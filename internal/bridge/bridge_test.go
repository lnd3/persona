package bridge

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/recovery"
	"github.com/lnd3/persona/internal/revocation"
)

func frame(t *testing.T, v any) []byte {
	var b bytes.Buffer
	if err := WriteMsg(&b, v); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFraming(t *testing.T) {
	raw := frame(t, map[string]string{"type": "state"})
	if n := binary.LittleEndian.Uint32(raw); int(n) != len(raw)-4 {
		t.Fatalf("length prefix %d for %d bytes", n, len(raw)-4)
	}
	got, err := ReadMsg(bytes.NewReader(raw))
	if err != nil || string(got) != `{"type":"state"}` {
		t.Fatalf("read back %q %v", got, err)
	}
	// Oversized and empty frames are refused before any allocation.
	for _, n := range []uint32{0, maxIn + 1} {
		var b bytes.Buffer
		binary.Write(&b, binary.LittleEndian, n)
		if _, err := ReadMsg(&b); err == nil {
			t.Fatalf("frame of %d accepted", n)
		}
	}
	if _, err := ReadMsg(bytes.NewReader(nil)); !errors.Is(err, io.EOF) {
		t.Fatalf("closed pipe: %v", err)
	}
}

type fakeApp struct {
	st      State
	stErr   error
	signed  []Template
	origins []string
}

func (f *fakeApp) State() (State, error) { return f.st, f.stErr }
func (f *fakeApp) Sign(t Template, origin string) (*nostr.Event, error) {
	if err := Check(t); err != nil {
		return nil, err
	}
	f.signed, f.origins = append(f.signed, t), append(f.origins, origin)
	return &nostr.Event{Kind: t.Kind, Content: t.Content}, nil
}
func (f *fakeApp) Open() (string, error) { return "http://127.0.0.1:8097/launch?t=x", nil }

func roundTrip(t *testing.T, app App, reqs ...any) []Reply {
	var in bytes.Buffer
	for _, r := range reqs {
		in.Write(frame(t, r))
	}
	var out bytes.Buffer
	if err := Serve(&in, &out, app); err != nil {
		t.Fatal(err)
	}
	var replies []Reply
	for out.Len() > 0 {
		raw, err := ReadMsg(&out)
		if err != nil {
			t.Fatal(err)
		}
		var r Reply
		if err := json.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		replies = append(replies, r)
	}
	if len(replies) != len(reqs) {
		t.Fatalf("%d replies to %d requests", len(replies), len(reqs))
	}
	return replies
}

func TestServe(t *testing.T) {
	app := &fakeApp{st: State{Running: true, Exists: true, Unlocked: true, PubKey: "ab"}}
	rs := roundTrip(t, app,
		Request{ID: "1", Type: "getPublicKey"},
		Request{ID: "2", Type: "signEvent", Origin: "https://example.org", Event: &Template{Kind: 1, Content: "hi"}},
		Request{ID: "3", Type: "signEvent"},
		Request{ID: "4", Type: "nip04.decrypt"},
		"not an object",
		Request{ID: "6", Type: "open"},
	)
	if !rs[0].OK || rs[0].Result != "ab" || rs[0].ID != "1" {
		t.Fatalf("getPublicKey: %+v", rs[0])
	}
	if !rs[1].OK || len(app.signed) != 1 || app.origins[0] != "https://example.org" {
		t.Fatalf("signEvent: %+v %+v", rs[1], app.signed)
	}
	if rs[2].OK || rs[3].OK || rs[4].OK || rs[4].Code != "error" {
		t.Fatalf("bad requests answered OK: %+v", rs[2:5])
	}
	if !rs[5].OK || !strings.Contains(rs[5].Result.(map[string]any)["url"].(string), "/launch?t=") {
		t.Fatalf("open: %+v", rs[5])
	}

	// Not running: state says so (not an error); getPublicKey carries the code.
	down := &fakeApp{stErr: ErrNotRunning}
	rs = roundTrip(t, down, Request{Type: "state"}, Request{Type: "getPublicKey"})
	if !rs[0].OK || rs[1].OK || rs[1].Code != "not_running" {
		t.Fatalf("not running: %+v", rs)
	}
	// Running with no key.
	rs = roundTrip(t, &fakeApp{st: State{Running: true}}, Request{Type: "getPublicKey"})
	if rs[0].Code != "no_key" {
		t.Fatalf("no key: %+v", rs[0])
	}
}

func TestRefused(t *testing.T) {
	claim := func(ct string) Template {
		return Template{Kind: 3300, Tags: nostr.Tags{{"p", "ab"}, {"claim_type", ct}, {"claim_value", "{}"}}}
	}
	for _, ct := range []string{revocation.RevokeClaimType, revocation.SuccessorClaimType} {
		err := Check(claim(ct))
		var e *Error
		if !errors.As(err, &e) || e.Code != "refused" {
			t.Fatalf("%s: %v", ct, err)
		}
	}
	// solemn.network/recovery designates guardians through NIP-07.
	for _, ct := range []string{recovery.GuardianClaimType, "network.solemn.core.trust", "org.example.skill"} {
		if err := Check(claim(ct)); err != nil {
			t.Fatalf("%s refused: %v", ct, err)
		}
	}
	if Check(Template{Kind: 70000}) == nil || Check(Template{Kind: 1, CreatedAt: -1}) == nil {
		t.Fatal("bad template accepted")
	}
	// Refused through the host too, with the code the popup shows.
	rs := roundTrip(t, &fakeApp{}, Request{Type: "signEvent", Event: ptr(claim(revocation.RevokeClaimType))})
	if rs[0].OK || rs[0].Code != "refused" {
		t.Fatalf("host: %+v", rs[0])
	}
}

func ptr[T any](v T) *T { return &v }

func TestInvocationAndOrigins(t *testing.T) {
	if !IsHostInvocation([]string{Origins[0]}) || !IsHostInvocation([]string{Origins[0], "--parent-window=0"}) {
		t.Fatal("browser start not recognised")
	}
	if IsHostInvocation(nil) || IsHostInvocation([]string{"ui"}) {
		t.Fatal("command taken for a browser start")
	}
	if !Allowed(Origins[0]) || Allowed("chrome-extension://aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/") {
		t.Fatal("origin check")
	}
}

func TestManifest(t *testing.T) {
	dir := t.TempDir()
	p, err := WriteManifest(filepath.Join(dir, "NativeMessagingHosts"), NewManifest("/opt/persona"))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	raw, _ := os.ReadFile(p)
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != Name || m.Type != "stdio" || m.Path != "/opt/persona" || len(m.AllowedOrigins) != 1 ||
		filepath.Base(p) != Name+".json" {
		t.Fatalf("manifest %+v at %s", m, p)
	}
	// Only browsers whose own folder exists get a manifest.
	have := filepath.Join(dir, "chromium")
	os.Mkdir(have, 0o755)
	got := browserDirs([]string{have, filepath.Join(dir, "google-chrome")})
	if len(got) != 1 || got[0] != filepath.Join(have, "NativeMessagingHosts") {
		t.Fatalf("browser dirs %v", got)
	}
}
