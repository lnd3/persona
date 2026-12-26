package bunker

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip44"
	"github.com/nbd-wtf/go-nostr/nip46"

	"github.com/lnd3/persona/internal/identity"
)

type fakeKeys struct {
	mu     sync.Mutex
	pub    map[string]string
	sec    map[string]string
	locked map[string]bool
	signer identity.Signer // the key is kept outside the app
}

func (k *fakeKeys) Public(l string) (string, bool) { p, ok := k.pub[l]; return p, ok }
func (k *fakeKeys) Key(_ context.Context, l string) (identity.Persona, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.signer != nil {
		return identity.Persona{PublicKey: k.pub[l], Signer: k.signer}, !k.locked[l]
	}
	if k.locked[l] {
		return identity.Persona{}, false
	}
	p, err := identity.FromPrivateKey(k.sec[l])
	return p, err == nil
}
func (k *fakeKeys) lock(l string, v bool) { k.mu.Lock(); k.locked[l] = v; k.mu.Unlock() }

type sent struct {
	relays []string
	evt    nostr.Event
}

type env struct {
	t     *testing.T
	s     *Service
	keys  *fakeKeys
	mu    sync.Mutex
	out   []sent
	path  string
	me    string // the identity's public key
	waits chan Pending
}

func newEnv(t *testing.T) *env {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	e := &env{t: t, keys: &fakeKeys{pub: map[string]string{"main": pk}, sec: map[string]string{"main": sk}, locked: map[string]bool{}},
		path: filepath.Join(t.TempDir(), "bunker.json"), me: pk, waits: make(chan Pending, 32)}
	var err error
	e.s, err = Open(e.path, e.keys, func(_ context.Context, rs []string, evt nostr.Event) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.out = append(e.out, sent{rs, evt})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	e.s.OnRequest = func(p Pending) { e.waits <- p }
	return e
}

// client is a website's side of one connection.
type client struct {
	e      *env
	sk, pk string
	signer string // the connection's transport key
	ck     [32]byte
	n      int
}

func (e *env) client(signer string) *client {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	c := &client{e: e, sk: sk, pk: pk, signer: signer}
	if signer != "" {
		var err error
		if c.ck, err = nip44.GenerateConversationKey(signer, sk); err != nil {
			e.t.Fatal(err)
		}
	}
	return c
}

func (c *client) request(method string, params ...string) *nostr.Event {
	c.n++
	b, _ := json.Marshal(nip46.Request{ID: "r" + string(rune('a'+c.n)), Method: method, Params: params})
	ct, err := nip44.Encrypt(string(b), c.ck)
	if err != nil {
		c.e.t.Fatal(err)
	}
	evt := &nostr.Event{Kind: nostr.KindNostrConnect, CreatedAt: nostr.Now(), Content: ct, Tags: nostr.Tags{{"p", c.signer}}}
	if err := evt.Sign(c.sk); err != nil {
		c.e.t.Fatal(err)
	}
	return evt
}

// call sends a request and returns the answer to it, or ok false if the
// app didn't answer.
func (c *client) call(method string, params ...string) (nip46.Response, bool) {
	c.e.t.Helper()
	before := c.e.sentN()
	if err := c.e.s.Handle(context.Background(), c.request(method, params...)); err != nil {
		c.e.t.Fatal(err)
	}
	return c.answer(before)
}

func (c *client) answer(before int) (nip46.Response, bool) {
	c.e.t.Helper()
	c.e.mu.Lock()
	defer c.e.mu.Unlock()
	for _, o := range c.e.out[before:] {
		if o.evt.Tags.Find("p").Value() != c.pk || o.evt.PubKey != c.signer {
			continue
		}
		if ok, _ := o.evt.CheckSignature(); !ok {
			c.e.t.Fatal("answer not signed by the transport key")
		}
		plain, err := nip44.Decrypt(o.evt.Content, c.ck)
		if err != nil {
			c.e.t.Fatal(err)
		}
		var r nip46.Response
		_ = json.Unmarshal([]byte(plain), &r)
		return r, true
	}
	return nip46.Response{}, false
}

// callAsync sends a request that will wait for the user; done gets the
// answer.
func (c *client) callAsync(method string, params ...string) <-chan nip46.Response {
	done := make(chan nip46.Response, 1)
	before := c.e.sentN()
	evt := c.request(method, params...)
	go func() {
		_ = c.e.s.Handle(context.Background(), evt)
		r, _ := c.answer(before)
		done <- r
	}()
	return done
}

func (e *env) sentN() int { e.mu.Lock(); defer e.mu.Unlock(); return len(e.out) }

func (e *env) waiting() Pending {
	e.t.Helper()
	select {
	case p := <-e.waits:
		return p
	case <-time.After(5 * time.Second):
		e.t.Fatal("no request waiting")
	}
	return Pending{}
}

func eventJSON(kind int, tags nostr.Tags) string {
	b, _ := json.Marshal(nostr.Event{Kind: kind, CreatedAt: nostr.Now(), Content: "hello", Tags: tags})
	return string(b)
}

func signed(t *testing.T, r nip46.Response) nostr.Event {
	t.Helper()
	if r.Error != "" {
		t.Fatalf("error: %s", r.Error)
	}
	var evt nostr.Event
	if err := json.Unmarshal([]byte(r.Result), &evt); err != nil {
		t.Fatal(err)
	}
	if ok, _ := evt.CheckSignature(); !ok {
		t.Fatal("bad signature")
	}
	return evt
}

func connectBunker(t *testing.T, e *env) (*client, Conn) {
	t.Helper()
	conn, u, err := e.s.NewBunker("main", "example.org", []string{"wss://relay.example"})
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	if pu.Host != conn.ID || pu.Query().Get("relay") != "wss://relay.example" || pu.Query().Get("secret") == "" {
		t.Fatalf("bunker URL %s", u)
	}
	c := e.client(conn.ID)
	if r, ok := c.call("connect", conn.ID, pu.Query().Get("secret")); !ok || r.Result != "ack" {
		t.Fatalf("connect: %+v %v", r, ok)
	}
	return c, conn
}

func TestBunkerConnect(t *testing.T) {
	e := newEnv(t)
	conn, u, _ := e.s.NewBunker("main", "example.org", []string{"wss://relay.example"})
	secret, _ := url.Parse(u)

	// Nothing but connect is answered before a site connects.
	c := e.client(conn.ID)
	if _, ok := c.call("get_public_key"); ok {
		t.Fatal("answered before connect")
	}
	// A wrong secret is refused.
	if r, ok := c.call("connect", conn.ID, "nope"); !ok || r.Error == "" {
		t.Fatalf("wrong secret: %+v", r)
	}
	if r, _ := c.call("connect", conn.ID, secret.Query().Get("secret")); r.Result != "ack" {
		t.Fatalf("connect: %+v", r)
	}
	if r, _ := c.call("get_public_key"); r.Result != e.me {
		t.Fatalf("get_public_key: %+v", r)
	}
	// The secret is used up: another site with it gets nothing, and
	// isn't answered at all after.
	other := e.client(conn.ID)
	if _, ok := other.call("connect", conn.ID, secret.Query().Get("secret")); ok {
		t.Fatal("a second site connected with a used secret")
	}
	if _, ok := other.call("get_public_key"); ok {
		t.Fatal("answered an unconnected site")
	}
	if got, _ := e.s.Get(conn.ID); got.Secret != "" || got.Client != c.pk {
		t.Fatalf("after connect: %+v", got)
	}
	// Kept across restarts; the secret isn't shown in List.
	s2, err := Open(e.path, e.keys, nil)
	if err != nil || len(s2.List()) != 1 || s2.List()[0].Client != c.pk || s2.List()[0].Handler != "" {
		t.Fatalf("reopened: %+v %v", s2.List(), err)
	}
	// Replays and stale requests are ignored.
	evt := c.request("ping")
	before := e.sentN()
	_ = e.s.Handle(context.Background(), evt)
	_ = e.s.Handle(context.Background(), evt)
	if e.sentN()-before != 1 {
		t.Fatalf("a replay was answered: %d answers", e.sentN()-before)
	}
	old := c.request("ping")
	old.CreatedAt -= 300
	_ = old.Sign(c.sk)
	before = e.sentN()
	_ = e.s.Handle(context.Background(), old)
	if e.sentN() != before {
		t.Fatal("a stale request was answered")
	}
}

func TestBunkerSigning(t *testing.T) {
	e := newEnv(t)
	c, conn := connectBunker(t, e)

	// Asked each time until "always"; once signs just this one.
	done := c.callAsync("sign_event", eventJSON(1, nil))
	p := e.waiting()
	if p.Method != "sign_event" || p.Event.Kind != 1 || !p.CanAlways || p.Name != "example.org" {
		t.Fatalf("pending %+v", p)
	}
	if err := e.s.Answer(p.ID, Once); err != nil {
		t.Fatal(err)
	}
	if evt := signed(t, <-done); evt.PubKey != e.me || evt.Content != "hello" {
		t.Fatalf("signed %+v", evt)
	}
	// Rejected: an error.
	done = c.callAsync("sign_event", eventJSON(1, nil))
	_ = e.s.Answer(e.waiting().ID, Reject)
	if r := <-done; r.Error == "" {
		t.Fatal("rejected but signed")
	}
	// Always for kind 1: the next kind 1 signs without asking; kind 7
	// still asks.
	done = c.callAsync("sign_event", eventJSON(1, nil))
	_ = e.s.Answer(e.waiting().ID, Always)
	signed(t, <-done)
	if r, ok := c.call("sign_event", eventJSON(1, nil)); !ok {
		t.Fatal("no answer")
	} else {
		signed(t, r)
	}
	done = c.callAsync("sign_event", eventJSON(7, nil))
	p = e.waiting()
	if p.Event.Kind != 7 {
		t.Fatalf("kind 7 not asked: %+v", p)
	}
	_ = e.s.Answer(p.ID, Reject)
	<-done
	// Forget it: asked again.
	if err := e.s.Forget(conn.ID, "kind:1"); err != nil {
		t.Fatal(err)
	}
	done = c.callAsync("sign_event", eventJSON(1, nil))
	_ = e.s.Answer(e.waiting().ID, Reject)
	<-done

	// Locked: even an allowed kind waits, and approving needs the key.
	_ = e.s.Forget(conn.ID, "kind:1")
	done = c.callAsync("sign_event", eventJSON(1, nil))
	_ = e.s.Answer(e.waiting().ID, Always)
	signed(t, <-done)
	e.keys.lock("main", true)
	done = c.callAsync("sign_event", eventJSON(1, nil))
	p = e.waiting()
	if !p.Locked {
		t.Fatalf("not marked locked: %+v", p)
	}
	if err := e.s.Answer(p.ID, Once); !errors.Is(err, ErrLocked) {
		t.Fatalf("approved while locked: %v", err)
	}
	e.keys.lock("main", false)
	if err := e.s.Answer(p.ID, Once); err != nil {
		t.Fatal(err)
	}
	signed(t, <-done)

	// An event naming another key is refused.
	b, _ := json.Marshal(nostr.Event{Kind: 1, PubKey: strings.Repeat("ab", 32), CreatedAt: nostr.Now()})
	if r, _ := c.call("sign_event", string(b)); r.Error == "" {
		t.Fatal("signed an event naming another key")
	}

	// Not answered in time.
	e.s.Wait = 50 * time.Millisecond
	done = c.callAsync("sign_event", eventJSON(9, nil))
	e.waiting()
	if r := <-done; !strings.Contains(r.Error, "in time") || len(e.s.Waiting()) != 0 {
		t.Fatalf("timeout: %+v, waiting %d", r, len(e.s.Waiting()))
	}
}

func TestBunkerRefusals(t *testing.T) {
	e := newEnv(t)
	c, _ := connectBunker(t, e)
	claim := func(ct string) string {
		return eventJSON(3300, nostr.Tags{{"p", strings.Repeat("cd", 32)}, {"claim_type", ct}, {"claim_value", "x"}})
	}
	// Refused without asking, whatever was approved before.
	for _, ct := range []string{"network.solemn.core.key_revoke", "network.solemn.core.key_successor",
		"network.solemn.core.grant", "network.solemn.core.grant_accept", "network.solemn.core.grant_withdraw"} {
		if r, ok := c.call("sign_event", claim(ct)); !ok || !strings.Contains(r.Error, "refused") {
			t.Fatalf("%s: %+v", ct, r)
		}
	}
	if r, _ := c.call("sign_event", eventJSON(nostr.KindNostrConnect, nil)); !strings.Contains(r.Error, "refused") {
		t.Fatalf("kind 24133: %+v", r)
	}
	// Attestations are asked about every time, with a warning; never
	// "always".
	done := c.callAsync("sign_event", claim("network.solemn.core.recovery_guardian"))
	p := e.waiting()
	if p.CanAlways || !strings.Contains(p.Warning, "guardians") {
		t.Fatalf("guardian claim: %+v", p)
	}
	if err := e.s.Answer(p.ID, Always); err == nil {
		t.Fatal("always allowed for an attestation")
	}
	_ = e.s.Answer(p.ID, Once)
	signed(t, <-done)
	if r, _ := c.call("switch_relays"); r.Result != "null" {
		t.Fatalf("switch_relays: %+v", r)
	}
	if r, _ := c.call("bogus_method"); r.Error == "" {
		t.Fatal("unknown method answered without error")
	}
}

func TestBunkerEncryption(t *testing.T) {
	e := newEnv(t)
	c, _ := connectBunker(t, e)
	peerSK := nostr.GeneratePrivateKey()
	peer, _ := nostr.GetPublicKey(peerSK)
	done := c.callAsync("nip44_encrypt", peer, "secret note")
	p := e.waiting()
	if p.Peer != peer || p.Method != "nip44_encrypt" {
		t.Fatalf("pending %+v", p)
	}
	_ = e.s.Answer(p.ID, Always)
	r := <-done
	ck, _ := nip44.GenerateConversationKey(e.me, peerSK)
	if plain, err := nip44.Decrypt(r.Result, ck); err != nil || plain != "secret note" {
		t.Fatalf("encrypted: %q %v (%+v)", plain, err, r)
	}
	// "always" covers the nip44 family: decrypt goes through now.
	if r, _ := c.call("nip44_decrypt", peer, r.Result); r.Result != "secret note" {
		t.Fatalf("decrypt: %+v", r)
	}
	// nip04 is its own permission.
	done = c.callAsync("nip04_encrypt", peer, "x")
	_ = e.s.Answer(e.waiting().ID, Reject)
	<-done
}

func TestNostrConnect(t *testing.T) {
	e := newEnv(t)
	site := e.client("") // signer unknown until the app answers
	uri := "nostrconnect://" + site.pk + "?relay=wss%3A%2F%2Fr1.example&relay=wss%3A%2F%2Fr2.example&secret=s3cr3t&name=Example+site&url=https%3A%2F%2Fexample.org&perms=sign_event%3A1"
	cu, err := ParseConnectURI(uri)
	if err != nil || cu.Client != site.pk || len(cu.Relays) != 2 || cu.Secret != "s3cr3t" || cu.Name != "Example site" {
		t.Fatalf("parse: %+v %v", cu, err)
	}
	for _, bad := range []string{"bunker://" + site.pk + "?relay=wss://r&secret=x", "nostrconnect://nope?relay=wss://r&secret=x",
		"nostrconnect://" + site.pk + "?secret=x", "nostrconnect://" + site.pk + "?relay=wss://r"} {
		if _, err := ParseConnectURI(bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	conn, err := e.s.NostrConnect(context.Background(), uri, "main")
	if err != nil {
		t.Fatal(err)
	}
	// The app tells the site, on its relays, with the secret.
	e.mu.Lock()
	o := e.out[len(e.out)-1]
	e.mu.Unlock()
	if o.evt.PubKey != conn.ID || len(o.relays) != 2 || o.relays[0] != "wss://r1.example" {
		t.Fatalf("connect answer %+v", o)
	}
	site.signer = conn.ID
	site.ck, _ = nip44.GenerateConversationKey(conn.ID, site.sk)
	plain, err := nip44.Decrypt(o.evt.Content, site.ck)
	if err != nil || !strings.Contains(plain, `"result":"s3cr3t"`) {
		t.Fatalf("connect answer %q %v", plain, err)
	}
	if !conn.SiteNamed {
		t.Fatal("a site's own name not marked")
	}
	// Permissions the URI asks for aren't granted.
	if len(conn.Always) != 0 {
		t.Fatalf("granted from the URI: %v", conn.Always)
	}
	if r, _ := site.call("get_public_key"); r.Result != e.me {
		t.Fatalf("get_public_key %+v", r)
	}
	if _, err := e.s.NostrConnect(context.Background(), uri, "main"); err == nil {
		t.Fatal("the same site connected twice")
	}
	if _, err := e.s.NostrConnect(context.Background(), strings.Replace(uri, site.pk, strings.Repeat("ef", 32), 1), "nobody"); err == nil {
		t.Fatal("connected an unknown identity")
	}

	// Removing it rejects what waits and stops answers.
	done := site.callAsync("sign_event", eventJSON(1, nil))
	e.waiting()
	if err := e.s.Remove(conn.ID); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.Error == "" || len(e.s.Waiting()) != 0 {
		t.Fatalf("a removed connection's request: %+v, still waiting %d", r, len(e.s.Waiting()))
	}
	if _, ok := site.call("get_public_key"); ok {
		t.Fatal("a removed connection answered")
	}
}

type sayNo struct{ asked int }

func (n *sayNo) SignEvents(string, []nostr.Event) ([]nostr.Event, error) {
	n.asked++
	return nil, errors.New("refused in the signer")
}

// A key kept in a signer outside the app signs only if that signer does,
// and encrypts nothing.
func TestBunkerKeyOutside(t *testing.T) {
	e := newEnv(t)
	c, _ := connectBunker(t, e)
	no := &sayNo{}
	e.keys.signer = no
	e.s.Wait = 5 * time.Second // a request that wrongly asks the user fails soon
	if r, _ := c.call("nip44_encrypt", e.me, "x"); !strings.Contains(r.Error, "outside persona") || r.Result != "" {
		t.Fatalf("encrypted: %+v", r)
	}
	if r, _ := c.call("nip04_decrypt", e.me, "x"); !strings.Contains(r.Error, "outside persona") {
		t.Fatalf("decrypted: %+v", r)
	}
	done := c.callAsync("sign_event", eventJSON(1, nil))
	p := e.waiting() // the site is named here; the signer doesn't know it
	if no.asked != 0 {
		t.Fatal("the signer was asked before the user answered here")
	}
	e.keys.lock("main", true)
	if err := e.s.Answer(p.ID, Once); !errors.Is(err, ErrLocked) {
		t.Fatalf("answered while the signer is locked: %v", err)
	}
	e.keys.lock("main", false)
	if err := e.s.Answer(p.ID, Once); err != nil {
		t.Fatal(err)
	}
	if r := <-done; !strings.Contains(r.Error, "refused in the signer") || no.asked != 1 {
		t.Fatalf("%+v, asked %d", r, no.asked)
	}
}
