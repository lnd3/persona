// Package bridge lets the persona browser extension (A012) sign with
// the key the installed app holds (A020), so a person has one key, not
// two. It's a native messaging host: the browser starts `persona` with
// the extension's origin as the first argument and talks to it over
// stdin and stdout, each message a 4-byte length (the platform's byte
// order; little-endian on every platform persona builds for) and JSON.
//
// The host holds no key. It forwards each request to the running app
// through the owner file `persona open|quit` use (webui/owner.go),
// which only this user can read. The app signs only while unlocked, and
// refuses key-lifecycle claims (Refused). The extension's own popup
// confirms every request before it reaches the host, as A012 requires.
//
// Only the extension IDs in Origins can start the host: the browser
// checks the manifest's allowed_origins before it starts anything.
package bridge

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/revocation"
)

// Name is the native messaging host's name, as the extension asks for
// it (chrome.runtime.sendNativeMessage).
const Name = "network.solemn.persona"

// Origins are the extensions allowed to start the host. The ID comes
// from the `key` in extension/manifest.json, so every unpacked install
// has it; a store listing's ID is added here when there is one.
var Origins = []string{"chrome-extension://flahoompkjacglnpcajdnnhggnmngmmd/"}

// IsHostInvocation reports whether args (os.Args[1:]) are a browser
// starting the native messaging host: Chrome passes the caller's
// origin first (and on Windows a --parent-window flag after it).
func IsHostInvocation(args []string) bool {
	return len(args) > 0 && strings.HasPrefix(args[0], "chrome-extension://")
}

// Allowed reports whether origin may use the host. The browser already
// checked the manifest; this is the same list, checked again.
func Allowed(origin string) bool {
	for _, o := range Origins {
		if o == origin {
			return true
		}
	}
	return false
}

// maxIn is the largest message accepted from the extension. Events
// signed through NIP-07 are small; this leaves room for long notes.
const maxIn = 1 << 20

// maxOut is Chrome's limit on a message from the host.
const maxOut = 1 << 20

// ReadMsg reads one framed message. io.EOF means the browser closed
// the connection.
func ReadMsg(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	if n == 0 || n > maxIn {
		return nil, fmt.Errorf("bridge: message of %d bytes", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return b, nil
}

// WriteMsg writes v as one framed message.
func WriteMsg(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > maxOut {
		return fmt.Errorf("bridge: reply of %d bytes is too large", len(b))
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Template is an unsigned event as NIP-07's signEvent takes it.
type Template struct {
	Kind      int        `json:"kind"`
	CreatedAt int64      `json:"created_at"`
	Tags      nostr.Tags `json:"tags"`
	Content   string     `json:"content"`
}

// Request is one message from the extension.
type Request struct {
	ID     string    `json:"id"`
	Type   string    `json:"type"`             // state, getPublicKey, signEvent, open
	Origin string    `json:"origin,omitempty"` // the web page asking (signEvent)
	Event  *Template `json:"event,omitempty"`
}

// State is what the app says about itself.
type State struct {
	Running  bool   `json:"running"`
	Exists   bool   `json:"exists"`
	Unlocked bool   `json:"unlocked"`
	PubKey   string `json:"pubkey,omitempty"` // hex; the current key, also while locked
	Npub     string `json:"npub,omitempty"`
	Version  string `json:"version,omitempty"`
}

// Reply is one message to the extension. Code is set on failure:
// not_running, locked, no_key, refused or error.
type Reply struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Code   string `json:"code,omitempty"`
}

// Error is a failure with a code the extension can act on.
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Common errors.
var (
	ErrNotRunning = &Error{"not_running", "The persona app isn't running. Start it from your applications menu (or run persona), then try again."}
	ErrLocked     = &Error{"locked", "The persona app is locked. Unlock it, then try again."}
	ErrNoKey      = &Error{"no_key", "The persona app has no key yet. Create or import one in the app first."}
)

// App is the running app, as the host reaches it.
type App interface {
	State() (State, error)
	Sign(t Template, origin string) (*nostr.Event, error)
	Open() (string, error) // a one-time launch link
}

// Serve answers requests from in until the browser closes it. Requests
// are answered one at a time, in order.
func Serve(in io.Reader, out io.Writer, app App) error {
	for {
		raw, err := ReadMsg(in)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var req Request
		if err := json.Unmarshal(raw, &req); err != nil {
			if err := WriteMsg(out, Reply{Code: "error", Error: "bad request"}); err != nil {
				return err
			}
			continue
		}
		if err := WriteMsg(out, handle(app, req)); err != nil {
			return err
		}
	}
}

func handle(app App, req Request) Reply {
	result, err := dispatch(app, req)
	if err != nil {
		code := "error"
		var e *Error
		if errors.As(err, &e) {
			code = e.Code
		}
		return Reply{ID: req.ID, Error: err.Error(), Code: code}
	}
	return Reply{ID: req.ID, OK: true, Result: result}
}

func dispatch(app App, req Request) (any, error) {
	switch req.Type {
	case "state":
		st, err := app.State()
		if errors.Is(err, ErrNotRunning) {
			return State{}, nil
		}
		return st, err
	case "getPublicKey":
		st, err := app.State()
		if err != nil {
			return nil, err
		}
		if st.PubKey == "" {
			return nil, ErrNoKey
		}
		return st.PubKey, nil
	case "signEvent":
		if req.Event == nil {
			return nil, &Error{"error", "no event to sign"}
		}
		return app.Sign(*req.Event, req.Origin)
	case "open":
		url, err := app.Open()
		if err != nil {
			return nil, err
		}
		return map[string]string{"url": url}, nil
	default:
		return nil, &Error{"error", fmt.Sprintf("unknown request %q", req.Type)}
	}
}

// refusedClaims are claim types the app never signs for a web page:
// revoking the key or naming its successor hands the identity on, and
// no website needs to do that. The app's own UI and the CLI sign them.
var refusedClaims = map[string]bool{
	revocation.RevokeClaimType:    true,
	revocation.SuccessorClaimType: true,
}

// Refused says why the app won't sign t for a web page, or nil.
func Refused(t Template) error {
	for _, tag := range t.Tags {
		if len(tag) >= 2 && tag[0] == "claim_type" && refusedClaims[tag[1]] {
			return &Error{"refused", fmt.Sprintf("persona doesn't sign %s claims for web pages: they give your identity to another key. "+
				"Use the persona app or the persona command instead.", tag[1])}
		}
	}
	return nil
}

// Check validates a template before signing.
func Check(t Template) error {
	if t.Kind < 0 || t.Kind > 65535 {
		return &Error{"error", "kind out of range"}
	}
	if t.CreatedAt < 0 {
		return &Error{"error", "bad created_at"}
	}
	return Refused(t)
}
