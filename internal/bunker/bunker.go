// Package bunker makes the app a NIP-46 remote signer (A022): websites
// ask it, through a relay, to sign as one of the app's identities, and
// the app asks its user.
//
// Each connection (one website) has its own transport key, so a site
// never learns another site's channel and removing a connection ends
// it. A connection starts one of two ways:
//
//   - bunker://: the app shows a URL with the transport key, relays and
//     a one-time secret; the first client to "connect" with that secret
//     is bound to the connection, and nobody else is answered.
//   - nostrconnect://: the site shows a URI with its own key, relays and
//     a secret; the user pastes it into the app, which binds that client
//     and answers with the secret (NIP-46).
//
// Every signature needs the user's approval in the app, once or always
// for one event kind on that connection. Some things are refused for
// websites whatever is approved: revoking a key, naming a successor, and
// grants (D003). Attestations (kind 3300) are asked about every time.
package bunker

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip04"
	"github.com/nbd-wtf/go-nostr/nip44"
	"github.com/nbd-wtf/go-nostr/nip46"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/recovery"
	"github.com/lnd3/persona/internal/revocation"
)

// Keys gives the service the app's identities.
type Keys interface {
	// Public is the public key of the identity labelled label.
	Public(label string) (string, bool)
	// Key signs as it; ok is false while it can't: locked, or its signer
	// is. ctx ends the wait for a signer outside the app (D007).
	Key(ctx context.Context, label string) (key identity.Persona, ok bool)
}

// Conn is one website's connection.
type Conn struct {
	ID      string `json:"id"` // transport public key
	Handler string `json:"handler_secret"`
	Client  string `json:"client,omitempty"` // the site's key, once bound
	Secret  string `json:"secret,omitempty"` // bunker:// one-time secret, until used
	Name    string `json:"name"`
	// SiteNamed: the name and URL are what the site said about itself
	// (nostrconnect://), not what the user typed: anyone can claim any.
	SiteNamed bool      `json:"site_named,omitempty"`
	URL       string    `json:"url,omitempty"`
	Identity  string    `json:"identity"` // key label
	Relays    []string  `json:"relays"`
	Always    []string  `json:"always,omitempty"` // "kind:N", "nip44", "nip04"
	Created   time.Time `json:"created"`
	LastUsed  time.Time `json:"last_used,omitempty"`
}

// Bound reports whether a site has connected.
func (c Conn) Bound() bool { return c.Client != "" }

// Pending is a request waiting for the user.
type Pending struct {
	ID        string       `json:"id"`
	Conn      string       `json:"conn"`
	Name      string       `json:"name"`
	SiteNamed bool         `json:"site_named,omitempty"`
	Identity  string       `json:"identity"`
	Method    string       `json:"method"`
	Event     *nostr.Event `json:"event,omitempty"` // sign_event: the event as asked
	Peer      string       `json:"peer,omitempty"`  // nip44/nip04: the other party
	Warning   string       `json:"warning,omitempty"`
	CanAlways bool         `json:"can_always"`
	Locked    bool         `json:"locked"` // allowed already, waiting for the key to be unlocked
	Created   time.Time    `json:"created"`

	perm   string
	answer chan Decision
}

// Decision is the user's answer to a pending request.
type Decision int

const (
	Reject Decision = iota
	Once
	Always
)

// Limits.
const (
	maxPendingPerConn = 16
	maxConns          = 64
	maxAge            = 2 * time.Minute // older requests are ignored (replays)
)

// ErrLocked: the identity has to be unlocked before it can sign.
var ErrLocked = errors.New("bunker: unlock this identity in the app first")

// Service holds the connections and answers requests.
type Service struct {
	path    string
	keys    Keys
	publish func(ctx context.Context, relays []string, evt nostr.Event) error
	// Wait is how long a request waits for the user (default 2 minutes).
	Wait time.Duration
	// OnRequest is told about each request that waits for the user.
	OnRequest func(Pending)
	Now       func() time.Time

	mu      sync.Mutex
	conns   []Conn
	pending []*Pending
	seen    map[string]time.Time
	changed chan struct{}
}

// Open loads the connections saved at path (none if it doesn't exist).
// publish sends a response to relays.
func Open(path string, keys Keys, publish func(context.Context, []string, nostr.Event) error) (*Service, error) {
	s := &Service{path: path, keys: keys, publish: publish, Wait: 2 * time.Minute, Now: time.Now,
		seen: map[string]time.Time{}, changed: make(chan struct{}, 1)}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.conns); err != nil {
		return nil, fmt.Errorf("bunker: %s: %w", path, err)
	}
	return s, nil
}

