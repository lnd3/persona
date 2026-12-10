package grant

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/revocation"
)

// Source supplies public events; revocation.RelaySource satisfies it.
type Source interface {
	// Authored returns kind 3300 events authored by key.
	Authored(ctx context.Context, key string) ([]*nostr.Event, error)
}

// Proof is when an event is proven to have existed: the lowest block
// height of a valid NIP-03 proof, and that block's time.
type Proof struct {
	Height int64
	Time   time.Time
}

// Inputs is what Check reads.
type Inputs struct {
	Source Source
	// Proven returns a Proof for each of ids that has one; ids without
	// one are absent.
	Proven func(ctx context.Context, ids []string) (map[string]Proof, error)
	// Revoked says whether key has been revoked (D002), and if so the
	// resolver's step for it: its proven revocation height (0: not
	// proven yet) and the block it was marked compromised since (D004).
	Revoked func(ctx context.Context, key string) (st revocation.Step, revoked bool, err error)
}

// Status is Check's verdict.
type Status string

const (
	Valid   Status = "valid"   // counts as the root's
	Pending Status = "pending" // would count, but timestamps aren't proven yet
	Invalid Status = "invalid"
)

// Hop is one grant of a chain, from the signer upward.
type Hop struct {
	Grantor  string    `json:"grantor"`
	Grantee  string    `json:"grantee"`
	Grant    string    `json:"grant"`  // grant event id
	Accept   string    `json:"accept"` // acceptance event id
	Label    string    `json:"label,omitempty"`
	NotAfter time.Time `json:"not_after"`
}

// Result is the outcome of one Check.
type Result struct {
	Status Status `json:"status"`
	Signer string `json:"signer"`
	Root   string `json:"root"`
	Path   []Hop  `json:"path,omitempty"` // empty when the root signed itself
	Why    string `json:"why"`
}

// Check decides whether evt (a signed kind 3300 claim) counts as made
// by root (D003 §3). It holds when evt is signed by root itself, or
// when some chain of accepted grants from root down to evt's signer
// passes every rule:
//
//   - each hop's grant, minus what was withdrawn from it before, allows
//     what the hop below did: evt's claim type and value at the bottom,
//     a narrower grant (and the right to grant) above it;
//   - each of those acts is OTS-proven no later than its grant's
//     not_after, and its created_at is inside the window. Without a
//     proof the answer is Pending, never Valid;
//   - a withdrawal counts unless both it and the act are proven and the
//     act is in an earlier block (the same block: the withdrawal wins);
//     withdrawals by the grantee or any grantor up the chain count;
//   - a withdrawal by a grantor (not the grantee) may name a since_block
//     (D004): then every act at or below that grant must be proven
//     before that block too, or it fails;
//   - no key on the chain was revoked before the act it signed (proven
//     earlier, or it fails: D002 fails closed), counting from the block
//     it was marked compromised since, if that's earlier (D004).
//
// At most MaxDepth grants. The first Valid chain wins; otherwise a
// Pending one; otherwise the first chain's reason.
func Check(ctx context.Context, in Inputs, evt *nostr.Event, root string) (Result, error) {
	res := Result{Status: Invalid, Signer: evt.PubKey, Root: root}
	c, err := attestation.Verify(evt)
	if err != nil {
		res.Why = err.Error()
		return res, nil
	}
	ck := &checker{in: in, authored: map[string][]*nostr.Event{}}
	if evt.PubKey == root {
		st, why, err := ck.direct(ctx, evt, root)
		if err != nil {
			return res, err
		}
		res.Status, res.Why = st, why
		return res, nil
	}
	paths, err := ck.paths(ctx, evt.PubKey, root, nil)
	if err != nil {
		return res, err
	}
	if len(paths) == 0 {
		res.Why = "no chain of accepted grants leads from the root to the signer"
		return res, nil
	}
	var pending *Result
	for _, p := range paths {
		st, why, err := ck.judge(ctx, evt, c, p)
		if err != nil {
			return res, err
		}
		r := Result{Status: st, Signer: res.Signer, Root: root, Path: hops(p), Why: why}
		switch st {
		case Valid:
			return r, nil
		case Pending:
			if pending == nil {
				pending = &r
			}
		default:
			if res.Path == nil {
				res = r
			}
		}
	}
	if pending != nil {
		return *pending, nil
	}
	return res, nil
}

type checker struct {
	in       Inputs
	authored map[string][]*nostr.Event
}

func (ck *checker) events(ctx context.Context, key string) ([]*nostr.Event, error) {
	if evs, ok := ck.authored[key]; ok {
		return evs, nil
	}
	evs, err := ck.in.Source.Authored(ctx, key)
	if err != nil {
		return nil, err
	}
	ck.authored[key] = evs
	return evs, nil
}

