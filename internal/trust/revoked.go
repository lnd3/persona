package trust

import (
	"context"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/revocation"
)

// KeyResolver runs D002's reader procedure for one key.
type KeyResolver func(ctx context.Context, pubkey string) (revocation.Result, error)

// Resolved is a revocation-aware trust computation (D002 "Trust").
type Resolved struct {
	// Weights: trust in each key's claims. A revoked key keeps the
	// weight it was given, but Score only counts its claims that are
	// proven to predate the revocation.
	Weights Weights
	// Steps: what the reader concluded about every key it met.
	Steps map[string]revocation.Step
}

// ComputeResolved is Compute with revocation honoured:
//   - trust given to a key whose chain ends at a current key passes to
//     every key on that chain at the same weight, and the walk goes on
//     from the current key ("continues the identity");
//   - a revoked key whose succession is pending or contested, or that
//     has no successor, keeps its weight but its trust edges are not
//     followed: nothing it vouches for gains trust through it.
//
// Revoked keys' outgoing edges are dropped entirely, even ones proven
// to predate the revocation — stricter than D002 allows, and simpler;
// the owner re-issues edges from the successor.
func ComputeResolved(ctx context.Context, fetch EdgeFetcher, resolve KeyResolver, seed []string) (Resolved, error) {
	out := Resolved{Weights: Weights{}, Steps: map[string]revocation.Step{}}
	results := map[string]revocation.Result{}

	type entry struct {
		pubkey string
		weight float64
		depth  int
	}
	// admit gives pk (and its chain) weight w and returns the key whose
	// edges should be followed, or "" if none.
	admit := func(pk string, w float64) (string, error) {
		res, ok := results[pk]
		if !ok {
			var err error
			if res, err = resolve(ctx, pk); err != nil {
				return "", err
			}
			results[pk] = res
			for _, st := range res.Steps {
				out.Steps[st.Key] = st
			}
		}
		raise := func(k string) {
			if out.Weights[k] < w {
				out.Weights[k] = w
			}
		}
		raise(pk)
		for _, st := range res.Steps {
			raise(st.Key)
		}
		return res.Current, nil
	}

	var frontier []entry
	for _, pk := range seed {
		cur, err := admit(pk, directWeight)
		if err != nil {
			return out, err
		}
		if cur != "" {
			frontier = append(frontier, entry{cur, directWeight, 1})
		}
	}
	expanded := map[string]float64{}
	for len(frontier) > 0 {
		var next []entry
		for _, e := range frontier {
			if e.depth >= MaxDepth {
				continue
			}
			if w, ok := expanded[e.pubkey]; ok && w >= e.weight {
				continue
			}
			expanded[e.pubkey] = e.weight
			children, err := fetch(ctx, e.pubkey)
			if err != nil {
				return out, err
			}
			cw := e.weight / 2
			for _, child := range children {
				if existing, ok := out.Weights[child]; ok && existing >= cw {
					continue
				}
				cur, err := admit(child, cw)
				if err != nil {
					return out, err
				}
				if cur != "" {
					next = append(next, entry{cur, cw, e.depth + 1})
				}
			}
		}
		frontier = next
	}
	return out, nil
}

// ScoreResolved is Score with revocation honoured: a claim whose
// attester is revoked counts only if proven (OTS, event id -> block
// height in proven) to predate the revocation's earliest proven height,
// or the block it was marked compromised since (D004) if earlier.
// created_at can't be used for this: the thief chooses it.
func ScoreResolved(events []*nostr.Event, r Resolved, proven map[string]int64) map[string][]ScoredClaim {
	var kept []*nostr.Event
	for _, evt := range events {
		claim, err := attestation.Verify(evt)
		if err != nil {
			continue
		}
		if st, ok := r.Steps[claim.AttesterKey]; ok && st.State != revocation.Active {
			h := proven[evt.ID]
			if ok, _ := st.Before(h); !ok {
				continue
			}
		}
		kept = append(kept, evt)
	}
	return Score(kept, r.Weights)
}
