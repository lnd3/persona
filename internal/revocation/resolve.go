package revocation

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/recovery"
	"github.com/lnd3/persona/internal/relays"
)

// State is what a reader concludes about one key.
type State string

const (
	Active    State = "active"    // not revoked
	Revoked   State = "revoked"   // revoked, no successor named
	Pending   State = "pending"   // revoked, one successor, window still open
	Contested State = "contested" // revoked, rival successors: nobody inherits
	Final     State = "final"     // revoked, successor final
)

// Source supplies the public events the reader procedure needs.
type Source interface {
	// About returns kind 3300 events tagged #p: key.
	About(ctx context.Context, key string) ([]*nostr.Event, error)
	// Authored returns kind 3300 events authored by key.
	Authored(ctx context.Context, key string) ([]*nostr.Event, error)
	// Proofs returns kind 1040 (NIP-03) events for the given event ids.
	Proofs(ctx context.Context, ids []string) ([]*nostr.Event, error)
}

// Candidate is a successor with the authority to claim succession.
type Candidate struct {
	Successor string
	Height    int64    // proven height of the succession; 0 = unproven
	Sources   []string // "self" or "guardians:<group>"
}

// Step is the reader's conclusion about one key in the chain.
type Step struct {
	Key           string
	State         State
	Successor     string // for Pending and Final
	Candidates    []Candidate
	RevokedHeight int64 // earliest proven revocation height; 0 = unproven or not revoked
	// CompromisedSince is the earliest since_block (D004) among the
	// revocations that count; 0 = none named.
	CompromisedSince int64
}

// Cutoff is the block from which the key's claims stop counting: the
// revocation's proven height, or the block it was marked compromised
// since if that's earlier. 0 means no proven cutoff (not revoked, or
// the revocation isn't proven yet, in which case nothing is ordered).
func (s Step) Cutoff() int64 {
	if s.RevokedHeight == 0 {
		return 0
	}
	if s.CompromisedSince > 0 && s.CompromisedSince < s.RevokedHeight {
		return s.CompromisedSince
	}
	return s.RevokedHeight
}

// Before explains whether a claim proven at height counts given this
// step: "" with ok when it was made in time, else why not. Only for a
// revoked step.
func (s Step) Before(height int64) (ok bool, why string) {
	cut := s.Cutoff()
	switch {
	case s.RevokedHeight == 0:
		return false, "the key has been revoked; the revocation isn't timestamped yet, so the order can't be checked"
	case height == 0:
		return false, "the key was later revoked, and nothing timestamps this claim before that"
	case height < cut && cut < s.RevokedHeight:
		return true, fmt.Sprintf("timestamped at block %d, before block %d, from which the key was marked compromised", height, cut)
	case height < cut:
		return true, fmt.Sprintf("timestamped at block %d, before the key was revoked at block %d", height, cut)
	case cut < s.RevokedHeight:
		return false, fmt.Sprintf("timestamped at block %d, after the key was marked compromised from block %d (revoked at block %d)", height, cut, s.RevokedHeight)
	default:
		return false, fmt.Sprintf("timestamped at block %d, not before the key's revocation at block %d", height, cut)
	}
}

// Result is the whole chain from the key asked about.
type Result struct {
	Steps   []Step
	Current string // the key the identity lives under now; "" if none
	State   State  // Active if Current is set, else the state that stopped the walk
	Tip     int64  // chain tip used; 0 = no chain, so nothing could be final
}

// Resolver runs D002's reader procedure.
type Resolver struct {
	Source Source
	// Chain verifies OTS proofs. Nil means proofs can't be checked:
	// revocation is still honoured, succession never becomes final.
	Chain ots.Chain

	// testHeights replaces OTS verification in tests (event id -> height).
	testHeights map[string]int64
}

// Resolve follows key's chain to its current key.
func (r Resolver) Resolve(ctx context.Context, key string) (Result, error) {
	var res Result
	if r.Chain != nil {
		if tip, err := r.Chain.TipHeight(); err == nil {
			res.Tip = tip
		}
	}
	seen := map[string]bool{}
	for depth := 0; ; depth++ {
		if depth >= MaxDepth || seen[key] {
			res.State = Contested // a cycle or an absurd chain gives nobody the identity
			return res, nil
		}
		seen[key] = true
		st, err := r.step(ctx, key, res.Tip)
		if err != nil {
			return res, err
		}
		res.Steps = append(res.Steps, st)
		switch st.State {
		case Active:
			res.Current, res.State = key, Active
			return res, nil
		case Final:
			key = st.Successor
		default:
			res.State = st.State
			return res, nil
		}
	}
}

// ProvenHeights returns, for each of ids that has a valid NIP-03 proof
// at or below tip, its lowest proven block height (D002's ordering).
// Ids without one are absent. tip is Result.Tip from the same check.
func (r Resolver) ProvenHeights(ctx context.Context, ids []string, tip int64) (map[string]int64, error) {
	return r.heights(ctx, ids, tip)
}

