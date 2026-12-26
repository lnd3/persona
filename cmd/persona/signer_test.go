package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/relays/relaytest"
	"github.com/lnd3/persona/internal/signer/signertest"
)

func TestSignerCommands(t *testing.T) {
	dir := t.TempDir()
	st := signertest.New(t)
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age"), "PERSONA_SIGNER": st.URL}
	run := func(stdin string, args ...string) (string, string) {
		t.Helper()
		out, errOut, err := ringRun(t, env, stdin, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errOut)
		}
		return strings.TrimSpace(out), errOut
	}
	fails := func(says, stdin string, args ...string) {
		t.Helper()
		if _, _, err := ringRun(t, env, stdin, args...); err == nil || !strings.Contains(err.Error(), says) {
			t.Fatalf("%v: %v, want %q", args, err, says)
		}
	}
	me, _ := identity.New()
	meNpub, _ := me.Npub()
	st.Offer("Me", me)
	mainNpub, _ := run("main pass\n", "init")
	fails("isn't connected", "", "signer")
	fails("on this computer", "", "signer", "connect", "--url", "http://example.org")
	st.Refuse(true)
	fails("refused", "", "signer", "connect")
	st.Refuse(false)
	if out, _ := run("", "signer", "connect"); !strings.Contains(out, "me ") || !strings.Contains(out, meNpub) {
		t.Fatalf("connect: %q", out)
	}
	if out, _ := run("", "keys", "list", "--local"); !strings.Contains(out, "in notevault") {
		t.Fatalf("list: %q", out)
	}

	// No passphrase; the signature is by the signer's key.
	if out, _ := run("", "whoami", "--as", "me"); out != meNpub {
		t.Fatal(out)
	}
	out, errOut := run(`{"kind":1,"content":"hi"}`, "sign", "--as", "me")
	var evt nostr.Event
	if err := json.Unmarshal([]byte(out), &evt); err != nil || evt.PubKey != me.PublicKey {
		t.Fatalf("%s %v", out, err)
	}
	if ok, _ := evt.CheckSignature(); !ok || !strings.Contains(errOut, "approve it in notevault") {
		t.Fatalf("%v %q", ok, errOut)
	}
	st.Fail(423)
	fails("unlock it", `{"kind":1,"content":"hi"}`, "sign", "--as", "me")
	st.Fail(0)
	fails("copy it there", "x\n", "keys", "export", "me", "--text")
	fails("migrate replaces", "", "migrate", "--as", "me")

	// A grant from it to a key kept here.
	run("ci pass\n", "keys", "new", "ci")
	out, _ = run("ci pass\n", "grant", "--as", "me", "--to", "ci", "--can", "org.example.x")
	if n := strings.Count(out, `"sig"`); n != 2 {
		t.Fatalf("%d signed events: %s", n, out)
	}

	// Keep main only there.
	ks := env["PERSONA_KEYSTORE"]
	fails("wrong passphrase", "nope\n", "signer", "keep", "main")
	fails("stays here", "main pass\n", "signer", "keep", "main")
	a, _, _ := ringApp(t, env, "main pass\n")
	mainKey, err := a.unlock(&common{}, false)
	if err != nil {
		t.Fatal(err)
	}
	st.Offer("main", mainKey)
	if out, _ := run("", "signer"); !strings.Contains(out, "in persona as well") {
		t.Fatal(out)
	}
	if _, err := os.Stat(ks); err != nil {
		t.Fatal(err)
	}
	run("main pass\n", "signer", "keep", "main")
	if _, err := os.Stat(ks); !os.IsNotExist(err) {
		t.Fatal("the keystore stayed")
	}
	if out, _ := run("", "whoami"); out != mainNpub {
		t.Fatalf("main is now %s", out)
	}
	fails("your main key is kept in notevault", "new pass\n", "init")

	run("", "signer", "disconnect")
	fails("isn't connected", `{"kind":1,"content":"hi"}`, "sign")
}

// persona watch names the computer the signer knows, and still warns.
func TestWatchNamesTheComputer(t *testing.T) {
	dir := t.TempDir()
	relay := relaytest.Start(t)
	st := signertest.New(t)
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age"), "PERSONA_SIGNER": st.URL, "PERSONA_RELAYS": relay.URL}
	run := func(args ...string) string {
		t.Helper()
		out, errOut, err := ringRun(t, env, "", args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errOut)
		}
		return out
	}
	me := mustID(t)
	st.Offer("me", me)
	run("signer", "connect")
	claim, _ := attestation.New(me, mustID(t).PublicKey, "network.solemn.core.test", "x", "")
	relay.Add(claim)
	watch := func() string { return run("watch", "--as", "me", "--esplora", "") }
	if out := watch(); !strings.Contains(out, claim.ID[:12]) || strings.Contains(out, "notevault says") {
		t.Fatalf("before: %s", out)
	}
	st.SignedOn("mini1", me.PublicKey, claim.ID)
	if out := watch(); !strings.Contains(out, "signed on mini1, notevault says") {
		t.Fatalf("named: %s", out)
	}
	run("devices", "not-mine", claim.ID[:12])
	if out := watch(); !strings.Contains(out, "you said it wasn't you") {
		t.Fatalf("not mine: %s", out)
	}
	run("devices", "mine", claim.ID[:12])
	if out := watch(); strings.Contains(out, claim.ID[:12]) {
		t.Fatalf("mine: %s", out)
	}
}
