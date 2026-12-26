package webui

// Identities whose key is kept in a signer outside persona (D007),
// notevault first. Once the user has connected it, the keys it offers
// show up here by themselves, and signing with one asks the signer, whose
// own window asks the user. persona never gets such a key. Without a
// signer nothing here runs.

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/signer"
)

// How the signer, or a key in it, stands.
const (
	sigOff     = "off"     // not connected
	sigOK      = "ok"      // answers
	sigLocked  = "locked"  // the user must unlock it
	sigStopped = "stopped" // doesn't answer
	sigDenied  = "denied"  // doesn't allow persona any more
	sigGone    = "gone"    // a key it doesn't offer (any more)
)

// signerEvery is how often the signer is asked which keys it offers.
const signerEvery = 10 * time.Second

type signerConn struct {
	round   sync.Mutex // one refresh or change of the connection at a time
	mu      sync.Mutex
	stop    context.CancelFunc // ends a request for access; nil if none waits
	state   string
	problem string
	offered map[string]string // public key -> name in the signer
}

// note keeps what a call to the signer showed about it.
func (c *signerConn) note(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.problem = ""
	switch {
	case err == nil:
		c.state = sigOK
	case errors.Is(err, signer.ErrLocked):
		c.state = sigLocked
	case errors.Is(err, signer.ErrNoAccess):
		c.state = sigDenied
	case errors.Is(err, signer.ErrNotRunning):
		c.state = sigStopped
	default:
		c.state, c.problem = sigStopped, err.Error()
	}
}

// keyState is how the key pk in the signer stands.
func (c *signerConn) keyState(pk string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == "" {
		return sigOff
	}
	if c.state == sigOK && c.offered[pk] == "" {
		return sigGone
	}
	return c.state
}

// askSigner is the signer as an identity.Signer for one request.
type askSigner struct {
	s   *Server
	ctx context.Context
}

func (a *askSigner) SignEvents(pk string, evts []nostr.Event) ([]nostr.Event, error) {
	c, ok := signer.Load(a.s.ring().Root)
	if !ok {
		return nil, errors.New("this key is in " + signer.Name + ": connect it first (⋮, \"Keys in " + signer.Name + "\")")
	}
	out, err := (&signer.Bound{Client: c, Ctx: a.ctx}).SignEvents(pk, evts)
	if errors.Is(err, signer.ErrLocked) || errors.Is(err, signer.ErrNoAccess) || errors.Is(err, signer.ErrNotRunning) {
		a.s.signer.note(err)
	}
	return out, err
}

// key is what signs as e: its unlocked record, or for a key in the
// signer one that asks there. nil if it's locked here. ctx ends the wait
// for the user's answer in the signer.
func (s *Server) key(ctx context.Context, e keyring.Entry) *keystore.Record {
	s.mu.Lock()
	rec := s.keys[e.Label]
	s.mu.Unlock()
	if rec == nil && e.InSigner {
		rec = &keystore.Record{Persona: identity.Persona{PublicKey: e.PubKey, Signer: &askSigner{s, ctx}}}
	}
	return rec
}

// refreshSigner asks the signer for its keys and adds the new ones.
func (s *Server) refreshSigner(ctx context.Context) {
	s.signer.round.Lock()
	defer s.signer.round.Unlock()
	root := s.ring().Root
	c, ok := signer.Load(root)
	if !ok {
		s.signer.mu.Lock()
		s.signer.state, s.signer.problem, s.signer.offered = "", "", nil
		s.signer.mu.Unlock()
		return
	}
	keys, err := c.Keys(ctx)
	if ctx.Err() != nil {
		return
	}
	if err == nil {
		_, err = s.ring().SyncSigner(s.entries(), keys)
	}
	if keys != nil {
		offered := map[string]string{}
		for _, k := range keys {
			offered[k.PubKey] = k.Name
			if k.Name == "" {
				offered[k.PubKey] = k.PubKey
			}
		}
		s.signer.mu.Lock()
		s.signer.offered = offered
		s.signer.mu.Unlock()
	}
	s.signer.note(err)
}

// nameSigned asks the signer on which computer the events that raise a
// warning here were signed. That names the computer in the warning; only
// the user's answer clears it.
func (s *Server) nameSigned(ctx context.Context) {
	c, ok := signer.Load(s.ring().Root)
	if !ok {
		return
	}
	ask := map[string][]string{}
	s.mu.Lock()
	for _, f := range s.foreign {
		ask[f.key] = append(ask[f.key], f.EventID)
	}
	if s.report != nil {
		for _, f := range s.report.Findings {
			if !f.Mine {
				ask[f.Attester] = append(ask[f.Attester], f.EventID)
			}
		}
	}
	s.mu.Unlock()
	// It only offers some keys: asking about others tells it nothing it
	// needs to know.
	for k := range ask {
		if s.signer.keyState(k) != sigOK {
			delete(ask, k)
		}
	}
	if added, _ := s.devices().AskSigner(ctx, c, ask); added {
		s.loadShared()
	}
}

// nameEvery is how many rounds of RunSigner pass between asking again
// about warnings: the signer's own record may arrive after the event.
const nameEvery = 6

