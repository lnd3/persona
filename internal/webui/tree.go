package webui

// The identity tree the page is built around: which of your keys acts
// for which. A key's place comes from the grants it holds, as found on
// the relays, so it's the same tree anyone else can see. Nothing about
// a key's kind is stored: a key sits under the key here it holds its
// oldest live grant from, and names any other grantors beside it.

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/relays"
)

// stamping reports whether one of your keys is still waiting for id's
// Bitcoin timestamp.
func (s *Server) stamping(id string) bool {
	for _, e := range s.entries() {
		if ots.Waiting(otsDir(e), id) {
			return true
		}
	}
	return false
}

// heldView is one grant a key here holds, without the chain above it.
type heldView struct {
	ID           string   `json:"id"`
	From         string   `json:"from"`
	FromLabel    string   `json:"from_label,omitempty"`
	Label        string   `json:"label"`
	Capabilities []string `json:"capabilities"`
	NotAfter     string   `json:"not_after"`
	State        string   `json:"state"`
	Active       bool     `json:"active"`
	Withdrawn    bool     `json:"withdrawn"`
	Expired      bool     `json:"expired"`
	Stamping     bool     `json:"stamping"`
	Created      int64    `json:"created"` // the grant's created_at: the oldest live one picks the main parent
}

// handleTree returns, for each key here whose public key is known, the
// grants it holds directly. Keys are looked up side by side; a key whose
// lookup failed is listed in "failed" and has no entry. "missing" are the
// relays that didn't answer everything: what only they hold isn't here,
// so a grant not accepted may be one whose acceptance wasn't seen.
func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()
	ctx, missing := relays.Track(ctx)
	src := grant.Once(s.cfg.Events) // most keys share a grantor
	labels := s.labels()
	now := s.cfg.Now()
	held := map[string][]heldView{}
	failed := []string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for pk, label := range labels {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ns, err := grant.Held(ctx, src, pk, now)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed = append(failed, label)
				return
			}
			vs := []heldView{}
			for _, n := range ns {
				vs = append(vs, s.heldView(n, labels))
			}
			held[label] = vs
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"held": held, "failed": failed, "missing": missing.Relays()})
}

func (s *Server) heldView(n grant.Node, labels map[string]string) heldView {
	_, until := n.Value.Window()
	v := heldView{ID: n.Event.ID, From: npub(n.Grantor), FromLabel: labels[n.Grantor], Label: n.Value.Label,
		NotAfter: until.Format(time.RFC3339), State: n.State(), Active: n.Active(),
		Withdrawn: n.Withdrawn, Expired: n.Expired, Stamping: s.stamping(n.Event.ID), Capabilities: []string{},
		Created: int64(n.Event.CreatedAt)}
	for _, c := range n.Value.Capabilities {
		if !slices.ContainsFunc(n.Partly, c.Equal) {
			v.Capabilities = append(v.Capabilities, c.String())
		}
	}
	return v
}
