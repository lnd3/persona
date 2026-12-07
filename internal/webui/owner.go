package webui

// `persona open`, `persona quit` and `persona --tray` talk to the
// running server as its owner: they read a key from ownerFile, next to
// the keystore, which only this user can read (the same trust as the
// keystore's own directory). A website can't read the file, and the
// request it would need (a POST with a custom header and no Origin) is
// one a browser won't send cross-site. Same scheme as notevault's
// open.go.

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"
)

const (
	ownerFile   = "ui.json"
	ownerHeader = "X-Persona-Owner"
)

type ownerInfo struct {
	Addr string `json:"addr"`
	Key  string `json:"key"`
}

func nostrNpub(hex string) (string, error) { return nip19.EncodePublicKey(hex) }

// parseNpub reads an npub or a hex public key.
func parseNpub(s string) (string, error) {
	if strings.HasPrefix(s, "npub1") {
		_, v, err := nip19.Decode(s)
		if err != nil {
			return "", err
		}
		if pk, ok := v.(string); ok {
			return pk, nil
		}
		return "", errors.New("not an npub")
	}
	if !nostr.IsValidPublicKey(s) {
		return "", errors.New("not an npub or hex public key")
	}
	return s, nil
}

// OwnerPath is where the running server leaves its address and owner
// key, in the directory dir (the keystore's).
func OwnerPath(dir string) string { return filepath.Join(dir, ownerFile) }

// PublishOwner writes the owner file so `persona open|quit` can find
// this server. The returned func removes it again.
func (s *Server) PublishOwner() (func(), error) {
	key, err := token()
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(s.cfg.Keystore.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(ownerInfo{Addr: s.addr, Key: key})
	path := OwnerPath(dir)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.ownerKey = key
	s.mu.Unlock()
	return func() { os.Remove(path) }, nil
}

func (s *Server) fromOwner(r *http.Request) bool {
	s.mu.Lock()
	key := s.ownerKey
	s.mu.Unlock()
	return r.Method == http.MethodPost && r.Header.Get("Origin") == "" && key != "" &&
		subtle.ConstantTimeCompare([]byte(r.Header.Get(ownerHeader)), []byte(key)) == 1
}

func (s *Server) handleOwnerOpen(w http.ResponseWriter, r *http.Request) {
	if !s.fromOwner(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	link, err := s.FreshLink()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": link})
}

func (s *Server) handleOwnerPing(w http.ResponseWriter, r *http.Request) {
	if !s.fromOwner(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleOwnerQuit shuts the server down (`persona quit`, which hearth
// runs before starting a new version). The key locks, as on any exit.
func (s *Server) handleOwnerQuit(w http.ResponseWriter, r *http.Request) {
	if !s.fromOwner(r) || s.OnQuit == nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s.Lock()
	w.WriteHeader(http.StatusNoContent)
	go s.OnQuit()
}

// ErrNotRunning means no persona UI answered.
var ErrNotRunning = errors.New("persona isn't running; start it with: persona ui")

func ask(dir, path string) (int, []byte, error) {
	raw, err := os.ReadFile(OwnerPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil, ErrNotRunning
	}
	if err != nil {
		return 0, nil, err
	}
	var info ownerInfo
	if err := json.Unmarshal(raw, &info); err != nil || info.Addr == "" || info.Key == "" {
		return 0, nil, fmt.Errorf("%s is damaged; restart persona ui", OwnerPath(dir))
	}
	req, _ := http.NewRequest(http.MethodPost, "http://"+info.Addr+path, nil)
	req.Header.Set(ownerHeader, info.Key)
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return 0, nil, ErrNotRunning // a file left behind by a server that was killed
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	return res.StatusCode, body, nil
}

// LaunchLink asks the running server for a fresh launch link.
func LaunchLink(dir string) (string, error) {
	code, body, err := ask(dir, "/owner/open")
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", ErrNotRunning
	}
	var out struct{ URL string }
	if err := json.Unmarshal(body, &out); err != nil || out.URL == "" {
		return "", errors.New("unexpected answer from the server")
	}
	return out.URL, nil
}

// Ping reports whether the server is running: nil if it is.
func Ping(dir string) error {
	code, _, err := ask(dir, "/owner/ping")
	if err != nil {
		return err
	}
	if code != http.StatusNoContent {
		return ErrNotRunning
	}
	return nil
}

// Quit asks the running server to shut down.
func Quit(dir string) error {
	code, _, err := ask(dir, "/owner/quit")
	if err != nil {
		return err
	}
	if code != http.StatusNoContent {
		return ErrNotRunning
	}
	return nil
}
