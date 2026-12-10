package main

// Several keys on one machine (D003, A023): identities and utility
// keys, each in its own keystore. Every signing command takes
// --as LABEL|NPUB; without it, the main key is used as before.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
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
  persona keys export LABEL (--out FILE | --text) [--new-passphrase-file PATH | --keep-passphrase]
                                     copy a key to FILE under a new passphrase (for a
                                     build machine, or a backup); --text (or --out -)
                                     prints it as text to paste into a vault, still encrypted
  persona keys import (FILE | -) --label LABEL [--utility]
                                     add a key exported from another machine; - reads
                                     pasted text from stdin (give the passphrase with
                                     --passphrase-file unless stdin is a terminal)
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
	out := fs.String("out", "", "file to write; - prints text (as --text)")
	text := fs.Bool("text", false, "print the export as text (armored, still encrypted) for a vault")
	newPassFile := fs.String("new-passphrase-file", "", "read the export's passphrase from this file")
	keep := fs.Bool("keep-passphrase", false, "encrypt the export under the key's current passphrase")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *out == "-" {
		*out, *text = "", true
	}
	if fs.NArg() != 1 || (*out == "") == !*text {
		return errors.New("usage: persona keys export LABEL (--out FILE | --text)")
	}
	if *keep && *newPassFile != "" {
		return errors.New("give --keep-passphrase or --new-passphrase-file, not both")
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
	newPass := pass
	if !*keep {
		fmt.Fprintln(a.stderr, "The export gets its own passphrase (on a build machine, from its secret store).")
		if newPass, err = a.newPassphrase(*newPassFile); err != nil {
			return err
		}
		defer clear(newPass)
	}
	if *text {
		sealed, err := keystore.Seal(newPass, rec, a.workFactor)
		if err != nil {
			return err
		}
		fmt.Fprint(a.stdout, string(keystore.Armor(sealed)))
		fmt.Fprintf(a.stderr, "%s printed as text, encrypted. Import it with `persona keys import - --label %s` and paste it.\n", e.Label, e.Label)
	} else {
		if err := (keystore.FileStore{Path: *out, WorkFactor: a.workFactor}).Create(newPass, rec); err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "%s written to %s, encrypted. Import it with `persona keys import %s --label %s`.\n",
			e.Label, *out, *out, e.Label)
	}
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
		return errors.New("usage: persona keys import (FILE | -) --label LABEL [--utility]")
	}
	var raw []byte
	var err error
	fromStdin := fs.Arg(0) == "-"
	if fromStdin {
		if a.stdinIsTerminal {
			fmt.Fprintln(a.stderr, "Paste the exported text, then press Enter and Ctrl-D (Ctrl-Z, Enter on Windows):")
		}
		raw, err = io.ReadAll(io.LimitReader(a.in(), 1<<20))
	} else {
		raw, err = os.ReadFile(fs.Arg(0))
	}
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("nothing to import: the text is empty")
	}
	pass, err := a.secret("Passphrase of the exported key: ", c.passphraseFile, fromStdin && !a.stdinIsTerminal)
	if err != nil {
		return err
	}
	defer clear(pass)
	rec, err := keystore.Open(raw, pass)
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
