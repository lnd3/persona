package release

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/buildattest"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/revocation"
)

// Inputs is what Verify reads. In the app: a revocation.RelaySource, the
// creator's revocation.Resolver result, and that resolver's
// ProvenHeights.
type Inputs struct {
	Source revocation.Source
	// Chain is the creator key's resolved chain (D002).
	Chain revocation.Result
	// Heights gives the lowest proven block height of each event id that
	// has one (NIP-03); ids without a proof are absent.
	Heights func(ctx context.Context, ids []string) (map[string]int64, error)
	// Granted checks a claim signed by another key for creator, under
	// a grant (D003). Nil: such claims never count.
	Granted func(ctx context.Context, evt *nostr.Event, creator string) (grant.Result, error)
}

// Signed is one release claim by a key in the creator's chain for the
// app and tag asked about.
type Signed struct {
	Signer  string `json:"signer"`
	EventID string `json:"event_id"`
	Height  int64  `json:"height"` // proven block height; 0 = not proven
	Commit  string `json:"commit"`
	Source  string `json:"source,omitempty"`
	// Match: every file checked is listed in the claim with the same hash.
	Match    bool     `json:"match"`
	Mismatch []string `json:"mismatch,omitempty"`
	// Valid: the signing key was good when the claim was made (below).
	Valid bool   `json:"valid"`
	Why   string `json:"why"`
	// Via: for a claim signed under a grant, the chain from the signer
	// up to the creator (D003).
	Via []grant.Hop `json:"via,omitempty"`
	// Pending: signed under a grant that allows it, but not every
	// timestamp is proven yet. Not Valid until it is.
	Pending bool `json:"pending,omitempty"`
}

// Rebuild is one reproduced-build attestation about the creator's key
// for this app and tag.
type Rebuild struct {
	Attester string   `json:"attester"`
	EventID  string   `json:"event_id"`
	Agrees   bool     `json:"agrees"` // every checked file it lists has the same hash
	Differs  []string `json:"differs,omitempty"`
}