type idHeights map[string]int64 // event id -> lowest proven height

func (h idHeights) of(ids ...string) int64 {
	var best int64
	for _, id := range ids {
		if v := h[id]; v > 0 && (best == 0 || v < best) {
			best = v
		}
	}
	return best
}

func (r Resolver) heights(ctx context.Context, ids []string, tip int64) (idHeights, error) {
	h := idHeights{}
	if r.testHeights != nil {
		for _, id := range ids {
			if v := r.testHeights[id]; v > 0 && v <= tip {
				h[id] = v
			}
		}
		return h, nil
	}
	if r.Chain == nil || tip == 0 || len(ids) == 0 {
		return h, nil
	}
	proofs, err := r.Source.Proofs(ctx, ids)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for _, p := range proofs {
		t := p.Tags.Find("e")
		if t == nil || !want[t[1]] {
			continue
		}
		height, ok, _ := ots.ProvenHeight(p, t[1], r.Chain)
		if ok && height <= tip && (h[t[1]] == 0 || height < h[t[1]]) {
			h[t[1]] = height
		}
	}
	return h, nil
}

func verified(evs []*nostr.Event) []attestation.Claim {
	var out []attestation.Claim
	ids := map[string]bool{}
	for _, e := range evs {
		c, err := attestation.Verify(e)
		if err != nil || ids[e.ID] {
			continue
		}
		ids[e.ID] = true
		out = append(out, c)
	}
	return out
}

type round struct{ group, nonce, successor string }

func (r Resolver) step(ctx context.Context, key string, tip int64) (Step, error) {
	about, err := r.Source.About(ctx, key)
	if err != nil {
		return Step{}, err
	}
	authored, err := r.Source.Authored(ctx, key)
	if err != nil {
		return Step{}, err
	}

	type claimEv struct {
		c  attestation.Claim
		id string
	}
	var selfRevokes, guardianRevokes, accepts []claimEv
	var designations []attestation.Claim
	var ids []string
	byID := map[string]bool{}
	for _, e := range about {
		c, err := attestation.Verify(e)
		if err != nil || c.SubjectKey != key || byID[e.ID] {
			continue
		}
		byID[e.ID] = true
		switch c.ClaimType {
		case RevokeClaimType:
			if _, err := ParseRevoke(c); err != nil {
				continue
			}
			if c.AttesterKey == key {
				selfRevokes = append(selfRevokes, claimEv{c, e.ID})
			} else {
				guardianRevokes = append(guardianRevokes, claimEv{c, e.ID})
			}
			ids = append(ids, e.ID)
		case SuccessorClaimType:
			if c.ClaimValue == successorAccept && c.AttesterKey != key {
				accepts = append(accepts, claimEv{c, e.ID})
				ids = append(ids, e.ID)
			}
		}
	}
	// Guardian designations count only if the key itself made them:
	// anyone can publish a recovery_guardian claim naming anyone.
	for _, c := range verified(authored) {
		if c.AttesterKey == key && c.ClaimType == recovery.GuardianClaimType {
			designations = append(designations, c)
		}
	}

	h, err := r.heights(ctx, ids, tip)
	if err != nil {
		return Step{}, err
	}

	st := Step{Key: key, State: Active}
	revoked := false
	type src struct {
		height int64
		name   string
	}
	sources := map[string][]src{} // successor -> sources of authority

	for _, sr := range selfRevokes {
		v, _ := ParseRevoke(sr.c)
		revoked = true
		st.RevokedHeight = minProven(st.RevokedHeight, h.of(sr.id))
		st.CompromisedSince = minProven(st.CompromisedSince, sr.c.SinceBlock)
		if v.Successor != "" {
			sources[v.Successor] = append(sources[v.Successor], src{h.of(sr.id), "self"})
		}
	}

	rounds := map[round][]claimEv{}
	for _, gr := range guardianRevokes {
		v, _ := ParseRevoke(gr.c)
		k := round{v.Group, v.Nonce, v.Successor}
		rounds[k] = append(rounds[k], gr)
	}
	for k, claims := range rounds {
		threshold, guardians, err := recovery.GuardianSet(designations, k.group)
		if err != nil {
			continue
		}
		perGuardian := map[string]int64{} // guardian -> lowest proven height (0 = unproven)
		sinceBy := map[string]int64{}     // guardian -> lowest since_block named (0 = none)
		for _, gr := range claims {
			if !guardians[gr.c.AttesterKey] {
				continue
			}
			sinceBy[gr.c.AttesterKey] = minProven(sinceBy[gr.c.AttesterKey], gr.c.SinceBlock)
			hh := h.of(gr.id)
			if cur, ok := perGuardian[gr.c.AttesterKey]; !ok || (hh > 0 && (cur == 0 || hh < cur)) {
				perGuardian[gr.c.AttesterKey] = hh
			}
		}
		if len(perGuardian) < threshold {
			continue
		}
		revoked = true
		// The quorum existed once threshold-many proofs did.
		var proven []int64
		for _, hh := range perGuardian {
			if hh > 0 {
				proven = append(proven, hh)
			}
		}
		var roundHeight int64
		if len(proven) >= threshold {
			sort.Slice(proven, func(i, j int) bool { return proven[i] < proven[j] })
			roundHeight = proven[threshold-1]
		}
		st.RevokedHeight = minProven(st.RevokedHeight, roundHeight)
		// A guardian naming block N also agrees to any later cutoff, so
		// the quorum's cutoff is the threshold-th lowest block named.
		var named []int64
		for _, n := range sinceBy {
			if n > 0 {
				named = append(named, n)
			}
		}
		if len(named) >= threshold {
			sort.Slice(named, func(i, j int) bool { return named[i] < named[j] })
			st.CompromisedSince = minProven(st.CompromisedSince, named[threshold-1])
		}
		if k.successor != "" {
			sources[k.successor] = append(sources[k.successor], src{roundHeight, "guardians:" + k.group})
		}
	}

	if !revoked {
		return st, nil
	}
	st.State = Revoked

	// A successor counts only if it accepted.
	acceptHeight := map[string]int64{}
	accepted := map[string]bool{}
	for _, a := range accepts {
		s := a.c.AttesterKey
		accepted[s] = true
		acceptHeight[s] = minProven(acceptHeight[s], h.of(a.id))
	}
	for s, srcs := range sources {
		if !accepted[s] {
			continue
		}
		c := Candidate{Successor: s}
		for _, x := range srcs {
			c.Sources = append(c.Sources, x.name)
			if x.height > 0 && acceptHeight[s] > 0 {
				c.Height = minProven(c.Height, max(x.height, acceptHeight[s]))
			}
		}
		sort.Strings(c.Sources)
		st.Candidates = append(st.Candidates, c)
	}
	sort.Slice(st.Candidates, func(i, j int) bool { return st.Candidates[i].Successor < st.Candidates[j].Successor })
	if len(st.Candidates) == 0 {
		return st, nil
	}
	decide(&st, tip)
	return st, nil
}

