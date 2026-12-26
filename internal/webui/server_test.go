package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/release"
	"github.com/lnd3/persona/internal/revocation"
	"github.com/lnd3/persona/internal/watch"
)

const addr = "127.0.0.1:8097"

type fakeSource struct {
	mu  sync.Mutex
	evs []*nostr.Event
}

func (f *fakeSource) About(context.Context, string) ([]*nostr.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.evs, nil
}

func (f *fakeSource) Authored(_ context.Context, k string) ([]*nostr.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*nostr.Event
	for _, e := range f.evs {
		if e.PubKey == k {
			out = append(out, e)
		}
	}
	return out, nil
}

// publish is the fake relay: what's published can be read back.
func (f *fakeSource) publish(_ context.Context, evt *nostr.Event) ([]relays.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evs = append(f.evs, evt)
	return []relays.Result{{Relay: "ws://fake"}}, nil
}

type env struct {
	t       *testing.T
	heights map[string]int64 // proven block per event id, for Config.Heights
	s       *Server
	link    string
	cookie  *http.Cookie
	now     time.Time
	src     *fakeSource
	alerts  []watch.Report
	foreign []int
	answers chan nostr.Event // what the bunker sent to sites
	asked   chan string      // OnSiteRequest
}

func newEnv(t *testing.T) *env {
	e := &env{t: t, heights: map[string]int64{}, now: time.Unix(1_800_000_000, 0), src: &fakeSource{}, answers: make(chan nostr.Event, 64), asked: make(chan string, 64)}
	ks := keystore.FileStore{Path: filepath.Join(t.TempDir(), "keystore.age"), WorkFactor: 10}
	s, link, err := New(Config{Keystore: ks, Relays: []string{"ws://127.0.0.1:1"}, Version: "test",
		Source: e.src, Publish: e.src.publish, Timeout: time.Second,
		Stamp:     func(context.Context, string) ([]byte, error) { return []byte("pending proof"), nil },
		OnForeign: func(n int) { e.foreign = append(e.foreign, n) }, Now: func() time.Time { return e.now },
		OnAlert:       func(r watch.Report) { e.alerts = append(e.alerts, r) },
		PublishTo:     func(_ context.Context, _ []string, evt nostr.Event) error { e.answers <- evt; return nil },
		OnSiteRequest: func(site, what string) { e.asked <- site + " " + what },
		NewKey:        func(string) (identity.Persona, error) { return identity.New() },
		Heights:       func(context.Context, []string) (map[string]int64, error) { return e.heights, nil }}, addr)
	if err != nil {
		t.Fatal(err)
	}
	e.s, e.link = s, link
	return e
}

func (e *env) do(method, path, body string, mod func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+addr+path, strings.NewReader(body))
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	if method == http.MethodPost {
		r.Header.Set("Origin", "http://"+addr)
		r.Header.Set(headerName, "1")
	}
	if mod != nil {
		mod(r)
	}
	w := httptest.NewRecorder()
	e.s.ServeHTTP(w, r)
	return w
}

func (e *env) login() {
	w := e.do(http.MethodGet, strings.TrimPrefix(e.link, "http://"+addr), "", nil)
	if w.Code != http.StatusSeeOther {
		e.t.Fatalf("launch: %d %s", w.Code, w.Body)
	}
	e.cookie = w.Result().Cookies()[0]
}

func (e *env) state() stateResp {
	w := e.do(http.MethodGet, "/api/state", "", nil)
	if w.Code != 200 {
		e.t.Fatalf("state: %d %s", w.Code, w.Body)
	}
	var st stateResp
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		e.t.Fatal(err)
	}
	return st
}

func TestGate(t *testing.T) {
	e := newEnv(t)
	launch := strings.TrimPrefix(e.link, "http://"+addr)
	// DNS rebinding: any other Host is refused, even with a valid token.
	if w := e.do(http.MethodGet, launch, "", func(r *http.Request) { r.Host = "evil.example:8097" }); w.Code != 403 {
		t.Fatalf("foreign host: %d", w.Code)
	}
	if w := e.do(http.MethodGet, "/api/state", "", nil); w.Code != 403 {
		t.Fatalf("no session: %d", w.Code)
	}
	if w := e.do(http.MethodGet, "/", "", nil); w.Code != 403 {
		t.Fatalf("page without session: %d", w.Code)
	}
	if w := e.do(http.MethodGet, "/launch?t=wrong", "", nil); w.Code != 403 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	e.login()
	c := e.cookie
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie flags: %+v", c)
	}
	// The launch token dies on first use.
	e.cookie = nil
	if w := e.do(http.MethodGet, launch, "", nil); w.Code != 403 {
		t.Fatalf("token reused: %d", w.Code)
	}
	e.cookie = c
	w := e.do(http.MethodGet, "/", "", nil)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("page: %d %v", w.Code, w.Header())
	}
	// Cross-site POSTs: wrong Origin, or no custom header.
	if w := e.do(http.MethodPost, "/api/lock", "{}", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); w.Code != 403 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/lock", "{}", func(r *http.Request) { r.Header.Del(headerName) }); w.Code != 403 {
		t.Fatalf("no header: %d", w.Code)
	}
	// Owner endpoints need the owner key, and no Origin.
	if w := e.do(http.MethodPost, "/owner/open", "", nil); w.Code != 403 {
		t.Fatalf("owner without key: %d", w.Code)
	}
}