func (s *Service) saveLocked() error {
	b, err := json.MarshalIndent(s.conns, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Service) newConnLocked(identity, name string, relays []string) (Conn, error) {
	if len(s.conns) >= maxConns {
		return Conn{}, fmt.Errorf("bunker: at most %d connections; remove one first", maxConns)
	}
	if _, ok := s.keys.Public(identity); !ok {
		return Conn{}, fmt.Errorf("bunker: no identity %q", identity)
	}
	if len(relays) == 0 {
		return Conn{}, errors.New("bunker: no relay")
	}
	for _, r := range relays {
		if !strings.HasPrefix(r, "wss://") && !strings.HasPrefix(r, "ws://") {
			return Conn{}, fmt.Errorf("bunker: relay %q isn't a ws(s):// URL", r)
		}
	}
	sk := nostr.GeneratePrivateKey()
	pk, err := nostr.GetPublicKey(sk)
	if err != nil {
		return Conn{}, err
	}
	return Conn{ID: pk, Handler: sk, Name: name, Identity: identity, Relays: relays, Created: s.Now().UTC()}, nil
}

// NewBunker makes a connection for a site to connect to with the
// returned bunker:// URL.
func (s *Service) NewBunker(identity, name string, relays []string) (Conn, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.newConnLocked(identity, name, relays)
	if err != nil {
		return Conn{}, "", err
	}
	c.Secret = randomHex(16)
	s.conns = append(s.conns, c)
	if err := s.saveLocked(); err != nil {
		return Conn{}, "", err
	}
	return c, BunkerURL(c), nil
}

// BunkerURL is c's bunker:// URL (with its secret, while unused).
func BunkerURL(c Conn) string {
	q := url.Values{}
	for _, r := range c.Relays {
		q.Add("relay", r)
	}
	if c.Secret != "" {
		q.Set("secret", c.Secret)
	}
	return "bunker://" + c.ID + "?" + q.Encode()
}

// ConnectURI is a parsed nostrconnect:// URI.
type ConnectURI struct {
	Client string
	Relays []string
	Secret string
	Name   string
	URL    string
	Perms  []string
}

// ParseConnectURI reads a site's nostrconnect:// URI.
func ParseConnectURI(uri string) (ConnectURI, error) {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil || u.Scheme != "nostrconnect" {
		return ConnectURI{}, errors.New("bunker: not a nostrconnect:// URI")
	}
	q := u.Query()
	c := ConnectURI{Client: u.Host, Relays: q["relay"], Secret: q.Get("secret"), Name: q.Get("name"), URL: q.Get("url")}
	if c.Client == "" {
		c.Client = strings.TrimPrefix(u.Opaque, "//")
	}
	if !nostr.IsValidPublicKey(c.Client) {
		return ConnectURI{}, errors.New("bunker: the URI's key isn't valid")
	}
	if len(c.Relays) == 0 {
		return ConnectURI{}, errors.New("bunker: the URI names no relay")
	}
	if c.Secret == "" {
		return ConnectURI{}, errors.New("bunker: the URI has no secret")
	}
	if p := q.Get("perms"); p != "" {
		c.Perms = strings.Split(p, ",")
	}
	if c.Name == "" {
		c.Name = c.URL
	}
	if len(c.Name) > 80 {
		c.Name = c.Name[:80]
	}
	return c, nil
}

// NostrConnect binds the site behind uri to identity and tells it so.
// Permissions the site asks for in the URI are not granted: each is
// asked about on first use.
func (s *Service) NostrConnect(ctx context.Context, uri, identity string) (Conn, error) {
	cu, err := ParseConnectURI(uri)
	if err != nil {
		return Conn{}, err
	}
	s.mu.Lock()
	for _, c := range s.conns {
		if c.Client == cu.Client {
			s.mu.Unlock()
			return Conn{}, errors.New("bunker: that site is already connected")
		}
	}
	c, err := s.newConnLocked(identity, cu.Name, cu.Relays)
	if err != nil {
		s.mu.Unlock()
		return Conn{}, err
	}
	c.Client, c.URL, c.SiteNamed = cu.Client, cu.URL, true
	s.conns = append(s.conns, c)
	err = s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		return Conn{}, err
	}
	// NIP-46: the signer answers the URI with its secret as the result.
	if err := s.respond(ctx, c, cu.Client, randomHex(8), cu.Secret, nil); err != nil {
		return c, fmt.Errorf("bunker: connected, but couldn't tell the site: %w", err)
	}
	return c, nil
}

