package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestLatestRelease(t *testing.T) {
	files := map[string]string{
		"/timestamp.json":   `{"signed":{"meta":{"snapshot.json":{"version":93}}}}`,
		"/93.snapshot.json": `{"signed":{"meta":{"targets.json":{"version":77}}}}`,
		"/77.targets.json": `{"signed":{"targets":{
			"persona/v0.1.9/persona-linux-amd64.tar.gz":{},
			"persona/v0.1.10/persona-linux-amd64.tar.gz":{},
			"persona/v0.2.0-rc1/persona-linux-amd64.tar.gz":{},
			"hearth/v9.9.9/hearth-linux-amd64.tar.gz":{},
			"persona/README":{}}}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f, ok := files[r.URL.Path]; ok {
			w.Write([]byte(f))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	l := &latestRelease{catalog: srv.URL, product: "persona", client: srv.Client()}
	v, err := l.fetch(context.Background())
	if err != nil || v != "v0.1.10" {
		t.Fatalf("got %q %v (v0.1.10 sorts above v0.1.9; other products and rc tags don't count)", v, err)
	}

	page := []byte(`<td><span data-release>v0.1.9</span> — the app</td>`)
	if got := string(withRelease(page, "v0.1.10")); got != `<td><span data-release>v0.1.10</span> — the app</td>` {
		t.Fatalf("page: %s", got)
	}
	if got := string(withRelease(page, "")); got != string(page) {
		t.Fatalf("unknown version changed the page: %s", got)
	}

	delete(files, "/77.targets.json")
	if _, err := l.fetch(context.Background()); err == nil {
		t.Fatal("a missing targets file wasn't an error")
	}
}

// The real catalog, when asked for (PERSONA_LIVE_CATALOG=1).
func TestLatestReleaseLive(t *testing.T) {
	if os.Getenv("PERSONA_LIVE_CATALOG") == "" {
		t.Skip("set PERSONA_LIVE_CATALOG=1")
	}
	l := &latestRelease{catalog: "https://hearth.cinderapps.org", product: "persona", client: http.DefaultClient}
	v, err := l.fetch(context.Background())
	t.Logf("live: %q %v", v, err)
	if err != nil || v == "" {
		t.Fatal(err)
	}
}
