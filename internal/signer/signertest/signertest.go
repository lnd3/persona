// Package signertest is a stand-in signer for tests: the interface in
// docs/signer.md, with a user who answers as the test says.
package signertest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/signer"
)

// Signer is a running stand-in.
type Signer struct {
	URL string

	mu     sync.Mutex
	keys   []signer.Key
	secret map[string]string
	token  string
	// Fail answers every call with this status instead (423 locked, ...).
	fail int
	// refuse says no to access and signatures.
	refuse bool
	twist  func([]nostr.Event)
	asked  [][]nostr.Event
}

// New starts one. It stops with the test.
func New(t testing.TB) *Signer {
	s := &Signer{secret: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func (s *Signer) set(fn func()) { s.mu.Lock(); defer s.mu.Unlock(); fn() }

// Offer adds p under name to the keys offered to apps.
func (s *Signer) Offer(name string, p identity.Persona) {
	s.set(func() {
		s.keys = append(s.keys, signer.Key{PubKey: p.PublicKey, Name: name})
		s.secret[p.PublicKey] = p.PrivateKey
	})
}

// Withdraw stops offering every key.
func (s *Signer) Withdraw() { s.set(func() { s.keys = nil }) }

// Fail makes every call answer with code; 0 is back to normal.
func (s *Signer) Fail(code int) { s.set(func() { s.fail = code }) }

// Refuse makes the user say no.
func (s *Signer) Refuse(no bool) { s.set(func() { s.refuse = no }) }

// Revoke takes persona's access away.
func (s *Signer) Revoke() { s.set(func() { s.token = "" }) }

// Twist changes signed events before they're returned: a bad signer.
func (s *Signer) Twist(fn func([]nostr.Event)) { s.set(func() { s.twist = fn }) }

// Asked is every signing request so far.
func (s *Signer) Asked() [][]nostr.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]nostr.Event(nil), s.asked...)
}

func (s *Signer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	bad := func(code int) { answer(code, map[string]string{"error": "no: " + http.StatusText(code)}) }
	if r.Method != http.MethodPost || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		bad(http.StatusForbidden)
		return
	}
	if r.URL.Path == "/v1/apps/request" {
		var in struct{ Name, Scope string }
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name == "" || in.Scope != "nostr" {
			bad(http.StatusBadRequest)
			return
		}
		if s.refuse {
			bad(http.StatusForbidden)
			return
		}
		s.token = "main.token"
		answer(http.StatusOK, map[string]string{"token": s.token, "app": "1"})
		return
	}
	if s.token == "" || r.Header.Get("Authorization") != "Bearer "+s.token {
		bad(http.StatusUnauthorized)
		return
	}
	if s.fail != 0 {
		bad(s.fail)
		return
	}
	switch r.URL.Path {
	case "/v1/nostr/keys":
		answer(http.StatusOK, map[string]any{"keys": s.keys})
	case "/v1/nostr/sign":
		var in struct {
			PubKey string
			Events []nostr.Event
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Events) == 0 || len(in.Events) > signer.MaxBatch {
			bad(http.StatusBadRequest)
			return
		}
		offered := false
		for _, k := range s.keys {
			offered = offered || k.PubKey == in.PubKey
		}
		if !offered {
			bad(http.StatusNotFound)
			return
		}
		s.asked = append(s.asked, append([]nostr.Event(nil), in.Events...))
		if s.refuse {
			bad(http.StatusForbidden)
			return
		}
		for i := range in.Events {
			if err := in.Events[i].Sign(s.secret[in.PubKey]); err != nil {
				bad(http.StatusInternalServerError)
				return
			}
		}
		if s.twist != nil {
			s.twist(in.Events)
		}
		answer(http.StatusOK, map[string]any{"events": in.Events})
	default:
		bad(http.StatusNotFound)
	}
}
