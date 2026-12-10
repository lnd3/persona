package keystore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lnd3/persona/internal/identity"
)

func testStore(t *testing.T) FileStore {
	t.Helper()
	return FileStore{Path: filepath.Join(t.TempDir(), "sub", "keystore.age"), WorkFactor: 10}
}

func TestCreateUnlockRoundTrip(t *testing.T) {
	s := testStore(t)
	p, _ := identity.New()
	if s.Exists() {
		t.Fatal("exists before create")
	}
	if err := s.Create([]byte("correct horse"), NewRecord(p)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := s.Unlock([]byte("correct horse"))
	if err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	if got.Persona != p || got.Generation != 1 || got.Created.IsZero() {
		t.Fatalf("unlocked record differs: %+v", got)
	}
	fi, err := os.Stat(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestKeyNotStoredInPlaintext(t *testing.T) {
	s := testStore(t)
	p, _ := identity.New()
	if err := s.Create([]byte("pw"), NewRecord(p)); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.Path)
	nsec, _ := p.Nsec()
	for _, secret := range []string{p.PrivateKey, nsec} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("private key found in plaintext on disk")
		}
	}
}

func TestWrongPassphrase(t *testing.T) {
	s := testStore(t)
	p, _ := identity.New()
	_ = s.Create([]byte("right"), NewRecord(p))
	if _, err := s.Unlock([]byte("wrong")); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("got %v, want ErrWrongPassphrase", err)
	}
}

func TestRefusesOverwrite(t *testing.T) {
	s := testStore(t)
	p1, _ := identity.New()
	p2, _ := identity.New()
	if err := s.Create([]byte("pw"), NewRecord(p1)); err != nil {
		t.Fatal(err)
	}
	if err := s.Create([]byte("pw"), NewRecord(p2)); !errors.Is(err, ErrExists) {
		t.Fatalf("got %v, want ErrExists", err)
	}
	got, _ := s.Unlock([]byte("pw"))
	if got.Persona != p1 {
		t.Fatal("original key was replaced")
	}
}

func TestRejectsMismatchedKeyAndEmptyPassphrase(t *testing.T) {
	s := testStore(t)
	p1, _ := identity.New()
	p2, _ := identity.New()
	if err := s.Create([]byte("pw"), NewRecord(identity.Persona{PrivateKey: p1.PrivateKey, PublicKey: p2.PublicKey})); err == nil {
		t.Fatal("accepted mismatched keypair")
	}
	if err := s.Create(nil, NewRecord(p1)); err == nil {
		t.Fatal("accepted empty passphrase")
	}
}

func TestUnlockMissing(t *testing.T) {
	s := testStore(t)
	if _, err := s.Unlock([]byte("pw")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestReplaceOnlyWithNewer(t *testing.T) {
	s := testStore(t)
	p1, _ := identity.New()
	p2, _ := identity.New()
	r1 := NewRecord(p1)
	if err := s.Create([]byte("pw"), r1); err != nil {
		t.Fatal(err)
	}
	same := Record{Persona: p2, Generation: 1, Created: r1.Created}
	if err := s.Replace([]byte("pw"), same); !errors.Is(err, ErrNotNewer) {
		t.Fatalf("got %v, want ErrNotNewer", err)
	}
	r2 := Record{Persona: p2, Generation: 2, Created: r1.Created}
	if err := s.Replace([]byte("pw"), r2); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	got, _ := s.Unlock([]byte("pw"))
	if got.Persona != p2 || got.Generation != 2 {
		t.Fatalf("got %+v", got)
	}
	if err := s.Replace([]byte("pw"), r1); !errors.Is(err, ErrNotNewer) {
		t.Fatalf("downgrade allowed: %v", err)
	}
}

func TestNewest(t *testing.T) {
	p, _ := identity.New()
	t0 := time.Unix(1_800_000_000, 0)
	a := Record{Persona: p, Generation: 1, Created: t0}
	b := Record{Persona: p, Generation: 1, Created: t0.Add(time.Hour)}
	c := Record{Persona: p, Generation: 2, Created: t0} // older date, newer generation
	if got, _ := Newest(a, c, b); got != c {
		t.Fatalf("generation should beat date: %+v", got)
	}
	if got, _ := Newest(b, a); got != b {
		t.Fatalf("later date should win within a generation: %+v", got)
	}
	if _, ok := Newest(); ok {
		t.Fatal("empty Newest reported ok")
	}
}

func TestArmoredText(t *testing.T) {
	p, err := identity.New()
	if err != nil {
		t.Fatal(err)
	}
	rec := NewRecord(p)
	sealed, err := Seal([]byte("export pass"), rec, 10)
	if err != nil {
		t.Fatal(err)
	}
	text := string(Armor(sealed))
	if !strings.HasPrefix(text, "-----BEGIN AGE ENCRYPTED FILE-----\n") {
		t.Fatalf("not armored: %q", text[:40])
	}
	// Pasted: indented, CRLF, blank lines around.
	pasted := "\r\n\r\n"
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		pasted += "   " + l + "  \r\n\r\n"
	}
	got, err := Open([]byte(pasted), []byte("export pass"))
	if err != nil || got.Persona.PublicKey != p.PublicKey {
		t.Fatalf("open pasted: %v", err)
	}
	if _, err := Open([]byte(text), []byte("wrong")); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	// Cut short, or a character changed in the body.
	lines := strings.Split(strings.TrimSpace(text), "\n")
	short := strings.Join(append(lines[:len(lines)-2:len(lines)-2], lines[len(lines)-1]), "\n")
	if _, err := Open([]byte(short), []byte("export pass")); !errors.Is(err, ErrDamaged) {
		t.Fatalf("cut short: %v", err)
	}
	body := []byte(text)
	i := strings.Index(text, lines[len(lines)-2]) + 2 // in the last line of the payload
	if body[i] == 'A' {
		body[i] = 'B'
	} else {
		body[i] = 'A'
	}
	if _, err := Open(body, []byte("export pass")); !errors.Is(err, ErrDamaged) {
		t.Fatalf("changed: %v", err)
	}
	// A binary keystore still opens.
	if got, err := Open(sealed, []byte("export pass")); err != nil || got.Persona.PublicKey != p.PublicKey {
		t.Fatalf("binary: %v", err)
	}
}