// List is the connections, without their secrets.
func (s *Service) List() []Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Conn, len(s.conns))
	for i, c := range s.conns {
		c.Handler = ""
		out[i] = c
	}
	return out
}

// Get is one connection, with its secrets.
func (s *Service) Get(id string) (Conn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		if c.ID == id {
			return c, true
		}
	}
	return Conn{}, false
}

// Remove ends a connection; its waiting requests are rejected.
func (s *Service) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.conns, func(c Conn) bool { return c.ID == id })
	if i < 0 {
		return errors.New("bunker: no such connection")
	}
	s.conns = slices.Delete(s.conns, i, i+1)
	for _, p := range s.pending {
		if p.Conn == id {
			select {
			case p.answer <- Reject:
			default:
			}
		}
	}
	s.pending = slices.DeleteFunc(s.pending, func(p *Pending) bool { return p.Conn == id })
	return s.saveLocked()
}

// Forget withdraws an "always" permission from a connection.
func (s *Service) Forget(id, perm string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.conns {
		if s.conns[i].ID == id {
			s.conns[i].Always = slices.DeleteFunc(s.conns[i].Always, func(p string) bool { return p == perm })
			return s.saveLocked()
		}
	}
	return errors.New("bunker: no such connection")
}

// Waiting is the requests waiting for the user, oldest first.
func (s *Service) Waiting() []Pending {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Pending, len(s.pending))
	for i, p := range s.pending {
		out[i] = *p
	}
	return out
}

// Answer answers a waiting request. Approving needs the identity
// unlocked (ErrLocked otherwise; the request keeps waiting).
func (s *Service) Answer(id string, d Decision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.pending, func(p *Pending) bool { return p.ID == id })
	if i < 0 {
		return errors.New("bunker: no such request (answered or timed out)")
	}
	p := s.pending[i]
	if d == Always && !p.CanAlways {
		return errors.New("bunker: this kind of request is asked about every time")
	}
	if d != Reject {
		if _, ok := s.keys.Key(context.Background(), p.Identity); !ok {
			return ErrLocked
		}
	}
	s.pending = slices.Delete(s.pending, i, i+1)
	p.answer <- d
	return nil
}

// Refused is why a website may never have evt signed, or "".
func Refused(evt nostr.Event) string {
	switch evt.Kind {
	case nostr.KindNostrConnect:
		return "remote-signing messages aren't signed for websites"
	case attestation.Kind:
		ct := evt.Tags.Find("claim_type").Value()
		switch ct {
		case revocation.RevokeClaimType, revocation.SuccessorClaimType:
			return "revoking a key or naming its successor is done in the app, never for a website"
		case grant.GrantType, grant.AcceptType, grant.WithdrawType:
			return "grants are given, accepted and withdrawn in the app, never for a website"
		}
	}
	return ""
}

// warning is what the approval should point out about evt.
func warning(evt nostr.Event) string {
	if evt.Kind != attestation.Kind {
		return ""
	}
	switch evt.Tags.Find("claim_type").Value() {
	case recovery.GuardianClaimType:
		return "This names recovery guardians: enough of them together can move your identity to a new key. Approve only if you meant to choose them."
	case recovery.ConfirmClaimType:
		return "This confirms a recovery: it helps move someone's identity to a new key."
	}
	return "This is a signed claim about someone, published for good."
}

func (s *Service) conn(id string) (Conn, bool) { return s.Get(id) }

// Handle answers one request event addressed to a connection. It
// returns once the request is answered, which can take as long as the
// user does (up to Wait); Run calls it in its own goroutine.
func (s *Service) Handle(ctx context.Context, evt *nostr.Event) error {
	if evt.Kind != nostr.KindNostrConnect {
		return nil
	}
	now := s.Now()
	if time.Duration(now.Unix()-int64(evt.CreatedAt))*time.Second > maxAge {
		return nil
	}
	if ok, _ := evt.CheckSignature(); !ok {
		return nil
	}
	s.mu.Lock()
	if _, dup := s.seen[evt.ID]; dup {
		s.mu.Unlock()
		return nil
	}
	s.seen[evt.ID] = now
	for id, t := range s.seen {
		if now.Sub(t) > 2*maxAge {
			delete(s.seen, id)
		}
	}
	s.mu.Unlock()

	c, ok := s.conn(evt.Tags.Find("p").Value())
	if !ok {
		return nil
	}
	sess, err := session(c, evt.PubKey)
	if err != nil {
		return nil
	}
	req, err := sess.ParseRequest(evt)
	if err != nil {
		return nil
	}

	if req.Method == "connect" {
		return s.handleConnect(ctx, c, evt.PubKey, req)
	}
	// Only the bound site is answered at all.
	if !c.Bound() || c.Client != evt.PubKey {
		return nil
	}
	s.touch(c.ID)
	result, rerr := s.serve(ctx, c, req)
	return s.respond(ctx, c, evt.PubKey, req.ID, result, rerr)
}

