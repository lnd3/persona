package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip44"
	"github.com/nbd-wtf/go-nostr/nip46"
)

type sitesData struct {
	Sites    []siteView    `json:"sites"`
	Requests []requestView `json:"requests"`
}

func (e *env) sites() sitesData {
	e.t.Helper()
	w := e.do(http.MethodGet, "/api/sites", "", nil)
	if w.Code != http.StatusOK {
		e.t.Fatalf("sites: %d %s", w.Code, w.Body)
	}
	var d sitesData
	_ = json.Unmarshal(w.Body.Bytes(), &d)
	return d
}

// site is a website using a bunker:// address.
type site struct {
	e              *env
	sk, pk, signer string
	ck             [32]byte
	n              int
}

func (e *env) site(bunkerURL string) *site {
	u, err := url.Parse(bunkerURL)
	if err != nil {
		e.t.Fatal(err)
	}
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	ck, _ := nip44.GenerateConversationKey(u.Host, sk)
	return &site{e: e, sk: sk, pk: pk, signer: u.Host, ck: ck}
}

// send delivers a request to the app as its relay would; done gets the
// app's answer.
func (s *site) send(method string, params ...string) <-chan nip46.Response {
	s.n++
	b, _ := json.Marshal(nip46.Request{ID: strings.Repeat("x", s.n), Method: method, Params: params})
	ct, _ := nip44.Encrypt(string(b), s.ck)
	evt := &nostr.Event{Kind: nostr.KindNostrConnect, CreatedAt: nostr.Now(), Content: ct, Tags: nostr.Tags{{"p", s.signer}}}
	_ = evt.Sign(s.sk)
	done := make(chan nip46.Response, 1)
	go func() {
		_ = s.e.s.bunker.Handle(context.Background(), evt)
		select {
		case a := <-s.e.answers:
			plain, _ := nip44.Decrypt(a.Content, s.ck)
			var r nip46.Response
			_ = json.Unmarshal([]byte(plain), &r)
			done <- r
		case <-time.After(5 * time.Second):
			done <- nip46.Response{Error: "no answer"}
		}
	}()
	return done
}

func TestWebsitesInTheApp(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	me := e.mustPub("main")

	e.post("/api/sites/new", `{"name":""}`, 400)
	e.post("/api/sites/new", `{"name":"example.org","identity":"nobody"}`, 400)
	e.post("/api/sites/new", `{"name":"example.org"}`, 200)
	d := e.sites()
	if len(d.Sites) != 1 || d.Sites[0].Connected || !strings.HasPrefix(d.Sites[0].Bunker, "bunker://") || d.Sites[0].Identity != "main" {
		t.Fatalf("new site %+v", d.Sites)
	}
	bu, _ := url.Parse(d.Sites[0].Bunker)
	s := e.site(d.Sites[0].Bunker)
	if r := <-s.send("connect", s.signer, bu.Query().Get("secret")); r.Result != "ack" {
		t.Fatalf("connect %+v", r)
	}
	if d = e.sites(); !d.Sites[0].Connected || d.Sites[0].Bunker != "" {
		t.Fatalf("after connect %+v", d.Sites[0])
	}

	// A request waits; the page shows it, the tray hears of it.
	note, _ := json.Marshal(nostr.Event{Kind: 1, CreatedAt: nostr.Now(), Content: "<b>hi</b>"})
	done := s.send("sign_event", string(note))
	if a := <-e.asked; !strings.Contains(a, "example.org") || !strings.Contains(a, "a note") {
		t.Fatalf("tray told %q", a)
	}
	d = e.sites()
	if len(d.Requests) != 1 || d.Requests[0].Content != "<b>hi</b>" || *d.Requests[0].Kind != 1 || !d.Requests[0].Unlocked {
		t.Fatalf("request %+v", d.Requests)
	}
	id := d.Requests[0].ID

	// Locked: approving is refused until it's unlocked.
	e.post("/api/lock", "{}", 204)
	if d = e.sites(); d.Requests[0].Unlocked {
		t.Fatal("shown unlocked")
	}
	e.post("/api/sites/answer", `{"id":"`+id+`","decision":"once"}`, 403)
	e.post("/api/unlock", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/sites/answer", `{"id":"`+id+`","decision":"sometimes"}`, 400)
	e.post("/api/sites/answer", `{"id":"`+id+`","decision":"always"}`, 200)
	r := <-done
	var evt nostr.Event
	if err := json.Unmarshal([]byte(r.Result), &evt); err != nil || evt.PubKey != me {
		t.Fatalf("signed %+v %v", r, err)
	}
	if ok, _ := evt.CheckSignature(); !ok {
		t.Fatal("bad signature")
	}
	if d = e.sites(); len(d.Sites[0].Always) != 1 || d.Sites[0].Always[0] != "kind:1" || len(d.Requests) != 0 {
		t.Fatalf("after always %+v", d)
	}
	// Refused for websites without asking.
	rv, _ := json.Marshal(nostr.Event{Kind: 3300, CreatedAt: nostr.Now(), Tags: nostr.Tags{{"p", me}, {"claim_type", "network.solemn.core.key_revoke"}}})
	if r := <-s.send("sign_event", string(rv)); !strings.Contains(r.Error, "refused") {
		t.Fatalf("revocation for a website: %+v", r)
	}
	// Ask again for kind 1, then disconnect.
	e.post("/api/sites/remove", `{"id":"`+d.Sites[0].ID+`","perm":"kind:1"}`, 200)
	if d = e.sites(); len(d.Sites[0].Always) != 0 {
		t.Fatal("permission not forgotten")
	}
	e.post("/api/sites/remove", `{"id":"`+d.Sites[0].ID+`"}`, 200)
	if d = e.sites(); len(d.Sites) != 0 {
		t.Fatal("not removed")
	}

	// nostrconnect: a bad URI is refused.
	e.post("/api/sites/connect", `{"uri":"https://example.org"}`, 400)
}
