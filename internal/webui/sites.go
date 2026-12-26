package webui

// Websites (A022): the app as a NIP-46 remote signer. The page lists
// the connected sites, makes new connections, and shows each request
// that waits for the user.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/bunker"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/relays"
)

// bunkerKeys gives the bunker the app's identities: public keys always,
// the keys themselves only while unlocked.
type bunkerKeys struct{ s *Server }

func (k bunkerKeys) Public(label string) (string, bool) {
	e, ok := k.s.entry(label)
	if !ok || e.PubKey == "" {
		return "", false
	}
	return e.PubKey, true
}

func (k bunkerKeys) Key(ctx context.Context, label string) (identity.Persona, bool) {
	e, ok := k.s.entry(label)
	if !ok {
		return identity.Persona{}, false
	}
	r := k.s.key(ctx, e)
	if r == nil {
		return identity.Persona{}, false
	}
	return r.Persona, r.Persona.Signer == nil || k.s.signer.keyState(e.PubKey) == sigOK
}

// openBunker sets up the remote signer, its connections kept next to
// the keystore.
func (s *Server) openBunker() error {
	path := s.cfg.BunkerFile
	if path == "" {
		path = filepath.Join(filepath.Dir(s.cfg.Keystore.Path), "bunker.json")
	}
	pub := s.cfg.PublishTo
	if pub == nil {
		pub = func(ctx context.Context, urls []string, evt nostr.Event) error {
			res, err := relays.Publish(ctx, &evt, urls)
			if err != nil {
				return err
			}
			for _, r := range res {
				if r.Err == nil {
					return nil
				}
			}
			return errors.New("no relay accepted the answer")
		}
	}
	b, err := bunker.Open(path, bunkerKeys{s}, pub)
	if err != nil {
		return err
	}
	b.OnRequest = func(p bunker.Pending) {
		if s.cfg.OnSiteRequest != nil {
			s.cfg.OnSiteRequest(p.Name, requestText(p))
		}
	}
	s.bunker = b
	return nil
}

// RunBunker answers websites until ctx ends.
func (s *Server) RunBunker(ctx context.Context) {
	pool := nostr.NewSimplePool(ctx)
	s.bunker.Run(ctx, func(ctx context.Context, urls []string, f nostr.Filter) <-chan *nostr.Event {
		out := make(chan *nostr.Event)
		go func() {
			defer close(out)
			for ie := range pool.SubscribeMany(ctx, urls, f) {
				select {
				case out <- ie.Event:
				case <-ctx.Done():
					return
				}
			}
		}()
		return out
	})
}

func requestText(p bunker.Pending) string {
	switch {
	case p.Event != nil:
		return "wants to sign " + kindName(p.Event.Kind)
	case strings.HasSuffix(p.Method, "decrypt"):
		return "wants to read a message sent to you"
	default:
		return "wants to encrypt a message as you"
	}
}

func kindName(k int) string {
	switch k {
	case 0:
		return "your profile (kind 0)"
	case 1:
		return "a note (kind 1)"
	case 3:
		return "your follow list (kind 3)"
	case 5:
		return "a deletion (kind 5)"
	case 7:
		return "a reaction (kind 7)"
	case 3300:
		return "a signed claim (kind 3300)"
	case 22242:
		return "a relay login (kind 22242)"
	case 27235:
		return "a web login (kind 27235)"
	}
	return "an event of kind " + strconv.Itoa(k)
}

// kindPlural names many events of kind k, for "Always ‹…› from this site".
func kindPlural(k int) string {
	switch k {
	case 0:
		return "profile updates"
	case 1:
		return "notes"
	case 3:
		return "follow-list updates"
	case 5:
		return "deletions"
	case 7:
		return "reactions"
	case 22242:
		return "relay logins"
	case 27235:
		return "web logins"
	}
	return "kind " + strconv.Itoa(k) + " events"
}

type siteView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	SiteNamed bool       `json:"site_named"`
	URL       string     `json:"url,omitempty"`
	Identity  string     `json:"identity"`
	Npub      string     `json:"npub"`
	Connected bool       `json:"connected"`
	Bunker    string     `json:"bunker,omitempty"` // the bunker:// URL, until a site uses it
	Relays    []string   `json:"relays"`
	Always    []string   `json:"always"`
	Created   time.Time  `json:"created"`
	LastUsed  *time.Time `json:"last_used,omitempty"`
}