func session(c Conn, client string) (nip46.Session, error) {
	shared, err := nip04.ComputeSharedSecret(client, c.Handler)
	if err != nil {
		return nip46.Session{}, err
	}
	ck, err := nip44.GenerateConversationKey(client, c.Handler)
	if err != nil {
		return nip46.Session{}, err
	}
	return nip46.Session{SharedKey: shared, ConversationKey: ck}, nil
}

func (s *Service) handleConnect(ctx context.Context, c Conn, client string, req nip46.Request) error {
	if c.Bound() {
		if c.Client != client {
			return nil // somebody else: not answered
		}
		return s.respond(ctx, c, client, req.ID, "ack", nil)
	}
	secret := ""
	if len(req.Params) >= 2 {
		secret = req.Params[1]
	}
	if c.Secret == "" || subtle.ConstantTimeCompare([]byte(secret), []byte(c.Secret)) != 1 {
		return s.respond(ctx, c, client, req.ID, "", errors.New("wrong or missing secret"))
	}
	s.mu.Lock()
	bound := false
	for i := range s.conns {
		if s.conns[i].ID == c.ID && s.conns[i].Client == "" && s.conns[i].Secret == c.Secret {
			s.conns[i].Client, s.conns[i].Secret = client, ""
			s.conns[i].LastUsed = s.Now().UTC()
			bound = true
		}
	}
	var err error
	if bound {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if !bound {
		return nil
	}
	if err != nil {
		return err
	}
	return s.respond(ctx, c, client, req.ID, "ack", nil)
}

func (s *Service) touch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.conns {
		if s.conns[i].ID == id {
			s.conns[i].LastUsed = s.Now().UTC()
		}
	}
}

func (s *Service) serve(ctx context.Context, c Conn, req nip46.Request) (string, error) {
	pub, ok := s.keys.Public(c.Identity)
	if !ok {
		return "", errors.New("this identity is no longer in the app")
	}
	switch req.Method {
	case "ping":
		return "pong", nil
	case "switch_relays":
		return "null", nil // keep the relays the connection was made on
	case "get_public_key":
		return pub, nil
	case "sign_event":
		if len(req.Params) != 1 {
			return "", errors.New("sign_event takes one event")
		}
		var evt nostr.Event
		if err := json.Unmarshal([]byte(req.Params[0]), &evt); err != nil {
			return "", errors.New("sign_event: not an event")
		}
		if evt.PubKey != "" && evt.PubKey != pub {
			return "", errors.New("sign_event: the event names another key")
		}
		if why := Refused(evt); why != "" {
			return "", errors.New("refused: " + why)
		}
		p := &Pending{Method: req.Method, Event: &evt, Warning: warning(evt), CanAlways: evt.Kind != attestation.Kind,
			perm: "kind:" + strconv.Itoa(evt.Kind)}
		key, err := s.approve(ctx, c, p)
		if err != nil {
			return "", err
		}
		if err := key.Sign(&evt); err != nil {
			return "", err
		}
		b, _ := json.Marshal(evt)
		return string(b), nil
	case "nip44_encrypt", "nip44_decrypt", "nip04_encrypt", "nip04_decrypt":
		if len(req.Params) != 2 || !nostr.IsValidPublicKey(req.Params[0]) {
			return "", fmt.Errorf("%s takes a public key and a text", req.Method)
		}
		if k, _ := s.keys.Key(ctx, c.Identity); k.Signer != nil {
			return "", fmt.Errorf("%s: this identity's key is kept outside persona, where it can only sign", req.Method)
		}
		family := req.Method[:5]
		p := &Pending{Method: req.Method, Peer: req.Params[0], CanAlways: true, perm: family}
		if strings.HasSuffix(req.Method, "decrypt") {
			p.Warning = "This lets the site read a message sent to you."
		}
		key, err := s.approve(ctx, c, p)
		if err != nil {
			return "", err
		}
		if key.PrivateKey == "" {
			return "", identity.ErrNoPrivateKey
		}
		return crypt(req.Method, key.PrivateKey, req.Params[0], req.Params[1])
	default:
		return "", fmt.Errorf("%s isn't supported", req.Method)
	}
}

