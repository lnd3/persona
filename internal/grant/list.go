package grant

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
)

// ParseCapability reads NAME or NAME:field=value,field=value.
func ParseCapability(s string) (Capability, error) {
	name, rest, _ := strings.Cut(strings.TrimSpace(s), ":")
	c := Capability{Can: strings.TrimSpace(name)}
	if err := attestation.ValidateClaimType(c.Can); err != nil {
		return c, fmt.Errorf("capability %q: %w", s, err)
	}
	if rest != "" {
		c.Where = map[string]string{}
		for _, kv := range strings.Split(rest, ",") {
			k, v, ok := strings.Cut(kv, "=")
			k = strings.TrimSpace(k)
			if !ok || k == "" {
				return c, fmt.Errorf("capability %q: want NAME:field=value,...", s)
			}
			c.Where[k] = strings.TrimSpace(v)
		}
	}
	return c, nil
}

// ListSource supplies a key's own claims and the claims about it;
// revocation.RelaySource satisfies it.
type ListSource interface {
	Source
	About(ctx context.Context, key string) ([]*nostr.Event, error)
}

// Listed is one grant a key gave or holds, as the relays have it. It
// isn't a verdict: Check judges timestamps and chains.
type Listed struct {
	Grant
	Gave       bool         // me is the grantor; else the grantee
	Accepted   bool         // the grantee's acceptance was found
	AcceptedAt time.Time    // when it says it was signed (the latest, if several)
	Withdrawn  bool         // withdrawn entirely
	Partly     []Capability // capabilities withdrawn, when not entirely
	Expired    bool
}

// List finds the grants me gave and holds.
func List(ctx context.Context, src ListSource, me string, now time.Time) ([]Listed, error) {
	src = Once(src)
	mine, err := src.Authored(ctx, me)
	if err != nil {
		return nil, err
	}
	about, err := src.About(ctx, me)
	if err != nil {
		return nil, err
	}
	var out []Listed
	seen := map[string]bool{}
	var gees []string
	others := map[string][]*nostr.Event{} // grantees' own claims, for their acceptances and withdrawals
	for _, e := range append(append([]*nostr.Event{}, mine...), about...) {
		g, err := ParseGrant(e)
		if err != nil || seen[e.ID] || (g.Grantor != me && g.Grantee != me) {
			continue
		}
		seen[e.ID] = true
		out = append(out, Listed{Grant: g, Gave: g.Grantor == me})
		if g.Grantor == me {
			if _, ok := others[g.Grantee]; !ok {
				others[g.Grantee] = nil
				gees = append(gees, g.Grantee)
			}
		}
	}
	Ahead(ctx, src, gees)
	for _, k := range gees {
		if others[k], err = src.Authored(ctx, k); err != nil {
			return nil, err // without it "not accepted" would be a guess
		}
	}
	for i := range out {
		l := &out[i]
		_, until := l.Value.Window()
		l.Expired = now.After(until)
		evs := append(append([]*nostr.Event{}, mine...), about...)
		evs = append(evs, others[l.Grantee]...)
		for _, e := range evs {
			c, err := attestation.Verify(e)
			if err != nil {
				continue
			}
			if c.ClaimType == AcceptType && e.PubKey == l.Grantee {
				if _, id, ok := accepts(e); ok && id == l.Event.ID {
					l.Accepted = true
					if at := e.CreatedAt.Time(); at.After(l.AcceptedAt) {
						l.AcceptedAt = at
					}
				}
			}
			if c.ClaimType == WithdrawType && (e.PubKey == l.Grantee || e.PubKey == l.Grantor) {
				if w, ok := withdrawal(e); ok && w.Grant == l.Event.ID {
					if len(w.Capabilities) == 0 {
						l.Withdrawn = true
					} else {
						l.Partly = append(l.Partly, w.Capabilities...)
					}
				}
			}
		}
	}
	return out, nil
}

// State is a short description of l: accepted or not, withdrawn,
// expired.
func (l Listed) State() string {
	s := "not accepted"
	if l.Accepted {
		s = "accepted"
	}
	switch {
	case l.Withdrawn:
		s = "withdrawn"
	case len(l.Partly) > 0:
		s += ", partly withdrawn"
	}
	if l.Expired {
		s += ", expired"
	}
	return s
}

// Active reports whether l is accepted, not withdrawn and not expired
// (as far as a listing can tell).
func (l Listed) Active() bool { return l.Accepted && !l.Withdrawn && !l.Expired }
