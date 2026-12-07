package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
)

func (e *env) post(path, body string, want int) map[string]any {
	e.t.Helper()
	w := e.do(http.MethodPost, path, body, nil)
	if w.Code != want {
		e.t.Fatalf("%s %s: %d %s", path, body, w.Code, w.Body)
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (e *env) grants() []grantView {
	e.t.Helper()
	w := e.do(http.MethodGet, "/api/grants", "", nil)
	if w.Code != 200 {
		e.t.Fatalf("grants: %d %s", w.Code, w.Body)
	}
	var out struct{ Grants []grantView }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out.Grants
}

func (e *env) keyView(label string) keyView {
	for _, k := range e.state().Keys {
		if k.Label == label {
			return k
		}
	}
	e.t.Fatalf("no key %q", label)
	return keyView{}
}

func TestSeveralKeys(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse"}`, 409) // no main yet
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"main","role":"identity","passphrase":"correct horse"}`, 400)
	e.post("/api/keys/new", `{"label":"Bad Name","role":"utility","passphrase":"correct horse"}`, 400)
	e.post("/api/keys/new", `{"label":"builds","role":"wizard","passphrase":"correct horse"}`, 400)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"cinderapps","role":"identity","passphrase":"another passphrase"}`, 200)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse"}`, 400) // taken

	st := e.state()
	if len(st.Keys) != 3 || st.Acting != "cinderapps" || st.Role != "identity" || !st.Unlocked {
		t.Fatalf("after new keys: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(e.s.cfg.Keystore.Path), "keys", "builds", "keystore.age")); err != nil {
		t.Fatal(err)
	}

	// One passphrase opens every key that shares it, and only those.
	e.post("/api/lock", "{}", 204)
	e.post("/api/unlock", `{"passphrase":"correct horse"}`, 200)
	if !e.keyView("main").Unlocked || !e.keyView("builds").Unlocked || e.keyView("cinderapps").Unlocked {
		t.Fatalf("shared passphrase: %+v", e.state().Keys)
	}
	e.post("/api/unlock", `{"passphrase":"correct horse","label":"cinderapps"}`, 403)
	e.post("/api/unlock", `{"passphrase":"another passphrase","label":"cinderapps"}`, 200)
	if !e.keyView("cinderapps").Unlocked {
		t.Fatal("cinderapps stayed locked")
	}

	// Acting as a key: publishing signs with it.
	e.post("/api/act-as", `{"label":"nobody"}`, 404)
	e.post("/api/act-as", `{"label":"builds"}`, 200)
	out := e.post("/api/publish", `{"event":{"kind":1,"content":"from builds"}}`, 200)
	pk := out["event"].(map[string]any)["pubkey"].(string)
	if npub(pk) != e.keyView("builds").Npub {
		t.Fatal("published as the wrong key")
	}
	// Every key is watched.
	if st := e.state(); len(st.Watched) != 3 {
		t.Fatalf("watched %v", st.Watched)
	}
	// No response carries a private key.
	for label, rec := range e.s.keys {
		for _, p := range []string{"/api/state", "/api/grants"} {
			if strings.Contains(e.do(http.MethodGet, p, "", nil).Body.String(), rec.Persona.PrivateKey) {
				t.Fatalf("%s leaks %s's key", p, label)
			}
		}
	}
}

func TestGrantsInTheApp(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"build pass"}`, 200)
	e.post("/api/act-as", `{"label":"main"}`, 200)

	give := `{"to":"builds","can":["org.cinderapps.hearth.software.release:app=persona"],"days":30,"label":"persona builds"}`
	// A local grantee accepts in the same step, so it must be unlocked.
	e.post("/api/lock", "{}", 204)
	e.post("/api/unlock", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/grant", give, 403)
	e.post("/api/unlock", `{"passphrase":"build pass","label":"builds"}`, 200)
	// Refused: never grantable, too long, no capability, unknown grantee.
	e.post("/api/grant", `{"to":"builds","can":["network.solemn.core.key_revoke"]}`, 400)
	e.post("/api/grant", `{"to":"builds","can":["org.example.x"],"days":400}`, 400)
	e.post("/api/grant", `{"to":"builds","can":[" "]}`, 400)
	e.post("/api/grant", `{"to":"nobody","can":["org.example.x"]}`, 400)

	out := e.post("/api/grant", give, 200)
	if out["grant"].(map[string]any)["stamped"] != true || out["accept"] == nil {
		t.Fatalf("grant: %v", out)
	}
	gs := e.grants()
	if len(gs) != 1 || !gs[0].Gave || !gs[0].Accepted || gs[0].OtherLabel != "builds" || gs[0].Label != "persona builds" {
		t.Fatalf("main's grants: %+v", gs)
	}
	id := gs[0].ID
	// Both events are timestamped in their signer's own folder.
	root := filepath.Dir(e.s.cfg.Keystore.Path)
	if _, err := os.Stat(filepath.Join(root, "ots", id+".ots")); err != nil {
		t.Fatal("grant not stamped in main's folder")
	}
	if m, _ := filepath.Glob(filepath.Join(root, "keys", "builds", "ots", "*.ots")); len(m) != 1 {
		t.Fatalf("acceptance not stamped in builds' folder: %v", m)
	}

	// From the grantee's side: held, accepted.
	e.post("/api/act-as", `{"label":"builds"}`, 200)
	if gs := e.grants(); len(gs) != 1 || gs[0].Gave || !gs[0].Accepted {
		t.Fatalf("builds' grants: %+v", gs)
	}

	// A grant to someone elsewhere waits for their acceptance; when they
	// accept in their own app, it shows accepted.
	other, _ := identity.New()
	e.post("/api/act-as", `{"label":"main"}`, 200)
	e.post("/api/grant", `{"to":"`+npub(other.PublicKey)+`","can":["org.example.thing"]}`, 200)
	var pending grantView
	for _, g := range e.grants() {
		if g.Other == npub(other.PublicKey) {
			pending = g
		}
	}
	if pending.Accepted || pending.State != "not accepted" {
		t.Fatalf("not yet accepted: %+v", pending)
	}

	// Withdrawing part, then all.
	e.post("/api/grant/withdraw", `{"id":"`+id+`","can":["org.example.other"]}`, 400)
	e.post("/api/grant/withdraw", `{"id":"`+id+`","can":["org.cinderapps.hearth.software.release:app=persona"]}`, 200)
	for _, g := range e.grants() {
		if g.ID == id && (len(g.Partly) != 1 || !g.Partly[0] || g.State != "accepted, partly withdrawn") {
			t.Fatalf("after partial withdrawal: %+v", g)
		}
	}
	e.post("/api/grant/withdraw", `{"id":"`+id+`"}`, 200)
	for _, g := range e.grants() {
		if g.ID == id && (!g.Withdrawn || g.State != "withdrawn") {
			t.Fatalf("after withdrawal: %+v", g)
		}
	}
	e.post("/api/grant/withdraw", `{"id":"`+strings.Repeat("0", 64)+`"}`, 404)

	// Accepting a grant someone else made to a key here.
	g, _ := grant.NewGrant(other, e.mustPub("builds"), grant.Value{Capabilities: []grant.Capability{{Can: "org.example.ci"}},
		NotBefore: e.now.Unix() - 60, NotAfter: e.now.Unix() + 86400})
	e.src.publish(context.Background(), g)
	e.post("/api/act-as", `{"label":"builds"}`, 200)
	e.post("/api/grant/accept", `{"id":"`+g.ID+`"}`, 200)
	for _, x := range e.grants() {
		if x.ID == g.ID && !x.Accepted {
			t.Fatalf("accept didn't show: %+v", x)
		}
	}
	// Nothing here was flagged as made elsewhere.
	e.s.Check(context.Background())
	if st := e.state(); len(st.Foreign) != 0 || len(e.foreign) != 0 {
		t.Fatalf("own grants flagged: %+v", st.Foreign)
	}
}

func (e *env) mustPub(label string) string {
	for _, en := range e.s.entries() {
		if en.Label == label && en.PubKey != "" {
			return en.PubKey
		}
	}
	e.t.Fatalf("no pubkey for %s", label)
	return ""
}

// A grant signed by your key that this computer didn't make means
// someone else may hold the key: it's flagged once, by the watch.
func TestForeignGrantAlerts(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	me := e.s.actingKey().Persona
	thief, _ := identity.New()
	g, _ := grant.NewGrant(me, thief.PublicKey, grant.Value{Capabilities: []grant.Capability{{Can: "org.example.everything"}},
		NotBefore: e.now.Unix(), NotAfter: e.now.Unix() + 86400})
	e.src.publish(context.Background(), g) // published by someone with a copy of the key
	e.s.Check(context.Background())
	st := e.state()
	if len(st.Foreign) != 1 || st.Foreign[0].EventID != g.ID || st.Foreign[0].Grantee != npub(thief.PublicKey) {
		t.Fatalf("foreign: %+v", st.Foreign)
	}
	e.s.Check(context.Background())
	if len(e.foreign) != 1 {
		t.Fatalf("notified %d times", len(e.foreign))
	}

	// A grant made in the app counts as made here even when the
	// calendars couldn't timestamp it.
	e.s.cfg.Stamp = func(context.Context, string) ([]byte, error) { return nil, errors.New("calendars down") }
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse"}`, 200)
	e.post("/api/act-as", `{"label":"main"}`, 200)
	out := e.post("/api/grant", `{"to":"builds","can":["org.example.ci"]}`, 200)
	if gv := out["grant"].(map[string]any); gv["stamped"] != false || gv["stamp_error"] == nil {
		t.Fatalf("stamp failure not reported: %v", gv)
	}
	e.s.Check(context.Background())
	if st := e.state(); len(st.Foreign) != 1 {
		t.Fatalf("own unstamped grant flagged: %+v", st.Foreign)
	}
}
