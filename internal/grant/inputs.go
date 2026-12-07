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
	revoked := map[string][2]int64{} // key -> {height, revoked 0/1}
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
		Revoked: func(ctx context.Context, key string) (int64, bool, error) {
			mu.Lock()
			v, ok := revoked[key]
			mu.Unlock()
			if ok {
				return v[0], v[1] == 1, nil
			}
			res, err := r.Resolve(ctx, key)
			if err != nil {
				return 0, false, err
			}
			v = [2]int64{0, 0}
			if len(res.Steps) > 0 && res.Steps[0].State != revocation.Active {
				v = [2]int64{res.Steps[0].RevokedHeight, 1}
			}
			mu.Lock()
			revoked[key] = v
			mu.Unlock()
			return v[0], v[1] == 1, nil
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
