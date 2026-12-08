package webui

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lnd3/seedmix"

	"github.com/lnd3/persona/internal/testmix"
)

// The real path: no key without the user's movement; with it, a key.
func TestKeysFromMovement(t *testing.T) {
	e := newEnv(t)
	e.s.cfg.NewKey = nil
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 400)
	if e.s.cfg.Keystore.Exists() {
		t.Fatal("a key without movement")
	}

	start := func() string {
		tok, _ := e.post("/api/mix/start", "{}", 200)["token"].(string)
		return tok
	}
	send := func(tok, body string, mod func(*http.Request)) int {
		return e.do(http.MethodPost, "/api/mix", body, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set(seedmix.TokenHeader, tok)
			if mod != nil {
				mod(r)
			}
		}).Code
	}
	tok := start()
	// Refused: a wrong token, another site, not JSON.
	if c := send("nope", "[[1,2,3]]", nil); c != http.StatusForbidden {
		t.Fatalf("wrong token: %d", c)
	}
	if c := send(tok, "[[1,2,3]]", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); c != http.StatusForbidden {
		t.Fatalf("cross-site: %d", c)
	}
	if c := send(tok, "[[1,2,3]]", func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); c != http.StatusForbidden {
		t.Fatalf("text/plain: %d", c)
	}
	// Too little movement: still no key.
	posts, wait := testmix.Batches(7)
	if c := send(tok, string(posts[0]), nil); c != http.StatusOK {
		t.Fatalf("first post: %d", c)
	}
	e.post("/api/create", `{"passphrase":"correct horse"}`, 400)

	// A full movement, as the page posts it.
	tok = start()
	for i, b := range posts {
		if i > 0 {
			time.Sleep(wait)
		}
		if c := send(tok, string(b), nil); c != http.StatusOK {
			t.Fatalf("post %d: %d", i, c)
		}
	}
	st := e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	if npub, _ := st["npub"].(string); !strings.HasPrefix(npub, "npub1") {
		t.Fatalf("created %v", st)
	}
	// Used up: the next key needs new movement.
	e.post("/api/keys/new", `{"label":"builds","role":"utility","passphrase":"correct horse"}`, 400)
	// A bad name is refused before the movement is used.
	e.post("/api/keys/new", `{"label":"Bad","role":"utility","passphrase":"correct horse"}`, 400)
	if w := e.do(http.MethodGet, "/seedmix.js", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "seedmix") {
		t.Fatalf("collector: %d", w.Code)
	}
}