// RunSigner follows the signer, once connected, until ctx ends.
func (s *Server) RunSigner(ctx context.Context) {
	t := time.NewTicker(signerEvery)
	defer t.Stop()
	for n := 1; ; n++ {
		s.refreshSigner(ctx)
		if n%nameEvery == 0 {
			s.nameSigned(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// connectSigner asks for access and waits for the user in the signer.
func (s *Server) connectSigner(ctx context.Context) {
	c := signer.Client{URL: s.cfg.Signer}
	tok, err := c.RequestAccess(ctx)
	canceled := ctx.Err() != nil
	if err == nil && !canceled {
		c.Token = tok
		s.signer.round.Lock()
		err = signer.Save(s.ring().Root, c)
		s.signer.round.Unlock()
	}
	if err == nil && !canceled {
		s.refreshSigner(ctx)
	}
	s.signer.mu.Lock()
	defer s.signer.mu.Unlock()
	if canceled {
		return // whoever canceled has cleared stop
	}
	s.signer.stop = nil
	if err != nil {
		s.signer.problem = err.Error()
	}
}

type signerView struct {
	Name    string          `json:"name"`
	State   string          `json:"state"`
	Asking  bool            `json:"asking"`
	Problem string          `json:"problem,omitempty"`
	Keys    []signerKeyView `json:"keys"`
}

// signerKeyView is a key the signer offers, and what it's called here.
type signerKeyView struct {
	Name  string `json:"name"`
	Npub  string `json:"npub"`
	Label string `json:"label"`
	// Here: persona has the key as well, in its own keystore.
	Here bool `json:"here"`
}

func (s *Server) signerView(entries []keyring.Entry) signerView {
	s.signer.mu.Lock()
	defer s.signer.mu.Unlock()
	v := signerView{Name: signer.Name, State: s.signer.state, Asking: s.signer.stop != nil, Problem: s.signer.problem, Keys: []signerKeyView{}}
	if v.State == "" {
		v.State = sigOff
	}
	for _, e := range entries {
		if name := s.signer.offered[e.PubKey]; name != "" && e.PubKey != "" {
			v.Keys = append(v.Keys, signerKeyView{Name: name, Npub: npub(e.PubKey), Label: e.Label, Here: !e.InSigner})
		}
	}
	return v
}

// handleSigner connects or disconnects the signer, or looks again.
// Connecting waits for the user in the signer, so it goes on after this
// answers; the page follows the state.
func (s *Server) handleSigner(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Do string `json:"do"` // on, off or check
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	switch req.Do {
	case "on":
		s.signer.mu.Lock()
		if s.signer.stop != nil {
			s.signer.mu.Unlock()
			fail(w, http.StatusConflict, "persona is already asking: answer it in "+signer.Name)
			return
		}
		ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
		s.signer.stop, s.signer.problem = cancel, ""
		s.signer.mu.Unlock()
		go func() { defer cancel(); s.connectSigner(ctx) }()
		// Long enough to say at once that it isn't there.
		time.Sleep(300 * time.Millisecond)
	case "off":
		s.signer.mu.Lock()
		if s.signer.stop != nil {
			s.signer.stop()
			s.signer.stop = nil
		}
		s.signer.mu.Unlock()
		s.signer.round.Lock()
		err := signer.Forget(s.ring().Root)
		s.signer.round.Unlock()
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.refreshSigner(r.Context())
	case "check":
		s.refreshSigner(r.Context())
	default:
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	s.handleState(w, r)
}

// handleSignerKeep leaves a key only in the signer: once the signer has
// signed a test with that very key, the keystore here is removed.
func (s *Server) handleSignerKeep(w http.ResponseWriter, r *http.Request) {
	e, ok := s.signerEntry(w, r)
	if !ok {
		return
	}
	if e.InSigner {
		fail(w, http.StatusConflict, e.Label+" is in "+signer.Name+" already")
		return
	}
	// The unlocked key says what the keystore really holds. The public
	// key remembered beside it could be out of date, and what's removed
	// below must be the key the signer has.
	rec := s.key(r.Context(), e)
	if rec == nil {
		fail(w, http.StatusForbidden, "unlock "+e.Label+" first, so persona can compare the two")
		return
	}
	e.PubKey = rec.Persona.PublicKey
	s.refreshSigner(r.Context())
	s.signer.mu.Lock()
	name := s.signer.offered[e.PubKey]
	s.signer.mu.Unlock()
	if st := s.signer.keyState(e.PubKey); st != sigOK {
		fail(w, http.StatusConflict, signerSays(st))
		return
	}
	if err := signer.Test(identity.Persona{PublicKey: e.PubKey, Signer: &askSigner{s, r.Context()}}); err != nil {
		fail(w, http.StatusConflict, "The key stays here: "+err.Error())
		return
	}
	if err := keyring.MoveToSigner(e, name); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	delete(s.keys, e.Label)
	s.mu.Unlock()
	s.handleState(w, r)
}

// handleSignerForget takes a key off the list that the signer no longer
// offers. One it does offer would come back at once.
func (s *Server) handleSignerForget(w http.ResponseWriter, r *http.Request) {
	e, ok := s.signerEntry(w, r)
	if !ok {
		return
	}
	if st := s.signer.keyState(e.PubKey); !e.InSigner || (st != sigGone && st != sigOff && st != sigDenied) {
		fail(w, http.StatusConflict, "only a key that "+signer.Name+" no longer offers can be taken off the list")
		return
	}
	if err := keyring.ForgetSigner(e); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.handleState(w, r)
}

func (s *Server) signerEntry(w http.ResponseWriter, r *http.Request) (keyring.Entry, bool) {
	var req struct {
		Label string `json:"label"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return keyring.Entry{}, false
	}
	e, ok := s.entry(req.Label)
	if !ok {
		fail(w, http.StatusNotFound, "no key named "+req.Label)
	}
	return e, ok
}

func signerSays(state string) string {
	switch state {
	case sigOff:
		return "connect " + signer.Name + " first"
	case sigLocked:
		return signer.ErrLocked.Error()
	case sigDenied:
		return signer.ErrNoAccess.Error()
	case sigGone:
		return signer.ErrNotOffered.Error()
	}
	return signer.ErrNotRunning.Error()
}
