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

	"github.com/lnd3/persona/internal/attestation"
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
	var out struct{ Up, Down []grantView }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return flat(append(out.Down, out.Up...))
}

// tree returns the acting key's tree as the page gets it.
func (e *env) tree() (up, down []grantView) {
	e.t.Helper()
	w := e.do(http.MethodGet, "/api/grants", "", nil)
	var out struct{ Up, Down []grantView }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out.Up, out.Down
}

func flat(vs []grantView) []grantView {
	var out []grantView
	for _, v := range vs {
		out = append(out, v)
		out = append(out, flat(v.Next)...)
	}
	return out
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
	e.post("/api/keys/new", `{"label":"builds","passphrase":"correct horse"}`, 409) // no main yet
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"main","passphrase":"correct horse"}`, 400)
	e.post("/api/keys/new", `{"label":"Bad Name","passphrase":"correct horse"}`, 400)
	e.post("/api/keys/new", `{"label":"builds","passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"cinderapps","passphrase":"another passphrase"}`, 200)
	e.post("/api/keys/new", `{"label":"builds","passphrase":"correct horse"}`, 400) // taken

	st := e.state()
	if len(st.Keys) != 3 || st.Acting != "cinderapps" || !st.Unlocked {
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
	// The page drops an answer for a key it has switched away from, so
	// the per-key lists name theirs.
	for _, p := range []string{"/api/grants", "/api/events"} {
		var got struct{ Npub string }
		w := e.do(http.MethodGet, p, "", nil)
		if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code == 200 && (err != nil || got.Npub != e.keyView("builds").Npub) {
			t.Fatalf("%s names %q (%v)", p, got.Npub, err)
		} else if w.Code != 200 && p == "/api/grants" {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body)
		}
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
	e.post("/api/keys/new", `{"label":"builds","passphrase":"build pass"}`, 200)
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
	if len(gs) != 1 || !gs[0].Gave || !gs[0].Accepted || gs[0].ToLabel != "builds" || gs[0].Label != "persona builds" {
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
		if g.To == npub(other.PublicKey) {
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
	me := e.s.actingKey(context.Background()).Persona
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
	e.post("/api/keys/new", `{"label":"builds","passphrase":"correct horse"}`, 200)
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

func find(vs []grantView, from, to string) grantView {
	for _, v := range flat(vs) {
		if v.FromLabel == from && v.ToLabel == to {
			return v
		}
	}
	return grantView{}
}

// A -> U and B -> U with the same capability, and U -> V below. Each
// branch stands alone: who may withdraw what, and whose withdrawal
// shows, depends on the path.
func TestGrantTree(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	for _, k := range []string{`"cinderapps"`, `"builds"`, `"ci"`} {
		e.post("/api/keys/new", `{"label":`+k+`,"passphrase":"correct horse"}`, 200)
	}
	rel := "org.cinderapps.hearth.software.release:app=persona"
	e.post("/api/act-as", `{"label":"main"}`, 200)
	e.post("/api/grant", `{"to":"builds","can":["`+rel+`","network.solemn.core.grant"]}`, 200)
	e.post("/api/act-as", `{"label":"cinderapps"}`, 200)
	e.post("/api/grant", `{"to":"builds","can":["`+rel+`"]}`, 200)
	e.post("/api/act-as", `{"label":"builds"}`, 200)
	e.post("/api/grant", `{"to":"ci","can":["`+rel+`"],"days":7}`, 200)

	// builds holds two grants, one from each identity, and gave one.
	up, down := e.tree()
	if len(up) != 2 || len(down) != 1 || find(up, "main", "builds").ID == "" || find(up, "cinderapps", "builds").ID == "" {
		t.Fatalf("builds' tree: up %+v down %+v", up, down)
	}
	if !find(up, "main", "builds").Onward || find(up, "cinderapps", "builds").Onward {
		t.Fatalf("onward: %+v", up)
	}
	sub := find(down, "builds", "ci")
	if !sub.CanWithdraw || sub.Depth != 1 {
		t.Fatalf("builds' own grant: %+v", sub)
	}

	// From main: builds' grant to ci sits below main's grant to builds,
	// and main may withdraw it.
	e.post("/api/act-as", `{"label":"main"}`, 200)
	_, down = e.tree()
	sub = find(down, "builds", "ci")
	if sub.Depth != 2 || !sub.CanWithdraw || find(down, "cinderapps", "builds").ID != "" {
		t.Fatalf("main's tree: %+v", down)
	}
	// And from ci, both branches lead up through builds.
	e.post("/api/act-as", `{"label":"ci"}`, 200)
	up, _ = e.tree()
	if len(up) != 1 || len(up[0].Next) != 2 {
		t.Fatalf("ci's tree: %+v", up)
	}

	// cinderapps withdraws its grant to builds: main's branch stands.
	e.post("/api/act-as", `{"label":"cinderapps"}`, 200)
	_, down = e.tree()
	e.post("/api/grant/withdraw", `{"id":"`+find(down, "cinderapps", "builds").ID+`"}`, 200)
	e.post("/api/act-as", `{"label":"builds"}`, 200)
	up, _ = e.tree()
	if !find(up, "cinderapps", "builds").Withdrawn || find(up, "main", "builds").Withdrawn {
		t.Fatalf("withdrawing one branch: %+v", up)
	}

	// D004: ci can't withdraw its own grant "since a block", nor ask for
	// a suggestion; main, above it, can. ci's claims made elsewhere are
	// listed, with the earliest proven one suggested.
	e.post("/api/act-as", `{"label":"ci"}`, 200)
	e.post("/api/grant/since", `{"id":"`+sub.ID+`"}`, 403)
	e.post("/api/grant/withdraw", `{"id":"`+sub.ID+`","since":5}`, 403)
	e.post("/api/act-as", `{"label":"main"}`, 200)
	thief, _ := attestation.New(e.s.keys["ci"].Persona, e.mustPub("main"), "org.cinderapps.hearth.software.release", `{"app":"persona","tag":"v9"}`, "x")
	e.src.mu.Lock()
	e.src.evs = append(e.src.evs, thief)
	e.src.mu.Unlock()
	e.heights[thief.ID] = 871204
	got := e.post("/api/grant/since", `{"id":"`+sub.ID+`"}`, 200)
	if got["suggest"] != float64(871204) || len(got["foreign"].([]any)) != 1 {
		t.Fatalf("since: %v", got)
	}

	// main withdraws the sub-grant from above, since that block.
	e.post("/api/act-as", `{"label":"main"}`, 200)
	e.post("/api/grant/withdraw", `{"id":"`+sub.ID+`","since":-1}`, 400)
	wd := e.post("/api/grant/withdraw", `{"id":"`+sub.ID+`","since":871204}`, 200)
	wid := wd["withdraw"].(map[string]any)["id"]
	e.src.mu.Lock()
	for _, ev := range e.src.evs {
		if ev.ID == wid && attestation.SinceBlock(ev) != 871204 {
			t.Errorf("no since_block tag: %v", ev.Tags)
		}
	}
	e.src.mu.Unlock()
	_, down = e.tree()
	if !find(down, "builds", "ci").Withdrawn {
		t.Fatal("withdrawal from above didn't show")
	}
	// It shows from below too, on main's branch.
	e.post("/api/act-as", `{"label":"ci"}`, 200)
	if up, _ = e.tree(); !up[0].Withdrawn {
		t.Fatalf("ci doesn't see main's withdrawal: %+v", up[0])
	}
	e.post("/api/act-as", `{"label":"main"}`, 200)

	// A grant nobody accepted carries nothing below it: what its grantee
	// gives on isn't in main's tree.
	stranger, _ := identity.New()
	e.post("/api/grant", `{"to":"`+npub(stranger.PublicKey)+`","can":["network.solemn.core.grant"]}`, 200)
	onward, _ := grant.NewGrant(stranger, e.mustPub("ci"), grant.Value{Capabilities: []grant.Capability{{Can: "org.example.x"}},
		NotBefore: e.now.Unix() - 60, NotAfter: e.now.Unix() + 86400})
	e.src.publish(context.Background(), onward)
	_, down = e.tree()
	for _, v := range flat(down) {
		if v.ID == onward.ID {
			t.Fatal("a grant below an unaccepted one is in the tree")
		}
	}

	// Someone outside the tree can't withdraw anything in it, and their
	// withdrawal wouldn't count anyway.
	other, _ := identity.New()
	g := find(down, "main", "builds")
	ge, _ := e.src.Authored(context.Background(), e.mustPub("main"))
	for _, ev := range ge {
		if ev.ID == g.ID {
			wd, _ := grant.NewWithdraw(other, ev, nil)
			e.src.publish(context.Background(), wd)
		}
	}
	_, down = e.tree()
	if find(down, "main", "builds").Withdrawn {
		t.Fatal("a stranger's withdrawal counted")
	}
	e.post("/api/act-as", `{"label":"ci"}`, 200)
	e.post("/api/grant/withdraw", `{"id":"`+g.ID+`"}`, 403) // ci is below that grant, not on it
}

// A key as text for a vault: exported encrypted, imported back on
// another machine (and as the first key on a fresh one).
func TestKeyAsText(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"builds","passphrase":"build pass"}`, 200)
	builds := e.mustPub("builds")

	e.post("/api/keys/export-text", `{"label":"builds","passphrase":"wrong pass"}`, 403)
	e.post("/api/keys/export-text", `{"label":"builds","passphrase":"build pass","new_passphrase":"short"}`, 400)
	e.post("/api/keys/export-text", `{"label":"nobody","passphrase":"build pass"}`, 404)
	out := e.post("/api/keys/export-text", `{"label":"builds","passphrase":"build pass","new_passphrase":"vault pass"}`, 200)
	text := out["text"].(string)
	if !strings.HasPrefix(text, "-----BEGIN AGE ENCRYPTED FILE-----") {
		t.Fatalf("text %q", text)
	}
	q := func(v any) string { b, _ := json.Marshal(v); return string(b) }

	// Back in on the same machine: it's already here.
	e.post("/api/keys/import-text", `{"text":`+q(text)+`,"label":"copy","passphrase":"vault pass"}`, 409)

	// A fresh machine: the first import becomes the main key.
	f := newEnv(t)
	f.login()
	f.post("/api/keys/import-text", `{"text":`+q(text)+`,"passphrase":"build pass"}`, 403)
	lines := strings.Split(text, "\n")
	cut := strings.Join(append(lines[:2:2], lines[3:]...), "\n")
	f.post("/api/keys/import-text", `{"text":`+q(cut)+`,"passphrase":"vault pass"}`, 400)
	f.post("/api/keys/import-text", `{"text":`+q("\r\n  "+strings.ReplaceAll(text, "\n", "\r\n  "))+`,"passphrase":"vault pass"}`, 200)
	if got := f.mustPub("main"); got != builds {
		t.Fatalf("main is %s, want %s", got, builds)
	}
	// Then others need a name.
	other := e.post("/api/keys/export-text", `{"label":"main","passphrase":"correct horse"}`, 200)["text"].(string)
	f.post("/api/keys/import-text", `{"text":`+q(other)+`,"label":"main","passphrase":"correct horse"}`, 400)
	f.post("/api/keys/import-text", `{"text":`+q(other)+`,"label":"old-main","passphrase":"correct horse"}`, 200)
	if f.mustPub("old-main") != e.mustPub("main") {
		t.Fatal("imported the wrong key")
	}
}
