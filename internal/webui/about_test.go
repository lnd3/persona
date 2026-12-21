package webui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	persona "github.com/lnd3/persona"
)

// About gives the running version and the release notes built into
// the program, behind the same session as everything else.
func TestAbout(t *testing.T) {
	e := newEnv(t)
	if w := e.do(http.MethodGet, "/api/about", "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("no session: %d", w.Code)
	}
	e.login()
	w := e.do(http.MethodGet, "/api/about", "", nil)
	var a struct{ Version, Notes string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		t.Fatalf("about: %d %s", w.Code, w.Body)
	}
	if a.Version != "test" || a.Notes != persona.ReleaseNotes || !strings.Contains(a.Notes, "## v0.1.0 — ") {
		t.Fatalf("about: %q, %d bytes of notes", a.Version, len(a.Notes))
	}
}
