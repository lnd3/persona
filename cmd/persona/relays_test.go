package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/relays/relaytest"
)

// sync copies claims by and about this machine's keys (and --npub
// keys), and their proofs, to the relays that lack them, and nothing
// else; $PERSONA_RELAYS picks the relays.
func TestRelaysSync(t *testing.T) {
	a, b, refusing := relaytest.Start(t), relaytest.Start(t), relaytest.Start(t)
	refusing.Refuse = true
	dir := t.TempDir()
	me, _ := identity.New()
	if _, err := (keyring.Ring{Root: dir, WorkFactor: 10}).Create("builds", []byte("pass"), keystore.NewRecord(me)); err != nil {
		t.Fatal(err)
	}
	creator, other, stranger := mustID(t), mustID(t), mustID(t)

	mine, _ := attestation.New(me, other.PublicKey, "network.solemn.core.test", "x", "by me")
	aboutMe, _ := attestation.New(creator, me.PublicKey, "network.solemn.core.test", "y", "about me")
	byCreator, _ := attestation.New(creator, other.PublicKey, "network.solemn.core.test", "z", "by the creator")
	unrelated, _ := attestation.New(stranger, other.PublicKey, "network.solemn.core.test", "w", "nothing to do with us")
	proof := &nostr.Event{Kind: nostr.KindOpenTimestamps, CreatedAt: nostr.Now(), Content: "cHJvb2Y=", Tags: nostr.Tags{{"e", mine.ID}, {"k", "3300"}}}
	proof.Sign(me.PrivateKey)
	a.Add(mine, proof, unrelated)
	b.Add(aboutMe, byCreator)

	cnpub, _ := creator.Npub()
	env := map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age"),
		"PERSONA_RELAYS": a.URL + ", " + b.URL + " " + refusing.URL}

	out, errOut, err := ringRun(t, env, "", "relays", "sync", "--dry-run")
	if err != nil || !strings.Contains(out, "would copy 1 to "+a.URL) || !strings.Contains(out, "would copy 2 to "+b.URL) || b.Has(mine.ID) {
		t.Fatalf("dry run: %v\n%s%s", err, out, errOut)
	}
	out, errOut, err = ringRun(t, env, "", "relays", "sync", "--key", "builds", "--key", cnpub)
	if err == nil || !strings.Contains(errOut, "fail  "+refusing.URL) {
		t.Fatalf("a refusing relay should be reported: %v\n%s%s", err, out, errOut)
	}
	for _, e := range []*nostr.Event{mine, aboutMe, byCreator, proof} {
		if !a.Has(e.ID) || !b.Has(e.ID) {
			t.Fatalf("not copied both ways: %s (a %v, b %v)\n%s", e.Content, a.Has(e.ID), b.Has(e.ID), out)
		}
	}
	if b.Has(unrelated.ID) {
		t.Fatal("copied a stranger's claim")
	}

	// Again: nothing left to copy. Without the refusing relay, no error.
	env["PERSONA_RELAYS"] = a.URL + "," + b.URL
	if out, errOut, err := ringRun(t, env, "", "relays", "sync", "--key", "builds", "--key", cnpub); err != nil || !strings.Contains(out, "copied 0 to "+a.URL) || !strings.Contains(out, "copied 0 to "+b.URL) {
		t.Fatalf("second sync: %v\n%s%s", err, out, errOut)
	}

	// persona relays lists and checks; --relay overrides the env.
	out, errOut, err = ringRun(t, env, "", "relays")
	if err != nil || !strings.Contains(errOut, "from $PERSONA_RELAYS") || strings.Count(out, "  ok    ") != 2 {
		t.Fatalf("relays: %v\n%s%s", err, out, errOut)
	}
	out, errOut, err = ringRun(t, env, "", "relays", "--relay", "ws://127.0.0.1:1")
	if err == nil || !strings.Contains(errOut, "from --relay") || !strings.Contains(out, "fail  ws://127.0.0.1:1") {
		t.Fatalf("relays --relay: %v\n%s%s", err, out, errOut)
	}
}

func mustID(t *testing.T) identity.Persona {
	t.Helper()
	p, err := identity.New()
	if err != nil {
		t.Fatal(err)
	}
	return p
}
