package webui

// The app's side of the extension bridge (A020, internal/bridge). The
// native messaging host reaches these endpoints as the owner (owner.go),
// never a web page: they're outside the session gate, and fromOwner
// demands the owner key and no Origin header.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/bridge"
)

const (
	maxBridgeBody = 1 << 20
	keepBridged   = 20
)

type bridgeEntry struct {
	At     time.Time
	Origin string
	Kind   int
	ID     string
}

type bridgeView struct {
	At     string `json:"at"`
	Origin string `json:"origin"`
	Kind   int    `json:"kind"`
	ID     string `json:"id"`
}

// bridgedView lists the bridge signatures, newest first. s.mu is held.
func (s *Server) bridgedView() []bridgeView {
	out := []bridgeView{}
	for i := len(s.bridged) - 1; i >= 0; i-- {
		e := s.bridged[i]
		out = append(out, bridgeView{At: e.At.UTC().Format(time.RFC3339), Origin: e.Origin, Kind: e.Kind, ID: e.ID})
	}
	return out
}

func (s *Server) bridgeState() bridge.State {
	st := bridge.State{Running: true, Exists: s.cfg.Keystore.Exists(), Version: s.cfg.Version}
	s.mu.Lock()
	st.Unlocked = s.key != nil
	s.mu.Unlock()
	if pk := s.currentKey(); pk != "" && st.Exists {
		st.PubKey, st.Npub = pk, npub(pk)
	}
	return st
}

func (s *Server) handleBridgeState(w http.ResponseWriter, r *http.Request) {
	if !s.fromOwner(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, s.bridgeState())
}

type bridgeSignReq struct {
	Event  bridge.Template `json:"event"`
	Origin string          `json:"origin"`
}

func bridgeFail(w http.ResponseWriter, code int, e *bridge.Error) {
	writeJSON(w, code, map[string]string{"error": e.Msg, "code": e.Code})
}

// handleBridgeSign signs an event the extension's popup approved, with
// the unlocked key. Key-lifecycle claims are refused (bridge.Refused).
func (s *Server) handleBridgeSign(w http.ResponseWriter, r *http.Request) {
	if !s.fromOwner(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req bridgeSignReq
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBridgeBody))
	if err == nil {
		err = json.Unmarshal(b, &req)
	}
	if err != nil {
		bridgeFail(w, http.StatusBadRequest, &bridge.Error{Code: "error", Msg: "bad request"})
		return
	}
	if err := bridge.Check(req.Event); err != nil {
		var be *bridge.Error
		errors.As(err, &be)
		bridgeFail(w, http.StatusForbidden, be)
		return
	}
	if !s.cfg.Keystore.Exists() {
		bridgeFail(w, http.StatusConflict, bridge.ErrNoKey)
		return
	}
	s.mu.Lock()
	key := s.key
	if key != nil {
		s.active = s.cfg.Now() // a signature the user approved counts as use
	}
	s.mu.Unlock()
	if key == nil {
		bridgeFail(w, http.StatusLocked, bridge.ErrLocked)
		return
	}
	t := req.Event
	evt := &nostr.Event{Kind: t.Kind, CreatedAt: nostr.Timestamp(t.CreatedAt), Tags: t.Tags, Content: t.Content}
	if evt.CreatedAt == 0 {
		evt.CreatedAt = nostr.Now()
	}
	if evt.Tags == nil {
		evt.Tags = nostr.Tags{}
	}
	if err := evt.Sign(key.Persona.PrivateKey); err != nil {
		bridgeFail(w, http.StatusInternalServerError, &bridge.Error{Code: "error", Msg: err.Error()})
		return
	}
	s.mu.Lock()
	s.bridged = append(s.bridged, bridgeEntry{At: s.cfg.Now(), Origin: req.Origin, Kind: evt.Kind, ID: evt.ID})
	if len(s.bridged) > keepBridged {
		s.bridged = s.bridged[len(s.bridged)-keepBridged:]
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, evt)
}

// OwnerApp is the running app as the native messaging host reaches it
// (bridge.App), through the owner file in Dir.
type OwnerApp struct{ Dir string }

func (o OwnerApp) call(path string, body any, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	} else {
		raw = []byte("{}")
	}
	code, resp, err := askBody(o.Dir, path, raw)
	if errors.Is(err, ErrNotRunning) {
		return bridge.ErrNotRunning
	}
	if err != nil {
		return &bridge.Error{Code: "error", Msg: err.Error()}
	}
	if code != http.StatusOK {
		var e struct{ Error, Code string }
		if json.Unmarshal(resp, &e) == nil && e.Code != "" {
			return &bridge.Error{Code: e.Code, Msg: e.Error}
		}
		if code == http.StatusForbidden {
			return bridge.ErrNotRunning // an older app without the bridge, or a stale owner file
		}
		return &bridge.Error{Code: "error", Msg: http.StatusText(code)}
	}
	return json.Unmarshal(resp, out)
}

// State asks the app whether it's running and unlocked.
func (o OwnerApp) State() (bridge.State, error) {
	var st bridge.State
	err := o.call("/owner/bridge/state", nil, &st)
	return st, err
}

// Sign asks the app to sign t for origin.
func (o OwnerApp) Sign(t bridge.Template, origin string) (*nostr.Event, error) {
	var evt nostr.Event
	if err := o.call("/owner/bridge/sign", bridgeSignReq{Event: t, Origin: origin}, &evt); err != nil {
		return nil, err
	}
	return &evt, nil
}

// Open gets a one-time launch link for the extension to open.
func (o OwnerApp) Open() (string, error) {
	url, err := LaunchLink(o.Dir)
	if errors.Is(err, ErrNotRunning) {
		return "", bridge.ErrNotRunning
	}
	return url, err
}
