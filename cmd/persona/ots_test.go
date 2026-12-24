package main

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/ots"
)

// A script learns from the exit code whether a timestamp is only
// waiting (fine) or couldn't be checked (not fine).
func TestOTSUpgradeExit(t *testing.T) {
	status := 404
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := hex.DecodeString("0083dfe30d2ef90c8e")
			b = append(b, byte(len(srv.URL)+1), byte(len(srv.URL)))
			w.Write(append(b, srv.URL...))
			return
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()

	dir := t.TempDir()
	id := strings.Repeat("ab", 32)
	proof, err := ots.Stamp(context.Background(), id, []string{srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := ots.Save(filepath.Join(dir, "ots"), &nostr.Event{ID: id, Kind: 3300}, proof); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age")}

	_, errOut, err := ringRun(t, env, "", "ots", "upgrade")
	if err != nil || !strings.Contains(errOut, "not in a Bitcoin block yet") {
		t.Fatalf("waiting: %v\n%s", err, errOut)
	}
	status = 503
	_, errOut, err = ringRun(t, env, "", "ots", "upgrade")
	if err == nil || !strings.Contains(errOut, "returned 503") || strings.Contains(errOut, "not in a Bitcoin block yet") {
		t.Fatalf("failing: %v\n%s", err, errOut)
	}
}
