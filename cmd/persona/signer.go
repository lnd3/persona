package main

// Keys kept in a signer outside persona (D007), notevault first.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"text/tabwriter"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/signer"
)

const signerUsage = `
Keys kept in notevault, or another signer on this computer (docs/signer.md). Optional:
  persona signer                     the keys it offers; new ones are added to persona's list
  persona signer connect [--url URL] ask to be allowed; you answer in notevault ($PERSONA_SIGNER
                                     is the address, else http://127.0.0.1:8095)
  persona signer disconnect          forget the connection (revoke it in notevault too)
  persona signer keep LABEL          leave a key only in notevault: once it has signed a test
                                     with that key there, persona's own copy is removed
Its vault syncs, so the same identities show on every computer that has it. persona never
gets such a key: it asks, and you approve each signature in notevault.
`

func (a *app) cmdSigner(args []string) error {
	sub := ""
	if len(args) > 0 && (args[0] == "" || args[0][0] != '-') {
		sub, args = args[0], args[1:]
	}
	var c common
	fs := a.flags("signer "+sub, &c)
	url := new(string)
	if sub == "connect" {
		url = fs.String("url", a.getenv("PERSONA_SIGNER"), "the signer's address on this computer")
	}
	if err := parse(fs, args); err != nil {
		return err
	}
	want := 0
	if sub == "keep" {
		want = 1
	}
	if fs.NArg() != want {
		return errors.New("usage: persona signer [connect | disconnect | keep LABEL] (see persona help)")
	}
	r, err := a.ring(&c)
	if err != nil {
		return err
	}
	switch sub {
	case "":
		return a.signerList(r)
	case "connect":
		if *url != "" {
			if err := signer.CheckURL(*url); err != nil {
				return err
			}
		}
		fmt.Fprintf(a.stderr, "Allow persona in %s now…\n", signer.Name)
		cl := signer.Client{URL: *url}
		if cl.Token, err = cl.RequestAccess(context.Background()); err != nil {
			return err
		}
		if err := signer.Save(r.Root, cl); err != nil {
			return err
		}
		return a.signerList(r)
	case "disconnect":
		if err := signer.Forget(r.Root); err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "Disconnected. Revoke persona's access in %s too.\n", signer.Name)
		return nil
	case "keep":
		return a.signerKeep(r, &c, fs.Arg(0))
	}
	return fmt.Errorf("unknown signer command %q (connect, disconnect or keep)", sub)
}

func signerAt(r keyring.Ring) (signer.Client, error) {
	c, ok := signer.Load(r.Root)
	if !ok {
		return c, fmt.Errorf("%s isn't connected: persona signer connect", signer.Name)
	}
	return c, nil
}

func (a *app) signerList(r keyring.Ring) error {
	c, err := signerAt(r)
	if err != nil {
		return err
	}
	keys, err := c.Keys(context.Background())
	if err != nil {
		return err
	}
	all, err := r.List()
	if err != nil {
		return err
	}
	added, err := r.SyncSigner(all, keys)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		fmt.Fprintf(a.stdout, "%s offers no key to apps. Turn that on there for the keys persona may use.\n", signer.Name)
		return nil
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	for _, k := range keys {
		e, ok := entryOf(append(all, added...), k.PubKey)
		if !ok {
			continue
		}
		note := "kept in " + signer.Name
		if !e.InSigner {
			note = "in persona as well (persona signer keep " + e.Label + " leaves it only there)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Label, npubOf(k.PubKey), note)
	}
	return tw.Flush()
}

// signerKeep removes a key's keystore here once the signer has signed
// with that very key: the unlocked one, not what is remembered of it.
func (a *app) signerKeep(r keyring.Ring, c *common, label string) error {
	e, err := r.Find(label)
	if err != nil {
		return err
	}
	if e.InSigner {
		return fmt.Errorf("%s is in %s already", e.Label, signer.Name)
	}
	cl, err := signerAt(r)
	if err != nil {
		return err
	}
	pass, err := a.secret(fmt.Sprintf("Passphrase of %s: ", e.Label), c.passphraseFile, false)
	if err != nil {
		return err
	}
	defer clear(pass)
	rec, err := r.Store(e).Unlock(pass)
	if err != nil {
		return err
	}
	e.PubKey = rec.Persona.PublicKey
	name := ""
	keys, err := cl.Keys(context.Background())
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.PubKey == e.PubKey {
			name = k.Name
		}
	}
	if err := signer.Test(a.inSigner(cl, e.PubKey)); err != nil {
		return fmt.Errorf("the key stays here: %w", err)
	}
	if err := keyring.MoveToSigner(e, name); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "%s is now only in %s; the copy here is removed. Keep a backup of the vault.\n", e.Label, signer.Name)
	return nil
}

// inSigner is the key pub, signed with in the signer.
func (a *app) inSigner(c signer.Client, pub string) identity.Persona {
	return identity.Persona{PublicKey: pub, Signer: &signer.Bound{Client: c, Ctx: context.Background(), Asking: func() {
		fmt.Fprintf(a.stderr, "Waiting for you to approve it in %s…\n", signer.Name)
	}}}
}

// signerKey is unlock for a key kept in the signer: nothing to unlock
// here. path is where its keystore would be.
func (a *app) signerKey(path string, k keyring.InSigner) (identity.Persona, error) {
	root := filepath.Dir(path)
	if up := filepath.Dir(root); filepath.Base(up) == "keys" { // <root>/keys/<label>
		root = filepath.Dir(up)
	}
	c, err := signerAt(keyring.Ring{Root: root})
	if err != nil {
		return identity.Persona{}, fmt.Errorf("this key is kept in %s: %w", signer.Name, err)
	}
	return a.inSigner(c, k.PubKey), nil
}
