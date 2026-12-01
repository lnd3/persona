package main

// Revocation commands (plan/designs/D002, plan/actions/A017).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/revocation"
)

const revocationUsage = `
Revocation and migration (D002):
  persona migrate [--reason lost|compromised|retired]
        make a new key, revoke this one naming it as successor, publish
        both claims, and keep the old key in an encrypted archive file
  persona revoke [--successor NPUB] [--reason R] [--publish]
        revoke this key (self-revocation), optionally naming a successor
  persona successor accept --old NPUB [--publish]
        this key accepts the identity of OLD (a successor must, or
        nobody inherits)
  persona guardian revoke --owner NPUB --group HEX --nonce HEX
        [--successor NPUB] [--reason R] [--publish]
        as a guardian, add your share to a quorum revocation of OWNER
  persona resolve NPUB [--esplora URL | --no-chain]
        follow NPUB's revocation chain to its current key
  persona watch
        look for revocation claims about your own key; exits non-zero
        if any exist — run it regularly: a thief's migration becomes
        final after 2016 blocks (~2 weeks) unless you contest it
  persona ots stamp [FILE|-]
        timestamp a signed event at OpenTimestamps calendars
  persona ots upgrade
        finish pending timestamps (hours after stamping) and publish
        them as NIP-03 proofs

Published revoke/successor claims are timestamped automatically; run
'persona ots upgrade' later to publish the proofs. Until a proof is
published, readers can't place the claim in time.
`

func reasonFlag(fs interface {
	String(string, string, string) *string
}) *string {
	return fs.String("reason", "retired", "lost, compromised or retired (informational only)")
}

// otsDir holds pending timestamps, next to the keystore.
func (a *app) otsDir(c *common) (string, error) {
	s, err := a.store(c)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(s.Path), "ots"), nil
}

// emit prints a signed claim, or publishes and timestamps it.
func (a *app) emit(c *common, evt *nostr.Event, publish bool, timeout time.Duration) error {
	if !publish {
		return a.printJSON(evt)
	}
	if err := a.publish(c, evt, timeout); err != nil {
		return err
	}
	return a.stamp(c, evt, timeout)
}

func (a *app) stamp(c *common, evt *nostr.Event, timeout time.Duration) error {
	dir, err := a.otsDir(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	proof, err := ots.Stamp(ctx, evt.ID, ots.Calendars)
	if err != nil {
		fmt.Fprintf(a.stderr, "  warning: not timestamped (%v); retry with 'persona ots stamp'\n", err)
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, evt.ID+".ots"), proof, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, evt.ID+".kind"), []byte(strconv.Itoa(evt.Kind)), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "  timestamp pending for %s… — run 'persona ots upgrade' in a few hours\n", evt.ID[:12])
	return nil
}

