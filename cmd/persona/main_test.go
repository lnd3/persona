package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/buildattest"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/release"
)

type harness struct {
	t        *testing.T
	ks       string
	passFile string
}

func newHarness(t *testing.T) *harness {
	dir := t.TempDir()
	pf := filepath.Join(dir, "pass")
	if err := os.WriteFile(pf, []byte("test passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, ks: filepath.Join(dir, "keystore.age"), passFile: pf}
}

// run executes the CLI with stdin as given; returns stdout, stderr, error.
func (h *harness) run(stdin string, args ...string) (string, string, error) {
	var out, errb bytes.Buffer
	a := &app{stdin: strings.NewReader(stdin), stdout: &out, stderr: &errb,
		getenv: func(string) string { return "" }, workFactor: 10, mix: fastMix,
		readPassword: func() ([]byte, error) { h.t.Fatal("unexpected terminal prompt"); return nil, nil }}
	twoWord := map[string]bool{"attest": true, "release": true, "successor": true, "guardian": true, "ots": true}
	if len(args) > 0 && !twoWord[args[0]] {
		args = append([]string{args[0], "--keystore", h.ks}, args[1:]...)
	} else if len(args) > 1 {
		args = append([]string{args[0], args[1], "--keystore", h.ks}, args[2:]...)
	}
	err := a.run(args)
	return out.String(), errb.String(), err
}

func (h *harness) init() string {
	out, _, err := h.run("", "init", "--passphrase-file", h.passFile)
	if err != nil {
		h.t.Fatalf("init: %v", err)
	}
	return strings.TrimSpace(out)
}

func TestInitWhoamiAndKeyAtRest(t *testing.T) {
	h := newHarness(t)
	npub := h.init()
	if !strings.HasPrefix(npub, "npub1") {
		t.Fatalf("init printed %q", npub)
	}
	out, _, err := h.run("test passphrase\n", "whoami")
	if err != nil || strings.TrimSpace(out) != npub {
		t.Fatalf("whoami: %q %v", out, err)
	}
	if _, _, err := h.run("wrong\n", "whoami"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	if _, _, err := h.run("", "init", "--passphrase-file", h.passFile); err == nil {
		t.Fatal("second init overwrote the keystore")
	}
	raw, _ := os.ReadFile(h.ks)
	if bytes.Contains(raw, []byte("nsec1")) || !bytes.HasPrefix(raw, []byte("age-encryption.org/v1")) {
		t.Fatal("keystore is not an age file")
	}
}

func TestImportKnownKey(t *testing.T) {
	h := newHarness(t)
	p, _ := identity.New()
	nsec, _ := p.Nsec()
	out, _, err := h.run(nsec+"\n", "init", "--import", "--passphrase-file", h.passFile)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := p.Npub()
	if strings.TrimSpace(out) != want {
		t.Fatalf("imported npub %q, want %q", out, want)
	}
	if _, _, err := newHarness(t).run("nsec1garbage\n", "init", "--import", "--passphrase-file", h.passFile); err == nil {
		t.Fatal("garbage nsec accepted")
	}
}

func TestSignThenVerify(t *testing.T) {
	h := newHarness(t)
	h.init()
	unsigned := `{"kind":30078,"content":"anchor","tags":[["d","hearth-anchors"]]}`
	if _, _, err := h.run(unsigned, "sign"); err == nil || !strings.Contains(err.Error(), "--passphrase-file") {
		t.Fatalf("event + passphrase both on stdin should be refused clearly, got %v", err)
	}
	out, _, err := h.run(unsigned, "sign", "--passphrase-file", h.passFile)
	if err != nil {
		t.Fatal(err)
	}
	var evt nostr.Event
	if err := json.Unmarshal([]byte(out), &evt); err != nil {
		t.Fatal(err)
	}
	if evt.Kind != 30078 || evt.Content != "anchor" || evt.CreatedAt == 0 || relays.Check(&evt) != nil {
		t.Fatalf("bad signed event: %s", out)
	}
	if _, _, err := h.run(out, "verify"); err != nil {
		t.Fatalf("verify signed: %v", err)
	}
	evt.Content = "tampered"
	b, _ := json.Marshal(evt)
	if _, _, err := h.run(string(b), "verify"); err == nil {
		t.Fatal("tampered event verified")
	}
}

func TestAttestBuild(t *testing.T) {
	h := newHarness(t)
	h.init()
	pub, _ := identity.New()
	npub, _ := pub.Npub()
	hash := strings.Repeat("0f", 32)
	out, _, err := h.run("test passphrase\n", "attest", "build", "--publisher", npub,
		"--app", "cindertunnel", "--tag", "v0.3.1", "--catalog-sha256", hash,
		"--artifact", "cindertunnel-linux-amd64="+strings.ToUpper(hash))
	if err != nil {
		t.Fatal(err)
	}
	var evt nostr.Event
	_ = json.Unmarshal([]byte(out), &evt)
	c, v, err := buildattest.Parse(&evt)
	if err != nil {
		t.Fatal(err)
	}
	if c.SubjectKey != pub.PublicKey || v.Artifacts["cindertunnel-linux-amd64"] != hash {
		t.Fatalf("claim wrong: %+v %+v", c, v)
	}
	// Bad input fails before any passphrase is asked for.
	if _, _, err := h.run("", "attest", "build", "--publisher", npub, "--app", "x", "--tag", "v1",
		"--catalog-sha256", "nope", "--artifact", "a="+hash); err == nil || strings.Contains(err.Error(), "passphrase") {
		t.Fatalf("got %v", err)
	}

	// --creator with --dir: the usual case (hearth D006 §5). Every file
	// but release.json is hashed; no catalog hash needed.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app-linux-amd64.tar.gz"), []byte("archive"), 0o600)
	os.WriteFile(filepath.Join(dir, "release.json"), []byte("{}"), 0o600)
	out, _, err = h.run("test passphrase\n", "attest", "build", "--creator", npub,
		"--app", "app", "--tag", "v1", "--dir", dir)
	if err != nil {
		t.Fatal(err)
	}
	evt = nostr.Event{}
	_ = json.Unmarshal([]byte(out), &evt)
	c, v, err = buildattest.Parse(&evt)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("archive"))
	if c.SubjectKey != pub.PublicKey || len(v.Artifacts) != 1 || v.Artifacts["app-linux-amd64.tar.gz"] != hex.EncodeToString(sum[:]) || v.CatalogSHA256 != "" {
		t.Fatalf("--dir claim wrong: %+v", v)
	}
	// Both subjects, or neither, is refused before the passphrase.
	for _, args := range [][]string{
		{"--creator", npub, "--publisher", npub, "--app", "a", "--tag", "v1", "--dir", dir},
		{"--app", "a", "--tag", "v1", "--dir", dir},
	} {
		if _, _, err := h.run("", append([]string{"attest", "build"}, args...)...); err == nil || strings.Contains(err.Error(), "passphrase") {
			t.Fatalf("%v: got %v", args, err)
		}
	}
}

func TestReleaseSign(t *testing.T) {
	h := newHarness(t)
	h.init()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app-linux-amd64.tar.gz"), []byte("archive"), 0o600)
	os.WriteFile(filepath.Join(dir, "release.json"), []byte("{}"), 0o600)
	commit := strings.Repeat("ab", 20)
	out, _, err := h.run("test passphrase\n", "release", "sign", "--app", "app", "--tag", "v1",
		"--commit", strings.ToUpper(commit), "--source", "https://github.com/example/app", "--dir", dir)
	if err != nil {
		t.Fatal(err)
	}
	var evt nostr.Event
	_ = json.Unmarshal([]byte(out), &evt)
	c, v, err := release.Parse(&evt)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("archive"))
	if c.SubjectKey != evt.PubKey || v.Commit != commit || len(v.Artifacts) != 1 || v.Artifacts["app-linux-amd64.tar.gz"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("claim wrong: %+v", v)
	}
	// Bad input fails before any passphrase is asked for.
	for _, args := range [][]string{
		{"--app", "app", "--tag", "v1", "--commit", "abc", "--dir", dir},
		{"--app", "app", "--tag", "v1", "--commit", commit, "--source", "http://x", "--dir", dir},
		{"--app", "app", "--tag", "v1", "--commit", commit},
	} {
		if _, _, err := h.run("", append([]string{"release", "sign"}, args...)...); err == nil || strings.Contains(err.Error(), "passphrase") {
			t.Fatalf("%v: got %v", args, err)
		}
	}
	if _, _, err := h.run("", "release", "verify", "--app", "app", "--tag", "v1", "--dir", dir); err == nil {
		t.Fatal("verify without --creator accepted")
	}
}

// TestRelayRoundTrip is the real interop check A019 requires: publish a
// signed event to real relays with the CLI, then fetch it back with the
// CLI over fresh connections and confirm it verifies. Skipped with -short
// or when no relay is reachable.
func TestRelayRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("network round trip skipped in -short mode")
	}
	h := newHarness(t)
	npub := h.init()
	marker := "persona A019 interop " + time.Now().UTC().Format(time.RFC3339Nano)
	unsigned := `{"kind":1,"content":` + jsonString(marker) + `}`
	out, errOut, err := h.run(unsigned, "publish", "--passphrase-file", h.passFile)
	if err != nil {
		t.Skipf("no relay accepted the event, skipping: %v\n%s", err, errOut)
	}
	t.Logf("publish:\n%s", errOut)
	var sent nostr.Event
	_ = json.Unmarshal([]byte(out), &sent)

	deadline := time.Now().Add(15 * time.Second)
	for {
		got, errOut, err := h.run("", "verify", "--author", npub, "--kind", "1")
		if err == nil && strings.Contains(got, sent.ID) {
			t.Logf("verify:\n%s", errOut)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("event %s not fetched back: %v\n%s", sent.ID, err, errOut)
		}
		time.Sleep(time.Second)
	}
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