func TestOwnerFile(t *testing.T) {
	e := newEnv(t)
	undo, err := e.s.PublishOwner()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(e.s.cfg.Keystore.Path)
	if st, _ := os.Stat(OwnerPath(dir)); st.Mode().Perm() != 0o600 {
		t.Fatalf("owner file mode %v", st.Mode())
	}
	key := e.s.ownerKey
	w := e.do(http.MethodPost, "/owner/open", "", func(r *http.Request) {
		r.Header.Del("Origin")
		r.Header.Set(ownerHeader, key)
	})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/launch?t=") {
		t.Fatalf("owner open: %d %s", w.Code, w.Body)
	}
	// From a page (with an Origin) the same key is refused.
	if w := e.do(http.MethodPost, "/owner/open", "", func(r *http.Request) { r.Header.Set(ownerHeader, key) }); w.Code != 403 {
		t.Fatalf("owner with origin: %d", w.Code)
	}
	undo()
	if _, err := os.Stat(OwnerPath(dir)); !os.IsNotExist(err) {
		t.Fatal("owner file left behind")
	}
	if err := Ping(dir); err != ErrNotRunning {
		t.Fatalf("ping with no server: %v", err)
	}
}

func TestCreateUnlockLockIdle(t *testing.T) {
	e := newEnv(t)
	e.login()
	if st := e.state(); st.Exists || st.Unlocked {
		t.Fatalf("fresh: %+v", st)
	}
	if w := e.do(http.MethodPost, "/api/create", `{"passphrase":"short"}`, nil); w.Code != 400 {
		t.Fatalf("short passphrase: %d", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/create", `{"passphrase":"correct horse"}`, nil); w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	st := e.state()
	if !st.Exists || !st.Unlocked || !strings.HasPrefix(st.Npub, "npub1") || len(st.Watched) != 1 {
		t.Fatalf("after create: %+v", st)
	}
	if w := e.do(http.MethodPost, "/api/create", `{"passphrase":"correct horse"}`, nil); w.Code != 409 {
		t.Fatalf("second create: %d", w.Code)
	}
	raw, _ := os.ReadFile(e.s.cfg.Keystore.Path)
	if !strings.HasPrefix(string(raw), "age-encryption.org/v1") {
		t.Fatal("keystore not age-encrypted")
	}
	// The private key never appears in any response.
	sk := e.s.actingKey(context.Background()).Persona.PrivateKey
	for _, p := range []string{"/api/state"} {
		if strings.Contains(e.do(http.MethodGet, p, "", nil).Body.String(), sk) {
			t.Fatalf("%s leaks the key", p)
		}
	}

	e.do(http.MethodPost, "/api/lock", "{}", nil)
	if st := e.state(); st.Unlocked || st.Npub != npub(e.mustKeys()[0]) {
		t.Fatalf("after lock: %+v", st) // the npub still shows, from the watch list
	}
	if w := e.do(http.MethodPost, "/api/unlock", `{"passphrase":"wrong one"}`, nil); w.Code != 403 {
		t.Fatalf("wrong passphrase: %d", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/unlock", `{"passphrase":"correct horse"}`, nil); w.Code != 200 {
		t.Fatalf("unlock: %d", w.Code)
	}
	e.now = e.now.Add(4 * time.Minute)
	e.s.LockIfIdle()
	if !e.state().Unlocked { // that request counted as use
		t.Fatal("locked before idle time")
	}
	e.now = e.now.Add(6 * time.Minute)
	e.s.LockIfIdle()
	if e.state().Unlocked {
		t.Fatal("not locked after idle time")
	}
}

func (e *env) mustKeys() []string {
	k, err := watch.Keys(e.s.cfg.Keystore.Path)
	if err != nil || len(k) == 0 {
		e.t.Fatalf("keys %v %v", k, err)
	}
	return k
}

func TestPublishNeedsUnlockAndValidSignature(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.do(http.MethodPost, "/api/create", `{"passphrase":"correct horse"}`, nil)
	e.do(http.MethodPost, "/api/lock", "{}", nil)
	if w := e.do(http.MethodPost, "/api/publish", `{"event":{"kind":1,"content":"hi"}}`, nil); w.Code != 403 {
		t.Fatalf("unsigned while locked: %d %s", w.Code, w.Body)
	}
	other, _ := identity.New()
	evt := nostr.Event{Kind: 1, Content: "x", CreatedAt: nostr.Now(), Tags: nostr.Tags{}}
	_ = evt.Sign(other.PrivateKey)
	evt.Content = "tampered"
	b, _ := json.Marshal(map[string]any{"event": evt})
	if w := e.do(http.MethodPost, "/api/publish", string(b), nil); w.Code != 400 {
		t.Fatalf("bad signature: %d %s", w.Code, w.Body)
	}
	if w := e.do(http.MethodPost, "/api/publish", `{"event":"nope"}`, nil); w.Code != 400 {
		t.Fatalf("garbage: %d", w.Code)
	}
}

// TestWatchAlertsOncePerNewClaim: the timer notifies on claims the
// owner didn't make, once per new set, and shows the owner's own as
// theirs without notifying.
func TestWatchAlertsOncePerNewClaim(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.s.Check(context.Background()) // nothing to watch yet: no error, no report
	if st := e.state(); st.Report != nil || st.WatchErr != "" {
		t.Fatalf("before any key: %+v", st)
	}
	e.do(http.MethodPost, "/api/create", `{"passphrase":"correct horse"}`, nil)
	old := e.s.actingKey(context.Background()).Persona
	next, _ := identity.New()
	thief, _ := identity.New()
	_ = watch.SaveKeys(e.s.cfg.Keystore.Path, next.PublicKey) // as after a migration

	mine, _ := revocation.NewSelfRevoke(old, next.PublicKey, revocation.ReasonRetired)
	e.src.evs = []*nostr.Event{mine}
	e.s.Check(context.Background())
	if len(e.alerts) != 0 {
		t.Fatal("own migration alerted")
	}
	if st := e.state(); st.Report == nil || st.Report.Alerts != 0 || len(st.Report.Findings) != 1 || len(st.Advice) != 0 {
		t.Fatalf("own claim: %+v", st.Report)
	}

	bad, _ := revocation.NewSelfRevoke(old, thief.PublicKey, revocation.ReasonCompromised)
	e.src.evs = append(e.src.evs, bad)
	e.s.Check(context.Background())
	e.s.Check(context.Background())
	if len(e.alerts) != 1 || e.alerts[0].Alerts() != 1 {
		t.Fatalf("alerts %d", len(e.alerts))
	}
	w := e.do(http.MethodPost, "/api/check", "{}", nil)
	var st stateResp
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.Report.Alerts != 1 || len(st.Advice) == 0 {
		t.Fatalf("state after alert: %+v", st)
	}
	acc, _ := revocation.NewSuccessorAccept(thief, old.PublicKey)
	e.src.evs = append(e.src.evs, acc)
	e.s.Check(context.Background())
	if len(e.alerts) != 2 {
		t.Fatalf("a new claim should alert again; alerts %d", len(e.alerts))
	}
}

func TestVerifyRelease(t *testing.T) {
	e := newEnv(t)
	creator, _ := identity.New()
	cnpub, _ := creator.Npub()
	h := strings.Repeat("ab", 32)
	var got struct {
		creator, app, tag string
		files             map[string]string
	}
	e.s.cfg.Verify = func(_ context.Context, c, app, tag string, files map[string]string) (release.Report, error) {
		got.creator, got.app, got.tag, got.files = c, app, tag, files
		return release.Report{App: app, Tag: tag, Files: files, OK: true,
			Chain:    revocation.Result{Current: c, State: revocation.Active, Steps: []revocation.Step{{Key: c, State: revocation.Active}}},
			Signed:   []release.Signed{{Signer: c, EventID: strings.Repeat("e", 64), Commit: strings.Repeat("c", 40), Match: true, Valid: true}},
			Rebuilds: []release.Rebuild{{Attester: c, EventID: strings.Repeat("f", 64), Agrees: true}}}, nil
	}
	body := `{"creator":"` + cnpub + `","app":"persona","tag":"v0.1.2","files":{"persona-linux-amd64.tar.gz":"` + h + `"}}`

	// Behind the same gate as everything else: no session, no check.
	if w := e.do(http.MethodPost, "/api/verify-release", body, nil); w.Code != http.StatusForbidden {
		t.Fatalf("no session: %d", w.Code)
	}
	e.login()
	if w := e.do(http.MethodPost, "/api/verify-release", body, func(r *http.Request) { r.Header.Del(headerName) }); w.Code != http.StatusForbidden {
		t.Fatalf("no X-Persona header: %d", w.Code)
	}
	// Needs no key: works before one exists.
	w := e.do(http.MethodPost, "/api/verify-release", body, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("verify: %d %s", w.Code, w.Body)
	}
	var pv policyView
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if got.creator != creator.PublicKey || got.app != "persona" || got.files["persona-linux-amd64.tar.gz"] != h {
		t.Fatalf("passed on wrong: %+v", got)
	}
	if !pv.OK || pv.Need != 1 || len(pv.Creators) != 1 || len(pv.Signers) != 1 || pv.Signers[0] != cnpub || len(pv.LimitNotes) == 0 {
		t.Fatalf("view: %+v", pv)
	}
	v := pv.Creators[0]
	if !v.OK || v.Creator != cnpub || v.Signed[0].Signer != cnpub || v.Rebuilds[0].Attester != cnpub || v.Agreeing != 1 {
		t.Fatalf("view: %+v", v)
	}
	if v.Rebuilds[0].Root != cnpub {
		t.Fatalf("an attester with no grants is its own root: %+v", v.Rebuilds[0])
	}

	// A build machine holding the creator's grant groups under it.
	builder, _ := identity.New()
	bnpub, _ := builder.Npub()
	now := e.s.cfg.Now().Unix()
	g, _ := grant.NewGrant(creator, builder.PublicKey, grant.Value{Capabilities: []grant.Capability{{Can: grant.GrantType}},
		NotBefore: now - 60, NotAfter: now + 86400})
	acc, _ := grant.NewAccept(builder, g)
	e.src.mu.Lock()
	e.src.evs = append(e.src.evs, g, acc)
	e.src.mu.Unlock()
	plain := e.s.cfg.Verify
	e.s.cfg.Verify = func(ctx context.Context, c, app, tag string, files map[string]string) (release.Report, error) {
		rep, err := plain(ctx, c, app, tag, files)
		rep.Rebuilds = append(rep.Rebuilds, release.Rebuild{Attester: builder.PublicKey, EventID: strings.Repeat("d", 64), Agrees: true})
		return rep, err
	}
	w = e.do(http.MethodPost, "/api/verify-release", body, nil)
	pv = policyView{}
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if rb := pv.Creators[0].Rebuilds; len(rb) != 2 || rb[1].Attester != bnpub || rb[1].Root != cnpub {
		t.Fatalf("builder's root: %+v", rb)
	}

	// The reader's policy: two creators, each checked; one signing key
	// between them falls short of need 2.
	other, _ := identity.New()
	onpub, _ := other.Npub()
	var asked []string
	e.s.cfg.Verify = func(_ context.Context, c, app, tag string, files map[string]string) (release.Report, error) {
		asked = append(asked, c)
		return release.Report{App: app, Tag: tag, Files: files, OK: true,
			Signed: []release.Signed{{Signer: creator.PublicKey, EventID: strings.Repeat("e", 64), Commit: strings.Repeat("c", 40), Match: true, Valid: true}}}, nil
	}
	pol := `{"creator":"` + cnpub + `,\n ` + onpub + `","need":2,"app":"persona","tag":"v0.1.2","files":{"x":"` + h + `"}}`
	w = e.do(http.MethodPost, "/api/verify-release", pol, nil)
	pv = policyView{}
	_ = json.Unmarshal(w.Body.Bytes(), &pv)
	if w.Code != http.StatusOK || len(asked) != 2 || asked[1] != other.PublicKey || pv.OK || pv.Need != 2 || len(pv.Creators) != 2 || len(pv.Signers) != 1 || len(pv.Problems) == 0 {
		t.Fatalf("policy: %d %+v asked %v", w.Code, pv, asked)
	}

	bad := []string{
		`{"creator":"npub1nope","app":"a","tag":"t","files":{"x":"` + h + `"}}`,
		`{"creator":"` + cnpub + `","app":"","tag":"t","files":{"x":"` + h + `"}}`,
		`{"creator":"` + cnpub + `","app":"a","tag":"t","files":{}}`,
		`{"creator":"` + cnpub + `","app":"a","tag":"t","files":{"x":"` + strings.ToUpper(h) + `"}}`,
		`{"creator":"` + cnpub + `","app":"a","tag":"t","files":{"":"` + h + `"}}`,
		`{"creator":"` + cnpub + ` ` + cnpub + `","app":"a","tag":"t","files":{"x":"` + h + `"}}`,
		`{"creator":"` + cnpub + `","need":-1,"app":"a","tag":"t","files":{"x":"` + h + `"}}`,
		`{"creator":" ","app":"a","tag":"t","files":{"x":"` + h + `"}}`,
	}
	for _, b := range bad {
		asked = nil
		if w := e.do(http.MethodPost, "/api/verify-release", b, nil); w.Code != http.StatusBadRequest || len(asked) != 0 {
			t.Errorf("accepted %s: %d", b, w.Code)
		}
	}
}