func (a *app) cmdRevoke(args []string) error {
	var c common
	fs := a.flags("revoke", &c)
	succ := fs.String("successor", "", "npub of the key that continues this identity")
	reason := reasonFlag(fs)
	pub := fs.Bool("publish", false, "publish (and timestamp) instead of printing")
	timeout := fs.Duration("timeout", 20*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	var s string
	if *succ != "" {
		var err error
		if s, err = parsePublic(*succ); err != nil {
			return fmt.Errorf("--successor: %w", err)
		}
	}
	p, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	evt, err := revocation.NewSelfRevoke(p, s, revocation.Reason(*reason))
	if err != nil {
		return err
	}
	return a.emit(&c, evt, *pub, *timeout)
}

func (a *app) cmdSuccessor(args []string) error {
	if len(args) == 0 || args[0] != "accept" {
		return errors.New("usage: persona successor accept --old NPUB [--publish]")
	}
	var c common
	fs := a.flags("successor accept", &c)
	old := fs.String("old", "", "npub of the key whose identity this key continues")
	pub := fs.Bool("publish", false, "publish (and timestamp) instead of printing")
	timeout := fs.Duration("timeout", 20*time.Second, "network timeout")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	o, err := parsePublic(*old)
	if err != nil {
		return fmt.Errorf("--old: %w", err)
	}
	p, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	evt, err := revocation.NewSuccessorAccept(p, o)
	if err != nil {
		return err
	}
	return a.emit(&c, evt, *pub, *timeout)
}

func (a *app) cmdGuardian(args []string) error {
	if len(args) == 0 || args[0] != "revoke" {
		return errors.New("usage: persona guardian revoke --owner NPUB --group HEX --nonce HEX ...")
	}
	var c common
	fs := a.flags("guardian revoke", &c)
	owner := fs.String("owner", "", "npub of the key being revoked")
	group := fs.String("group", "", "the owner's guardian group id")
	nonce := fs.String("nonce", "", "this round's nonce, agreed with the other guardians")
	succ := fs.String("successor", "", "npub of the owner's new key")
	reason := reasonFlag(fs)
	pub := fs.Bool("publish", false, "publish (and timestamp) instead of printing")
	timeout := fs.Duration("timeout", 20*time.Second, "network timeout")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	o, err := parsePublic(*owner)
	if err != nil {
		return fmt.Errorf("--owner: %w", err)
	}
	var s string
	if *succ != "" {
		if s, err = parsePublic(*succ); err != nil {
			return fmt.Errorf("--successor: %w", err)
		}
	}
	p, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	evt, err := revocation.NewGuardianRevoke(p, o, s, revocation.Reason(*reason), strings.ToLower(*group), strings.ToLower(*nonce))
	if err != nil {
		return err
	}
	return a.emit(&c, evt, *pub, *timeout)
}

// cmdMigrate is self-migration in one step. Order matters: the new key
// is stored (and the old one archived) before anything is published, so
// a network failure can never leave a published succession whose new
// key wasn't saved.
func (a *app) cmdMigrate(args []string) error {
	var c common
	fs := a.flags("migrate", &c)
	reason := reasonFlag(fs)
	timeout := fs.Duration("timeout", 20*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := a.store(&c)
	if err != nil {
		return err
	}
	if !s.Exists() {
		return keystore.ErrNotFound
	}
	pass, err := a.secret("Passphrase: ", c.passphraseFile, false)
	if err != nil {
		return err
	}
	defer clear(pass)
	cur, err := s.Unlock(pass)
	if err != nil {
		return err
	}
	next, err := identity.New()
	if err != nil {
		return err
	}
	accept, err := revocation.NewSuccessorAccept(next, cur.Persona.PublicKey)
	if err != nil {
		return err
	}
	rev, err := revocation.NewSelfRevoke(cur.Persona, next.PublicKey, revocation.Reason(*reason))
	if err != nil {
		return err
	}

	archive := fmt.Sprintf("%s.gen%d", s.Path, cur.Generation)
	if err := copyNew(s.Path, archive); err != nil {
		return fmt.Errorf("archiving the old key: %w", err)
	}
	if err := s.Replace(pass, keystore.Record{Persona: next, Generation: cur.Generation + 1,
		Created: time.Now().UTC().Truncate(time.Second)}); err != nil {
		return err
	}
	dir, err := a.otsDir(&c)
	if err != nil {
		return err
	}
	saved := filepath.Join(filepath.Dir(dir), "migration-"+rev.ID[:12]+".json")
	b, _ := json.MarshalIndent([]*nostr.Event{accept, rev}, "", " ")
	if err := os.WriteFile(saved, b, 0o600); err != nil {
		return err
	}
	oldNpub, _ := cur.Persona.Npub()
	newNpub, _ := next.Npub()
	fmt.Fprintf(a.stderr, "New key stored (generation %d); old key archived, encrypted, in %s\n", cur.Generation+1, archive)
	fmt.Fprintf(a.stderr, "Signed claims saved in %s\n", saved)
	fmt.Fprintf(a.stderr, "%s -> %s\n", oldNpub, newNpub)
	for _, e := range []*nostr.Event{accept, rev} {
		if err := a.publish(&c, e, *timeout); err != nil {
			return fmt.Errorf("%w — the new key is stored; republish with: persona publish (each event in %s)", err, saved)
		}
		if err := a.stamp(&c, e, *timeout); err != nil {
			return err
		}
	}
	fmt.Fprintln(a.stderr, "Succession becomes final 2016 blocks (~2 weeks) after its timestamps confirm, if uncontested.")
	return nil
}

// copyNew copies src to dst, refusing to overwrite dst.
func copyNew(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (a *app) resolver(c *common, esplora string, noChain bool) revocation.Resolver {
	r := revocation.Resolver{Source: revocation.RelaySource{URLs: c.relayList()}}
	if !noChain {
		r.Chain = ots.NewEsplora(esplora)
	}
	return r
}

func (a *app) cmdResolve(args []string) error {
	var c common
	fs := a.flags("resolve", &c)
	esplora := fs.String("esplora", ots.DefaultEsplora, "esplora API for Bitcoin block headers (your choice of source)")
	noChain := fs.Bool("no-chain", false, "don't check timestamps: revocation still counts, succession never becomes final")
	asJSON := fs.Bool("json", false, "print the full result as JSON")
	timeout := fs.Duration("timeout", 30*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: persona resolve NPUB")
	}
	k, err := parsePublic(fs.Arg(0))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	res, err := a.resolver(&c, *esplora, *noChain).Resolve(ctx, k)
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(res)
	}
	a.printResult(res)
	return nil
}

func npubOf(hex string) string {
	n, err := identityNpub(hex)
	if err != nil {
		return hex
	}
	return n
}

func (a *app) printResult(res revocation.Result) {
	if res.Tip == 0 {
		fmt.Fprintln(a.stdout, "(no Bitcoin header source: timestamps unchecked, nothing can be final)")
	} else {
		fmt.Fprintf(a.stdout, "(Bitcoin tip %d)\n", res.Tip)
	}
	for _, st := range res.Steps {
		line := fmt.Sprintf("%s  %s", npubOf(st.Key), st.State)
		if st.Successor != "" {
			line += " -> " + npubOf(st.Successor)
		}
		fmt.Fprintln(a.stdout, line)
		for _, cand := range st.Candidates {
			h := "unproven"
			if cand.Height > 0 {
				h = fmt.Sprintf("proven at block %d", cand.Height)
				if res.Tip > 0 {
					left := revocation.Window - (res.Tip - cand.Height)
					if left > 0 {
						h += fmt.Sprintf(", %d blocks of window left", left)
					}
				}
			}
			fmt.Fprintf(a.stdout, "    candidate %s (%s; %s)\n", npubOf(cand.Successor), strings.Join(cand.Sources, ", "), h)
		}
	}
	if res.Current != "" {
		fmt.Fprintf(a.stdout, "current key: %s\n", npubOf(res.Current))
	} else {
		fmt.Fprintf(a.stdout, "no current key (%s)\n", res.State)
	}
}

// cmdWatch looks for revocation claims about your current key and
// every archived generation (after a migration, the old key is the one
// at risk during the window). Claims that hand the identity to a key you
// hold are yours and only reported; anything else is an alert.
func (a *app) cmdWatch(args []string) error {
	var c common
	fs := a.flags("watch", &c)
	esplora := fs.String("esplora", ots.DefaultEsplora, "esplora API for Bitcoin block headers")
	timeout := fs.Duration("timeout", 30*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := a.store(&c)
	if err != nil {
		return err
	}
	if !s.Exists() {
		return keystore.ErrNotFound
	}
	pass, err := a.secret("Passphrase: ", c.passphraseFile, false)
	if err != nil {
		return err
	}
	defer clear(pass)
	cur, err := s.Unlock(pass)
	if err != nil {
		return err
	}
	watched := []string{cur.Persona.PublicKey}
	ours := map[string]bool{cur.Persona.PublicKey: true}
	archives, _ := filepath.Glob(s.Path + ".gen*")
	for _, f := range archives {
		r, err := keystore.FileStore{Path: f}.Unlock(pass)
		if err != nil {
			fmt.Fprintf(a.stderr, "  (skipping %s: %v)\n", filepath.Base(f), err)
			continue
		}
		watched = append(watched, r.Persona.PublicKey)
		ours[r.Persona.PublicKey] = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	src := revocation.RelaySource{URLs: c.relayList()}
	alerts := 0
	for _, k := range watched {
		about, err := src.About(ctx, k)
		if err != nil {
			return err
		}
		seen := 0
		for _, e := range about {
			cl, err := attestation.Verify(e)
			if err != nil || cl.SubjectKey != k {
				continue
			}
			mine := false
			switch cl.ClaimType {
			case revocation.SuccessorClaimType:
				mine = ours[cl.AttesterKey]
			case revocation.RevokeClaimType:
				v, err := revocation.ParseRevoke(cl)
				if err != nil {
					continue
				}
				mine = v.Successor != "" && ours[v.Successor]
			default:
				continue
			}
			seen++
			tag := "ALERT"
			if mine {
				tag = "yours"
			} else {
				alerts++
			}
			fmt.Fprintf(a.stdout, "[%s] %s about %s, by %s: %s\n", tag, cl.ClaimType, npubOf(k), npubOf(cl.AttesterKey), cl.ClaimValue)
		}
		if seen > 0 {
			if res, err := a.resolver(&c, *esplora, false).Resolve(ctx, k); err == nil {
				a.printResult(res)
			}
		}
	}
	if alerts == 0 {
		fmt.Fprintf(a.stdout, "no unexpected revocation claims about your %d key(s)\n", len(watched))
		return nil
	}
	return fmt.Errorf(`%d revocation claim(s) you didn't make. Contest inside the 2016-block window, or the other side's succession becomes final:
  - with the old key (or its archive): persona revoke --successor <a key you hold> --publish
    and from that key: persona successor accept --old <old npub> --publish
  - or have your guardians each run: persona guardian revoke --owner <old npub> ...
A contested succession gives the identity to nobody; you then rebuild from re-attestation`, alerts)
}

func (a *app) cmdOTS(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: persona ots stamp|upgrade")
	}
	var c common
	fs := a.flags("ots "+args[0], &c)
	timeout := fs.Duration("timeout", 30*time.Second, "network timeout")
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "stamp":
		evt, _, err := a.readEvent(fs)
		if err != nil {
			return err
		}
		if evt.ID == "" || !evt.CheckID() {
			return errors.New("give a signed event (with a valid id)")
		}
		return a.stamp(&c, evt, *timeout)
	case "upgrade":
		return a.otsUpgrade(&c, *timeout)
	default:
		return fmt.Errorf("unknown ots command %q", args[0])
	}
}

// otsUpgrade finishes pending timestamps and publishes each complete
// one as a NIP-03 event. The proof verifies itself, so it's signed with
// a throwaway key: no passphrase, and nothing links it to the user.
func (a *app) otsUpgrade(c *common, timeout time.Duration) error {
	dir, err := a.otsDir(c)
	if err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.ots"))
	if len(files) == 0 {
		fmt.Fprintln(a.stderr, "no pending timestamps")
		return nil
	}
	done := filepath.Join(dir, "done")
	pending := 0
	for _, f := range files {
		id := strings.TrimSuffix(filepath.Base(f), ".ots")
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		up, complete, err := ots.Upgrade(ctx, data)
		cancel()
		if err != nil {
			fmt.Fprintf(a.stderr, "  %s…: %v\n", id[:12], err)
			pending++
			continue
		}
		if !complete {
			fmt.Fprintf(a.stderr, "  %s…: not in a Bitcoin block yet\n", id[:12])
			pending++
			continue
		}
		kind := 0
		if b, err := os.ReadFile(filepath.Join(dir, id+".kind")); err == nil {
			kind, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		evt := ots.NIP03Event(id, kind, up)
		if err := evt.Sign(nostr.GeneratePrivateKey()); err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "  %s…: complete, publishing proof\n", id[:12])
		if err := a.publish(c, evt, timeout); err != nil {
			pending++
			continue
		}
		if err := os.MkdirAll(done, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(done, id+".ots"), up, 0o600); err != nil {
			return err
		}
		os.Remove(f)
		os.Remove(filepath.Join(dir, id+".kind"))
	}
	if pending > 0 {
		fmt.Fprintf(a.stderr, "%d still pending; run again later\n", pending)
	}
	return nil
}