// link is one hop as found: the grant and its acceptance.
type link struct {
	grant  Grant
	accept string
}

func hops(p []link) []Hop {
	out := make([]Hop, len(p))
	for i, l := range p {
		_, until := l.grant.Value.Window()
		out[i] = Hop{Grantor: l.grant.Grantor, Grantee: l.grant.Grantee, Grant: l.grant.Event.ID, Accept: l.accept,
			Label: l.grant.Value.Label, NotAfter: until}
	}
	return out
}

// paths finds chains of accepted grants from root down to key, each at
// most MaxDepth long and without repeating a key.
func (ck *checker) paths(ctx context.Context, key, root string, below []link) ([][]link, error) {
	if len(below) >= MaxDepth {
		return nil, nil
	}
	evs, err := ck.events(ctx, key)
	if err != nil {
		return nil, err
	}
	var out [][]link
	for _, a := range evs {
		grantor, gid, ok := accepts(a)
		if !ok || visited(below, grantor) || grantor == key {
			continue
		}
		g, ok, err := ck.findGrant(ctx, grantor, gid)
		if err != nil {
			return nil, err
		}
		if !ok || g.Grantee != key {
			continue
		}
		chain := append(append([]link{}, below...), link{grant: g, accept: a.ID})
		if grantor == root {
			out = append(out, chain)
			continue
		}
		more, err := ck.paths(ctx, grantor, root, chain)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func visited(p []link, key string) bool {
	for _, l := range p {
		if l.grant.Grantee == key || l.grant.Grantor == key {
			return true
		}
	}
	return false
}

func (ck *checker) findGrant(ctx context.Context, grantor, id string) (Grant, bool, error) {
	evs, err := ck.events(ctx, grantor)
	if err != nil {
		return Grant{}, false, err
	}
	for _, e := range evs {
		if e.ID != id {
			continue
		}
		g, err := ParseGrant(e)
		if err != nil || g.Grantor != grantor {
			return Grant{}, false, nil
		}
		return g, true, nil
	}
	return Grant{}, false, nil
}

// direct judges a claim signed by the root itself: only revocation
// matters.
func (ck *checker) direct(ctx context.Context, evt *nostr.Event, root string) (Status, string, error) {
	proofs, err := ck.in.Proven(ctx, []string{evt.ID})
	if err != nil {
		return Invalid, "", err
	}
	if why, err := ck.revokedBefore(ctx, root, evt, proofs); err != nil || why != "" {
		return Invalid, why, err
	}
	return Valid, "signed by the root itself", nil
}

// revokedBefore says why key's revocation rules out act, or "".
func (ck *checker) revokedBefore(ctx context.Context, key string, act *nostr.Event, proofs map[string]Proof) (string, error) {
	st, revoked, err := ck.in.Revoked(ctx, key)
	if err != nil || !revoked {
		return "", err
	}
	ok, why := st.Before(proofs[act.ID].Height)
	if ok {
		return "", nil
	}
	return fmt.Sprintf("%s… by key %s…: %s", act.ID[:12], key[:12], why), nil
}

// judge applies every rule to one chain. p[0] is the grant the signer
// holds; p[len-1] was given by the root.
func (ck *checker) judge(ctx context.Context, evt *nostr.Event, c attestation.Claim, p []link) (Status, string, error) {
	// The acts: evt under p[0], p[0]'s grant event under p[1], and so on.
	acts := make([]*nostr.Event, len(p))
	acts[0] = evt
	for i := 1; i < len(p); i++ {
		acts[i] = p[i-1].grant.Event
	}
	top := p[len(p)-1].grant

	// Withdrawals of any grant on the chain, by its grantee or any
	// grantor at or above it.
	withdrawn := map[string][]*nostr.Event{} // grant id -> withdrawal events
	since := map[string][]*nostr.Event{}     // grant id -> a grantor's withdrawals naming a since_block
	ids := []string{top.Event.ID}
	for _, a := range acts {
		ids = append(ids, a.ID)
	}
	for i, l := range p {
		authors := []string{l.grant.Grantee}
		for j := i; j < len(p); j++ {
			authors = append(authors, p[j].grant.Grantor)
		}
		for _, who := range authors {
			evs, err := ck.events(ctx, who)
			if err != nil {
				return Invalid, "", err
			}
			for _, e := range evs {
				if w, ok := withdrawal(e); ok && w.Grant == l.grant.Event.ID && e.Tags.Find("p").Value() == l.grant.Grantee {
					withdrawn[w.Grant] = append(withdrawn[w.Grant], e)
					ids = append(ids, e.ID)
					// The grantee may give a grant up, but not void its
					// past: that's for those who gave it (D004).
					if who != l.grant.Grantee && attestation.SinceBlock(e) > 0 {
						since[w.Grant] = append(since[w.Grant], e)
					}
				}
			}
		}
	}
	proofs, err := ck.in.Proven(ctx, ids)
	if err != nil {
		return Invalid, "", err
	}

	unproven := false
	for i, l := range p {
		act := acts[i]
		g := l.grant
		label := g.Value.Label
		if label == "" {
			label = g.Event.ID[:12] + "…"
		}

		// What's left of the grant at the time of act.
		caps := g.Value.Capabilities
		for _, w := range withdrawn[g.Event.ID] {
			wp, wok := proofs[w.ID]
			ap, aok := proofs[act.ID]
			cut := wp.Height
			if slices.Contains(since[g.Event.ID], w) {
				cut = min(cut, attestation.SinceBlock(w))
			}
			if wok && aok && ap.Height < cut {
				continue // the act came first
			}
			wv, _ := withdrawal(w)
			if len(wv.Capabilities) == 0 {
				caps = nil
				break
			}
			var left []Capability
			for _, h := range caps {
				gone := false
				for _, x := range wv.Capabilities {
					if h.Equal(x) {
						gone = true
					}
				}
				if !gone {
					left = append(left, h)
				}
			}
			caps = left
		}
		eff := Value{Capabilities: caps}

		// A whole grant withdrawn since block N takes every act below it
		// from N on with it, sub-grants' acts included.
		for _, w := range since[g.Event.ID] {
			if wv, _ := withdrawal(w); len(wv.Capabilities) > 0 {
				continue // a partial one only narrows this hop, above
			}
			n := attestation.SinceBlock(w)
			if wp, ok := proofs[w.ID]; ok && wp.Height < n {
				n = wp.Height
			}
			for j := 0; j < i; j++ {
				if ap, ok := proofs[acts[j].ID]; !ok || ap.Height >= n {
					return Invalid, fmt.Sprintf("grant %q was withdrawn since block %d, and nothing timestamps %s… before that", label, n, acts[j].ID[:12]), nil
				}
			}
		}

		// What the act needed from it.
		if i == 0 {
			ok := false
			for _, h := range caps {
				if h.Allows(c.ClaimType, c.ClaimValue) {
					ok = true
				}
			}
			if !ok {
				return Invalid, fmt.Sprintf("grant %q doesn't allow %s with this value (or it was withdrawn first)", label, c.ClaimType), nil
			}
		} else {
			sub := p[i-1].grant.Value
			if !eff.Has(Capability{Can: GrantType}) {
				return Invalid, fmt.Sprintf("grant %q doesn't allow granting further (or that was withdrawn first)", label), nil
			}
			for _, x := range sub.Capabilities {
				if !eff.Has(x) {
					return Invalid, fmt.Sprintf("grant %q doesn't cover %s, which the grant below it gives", label, x), nil
				}
			}
			if sub.NotBefore < g.Value.NotBefore || sub.NotAfter > g.Value.NotAfter {
				return Invalid, fmt.Sprintf("the grant below %q reaches outside its window", label), nil
			}
		}

		// When the act was made.
		nb, na := g.Value.Window()
		made := time.Unix(int64(act.CreatedAt), 0).UTC()
		if made.Before(nb) || made.After(na) {
			return Invalid, fmt.Sprintf("%s… says it was made %s, outside grant %q's window (%s to %s)",
				act.ID[:12], made.Format(time.RFC3339), label, nb.Format("2006-01-02"), na.Format("2006-01-02")), nil
		}
		if ap, ok := proofs[act.ID]; !ok {
			unproven = true
		} else if ap.Time.After(na) {
			return Invalid, fmt.Sprintf("%s… is first proven at block %d (%s), after grant %q ended",
				act.ID[:12], ap.Height, ap.Time.Format(time.RFC3339), label), nil
		}

		// Keys revoked before they acted.
		if why, err := ck.revokedBefore(ctx, g.Grantee, act, proofs); err != nil || why != "" {
			return Invalid, why, err
		}
	}
	if why, err := ck.revokedBefore(ctx, top.Grantor, top.Event, proofs); err != nil || why != "" {
		return Invalid, why, err
	}
	if unproven {
		return Pending, "every grant allows it, but not every step has its Bitcoin timestamp yet (usually a few hours)", nil
	}
	return Valid, "every grant on the chain allows it, and its timestamps fall inside their windows", nil
}
