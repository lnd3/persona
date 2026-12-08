package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/identity"
)

// fastMix stands in for random typing in tests: OS randomness only,
// which the real path never uses (identity.TestNoOSOnlyKeys).
func fastMix(purpose, why string) (identity.Persona, error) { return identity.New() }

// Without a terminal, making a key is refused, not done from OS
// randomness alone.
func TestMakeKeyNeedsATerminal(t *testing.T) {
	var out, errb bytes.Buffer
	a := &app{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, getenv: func(string) string { return "" }, workFactor: 10,
		openTTY: func() (*os.File, error) { return nil, errors.New("no tty") }}
	dir := t.TempDir()
	pf := writeFile(t, dir, "pf", "correct horse\n")
	err := a.run([]string{"init", "--keystore", dir + "/keystore.age", "--passphrase-file", pf})
	if err == nil || !strings.Contains(err.Error(), "random typing") {
		t.Fatalf("init without a terminal: %v", err)
	}
	if _, err := os.Stat(dir + "/keystore.age"); err == nil {
		t.Fatal("a key was made anyway")
	}
	// Importing an existing key needs no randomness.
	in := strings.NewReader(strings.Repeat("ab", 32) + "\n")
	a.stdin = in
	if err := a.run([]string{"init", "--import", "--keystore", dir + "/keystore.age", "--passphrase-file", pf}); err != nil {
		t.Fatalf("import: %v", err)
	}
}

// --keystore decides where the other keys go too: a key made with it
// lands next to that keystore, never in the user's real config.
func TestKeysNextToKeystoreFlag(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	t.Setenv("APPDATA", home+"/AppData")
	dir := t.TempDir()
	ks := dir + "/keystore.age"
	pf := writeFile(t, dir, "pf", "correct horse\n")
	env := map[string]string{}
	for _, args := range [][]string{
		{"init", "--keystore", ks, "--passphrase-file", pf},
		{"keys", "new", "builds", "--utility", "--keystore", ks, "--passphrase-file", pf},
	} {
		if _, errOut, err := ringRun(t, env, "", args...); err != nil {
			t.Fatalf("%v: %v %s", args, err, errOut)
		}
	}
	if _, err := os.Stat(dir + "/keys/builds/keystore.age"); err != nil {
		t.Fatalf("not next to --keystore: %v", err)
	}
	if _, err := os.Stat(home + "/.config/persona"); err == nil {
		t.Fatal("wrote into the user's config")
	}
	out, _, err := ringRun(t, env, "", "keys", "list", "--keystore", ks)
	if err != nil || !strings.Contains(out, "builds") {
		t.Fatalf("list: %v %s", err, out)
	}
}
