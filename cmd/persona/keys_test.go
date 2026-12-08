package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
)

// ringRun runs the CLI with $PERSONA_KEYSTORE (and optionally
// $PERSONA_AS) set, as a real user's machine would have, instead of
// --keystore.
func ringRun(t *testing.T, env map[string]string, stdin string, args ...string) (string, string, error) {
	var out, errb bytes.Buffer
	a := &app{stdin: strings.NewReader(stdin), stdout: &out, stderr: &errb,
		getenv: func(k string) string { return env[k] }, workFactor: 10, mix: fastMix,
		readPassword: func() ([]byte, error) { t.Fatal("unexpected terminal prompt"); return nil, nil }}
	err := a.run(args)
	return out.String(), errb.String(), err
}

func TestKeys(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age")}
	pf := filepath.Join(dir, "pass")
	os.WriteFile(pf, []byte("main pass\n"), 0o600)
	run := func(stdin string, args ...string) string {
		t.Helper()
		out, errOut, err := ringRun(t, env, stdin, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, errOut)
		}
		return strings.TrimSpace(out)
	}

	if out := run("", "keys", "list"); !strings.Contains(out, "No keys yet") {
		t.Fatalf("empty list: %q", out)
	}
	mainNpub := run("", "init", "--passphrase-file", pf)
	orgNpub := run("org pass\n", "keys", "new", "cinderapps")
	buildNpub := run("build pass\n", "keys", "new", "persona-builds", "--utility")
	if mainNpub == orgNpub || orgNpub == buildNpub || !strings.HasPrefix(buildNpub, "npub1") {
		t.Fatalf("npubs %s %s %s", mainNpub, orgNpub, buildNpub)
	}

	var rows []struct {
		Label, Role, Npub string
	}
	if err := json.Unmarshal([]byte(run("", "keys", "list", "--json")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Label != "main" || rows[0].Npub != mainNpub || rows[1].Label != "cinderapps" ||
		rows[2].Role != "utility" || rows[2].Npub != buildNpub {
		t.Fatalf("list %+v", rows)
	}

	// Without --as: the main key, as before. With --as (label or npub)
	// or $PERSONA_AS: that key, under its own passphrase.
	if got := run("main pass\n", "whoami"); got != mainNpub {
		t.Fatalf("default whoami %s", got)
	}
	if got := run("org pass\n", "whoami", "--as", "cinderapps"); got != orgNpub {
		t.Fatalf("--as label: %s", got)
	}
	if got := run("build pass\n", "whoami", "--as", buildNpub); got != buildNpub {
		t.Fatalf("--as npub: %s", got)
	}
	env["PERSONA_AS"] = "cinderapps"
	if got := run("org pass\n", "whoami"); got != orgNpub {
		t.Fatalf("PERSONA_AS: %s", got)
	}
	delete(env, "PERSONA_AS")
	if _, _, err := ringRun(t, env, "main pass\n", "whoami", "--as", "cinderapps"); err == nil {
		t.Fatal("another key's passphrase opened cinderapps")
	}

	// Signing as a key signs with it.
	evt := run("build pass\n", "sign", "--as", "persona-builds", "--passphrase-file", writeFile(t, dir, "bp", "build pass\n"),
		writeFile(t, dir, "e.json", `{"kind":1,"content":"from the build key"}`))
	var signed nostr.Event
	json.Unmarshal([]byte(evt), &signed)
	if ok, _ := signed.CheckSignature(); !ok || run("", "verify", writeFile(t, dir, "s.json", evt)) == "" {
		t.Fatal("signed event doesn't verify")
	}
	if pk, _ := identity.DecodeNpub(buildNpub); signed.PubKey != pk {
		t.Fatal("signed with the wrong key")
	}

	// Export the utility key to a build machine under a new passphrase,
	// import it there; it keeps that passphrase.
	exp := filepath.Join(dir, "persona-builds.age")
	run("build pass\nmachine secret\n", "keys", "export", "persona-builds", "--out", exp)
	machine := map[string]string{"PERSONA_KEYSTORE": filepath.Join(t.TempDir(), "keystore.age")}
	out, errOut, err := ringRun(t, machine, "machine secret\n", "keys", "import", exp, "--label", "persona-builds", "--utility")
	if err != nil || strings.TrimSpace(out) != buildNpub {
		t.Fatalf("import: %q %v %s", out, err, errOut)
	}
	if out, _, err := ringRun(t, machine, "machine secret\n", "whoami", "--as", "persona-builds"); err != nil || strings.TrimSpace(out) != buildNpub {
		t.Fatalf("whoami on the machine: %q %v", out, err)
	}
	if _, _, err := ringRun(t, machine, "build pass\n", "whoami", "--as", "persona-builds"); err == nil {
		t.Fatal("the machine's copy opened with the desktop passphrase")
	}

	// Refused: a taken label, a bad one, --as and --keystore together,
	// an unknown key.
	for _, args := range [][]string{
		{"keys", "new", "cinderapps"},
		{"keys", "new", "Bad Label"},
		{"whoami", "--as", "main", "--keystore", env["PERSONA_KEYSTORE"]},
		{"whoami", "--as", "nobody"},
	} {
		if _, _, err := ringRun(t, env, "x\n", args...); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
}

func writeFile(t *testing.T, dir, name, s string) string {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