// A development build keeps its keys in persona-dev/ and its app on
// another port, says so once, and still goes where it's pointed.
func TestDevBuildDefaults(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg) // os.UserConfigDir on macOS
	var errb bytes.Buffer
	env := map[string]string{}
	a := &app{stderr: &errb, getenv: func(k string) string { return env[k] }, dev: true}

	real, err := keystore.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.mainPath()
	if err != nil {
		t.Fatal(err)
	}
	if p == real || filepath.Base(filepath.Dir(p)) != "persona-dev" {
		t.Fatalf("dev keystore %s; want it under persona-dev, not %s", p, real)
	}
	a.mainPath()
	if n := strings.Count(errb.String(), "development build"); n != 1 {
		t.Fatalf("notice printed %d times: %q", n, errb.String())
	}
	if a.uiAddr() == defaultUIAddr {
		t.Fatal("dev app on the installed app's port")
	}

	env["PERSONA_KEYSTORE"] = "/somewhere/keystore.age"
	if p, _ := a.mainPath(); p != "/somewhere/keystore.age" {
		t.Fatalf("PERSONA_KEYSTORE ignored: %s", p)
	}

	rel := &app{stderr: &errb, getenv: func(string) string { return "" }}
	if p, _ := rel.mainPath(); p != real {
		t.Fatalf("release keystore %s, want %s", p, real)
	}
	if rel.uiAddr() != defaultUIAddr {
		t.Fatal("release app moved port")
	}
}
