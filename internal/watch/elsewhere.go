package watch

import (
	"context"
	"sort"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
)

// Made is a claim signed by one of your keys.
type Made struct {
	Key       string `json:"key"`
	EventID   string `json:"event_id"`
	ClaimType string `json:"claim_type"`
	Height    int64  `json:"height"` // proven block; 0 = not proven (yet)
}

// Elsewhere is what your keys signed that this computer didn't, and the
// block D004 suggests marking them compromised since.
type Elsewhere struct {
	Foreign []Made `json:"foreign"`
	// LastKnown is the highest proven block of a claim this computer
	// signed with those keys; 0 if none is proven.
	LastKnown int64 `json:"last_known"`
	// Suggest is the suggested since_block: the earliest proven foreign
	// claim, or the block after LastKnown when a foreign claim isn't
	// proven yet (it may land in any block from now) or there is none.
	// 0 means no suggestion (nothing signed at all).
	Suggest int64 `json:"suggest"`
}

// Authored returns kind 3300 events authored by key.
type Authored func(ctx context.Context, key string) ([]*nostr.Event, error)

// Heights returns proven block heights for the ids that have one.
type Heights func(ctx context.Context, ids []string) (map[string]int64, error)

// SignedElsewhere lists the claims authored by keys whose ids aren't in
// known (what this computer signed or timestamped, ots.Known). keep, if
// set, narrows which claims count (say, only those under one grant).
// heights may be nil: nothing is then proven.
func SignedElsewhere(ctx context.Context, authored Authored, keys []string, known map[string]bool,
	heights Heights, keep func(attestation.Claim) bool) (Elsewhere, error) {
	var out Elsewhere
	type ev struct {
		m     Made
		known bool
	}
	var all []ev
	seen := map[string]bool{}
	var ids []string
	for _, k := range keys {
		evs, err := authored(ctx, k)
		if err != nil {
			return out, err
		}
		for _, e := range evs {
			c, err := attestation.Verify(e)
			if err != nil || c.AttesterKey != k || seen[e.ID] || (keep != nil && !keep(c)) {
				continue
			}
			seen[e.ID] = true
			ids = append(ids, e.ID)
			all = append(all, ev{Made{Key: k, EventID: e.ID, ClaimType: c.ClaimType}, known[e.ID]})
		}
	}
	h := map[string]int64{}
	if heights != nil && len(ids) > 0 {
		var err error
		if h, err = heights(ctx, ids); err != nil {
			return out, err
		}
	}
	unproven := false
	var earliest int64
	for _, x := range all {
		x.m.Height = h[x.m.EventID]
		if x.known {
			out.LastKnown = max(out.LastKnown, x.m.Height)
			continue
		}
		out.Foreign = append(out.Foreign, x.m)
		switch {
		case x.m.Height == 0:
			unproven = true
		case earliest == 0 || x.m.Height < earliest:
			earliest = x.m.Height
		}
	}
	sort.Slice(out.Foreign, func(i, j int) bool {
		a, b := out.Foreign[i], out.Foreign[j]
		if a.Height != b.Height {
			return a.Height < b.Height
		}
		return a.EventID < b.EventID
	})
	after := out.LastKnown + 1 // 1 when nothing of yours is proven: everything
	switch {
	case earliest > 0 && unproven:
		out.Suggest = min(earliest, after)
	case earliest > 0:
		out.Suggest = earliest
	case unproven:
		out.Suggest = after
	case out.LastKnown > 0:
		out.Suggest = after
	}
	return out, nil
}
