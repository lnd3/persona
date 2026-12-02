package webui

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/bridge"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/revocation"
	"github.com/lnd3/persona/internal/watch"
)

// liveApp runs a real server on a free loopback port with its owner
// file published, as `persona ui` does.
func liveApp(t *testing.T) (*Server, string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ks := keystore.FileStore{Path: filepath.Join(dir, "keystore.age"), WorkFactor: 10}
	s, _, err := New(Config{Keystore: ks, Relays: []string{"ws://127.0.0.1:1"}, Version: "test", Source: &fakeSource{},
		Timeout: time.Second}, ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	undo, err := s.PublishOwner()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(undo)
	return s, dir
}

// host sends reqs through the native messaging host, as the browser
// would, and returns the replies.
func host(t *testing.T, dir string, reqs ...bridge.Request) []bridge.Reply {
	var in, out bytes.Buffer
	for _, r := range reqs {
		if err := bridge.WriteMsg(&in, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := bridge.Serve(&in, &out, OwnerApp{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	var rs []bridge.Reply
	for out.Len() > 0 {
		raw, err := bridge.ReadMsg(&out)
		if err != nil {
			t.Fatal(err)
		}
		var r bridge.Reply
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		rs = append(rs, r)
	}
	return rs
}

func TestBridgeThroughHost(t *testing.T) {
	s, dir := liveApp(t)
	note := &bridge.Template{Kind: 1, CreatedAt: 1_800_000_000, Content: "hello from a page"}
	sign := bridge.Request{ID: "s", Type: "signEvent", Origin: "https://example.org", Event: note}

	// No key yet.
	rs := host(t, dir, bridge.Request{Type: "state"}, bridge.Request{Type: "getPublicKey"}, sign)
	var st bridge.State
	b, _ := json.Marshal(rs[0].Result)
	json.Unmarshal(b, &st)
	if !st.Running || st.Exists || rs[1].Code != "no_key" || rs[2].Code != "no_key" {
		t.Fatalf("no key: %+v %+v", st, rs[1:])
	}

	// A key, locked: the public key is given, signing isn't.
	p, _ := identity.New()
	rec := keystore.NewRecord(p)
	if err := s.cfg.Keystore.Create([]byte("correct horse"), rec); err != nil {
		t.Fatal(err)
	}
	_ = watch.SaveKeys(s.cfg.Keystore.Path, p.PublicKey)
	pk := p.PublicKey
	rs = host(t, dir, bridge.Request{Type: "getPublicKey"}, sign)
	if rs[0].Result != pk || rs[1].Code != "locked" {
		t.Fatalf("locked: %+v", rs)
	}

	// Unlocked: it signs, with the app's key, and lists it with the origin.
	s.mu.Lock()
	s.key = &rec
	s.mu.Unlock()
	rs = host(t, dir, sign)
	var evt nostr.Event
	b, _ = json.Marshal(rs[0].Result)
	if err := json.Unmarshal(b, &evt); err != nil || !rs[0].OK {
		t.Fatalf("sign: %+v", rs[0])
	}
	if ok, err := evt.CheckSignature(); !ok || err != nil || evt.PubKey != pk || evt.Content != note.Content ||
		evt.CreatedAt != nostr.Timestamp(note.CreatedAt) {
		t.Fatalf("signed event %+v %v", evt, err)
	}
	if got := s.state().Bridged; len(got) != 1 || got[0].Origin != "https://example.org" || got[0].ID != evt.ID {
		t.Fatalf("bridged list %+v", got)
	}

	// Key-lifecycle claims are refused even unlocked, and not listed.
	revoke := &bridge.Template{Kind: 3300, Tags: nostr.Tags{{"p", pk}, {"claim_type", revocation.RevokeClaimType}, {"claim_value", "{}"}}}
	rs = host(t, dir, bridge.Request{Type: "signEvent", Origin: "https://evil.example", Event: revoke})
	if rs[0].OK || rs[0].Code != "refused" || len(s.state().Bridged) != 1 {
		t.Fatalf("revoke through bridge: %+v", rs[0])
	}

	// open hands back a one-time launch link.
	rs = host(t, dir, bridge.Request{Type: "open"})
	if !rs[0].OK || !strings.Contains(rs[0].Result.(map[string]any)["url"].(string), "/launch?t=") {
		t.Fatalf("open: %+v", rs[0])
	}

	// The bridge endpoints refuse a web page (an Origin), even one
	// that somehow had the owner key.
	for _, path := range []string{"/owner/bridge/state", "/owner/bridge/sign"} {
		r := httptest.NewRequest(http.MethodPost, "http://"+s.addr+path, strings.NewReader("{}"))
		r.Header.Set("Origin", "https://evil.example")
		r.Header.Set(ownerHeader, s.ownerKey)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s from a page: %d", path, w.Code)
		}
	}
}

func TestBridgeNotRunning(t *testing.T) {
	rs := host(t, t.TempDir(), bridge.Request{Type: "state"}, bridge.Request{Type: "getPublicKey"})
	if !rs[0].OK || rs[1].Code != "not_running" {
		t.Fatalf("%+v", rs)
	}
}
