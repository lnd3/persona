package grant

import (
	"context"
	"sync"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/revocation"
)

// FromResolver builds Check's inputs from D002's resolver: its relay
// source, its OTS proof heights at or below tip (Result.Tip of the same
// check), block times from its chain when the chain gives them, and its
// verdict on each key. Without a chain nothing is proven, so the best
// answer is Pending.
func FromResolver(r revocation.Resolver, tip int64) Inputs {
	var mu sync.Mutex
	type rev struct {
		st      revocation.Step
		revoked bool
	}
	revoked := map[string]rev{}
	return Inputs{
		Source: r.Source,
		Proven: func(ctx context.Context, ids []string) (map[string]Proof, error) {
			out := map[string]Proof{}
			bt, ok := r.Chain.(ots.BlockTimer)
			if !ok {
				return out, nil
			}
			hs, err := r.ProvenHeights(ctx, ids, tip)
			if err != nil {
				return nil, err
			}
			for id, h := range hs {
				t, err := bt.BlockTime(h)
				if err != nil {
					return nil, err
				}
				out[id] = Proof{Height: h, Time: t}
			}
			return out, nil
		},
		Revoked: func(ctx context.Context, key string) (revocation.Step, bool, error) {
			mu.Lock()
			v, ok := revoked[key]
			mu.Unlock()
			if ok {
				return v.st, v.revoked, nil
			}
			res, err := r.Resolve(ctx, key)
			if err != nil {
				return revocation.Step{}, false, err
			}
			if len(res.Steps) > 0 && res.Steps[0].State != revocation.Active {
				v = rev{res.Steps[0], true}
			}
			mu.Lock()
			revoked[key] = v
			mu.Unlock()
			return v.st, v.revoked, nil
		},
	}
}

// Checker is Check over FromResolver's inputs, for release.Inputs.
func Checker(r revocation.Resolver, tip int64) func(context.Context, *nostr.Event, string) (Result, error) {
	in := FromResolver(r, tip)
	return func(ctx context.Context, evt *nostr.Event, root string) (Result, error) {
		return Check(ctx, in, evt, root)
	}
}
