package keyring

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
)

func newRec(t *testing.T) keystore.Record {
	p, err := identity.New()
	if err != nil {
		t.Fatal(err)
	}
	return keystore.NewRecord(p)
}

func TestRing(t *testing.T) {
	r := Ring{Root: t.TempDir(), WorkFactor: 10}
	if all, err := r.List(); err != nil || len(all) != 0 {
		t.Fatalf("empty ring: %v %v", all, err)
	}

	// An existing single-key install: keystore.age at the root, made
	// the way persona always has. It becomes "main", unmoved.
	mainRec := newRec(t)
	if err := (keystore.FileStore{Path: filepath.Join(r.Root, "keystore.age"), WorkFactor: 10}).Create([]byte("pw"), mainRec); err != nil {
		t.Fatal(err)
	}
	all, _ := r.List()
	if len(all) != 1 || all[0].Label != Main || all[0].Role != Identity || all[0].Path != filepath.Join(r.Root, "keystore.age") {
		t.Fatalf("main: %+v", all)
	}

	org := newRec(t)
	if _, err := r.Create("cinderapps", Identity, []byte("org pw"), org); err != nil {
		t.Fatal(err)
	}
	build := newRec(t)
	e, err := r.Create("persona-builds", Utility, []byte("pw"), build)
	if err != nil {
		t.Fatal(err)
	}
	if e.PubKey != build.Persona.PublicKey || e.Npub() == "" {
		t.Fatalf("created entry %+v", e)
	}
	if st, _ := os.Stat(filepath.Dir(e.Path)); st.Mode().Perm() != 0o700 {
		t.Fatalf("key folder mode %v", st.Mode())
	}

	all, _ = r.List()
	if len(all) != 3 || all[0].Label != Main || all[1].Label != "cinderapps" || all[2].Label != "persona-builds" ||
		all[2].Role != Utility || all[1].Role != Identity {
		t.Fatalf("list %+v", all)
	}

	// Found by label, npub or hex; each opens with its own passphrase.
	npub, _ := org.Persona.Npub()
	for _, sel := range []string{"cinderapps", npub, org.Persona.PublicKey} {
		got, err := r.Find(sel)
		if err != nil || got.Label != "cinderapps" {
			t.Fatalf("find %s: %+v %v", sel, got, err)
		}
	}
	if rec, err := r.Store(all[1]).Unlock([]byte("org pw")); err != nil || rec.Persona.PrivateKey != org.Persona.PrivateKey {
		t.Fatalf("unlock org: %v", err)
	}
	if _, err := r.Find("nobody"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("find nobody: %v", err)
	}

	// Refused: a taken label, the same key twice, bad labels and roles.
	if _, err := r.Create("cinderapps", Identity, []byte("pw"), newRec(t)); !errors.Is(err, keystore.ErrExists) {
		t.Fatalf("taken label: %v", err)
	}
	if _, err := r.Create("again", Identity, []byte("pw"), org); err == nil {
		t.Fatal("same key stored twice")
	}
	for _, l := range []string{"", "Main2", "-x", "a/b", "../x", "a b", "x123456789012345678901234567890123"} {
		if _, err := r.Create(l, Identity, []byte("pw"), newRec(t)); err == nil {
			t.Fatalf("label %q accepted", l)
		}
	}
	if _, err := r.Create(Main, Utility, []byte("pw"), newRec(t)); err == nil {
		t.Fatal("utility main accepted")
	}
	if _, err := r.Create("x", "admin", []byte("pw"), newRec(t)); err == nil {
		t.Fatal("unknown role accepted")
	}
}

func TestMainCreatedThroughRing(t *testing.T) {
	r := Ring{Root: t.TempDir(), WorkFactor: 10}
	e, err := r.Create(Main, Identity, []byte("pw"), newRec(t))
	if err != nil || e.Path != filepath.Join(r.Root, "keystore.age") {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err := os.Stat(filepath.Join(r.Root, "keys")); !os.IsNotExist(err) {
		t.Fatal("made keys/ for main")
	}
}
