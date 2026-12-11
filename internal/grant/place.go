package grant

// Where a key sits among keys, from the grants it holds. Grants form a
// graph (a key can act for several grantors); it's drawn as a tree with
// one main parent per key, and the other grantors named beside it
// (superplan's recommendation, 2026-12-11).

import (
	"cmp"
	"slices"
)

// Parents returns the grantors of the active grants in held that pass
// ok, oldest grant first; the first is the main parent. A grantor
// appears once, at its oldest grant.
func Parents(held []Node, ok func(grantor string) bool) []string {
	var live []Node
	for _, n := range held {
		if n.Active() && (ok == nil || ok(n.Grantor)) {
			live = append(live, n)
		}
	}
	slices.SortStableFunc(live, func(a, b Node) int {
		return cmp.Or(cmp.Compare(a.Event.CreatedAt, b.Event.CreatedAt), cmp.Compare(a.Event.ID, b.Event.ID))
	})
	var out []string
	for _, n := range live {
		if !slices.Contains(out, n.Grantor) {
			out = append(out, n.Grantor)
		}
	}
	return out
}

// Root follows main parents up from the key that holds held (as Held
// returns it) and returns the top one: the identity it answers to, or
// key itself if it holds no active grant.
func Root(key string, held []Node) string {
	root, level := key, held
	for range MaxDepth + 1 {
		ps := Parents(level, nil)
		if len(ps) == 0 {
			break
		}
		root = ps[0]
		var next []Node
		for _, n := range level {
			if n.Active() && n.Grantor == root {
				next = append(next, n.Next...)
			}
		}
		level = next
	}
	return root
}
