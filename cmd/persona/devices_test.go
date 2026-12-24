package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/relays/relaytest"
)

// The same key on two computers: the desktop lists what the laptop
// signed, says so once it has the laptop's records, and stops only when
// told it was the user.
func TestDevicesAcrossTwoComputers(t *testing.T) {
	relay := relaytest.Start(t)
	me, _ := identity.New()
	setup := func() (string, map[string]string) {
		dir := t.TempDir()
		if _, err := (keyring.Ring{Root: dir, WorkFactor: 10}).Create("main", []byte("pass"), keystore.NewRecord(me)); err != nil {
			t.Fatal(err)
		}
		return dir, map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age"), "PERSONA_RELAYS": relay.URL}
	}
	lapDir, lap := setup()
	_, desk := setup()
	claim, _ := attestation.New(me, mustID(t).PublicKey, "network.solemn.core.test", "x", "from the laptop")
	relay.Add(claim)
	if err := ots.MarkSigned(filepath.Join(lapDir, "ots"), claim.ID); err != nil {
		t.Fatal(err)
	}
	run := func(env map[string]string, stdin string, args ...string) (string, string) {
		t.Helper()
		out, errOut, err := ringRun(t, env, stdin, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, out, errOut)
		}
		return out, errOut
	}
	watch := func() string { out, _ := run(desk, "pass\n", "watch", "--esplora", ""); return out }

	if _, _, err := ringRun(t, desk, "", "devices", "mine", claim.ID); err == nil {
		t.Fatal("answered an event no device reported")
	}
	if out := watch(); !strings.Contains(out, claim.ID[:12]) || strings.Contains(out, "it says") {
		t.Fatalf("before the records:\n%s", out)
	}
	run(lap, "", "devices", "name", "laptop")
	file := filepath.Join(t.TempDir(), "laptop.json")
	run(lap, "", "devices", "export", "--out", file)
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode: %v %v", st, err)
	}
	if _, _, err := ringRun(t, lap, "", "devices", "export", "--out", file); err == nil {
		t.Fatal("overwrote a file")
	}
	if _, _, err := ringRun(t, lap, "", "devices", "export", "--key", "nobody"); err == nil {
		t.Fatal("exported a key that isn't here")
	}
	run(desk, "", "devices", "import", file)
	if out := watch(); !strings.Contains(out, "signed on laptop, it says") {
		t.Fatalf("with the records:\n%s", out)
	}
	run(desk, "", "devices", "mine", claim.ID[:12])
	if out := watch(); strings.Contains(out, claim.ID[:12]) {
		t.Fatalf("after the answer:\n%s", out)
	}
	if out, _ := run(desk, "", "devices"); !strings.Contains(out, "laptop") || !strings.Contains(out, "this device") {
		t.Fatalf("list:\n%s", out)
	}
	// Through a pipe too.
	out, _ := run(lap, "", "devices", "export", "--key", "main")
	run(desk, out, "devices", "import", "-")
	run(desk, "", "devices", "forget", "laptop")
}