// Report is the outcome of one check.
type Report struct {
	App      string            `json:"app"`
	Tag      string            `json:"tag"`
	Files    map[string]string `json:"files"`
	Chain    revocation.Result `json:"chain"`
	Signed   []Signed          `json:"signed"`
	Rebuilds []Rebuild         `json:"rebuilds"`
	// OK: some valid creator claim matches every file, and no valid
	// creator claim for the same release disagrees.
	OK       bool     `json:"ok"`
	Problems []string `json:"problems,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

// Agreeing is the number of distinct attesters whose rebuild agrees.
func (r Report) Agreeing() int {
	seen := map[string]bool{}
	for _, b := range r.Rebuilds {
		if b.Agrees {
			seen[b.Attester] = true
		}
	}
	return len(seen)
}

// Verify checks files (name -> SHA-256) against the release claims made
// by the creator's chain for app and tag. The rules (A021):
//
//   - A claim by the key the identity lives under now (Chain.Current)
//     is valid.
//   - A claim by a key that has since been revoked is valid only if its
//     OTS proof is at a lower block height than the revocation's
//     proven height. Unproven either way means it can't be ordered, so
//     it isn't valid (fail closed).
//   - One valid claim that matches is enough; a valid claim for the same
//     app and tag with different hashes is a problem whatever else
//     matches (it is what a stolen key would produce).
//
// Rebuild attestations are listed, not judged: which attesters count is
// the viewer's decision (D001: no global trust score).
func Verify(ctx context.Context, in Inputs, app, tag string, files map[string]string) (Report, error) {
	rep := Report{App: app, Tag: tag, Files: files, Chain: in.Chain, Signed: []Signed{}, Rebuilds: []Rebuild{}}
	if len(files) == 0 {
		return rep, fmt.Errorf("release: no files to check")
	}
	revokedAt := map[string]int64{} // key -> proven revocation height; 0 = revoked, unproven
	var keys []string
	for _, st := range in.Chain.Steps {
		keys = append(keys, st.Key)
		if st.State != revocation.Active {
			revokedAt[st.Key] = st.RevokedHeight
		}
	}
	if len(keys) == 0 {
		return rep, fmt.Errorf("release: the creator's key couldn't be resolved")
	}

	// Claims by the creator's keys, and claims about them (signed by
	// others under a grant).
	var claims []*nostr.Event
	about := map[string][]*nostr.Event{}
	for _, k := range keys {
		evs, err := in.Source.Authored(ctx, k)
		if err != nil {
			return rep, err
		}
		claims = append(claims, evs...)
		if about[k], err = in.Source.About(ctx, k); err != nil {
			return rep, err
		}
		claims = append(claims, about[k]...)
	}
	type found struct {
		evt *nostr.Event
		v   Value
	}
	var mine []found
	seen := map[string]bool{}
	for _, e := range claims {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		c, v, err := Parse(e)
		if err != nil || v.App != app || v.Tag != tag || !slices.Contains(keys, c.SubjectKey) {
			continue
		}
		if c.AttesterKey != c.SubjectKey && in.Granted == nil {
			continue
		}
		mine = append(mine, found{e, v})
	}
	var ids []string
	for _, f := range mine {
		ids = append(ids, f.evt.ID)
	}
	heights := map[string]int64{}
	if len(ids) > 0 && in.Heights != nil {
		h, err := in.Heights(ctx, ids)
		if err != nil {
			return rep, err
		}
		heights = h
	}
	mineByID := map[string]found{}
	for _, f := range mine {
		mineByID[f.evt.ID] = f
		s := Signed{Signer: f.evt.PubKey, EventID: f.evt.ID, Height: heights[f.evt.ID], Commit: f.v.Commit, Source: f.v.Source}
		s.Mismatch = compare(files, f.v.Artifacts, true)
		s.Match = len(s.Mismatch) == 0
		if subj := f.evt.Tags.Find("p").Value(); subj != f.evt.PubKey {
			g, err := in.Granted(ctx, f.evt, subj)
			if err != nil {
				return rep, err
			}
			s.Via = g.Path
			s.Valid = g.Status == grant.Valid
			s.Pending = g.Status == grant.Pending
			s.Why = "under a grant: " + g.Why
			if s.Valid && len(g.Path) > 0 {
				top := g.Path[0]
				label := top.Label
				if label == "" {
					label = "a grant"
				}
				s.Why = fmt.Sprintf("signed for the creator by %s under %q, granted until %s", top.Grantee[:12]+"…", label, top.NotAfter.Format("2006-01-02"))
			}
		} else {
			s.Valid, s.Why = valid(s, revokedAt, in.Chain.Current)
		}
		rep.Signed = append(rep.Signed, s)
	}
	sort.Slice(rep.Signed, func(i, j int) bool { return rep.Signed[i].EventID < rep.Signed[j].EventID })

	// good: some valid claim matches every file. conflict: two valid
	// claims list different hashes for a file being checked — what a
	// stolen key would produce, so it fails even if one of them matches.
	var good, conflict bool
	var valids []found
	for i, s := range rep.Signed {
		if s.Valid {
			good = good || s.Match
			valids = append(valids, mineByID[rep.Signed[i].EventID])
		}
	}
	for i := 0; i < len(valids) && !conflict; i++ {
		for j := i + 1; j < len(valids) && !conflict; j++ {
			for name := range files {
				hi, oki := valids[i].v.Artifacts[name]
				hj, okj := valids[j].v.Artifacts[name]
				if oki && okj && hi != hj {
					conflict = true
					rep.Problems = append(rep.Problems, fmt.Sprintf("the creator signed two different hashes for %s in %s %s (events %s and %s)",
						name, app, tag, valids[i].evt.ID, valids[j].evt.ID))
					break
				}
			}
		}
	}
	switch {
	case len(rep.Signed) == 0:
		rep.Problems = append(rep.Problems, fmt.Sprintf("no release claim for %s %s by this creator's key", app, tag))
	case len(valids) == 0 && slices.ContainsFunc(rep.Signed, func(s Signed) bool { return s.Pending && s.Match }):
		rep.Problems = append(rep.Problems, "signed under a grant, but its Bitcoin timestamps aren't proven yet (usually a few hours): check again later")
	case len(valids) == 0:
		rep.Problems = append(rep.Problems, "no release claim made with a key that was good at the time")
	case !good:
		var differ []string
		for _, s := range rep.Signed {
			if s.Valid {
				differ = append(differ, s.Mismatch...)
			}
		}
		slices.Sort(differ)
		rep.Problems = append(rep.Problems, "these files aren't what the creator signed: "+strings.Join(slices.Compact(differ), ", "))
	}
	if in.Chain.State != revocation.Active {
		rep.Notes = append(rep.Notes, fmt.Sprintf("the creator's key is %s now: don't trust releases it signs from here on", in.Chain.State))
	} else if len(in.Chain.Steps) > 1 {
		rep.Notes = append(rep.Notes, "the creator moved to a new key; its earlier key's releases count only if timestamped before that key was revoked")
	}
	rep.OK = good && !conflict

	// Rebuilds name the creator as subject (D006 §3), any key in the chain.
	for _, k := range keys {
		for _, e := range about[k] {
			c, v, err := buildattest.Parse(e)
			if err != nil || v.App != app || v.Tag != tag || c.SubjectKey != k {
				continue
			}
			d := compare(files, v.Artifacts, false)
			listed := 0
			for name := range files {
				if _, ok := v.Artifacts[name]; ok {
					listed++
				}
			}
			if listed == 0 {
				continue // a rebuild of other files only says nothing about these
			}
			rep.Rebuilds = append(rep.Rebuilds, Rebuild{Attester: c.AttesterKey, EventID: e.ID, Agrees: len(d) == 0, Differs: d})
		}
	}
	sort.Slice(rep.Rebuilds, func(i, j int) bool { return rep.Rebuilds[i].EventID < rep.Rebuilds[j].EventID })
	return rep, nil
}

// compare lists the checked files whose hash differs from listed. With
// strict, a file missing from listed counts as differing too.
func compare(files, listed map[string]string, strict bool) []string {
	var out []string
	for name, h := range files {
		l, ok := listed[name]
		if (!ok && strict) || (ok && l != h) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func valid(s Signed, revokedAt map[string]int64, current string) (bool, string) {
	r, revoked := revokedAt[s.Signer]
	switch {
	case !revoked && s.Signer == current:
		return true, "signed with the creator's current key"
	case !revoked:
		return false, "signed with a key that isn't the creator's current key"
	case r == 0:
		return false, "signed with a key that has been revoked; the revocation isn't timestamped yet, so the order can't be checked"
	case s.Height == 0:
		return false, "signed with a key that was later revoked, and this claim has no timestamp proving it came first"
	case s.Height < r:
		return true, fmt.Sprintf("timestamped at block %d, before the key was revoked at block %d", s.Height, r)
	default:
		return false, fmt.Sprintf("timestamped at block %d, not before the key's revocation at block %d", s.Height, r)
	}
}
