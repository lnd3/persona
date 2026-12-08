package webui

// New keys from the user's own movement (superplan D019, through
// seedmix): the page collects mouse or touch movement with seedmix's
// collector and posts it here while the user moves; creating a key
// uses up the finished pool. Never OS randomness alone.

import (
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/lnd3/seedmix"

	"github.com/lnd3/persona/internal/identity"
)

var errNoMovement = errors.New("Move your mouse (or finger) around in the box until the bar is full, then try again.")

// handleMixStart begins a new collection, dropping any unfinished one.
func (s *Server) handleMixStart(w http.ResponseWriter, r *http.Request) {
	tok := seedmix.NewBrowserToken()
	s.mu.Lock()
	if s.mixPool != nil {
		s.mixPool.Discard()
	}
	s.mixPool, s.mixToken = seedmix.NewPointerPool(), tok
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"token": tok})
}

// handleMixEvents adds one post of movement.
func (s *Server) handleMixEvents(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	pool, tok := s.mixPool, s.mixToken
	s.mu.Unlock()
	host, _, _ := net.SplitHostPort(s.addr)
	if pool == nil {
		fail(w, http.StatusConflict, "no collection started")
		return
	}
	if err := seedmix.CheckBrowserRequest(r, tok, host); err != nil {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, seedmix.MaxBrowserBody))
	if err != nil {
		fail(w, http.StatusBadRequest, "too much at once")
		return
	}
	defer seedmix.Wipe(body)
	if err := pool.AddBrowserEvents(body); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	resp := map[string]any{"progress": pool.Progress(), "ready": false}
	switch err := pool.Ready(); {
	case err == nil:
		resp["ready"] = true
	case errors.Is(err, seedmix.ErrTooRegular):
		resp["why"] = "That looked too regular to be a hand's movement. Keep moving, less evenly."
	}
	writeJSON(w, http.StatusOK, resp)
}

// newPersona makes a key from the finished pool, using it up.
func (s *Server) newPersona(purpose string) (identity.Persona, error) {
	if s.cfg.NewKey != nil {
		return s.cfg.NewKey(purpose)
	}
	s.mu.Lock()
	pool := s.mixPool
	s.mixPool, s.mixToken = nil, ""
	s.mu.Unlock()
	if pool == nil {
		return identity.Persona{}, errNoMovement
	}
	in, err := pool.Sum()
	if err != nil {
		pool.Discard()
		return identity.Persona{}, errNoMovement
	}
	return identity.FromInput(purpose, in)
}