func crypt(method, sk, peer, text string) (string, error) {
	switch method {
	case "nip44_encrypt", "nip44_decrypt":
		ck, err := nip44.GenerateConversationKey(peer, sk)
		if err != nil {
			return "", err
		}
		if method == "nip44_encrypt" {
			return nip44.Encrypt(text, ck)
		}
		return nip44.Decrypt(text, ck)
	default:
		shared, err := nip04.ComputeSharedSecret(peer, sk)
		if err != nil {
			return "", err
		}
		if method == "nip04_encrypt" {
			return nip04.Encrypt(text, shared)
		}
		return nip04.Decrypt(text, shared)
	}
}

// approve returns the identity's key once the request may go ahead: at
// once when the connection always allows it and the key is unlocked,
// else after the user approves it in the app. A key in a signer outside
// the app is asked for there as well; that signer doesn't know the site.
func (s *Service) approve(ctx context.Context, c Conn, p *Pending) (identity.Persona, error) {
	var none identity.Persona
	allowed := p.CanAlways && slices.Contains(c.Always, p.perm)
	if allowed {
		if key, ok := s.keys.Key(ctx, c.Identity); ok {
			return key, nil
		}
		p.Locked = true
	}
	p.ID, p.Conn, p.Name, p.SiteNamed, p.Identity, p.Created = randomHex(8), c.ID, c.Name, c.SiteNamed, c.Identity, s.Now().UTC()
	p.answer = make(chan Decision, 1)
	s.mu.Lock()
	n := 0
	for _, q := range s.pending {
		if q.Conn == c.ID {
			n++
		}
	}
	if n >= maxPendingPerConn {
		s.mu.Unlock()
		return none, errors.New("too many requests waiting; answer them in the app first")
	}
	s.pending = append(s.pending, p)
	s.mu.Unlock()
	if s.OnRequest != nil {
		s.OnRequest(*p)
	}
	timer := time.NewTimer(s.Wait)
	defer timer.Stop()
	var d Decision
	select {
	case d = <-p.answer:
	case <-timer.C:
		s.drop(p.ID)
		return none, errors.New("not approved in time")
	case <-ctx.Done():
		s.drop(p.ID)
		return none, ctx.Err()
	}
	if d == Reject {
		return none, errors.New("the user rejected it")
	}
	if d == Always {
		s.mu.Lock()
		for i := range s.conns {
			if s.conns[i].ID == c.ID && !slices.Contains(s.conns[i].Always, p.perm) {
				s.conns[i].Always = append(s.conns[i].Always, p.perm)
			}
		}
		err := s.saveLocked()
		s.mu.Unlock()
		if err != nil {
			return none, err
		}
	}
	key, ok := s.keys.Key(ctx, c.Identity)
	if !ok {
		return none, ErrLocked
	}
	return key, nil
}

func (s *Service) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = slices.DeleteFunc(s.pending, func(p *Pending) bool { return p.ID == id })
}

func (s *Service) respond(ctx context.Context, c Conn, client, id, result string, rerr error) error {
	sess, err := session(c, client)
	if err != nil {
		return err
	}
	_, evt, err := sess.MakeResponse(id, client, result, rerr)
	if err != nil {
		return err
	}
	if err := evt.Sign(c.Handler); err != nil {
		return err
	}
	return s.publish(ctx, c.Relays, evt)
}

// Run listens on every connection's relays and handles requests until
// ctx ends. subscribe streams events matching filter from relays; it
// is called again whenever the connections change.
func (s *Service) Run(ctx context.Context, subscribe func(ctx context.Context, relays []string, f nostr.Filter) <-chan *nostr.Event) {
	for ctx.Err() == nil {
		s.mu.Lock()
		var ids, rs []string
		for _, c := range s.conns {
			ids = append(ids, c.ID)
			for _, r := range c.Relays {
				if !slices.Contains(rs, r) {
					rs = append(rs, r)
				}
			}
		}
		s.mu.Unlock()
		sub, cancel := context.WithCancel(ctx)
		var evs <-chan *nostr.Event
		if len(ids) > 0 {
			since := nostr.Timestamp(s.Now().Add(-maxAge).Unix())
			evs = subscribe(sub, rs, nostr.Filter{Kinds: []int{nostr.KindNostrConnect}, Tags: nostr.TagMap{"p": ids}, Since: &since})
		}
	listen:
		for {
			select {
			case <-ctx.Done():
				break listen
			case <-s.changed:
				break listen
			case e, ok := <-evs:
				if !ok {
					evs = nil
					// The relays dropped us; try again shortly.
					select {
					case <-time.After(5 * time.Second):
					case <-ctx.Done():
					}
					break listen
				}
				go s.Handle(ctx, e) //nolint:errcheck // a failed answer is the site's timeout
			}
		}
		cancel()
	}
}
