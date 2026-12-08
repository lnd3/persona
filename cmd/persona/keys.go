package main

// Several keys on one machine (D003, A023): identities and utility
// keys, each in its own keystore. Every signing command takes
// --as LABEL|NPUB; without it, the main key is used as before.

import (
	"encoding/json"
	"errors"
	"fmt"
	"text/tabwriter"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
)

const keysUsage = `
Several keys (identities, and utility keys made to hold grants):
  persona keys list [--json]         the keys on this machine
  persona keys new LABEL [--utility] [--import]
                                     make (or import) another key, under its own passphrase
  persona keys export LABEL --out FILE [--new-passphrase-file PATH]
                                     copy a key to FILE under a new passphrase (for a
                                     build machine, or a backup)
  persona keys import FILE --label LABEL [--utility]
                                     add a key exported from another machine
Any command takes --as LABEL|NPUB to act as that key ($PERSONA_AS works
too); without it, persona uses the main key, as it always has.
`

func (a *app) cmdKeys(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: persona keys list|new|export|import (see persona help)")
	}
	switch args[0] {
	case "list":
		return a.keysList(args[1:])
	case "new":
		return a.keysNew(args[1:])
	case "export":
		return a.keysExport(args[1:])
	case "import":
		return a.keysImport(args[1:])
	default:
		return fmt.Errorf("unknown keys command %q (list, new, export or import)", args[0])
	}
}

func (a *app) keysList(args []string) error {
	var c common
	fs := a.flags("keys list", &c)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	r, err := a.ring(&c)
	if err != nil {
		return err
	}
	all, err := r.List()
	if err != nil {
		return err
	}
	if *asJSON {
		type row struct {
			keyring.Entry
			Npub string `json:"npub,omitempty"`
		}
		rows := []row{}
		for _, e := range all {
			rows = append(rows, row{e, e.Npub()})
		}
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Fprintln(a.stdout, string(b))
		return nil
	}
	if len(all) == 0 {
		fmt.Fprintln(a.stdout, "No keys yet. Run `persona init` to make your first.")
		return nil
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	for _, e := range all {
		n := e.Npub()
		if n == "" {
			n = "(not unlocked on this machine yet)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Label, e.Role, n)
	}
	return tw.Flush()
}

func (a *app) keysNew(args []string) error {
	var c common
	fs := a.flags("keys new", &c)
	utility := fs.Bool("utility", false, "a utility key: made to hold grants, disposable (D003)")
	imp := fs.Bool("import", false, "import an existing nsec (or hex key) instead of generating one")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: persona keys new LABEL [--utility] [--import]")
	}
	label := fs.Arg(0)
	if !keyring.ValidLabel(label) {
		return fmt.Errorf("%q isn't a usable label: lowercase letters, digits and dashes, up to 32", label)
	}
	r, err := a.ring(&c)
	if err != nil {
		return err
	}
	if _, err := r.Find(label); err == nil {
		return fmt.Errorf("there's already a key labelled %q", label)
	}
	role, purpose, why := keyring.Identity, identity.PurposeIdentity, "the identity "+label
	if *utility {
		role, purpose, why = keyring.Utility, identity.PurposeUtility, "the utility key "+label
	}
	p, pass, err := a.newKey(&c, *imp, purpose, why)
	if err != nil {
		return err
	}
	defer clear(pass)
	e, err := r.Create(label, role, pass, keystore.NewRecord(p))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "%s key %q stored, encrypted, in %s\n", role, label, e.Path)
	fmt.Fprintln(a.stdout, e.Npub())
	return nil
}

func (a *app) keysExport(args []string) error {
	var c common
	fs := a.flags("keys export", &c)
	out := fs.String("out", "", "file to write")
	newPassFile := fs.String("new-passphrase-file", "", "read the export's passphrase from this file")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *out == "" {
		return errors.New("usage: persona keys export LABEL --out FILE")
	}
	r, err := a.ring(&c)
	if err != nil {
		return err
	}
	e, err := r.Find(fs.Arg(0))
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
	fmt.Fprintln(a.stderr, "The export gets its own passphrase (on a build machine, from its secret store).")
	newPass, err := a.newPassphrase(*newPassFile)
	if err != nil {
		return err
	}
	defer clear(newPass)
	if err := (keystore.FileStore{Path: *out, WorkFactor: a.workFactor}).Create(newPass, rec); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "%s written to %s, encrypted. Import it with `persona keys import %s --label %s`.\n",
		e.Label, *out, *out, e.Label)
	if e.Role == keyring.Identity {
		fmt.Fprintln(a.stderr, "This is an identity key. A build machine should get a utility key instead (D003).")
	}
	return nil
}

func (a *app) keysImport(args []string) error {
	var c common
	fs := a.flags("keys import", &c)
	label := fs.String("label", "", "the label to keep it under")
	utility := fs.Bool("utility", false, "a utility key")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *label == "" {
		return errors.New("usage: persona keys import FILE --label LABEL [--utility]")
	}
	pass, err := a.secret("Passphrase of the exported key: ", c.passphraseFile, false)
	if err != nil {
		return err
	}
	defer clear(pass)
	rec, err := keystore.FileStore{Path: fs.Arg(0)}.Unlock(pass)
	if err != nil {
		return err
	}
	r, err := a.ring(&c)
	if err != nil {
		return err
	}
	role := keyring.Identity
	if *utility {
		role = keyring.Utility
	}
	// Kept under the export's passphrase, so a machine's secret store
	// needs only that one.
	e, err := r.Create(*label, role, pass, rec)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "%s key %q stored in %s, under the export's passphrase.\n", role, e.Label, e.Path)
	fmt.Fprintln(a.stdout, e.Npub())
	return nil
}
