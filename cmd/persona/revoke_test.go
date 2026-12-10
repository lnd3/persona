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
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/revocation"
)

func parseEvent(t *testing.T, s string) *nostr.Event {
	t.Helper()
	var e nostr.Event
	if err := json.Unmarshal([]byte(s), &e); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return &e
}

func TestRevokeAndAcceptPrintValidClaims(t *testing.T) {
	h := newHarness(t)
	oldNpub := h.init()
	succ, _ := identity.New()
	sNpub, _ := succ.Npub()
	out, _, err := h.run("test passphrase\n", "revoke", "--successor", sNpub, "--reason", "compromised")
	if err != nil {
		t.Fatal(err)
	}
	c, err := attestation.Verify(parseEvent(t, out))
	if err != nil {
		t.Fatal(err)
	}
	v, err := revocation.ParseRevoke(c)
	if err != nil || v.Successor != succ.PublicKey || c.AttesterKey != c.SubjectKey {
		t.Fatalf("bad self-revoke: %+v %+v %v", c, v, err)
	}

	h2 := newHarness(t)
	h2.init()
	out, _, err = h2.run("test passphrase\n", "successor", "accept", "--old", oldNpub)
	if err != nil {
		t.Fatal(err)
	}
	c, _ = attestation.Verify(parseEvent(t, out))
	oldHex, _ := identity.DecodeNpub(oldNpub)
	if c.ClaimType != revocation.SuccessorClaimType || c.SubjectKey != oldHex {
		t.Fatalf("bad accept: %+v", c)
	}

	out, _, err = h2.run("test passphrase\n", "guardian", "revoke", "--owner", oldNpub, "--group", "AA11", "--nonce", "0f", "--successor", sNpub)
	if err != nil {
		t.Fatal(err)
	}
	c, _ = attestation.Verify(parseEvent(t, out))
	if v, err := revocation.ParseRevoke(c); err != nil || v.Group != "aa11" || c.SubjectKey != oldHex {
		t.Fatalf("bad guardian revoke: %+v %v", v, err)
	}
	if _, _, err := h2.run("test passphrase\n", "revoke", "--reason", "because"); err == nil {
		t.Fatal("unknown reason accepted")
	}
}

// If publishing fails mid-migration, the new key must already be stored
// and the old one archived, and the signed claims saved for republishing.
func TestMigrateStoresKeysBeforePublishing(t *testing.T) {
	h := newHarness(t)
	oldNpub := h.init()
	_, errOut, err := h.run("", "migrate", "--passphrase-file", h.passFile, "--relay", "ws://127.0.0.1:1", "--timeout", "2s")
	if err == nil || !strings.Contains(err.Error(), "new key is stored") {
		t.Fatalf("want a publish failure that says the key is stored, got %v\n%s", err, errOut)
	}
	pass := []byte("test passphrase")
	cur, err := keystore.FileStore{Path: h.ks}.Unlock(pass)
	if err != nil {
		t.Fatal(err)
	}
	oldHex, _ := identity.DecodeNpub(oldNpub)
	if cur.Generation != 2 || cur.Persona.PublicKey == oldHex {
		t.Fatalf("keystore not migrated: gen %d", cur.Generation)
	}
	arch, err := keystore.FileStore{Path: h.ks + ".gen1"}.Unlock(pass)
	if err != nil || arch.Persona.PublicKey != oldHex || arch.Generation != 1 {
		t.Fatalf("old key not archived: %+v %v", arch, err)
	}
	if n, _ := keystore.Newest(arch, cur); n.Persona != cur.Persona {
		t.Fatal("Newest doesn't prefer the migrated key")
	}
	saved, _ := filepath.Glob(filepath.Join(filepath.Dir(h.ks), "migration-*.json"))
	if len(saved) != 1 {
		t.Fatalf("saved claims: %v", saved)
	}
	b, _ := os.ReadFile(saved[0])
	var evs []*nostr.Event
	_ = json.Unmarshal(b, &evs)
	if len(evs) != 2 {
		t.Fatalf("want accept + revoke, got %d", len(evs))
	}
	for _, e := range evs {
		c, err := attestation.Verify(e)
		if err != nil || c.SubjectKey != oldHex {
			t.Fatalf("saved claim bad: %+v %v", c, err)
		}
	}
	// A second migrate must not clobber the archive of generation 1.
	if _, _, err := h.run("", "migrate", "--passphrase-file", h.passFile, "--relay", "ws://127.0.0.1:1", "--timeout", "2s"); err == nil {
		t.Fatal("expected publish failure")
	}
	arch, _ = keystore.FileStore{Path: h.ks + ".gen1"}.Unlock(pass)
	if arch.Persona.PublicKey != oldHex {
		t.Fatal("generation-1 archive overwritten")
	}
	if _, err := (keystore.FileStore{Path: h.ks + ".gen2"}).Unlock(pass); err != nil {
		t.Fatalf("generation-2 archive missing: %v", err)
	}
}

func TestRevokeSinceBlock(t *testing.T) {
	h := newHarness(t)
	h.init()
	out, errOut, err := h.run("test passphrase\n", "revoke", "--since-block", "871100")
	if err != nil {
		t.Fatal(err)
	}
	c, err := attestation.Verify(parseEvent(t, out))
	if err != nil {
		t.Fatal(err)
	}
	v, err := revocation.ParseRevoke(c)
	if err != nil || c.SinceBlock != 871100 || v.Reason != revocation.ReasonCompromised {
		t.Fatalf("since %d reason %q err %v", c.SinceBlock, v.Reason, err)
	}
	if !strings.Contains(errOut, "your own claims included") {
		t.Fatalf("no warning: %s", errOut)
	}
	if _, _, err := h.run("test passphrase\n", "revoke", "--since-block", "-1"); err == nil {
		t.Fatal("negative block accepted")
	}
}
