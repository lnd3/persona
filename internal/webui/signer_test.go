package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/revocation"
	"github.com/lnd3/persona/internal/signer/signertest"
)

// withSigner is an app connected to a stand-in signer.
func withSigner(t *testing.T) (*env, *signertest.Signer) {
	e := newEnv(t)
	st := signertest.New(t)
	e.s.cfg.Signer = st.URL
	e.login()
	return e, st
}

func (e *env) connect() {
	e.t.Helper()
	e.post("/api/signer", `{"do":"on"}`, 200)
	for range 100 {
		if s := e.state().Signer; !s.Asking && s.State == sigOK {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatalf("not connected: %+v", e.state().Signer)
}

// A new computer with nothing on it: connecting the signer is enough.
func TestSignerOnAnEmptyComputer(t *testing.T) {
	e, st := withSigner(t)
	me, _ := identity.New()
	st.Offer("Me", me)
	if s := e.state(); s.Exists || s.Signer.State != sigOff {
		t.Fatalf("%+v", s)
	}
	st.Refuse(true)
	e.post("/api/signer", `{"do":"on"}`, 200)
	if s := e.state(); s.Exists || s.Signer.Asking || !strings.Contains(s.Signer.Problem, "refused") {
		t.Fatalf("after a no: %+v", s.Signer)
	}
	st.Refuse(false)
	e.connect()
	s := e.state()
	if !s.Exists || s.Acting != "me" || !s.Unlocked || s.AnyOpen || s.Npub != npub(me.PublicKey) || s.Keystore != "" || e.keyView("me").Signer != sigOK {
		t.Fatalf("%+v", s)
	}
	// It signs, the signer is asked once, and the app holds no key.
	out := e.post("/api/publish", `{"event":{"kind":1,"content":"hello"}}`, 200)
	if out["event"].(map[string]any)["pubkey"] != me.PublicKey || len(st.Asked()) != 1 || len(e.s.keys) != 0 {
		t.Fatalf("%v, asked %d", out, len(st.Asked()))
	}
	// A key made here goes under it, with its own passphrase.
	e.post("/api/keys/new", `{"label":"ci","passphrase":"correct horse","same_as":"me","under":"me","grant":{"can":["org.example.x"]}}`, 400)
	e.post("/api/keys/new", `{"label":"ci","passphrase":"correct horse","under":"me","grant":{"can":["org.example.x"]}}`, 200)
	if g := e.grants(); len(g) != 1 || !g[0].Accepted || g[0].ToLabel != "ci" {
		t.Fatalf("%+v", g)
	}
	// Locking persona doesn't matter to it.
	e.post("/api/lock", "{}", 204)
	if !e.state().Unlocked {
		t.Fatal("persona's lock locked the signer's key")
	}
	e.post("/api/keys/export-text", `{"label":"me","passphrase":"x"}`, 409)
}

func TestSignerTrouble(t *testing.T) {
	e, st := withSigner(t)
	me, _ := identity.New()
	st.Offer("me", me)
	e.connect()
	sent := len(e.src.evs)
	publish := `{"event":{"kind":1,"content":"hello"}}`
	trouble := func(code int, state, says string) {
		t.Helper()
		st.Fail(code)
		if out := e.post("/api/publish", publish, 409); !strings.Contains(fmt.Sprint(out["error"]), says) {
			t.Errorf("%d: %v", code, out)
		}
		if v := e.keyView("me"); v.Signer != state || v.Unlocked != (state == sigOK) {
			t.Errorf("%d: %+v", code, v)
		}
		st.Fail(0)
		e.post("/api/signer", `{"do":"check"}`, 200)
		if v := e.keyView("me"); v.Signer != sigOK {
			t.Errorf("after %d: %+v", code, v)
		}
	}
	trouble(423, sigLocked, "unlock it")
	trouble(403, sigOK, "refused")
	trouble(408, sigOK, "nobody answered")
	st.Twist(func(evs []nostr.Event) { evs[0].Content = "else"; evs[0].ID = evs[0].GetID() })
	if out := e.post("/api/publish", publish, 409); !strings.Contains(fmt.Sprint(out["error"]), "something else") {
		t.Errorf("a changed event: %v", out)
	}
	st.Twist(nil)
	// Refused halfway, a grant leaves nothing published.
	st.Refuse(true)
	e.post("/api/grant", `{"to":"`+npub(strings.Repeat("1", 64))+`","can":["org.example.x"]}`, 400)
	st.Refuse(false)
	if len(e.src.evs) != sent {
		t.Fatal("something was published without a signature")
	}

	// No longer offered: it stays, unusable, until taken off the list.
	e.post("/api/signer/forget", `{"label":"me"}`, 409)
	st.Withdraw()
	e.post("/api/signer", `{"do":"check"}`, 200)
	if v := e.keyView("me"); v.Signer != sigGone || v.Unlocked {
		t.Fatalf("%+v", v)
	}
	e.post("/api/signer/forget", `{"label":"me"}`, 200)
	if e.state().Exists {
		t.Fatal("still there")
	}
	st.Revoke()
	e.post("/api/signer", `{"do":"check"}`, 200)
	if s := e.state().Signer; s.State != sigDenied {
		t.Fatalf("revoked: %+v", s)
	}
	e.post("/api/signer", `{"do":"off"}`, 200)
	if s := e.state().Signer; s.State != sigOff || len(s.Keys) != 0 {
		t.Fatalf("off: %+v", s)
	}
}

func TestKeepInSigner(t *testing.T) {
	e, st := withSigner(t)
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/signer/keep", `{"label":"main"}`, 409) // not connected
	e.connect()
	ks := e.s.cfg.Keystore
	keep := func(want int, says string) {
		t.Helper()
		out := e.post("/api/signer/keep", `{"label":"main"}`, want)
		if !strings.Contains(fmt.Sprint(out["error"]), says) {
			t.Errorf("want %q: %v", says, out["error"])
		}
		if _, err := os.Stat(ks.Path); (err == nil) != (want != 200) {
			t.Fatalf("%q: the keystore: %v", says, err)
		}
	}
	keep(409, "doesn't offer")
	rec, _ := ks.Unlock([]byte("correct horse"))
	st.Offer("Main", rec.Persona)
	e.post("/api/signer", `{"do":"check"}`, 200)
	if s := e.state(); len(s.Keys) != 1 || len(s.Signer.Keys) != 1 || !s.Signer.Keys[0].Here {
		t.Fatalf("one key in both: %+v", s.Signer)
	}
	e.post("/api/lock", "{}", 204)
	keep(403, "unlock main")
	e.post("/api/unlock", `{"passphrase":"correct horse"}`, 200)
	st.Refuse(true)
	keep(409, "stays here")
	st.Refuse(false)

	// The keystore holds another key than the one remembered beside it:
	// it must not be removed on the remembered one's account.
	next, _ := identity.New()
	if err := ks.Replace([]byte("correct horse"), keystore.Record{Persona: next, Generation: 2, Created: e.now}); err != nil {
		t.Fatal(err)
	}
	r2, _ := ks.Unlock([]byte("correct horse"))
	e.s.mu.Lock()
	old := e.s.keys["main"]
	e.s.keys["main"] = &r2
	e.s.mu.Unlock()
	keep(409, "doesn't offer")
	if err := os.Remove(ks.Path); err != nil {
		t.Fatal(err)
	}
	if err := ks.Create([]byte("correct horse"), rec); err != nil {
		t.Fatal(err)
	}
	e.s.mu.Lock()
	e.s.keys["main"] = old
	e.s.mu.Unlock()

	keep(200, "")
	s := e.state()
	if len(s.Keys) != 1 || s.Acting != "main" || !s.Unlocked || s.Npub != npub(rec.Persona.PublicKey) || len(e.s.keys) != 0 {
		t.Fatalf("%+v", s)
	}
	e.post("/api/create", `{"passphrase":"correct horse"}`, 409) // never over it
	e.post("/api/publish", `{"event":{"kind":1,"content":"still me"}}`, 200)
}

// A grant asked for from another device isn't accepted behind the
// user's back: the signer would ask, again and again.
func TestSignerKeyDoesntAcceptByItself(t *testing.T) {
	e, st := withSigner(t)
	me, _ := identity.New()
	st.Offer("me", me)
	e.connect()
	desk := newEnv(t)
	e.now, desk.now = time.Now(), time.Now()
	desk.login()
	desk.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	other := desk.s.keys["main"].Persona
	sendRecords(desk, e)
	e.post("/api/devices/ask", `{"label":"me","from":"`+npub(other.PublicKey)+`","can":["org.example.x"],"days":30}`, 200)
	v := grant.Value{Capabilities: []grant.Capability{{Can: "org.example.x"}}, NotBefore: e.now.Add(-time.Minute).Unix(), NotAfter: e.now.Add(24 * time.Hour).Unix()}
	g, err := grant.NewGrant(other, me.PublicKey, v)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.src.publish(context.Background(), g)
	e.s.checkRequests(context.Background(), true)
	if a := e.state().Asked; len(a) != 1 || a[0].State != reqSigner || len(st.Asked()) != 0 {
		b, _ := json.Marshal(a)
		t.Fatalf("%s, asked %d", b, len(st.Asked()))
	}
	e.post("/api/grant/accept", `{"id":"`+g.ID+`"}`, 200)
	e.s.checkRequests(context.Background(), true)
	if a := e.state().Asked; len(a) != 0 {
		t.Fatalf("%+v", a)
	}
}

// The signer names the computer in a warning. It never clears one, and
// the name stays while it's locked.
func TestSignerNamesTheComputer(t *testing.T) {
	e, st := withSigner(t)
	me, _ := identity.New()
	st.Offer("me", me)
	e.connect()
	other, _ := identity.New()
	mk := func(can string) string {
		g, err := grant.NewGrant(me, other.PublicKey, grant.Value{Capabilities: []grant.Capability{{Can: can}},
			NotBefore: e.now.Unix(), NotAfter: e.now.Unix() + 86400})
		if err != nil {
			t.Fatal(err)
		}
		e.src.publish(context.Background(), g)
		return g.ID
	}
	onMini, here, unknown := mk("org.example.a"), mk("org.example.b"), mk("org.example.c")
	v, _ := json.Marshal(map[string]string{"successor": other.PublicKey, "reason": "retired"})
	rev, err := attestation.New(me, me.PublicKey, revocation.RevokeClaimType, string(v), "")
	if err != nil {
		t.Fatal(err)
	}
	e.src.publish(context.Background(), rev)
	st.SignedOn("mini1", me.PublicKey, onMini)
	st.SignedOn("", me.PublicKey, here)
	st.SignedOn("mini1", me.PublicKey, rev.ID)
	e.s.Check(context.Background())
	foreign := func() map[string]foreignView {
		out := map[string]foreignView{}
		for _, f := range e.state().Foreign {
			out[f.EventID] = f
		}
		return out
	}
	want := func(when string) {
		t.Helper()
		f := foreign()
		if len(f) != 3 || f[onMini].Device != "mini1" || f[onMini].Via != "notevault" ||
			f[here].Device != "this computer" || f[unknown].Device != "" || f[unknown].Via != "" {
			t.Fatalf("%s: %+v", when, f)
		}
	}
	want("after the check")
	rep := e.state().Report
	if rep == nil || rep.Alerts != 1 || rep.Findings[0].Device != "mini1" || rep.Findings[0].Via != "notevault" || len(e.alerts) != 1 {
		t.Fatalf("the alert must stay, with the name: %+v", rep)
	}
	st.Fail(423)
	e.post("/api/signer", `{"do":"check"}`, 200)
	e.s.Check(context.Background())
	want("locked")
	st.Fail(0)
	e.post("/api/signer", `{"do":"check"}`, 200)

	// Its record can arrive after the event.
	e.post("/api/devices/answer", `{"id":"`+unknown+`","answer":"me"}`, 400)
	st.SignedOn("mini1", me.PublicKey, unknown)
	e.s.nameSigned(context.Background())
	if f := foreign(); len(f) != 3 || f[unknown].Device != "mini1" {
		t.Fatalf("named later: %+v", f)
	}
	e.post("/api/devices/answer", `{"id":"`+onMini+`","answer":"me"}`, 200)
	e.post("/api/devices/answer", `{"id":"`+unknown+`","answer":"not-me"}`, 200)
	e.s.Check(context.Background())
	if f := foreign(); len(f) != 2 || f[unknown].Answer != "not-me" || f[here].EventID == "" {
		t.Fatalf("after the answers: %+v", f)
	}
}