// decide applies D002's finality rule to a revoked step's candidates.
func decide(st *Step, tip int64) {
	var earliest *Candidate
	for i := range st.Candidates {
		c := &st.Candidates[i]
		if c.Height > 0 && (earliest == nil || c.Height < earliest.Height) {
			earliest = c
		}
	}
	if earliest == nil { // nothing proven
		if len(st.Candidates) == 1 {
			st.State, st.Successor = Pending, st.Candidates[0].Successor
		} else {
			st.State = Contested
		}
		return
	}
	windowOpen := tip-earliest.Height < Window
	for _, c := range st.Candidates {
		if c.Successor == earliest.Successor {
			continue
		}
		// A proven rival inside the earliest one's window contests it.
		if c.Height > 0 && c.Height < earliest.Height+Window {
			st.State = Contested
			return
		}
		// An unproven rival contests only while the window is open;
		// afterwards it can't be placed inside the window.
		if c.Height == 0 && windowOpen {
			st.State = Contested
			return
		}
	}
	st.Successor = earliest.Successor
	if windowOpen {
		st.State = Pending
	} else {
		st.State = Final
	}
}

func minProven(a, b int64) int64 {
	if a == 0 {
		return b
	}
	if b == 0 || a < b {
		return a
	}
	return b
}

// RelaySource is a Source over Nostr relays, verifying every event and
// not trusting relays to filter (relays.Fetch).
type RelaySource struct{ URLs []string }

func (s RelaySource) fetch(ctx context.Context, f nostr.Filter) ([]*nostr.Event, error) {
	got, err := relays.Fetch(ctx, f, s.URLs)
	if err != nil {
		return nil, err
	}
	for _, r := range got.Results {
		if r.Err == nil {
			return got.Events, nil
		}
	}
	var errs []string
	for _, r := range got.Results {
		errs = append(errs, fmt.Sprintf("%s: %v", r.Relay, r.Err))
	}
	return nil, fmt.Errorf("revocation: no relay answered (%s)", strings.Join(errs, "; "))
}

func (s RelaySource) About(ctx context.Context, key string) ([]*nostr.Event, error) {
	return s.fetch(ctx, nostr.Filter{Kinds: []int{attestation.Kind}, Tags: nostr.TagMap{"p": {key}}, Limit: 500})
}

func (s RelaySource) Authored(ctx context.Context, key string) ([]*nostr.Event, error) {
	return s.fetch(ctx, nostr.Filter{Kinds: []int{attestation.Kind}, Authors: []string{key}, Limit: 500})
}

func (s RelaySource) Proofs(ctx context.Context, ids []string) ([]*nostr.Event, error) {
	return s.fetch(ctx, nostr.Filter{Kinds: []int{nostr.KindOpenTimestamps}, Tags: nostr.TagMap{"e": ids}, Limit: 500})
}