type requestView struct {
	ID        string     `json:"id"`
	Site      string     `json:"site"`
	SiteNamed bool       `json:"site_named"`
	Identity  string     `json:"identity"`
	Npub      string     `json:"npub"`
	What      string     `json:"what"`
	Kind      *int       `json:"kind,omitempty"`
	Content   string     `json:"content,omitempty"`
	Tags      [][]string `json:"tags,omitempty"`
	Peer      string     `json:"peer,omitempty"`
	Warning   string     `json:"warning,omitempty"`
	CanAlways bool       `json:"can_always"`
	AlwaysFor string     `json:"always_for,omitempty"` // what "always" would cover, for its button
	Locked    bool       `json:"locked"`
	Unlocked  bool       `json:"unlocked"` // the identity is unlocked now
}

func (s *Server) sitesResp() map[string]any {
	keys := bunkerKeys{s}
	conns := []siteView{}
	for _, c := range s.bunker.List() {
		v := siteView{ID: c.ID, Name: c.Name, SiteNamed: c.SiteNamed, URL: c.URL, Identity: c.Identity, Connected: c.Bound(), Relays: c.Relays,
			Always: c.Always, Created: c.Created}
		if v.Always == nil {
			v.Always = []string{}
		}
		if pk, ok := keys.Public(c.Identity); ok {
			v.Npub = npub(pk)
		}
		if !c.LastUsed.IsZero() {
			t := c.LastUsed
			v.LastUsed = &t
		}
		if !c.Bound() {
			v.Bunker = bunker.BunkerURL(c)
		}
		conns = append(conns, v)
	}
	reqs := []requestView{}
	for _, p := range s.bunker.Waiting() {
		v := requestView{ID: p.ID, Site: p.Name, SiteNamed: p.SiteNamed, Identity: p.Identity, What: requestText(p), Peer: p.Peer, Warning: p.Warning,
			CanAlways: p.CanAlways, Locked: p.Locked}
		if pk, ok := keys.Public(p.Identity); ok {
			v.Npub = npub(pk)
		}
		_, v.Unlocked = keys.Key(context.Background(), p.Identity)
		if p.Event != nil {
			k := p.Event.Kind
			v.Kind, v.Content, v.AlwaysFor = &k, p.Event.Content, kindPlural(k)
			for _, t := range p.Event.Tags {
				v.Tags = append(v.Tags, []string(t))
			}
		}
		if v.Peer != "" {
			v.Peer = npub(v.Peer)
		}
		reqs = append(reqs, v)
	}
	return map[string]any{"sites": conns, "requests": reqs, "relays": s.cfg.Relays}
}

func (s *Server) handleSites(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sitesResp())
}

// identityFor is the label a new connection signs as: the one asked
// for, else the acting key.
func (s *Server) identityFor(sel string) (string, error) {
	if sel == "" {
		s.mu.Lock()
		sel = s.acting
		s.mu.Unlock()
	}
	e, ok := s.find(sel)
	if !ok {
		return "", errors.New("no such key")
	}
	return e.Label, nil
}

func (s *Server) handleSiteNew(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identity string `json:"identity"`
		Name     string `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	label, err := s.identityFor(req.Identity)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		fail(w, http.StatusBadRequest, "Name the site (up to 80 characters), so you can tell its requests apart.")
		return
	}
	if _, _, err := s.bunker.NewBunker(label, name, s.cfg.Relays); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.sitesResp())
}

func (s *Server) handleSiteConnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Identity string `json:"identity"`
		URI      string `json:"uri"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	label, err := s.identityFor(req.Identity)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()
	if _, err := s.bunker.NostrConnect(ctx, req.URI, label); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.sitesResp())
}

func (s *Server) handleSiteRemove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID   string `json:"id"`
		Perm string `json:"perm"` // only this "always" permission
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	var err error
	if req.Perm != "" {
		err = s.bunker.Forget(req.ID, req.Perm)
	} else {
		err = s.bunker.Remove(req.ID)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.sitesResp())
}

func (s *Server) handleSiteAnswer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Decision string `json:"decision"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	d := map[string]bunker.Decision{"once": bunker.Once, "always": bunker.Always, "reject": bunker.Reject}
	dec, ok := d[req.Decision]
	if !ok {
		fail(w, http.StatusBadRequest, "bad decision")
		return
	}
	if err := s.bunker.Answer(req.ID, dec); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, bunker.ErrLocked) {
			code = http.StatusForbidden
		}
		fail(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.sitesResp())
}
