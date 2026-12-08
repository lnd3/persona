package webui

import (
	"encoding/json"
	"net/http"
	"testing"
)

func (e *env) held() (map[string][]heldView, []string) {
	e.t.Helper()
	w := e.do(http.MethodGet, "/api/tree", "", nil)
	if w.Code != 200 {
		e.t.Fatalf("tree: %d %s", w.Code, w.Body)
	}
	var out struct {
		Held   map[string][]heldView
		Failed []string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out.Held, out.Failed
}

func TestKeyUnderIdentity(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)

	// "The same passphrase as main" is checked, so a typo doesn't leave
	// two keys that no longer unlock together.
	e.post("/api/keys/new", `{"label":"cinderapps","role":"identity","passphrase":"correct horsf","same_as":"main"}`, 403)
	e.post("/api/keys/new", `{"label":"cinderapps","role":"identity","passphrase":"correct horse","same_as":"nobody"}`, 400)
	e.post("/api/keys/new", `{"label":"cinderapps","role":"identity","passphrase":"correct horse","same_as":"main"}`, 200)
	if st := e.state(); st.Acting != "cinderapps" {
		t.Fatalf("a new identity is the one acting: %q", st.Acting)
	}

	grant := `"grant":{"can":["org.cinderapps.hearth.software.release:app=persona","network.solemn.core.grant"],"days":90,"label":"persona builds"}`
	// Refused before any key is made: an identity under a key, no grant,
	// a grant with nothing in it, an unknown parent.
	e.post("/api/keys/new", `{"label":"builds","role":"identity","passphrase":"correct horse","under":"cinderapps",`+grant+`}`, 400)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse","under":"cinderapps"}`, 400)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse","under":"cinderapps","grant":{"can":[" "]}}`, 400)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse","under":"nobody",`+grant+`}`, 400)
	// The parent signs the grant, so it must be unlocked.
	e.post("/api/lock", "{}", 204)
	e.post("/api/unlock", `{"passphrase":"correct horse","label":"main"}`, 200)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse","under":"cinderapps",`+grant+`}`, 403)
	for _, k := range e.state().Keys {
		if k.Label == "builds" {
			t.Fatal("a refused request made a key")
		}
	}
	e.post("/api/unlock", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse","under":"cinderapps",`+grant+`}`, 200)
	if st := e.state(); st.Acting != "cinderapps" {
		t.Fatalf("after making a key under it, the parent stays acting: %q", st.Acting)
	}

	// The grant is given and accepted in one step, and the tree puts
	// builds under cinderapps.
	held, failed := e.held()
	if len(failed) != 0 {
		t.Fatalf("failed: %v", failed)
	}
	hs := held["builds"]
	if len(hs) != 1 || hs[0].FromLabel != "cinderapps" || !hs[0].Active || hs[0].Label != "persona builds" ||
		len(hs[0].Capabilities) != 2 || !hs[0].Stamping {
		t.Fatalf("builds holds: %+v", hs)
	}
	if len(held["main"]) != 0 || len(held["cinderapps"]) != 0 {
		t.Fatalf("main and cinderapps hold nothing: %+v", held)
	}
	gs := e.grants()
	if len(gs) != 1 || gs[0].ToLabel != "builds" || !gs[0].Accepted || gs[0].NotBefore == "" || !gs[0].Stamping {
		t.Fatalf("cinderapps' grants: %+v", gs)
	}

	// Withdrawn, it stays in the tree as withdrawn, not active.
	e.post("/api/grant/withdraw", `{"id":"`+gs[0].ID+`"}`, 200)
	held, _ = e.held()
	if hs := held["builds"]; len(hs) != 1 || hs[0].Active || !hs[0].Withdrawn {
		t.Fatalf("after withdrawal: %+v", hs)
	}
}
