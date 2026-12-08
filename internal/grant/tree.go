package grant

import (
	"context"
	"slices"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// Node is one grant in a key's tree. Next are the grants beyond it: in
// the tree below a key, the grants its grantee gave on; above a key,
// the grants its grantor holds. A key can hold grants from several
// grantors (A -> U and B -> U); each is its own branch, counts only for
// its own grantor, and is withdrawn on its own.
type Node struct {
	Listed
	Depth int    // 1 for the key's own grants
	Next  []Node `json:"next"`
	// Withdrawers are the keys whose withdrawal of this grant counts:
	// its grantee, its grantor and every grantor above it on this path.
	Withdrawers []string
}

// Onward reports whether the grant lets its grantee grant further. A
// grant below one that doesn't never counts for that grantor (Check
// requires it), though the tree still shows it.
func (n Node) Onward() bool {
	for _, c := range n.Value.Capabilities {
		if c.Can == GrantType && !slices.ContainsFunc(n.Partly, c.Equal) {
			return true
		}
	}
	return false
}

// Tree finds the grants above me (where its authority comes from) and
// below it (what it handed on), each up to MaxDepth grants away. Like
// List it describes what the relays have; Check judges.
func Tree(ctx context.Context, src ListSource, me string, now time.Time) (up, down []Node, err error) {
	w := &walker{src: src, now: now, authored: map[string][]*nostr.Event{}, about: map[string][]*nostr.Event{}}
	if down, err = w.down(ctx, me, []string{me}, 1); err != nil {
		return nil, nil, err
	}
	if up, err = w.up(ctx, me, []string{me}, 1); err != nil {
		return nil, nil, err
	}
	return up, down, nil
}

// Held finds only the grants above me: the half of Tree a key's place
// among your keys needs.
func Held(ctx context.Context, src ListSource, me string, now time.Time) ([]Node, error) {
	w := &walker{src: src, now: now, authored: map[string][]*nostr.Event{}, about: map[string][]*nostr.Event{}}
	return w.up(ctx, me, []string{me}, 1)
}

type walker struct {
	src      ListSource
	now      time.Time
	authored map[string][]*nostr.Event
	about    map[string][]*nostr.Event
}

func (w *walker) by(ctx context.Context, k string) ([]*nostr.Event, error) {
	if evs, ok := w.authored[k]; ok {
		return evs, nil
	}
	evs, err := w.src.Authored(ctx, k)
	if err != nil {
		return nil, err
	}
	w.authored[k] = evs
	return evs, nil
}

func (w *walker) of(ctx context.Context, k string) ([]*nostr.Event, error) {
	if evs, ok := w.about[k]; ok {
		return evs, nil
	}
	evs, err := w.src.About(ctx, k)
	if err != nil {
		return nil, err
	}
	w.about[k] = evs
	return evs, nil
}

// state fills in acceptance (the grantee's) and withdrawals (by any of
// withdrawers).
func (w *walker) state(ctx context.Context, n *Node) error {
	_, until := n.Value.Window()
	n.Expired = w.now.After(until)
	gee, err := w.by(ctx, n.Grantee)
	if err != nil {
		return err
	}
	for _, e := range gee {
		if _, id, ok := accepts(e); ok && id == n.Event.ID && e.PubKey == n.Grantee {
			n.Accepted = true
		}
	}
	for _, k := range n.Withdrawers {
		evs, err := w.by(ctx, k)
		if err != nil {
			return err
		}
		for _, e := range evs {
			wv, ok := withdrawal(e)
			if !ok || wv.Grant != n.Event.ID || e.PubKey != k || e.Tags.Find("p").Value() != n.Grantee {
				continue
			}
			if len(wv.Capabilities) == 0 {
				n.Withdrawn = true
			} else {
				for _, c := range wv.Capabilities {
					if !slices.ContainsFunc(n.Partly, c.Equal) {
						n.Partly = append(n.Partly, c)
					}
				}
			}
		}
	}
	return nil
}

// down lists the grants key gave; path is the keys from the tree's
// root down to key (to stop cycles and know who's above).
func (w *walker) down(ctx context.Context, key string, path []string, depth int) ([]Node, error) {
	evs, err := w.by(ctx, key)
	if err != nil {
		return nil, err
	}
	var out []Node
	seen := map[string]bool{}
	for _, e := range evs {
		g, err := ParseGrant(e)
		if err != nil || g.Grantor != key || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		n := Node{Listed: Listed{Grant: g, Gave: true}, Depth: depth}
		n.Withdrawers = append(slices.Clone(path), g.Grantee)
		if err := w.state(ctx, &n); err != nil {
			return nil, err
		}
		if depth < MaxDepth && n.Accepted && !slices.Contains(path, g.Grantee) {
			if n.Next, err = w.down(ctx, g.Grantee, append(slices.Clone(path), g.Grantee), depth+1); err != nil {
				return nil, err
			}
		}
		out = append(out, n)
	}
	return out, nil
}

// up lists the grants key holds; path is the keys from the tree's root
// up to key.
func (w *walker) up(ctx context.Context, key string, path []string, depth int) ([]Node, error) {
	evs, err := w.of(ctx, key)
	if err != nil {
		return nil, err
	}
	var out []Node
	seen := map[string]bool{}
	for _, e := range evs {
		g, err := ParseGrant(e)
		if err != nil || g.Grantee != key || seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		n := Node{Listed: Listed{Grant: g}, Depth: depth}
		if depth < MaxDepth && !slices.Contains(path, g.Grantor) {
			if n.Next, err = w.up(ctx, g.Grantor, append(slices.Clone(path), g.Grantor), depth+1); err != nil {
				return nil, err
			}
		}
		// Above this grant: its grantor's own grantors, all the way up.
		n.Withdrawers = append([]string{g.Grantee, g.Grantor}, grantorsIn(n.Next)...)
		if err := w.state(ctx, &n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func grantorsIn(ns []Node) []string {
	var out []string
	for _, n := range ns {
		if !slices.Contains(out, n.Grantor) {
			out = append(out, n.Grantor)
		}
		for _, k := range grantorsIn(n.Next) {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// Find returns the node for grant id in ns, at any depth.
func Find(ns []Node, id string) (Node, bool) {
	for _, n := range ns {
		if n.Event.ID == id {
			return n, true
		}
		if f, ok := Find(n.Next, id); ok {
			return f, true
		}
	}
	return Node{}, false
}
