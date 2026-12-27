package main

// Several keys on one machine (D003, A023): identities and utility
// keys, each in its own keystore. Every signing command takes
// --as LABEL|NPUB; without it, the main key is used as before.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/signer"
)

const keysUsage = `
Several keys (identities, and keys acting for them through grants):
  persona keys list [--json] [--local]
                                     the keys on this machine, each under the key it
                                     holds its oldest live grant from (asks the relays;
                                     --local lists them flat)
  persona keys new LABEL [--utility] [--import]
                                     make (or import) another key, under its own
                                     passphrase; give it a grant to put it under a key
  persona keys export LABEL (--out FILE | --text) [--new-passphrase-file PATH | --keep-passphrase]
                                     copy a key to FILE under a new passphrase (for a
                                     build machine, or a backup); --text (or --out -)
                                     prints it as text to paste into a vault, still encrypted
  persona keys import (FILE | -) --label LABEL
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
	local := fs.Bool("local", false, "don't ask the relays which key acts for which: a flat list")
	timeout := fs.Duration("timeout", 15*time.Second, "network timeout")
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
	var pl placement
	if !*local {
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		pl = a.place(ctx, &c, all)
		cancel()
	}
	if *asJSON {
		type row struct {
			keyring.Entry
			Npub   string   `json:"npub,omitempty"`
			Parent string   `json:"parent,omitempty"` // the key it acts for (its oldest live grant)
			Also   []string `json:"also,omitempty"`   // other keys here it acts for
		}
		rows := []row{}
		for _, e := range all {
			ps := pl.parents[e.Label]
			rw := row{Entry: e, Npub: e.Npub()}
			if len(ps) > 0 {
				rw.Parent, rw.Also = ps[0], ps[1:]
			}
			rows = append(rows, rw)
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
	for _, row := range pl.rows(all) {
		n := row.e.Npub()
		if n == "" {
			n = "(not unlocked on this machine yet)"
		}
		note := ""
		if ps := pl.parents[row.e.Label]; len(ps) > 1 {
			note = "also acts for " + strings.Join(ps[1:], ", ")
		}
		if row.e.InSigner {
			note = strings.TrimPrefix(note+"; in "+signer.Name, "; ")
		}
		fmt.Fprintf(tw, "%s%s\t%s\t%s\n", strings.Repeat("  ", row.depth), row.e.Label, n, note)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(pl.failed) > 0 {
		fmt.Fprintf(a.stderr, "Couldn't reach the relays for %s, so it may belong under another key.\n", strings.Join(pl.failed, ", "))
	}
	return nil
}

// placement is where each key sits: under the key here it holds its
// oldest live grant from (D003 §1). Nothing about a key's kind is
// stored; the grants decide.
type placement struct {
	parents map[string][]string // label -> labels it acts for, main parent first
	failed  []string
}

// place asks the relays which grants each key holds.
func (a *app) place(ctx context.Context, c *common, all []keyring.Entry) placement {
	pl := placement{parents: map[string][]string{}}
	labels := map[string]string{}
	for _, e := range all {
		if e.PubKey != "" {
			labels[e.PubKey] = e.Label
		}
	}
	if len(labels) < 2 {
		return pl
	}
	src := a.grantSource
	if src == nil {
		src = a.resolver(c, "", true).Source
	}
	src = grant.Once(src)
	ctx, missing := relays.Track(ctx)
	defer func() { a.noAnswer(missing.Relays()) }()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for pk, label := range labels {
		wg.Add(1)
		go func() {
			defer wg.Done()
			held, err := grant.Held(ctx, src, pk, time.Now())
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				pl.failed = append(pl.failed, label)
				return
			}
			for _, g := range grant.Parents(held, func(k string) bool { return k != pk && labels[k] != "" }) {
				pl.parents[label] = append(pl.parents[label], labels[g])
			}
		}()
	}
	wg.Wait()
	slices.Sort(pl.failed)
	return pl
}

type placedRow struct {
	e     keyring.Entry
	depth int
}

// rows orders the keys as a tree, each once: under its main parent, or
// at the top. A loop of grants (A under B under A) puts its keys at
// the top.
func (pl placement) rows(all []keyring.Entry) []placedRow {
	children := map[string][]keyring.Entry{}
	var top []keyring.Entry
	for _, e := range all {
		if ps := pl.parents[e.Label]; len(ps) > 0 {
			children[ps[0]] = append(children[ps[0]], e)
		} else {
			top = append(top, e)
		}
	}
	var out []placedRow
	done := map[string]bool{}
	var walk func(e keyring.Entry, depth int)
	walk = func(e keyring.Entry, depth int) {
		if done[e.Label] {
			return
		}
		done[e.Label] = true
		out = append(out, placedRow{e, depth})
		for _, ch := range children[e.Label] {
			walk(ch, depth+1)
		}
	}
	for _, e := range top {
		walk(e, 0)
	}
	for _, e := range all {
		walk(e, 0)
	}
	return out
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
	purpose, why := identity.PurposeIdentity, "the key "+label
	if *utility {
		purpose = identity.PurposeUtility
	}
	p, pass, err := a.newKey(&c, *imp, purpose, why)
	if err != nil {
		return err
	}
	defer clear(pass)
	e, err := r.Create(label, pass, keystore.NewRecord(p))
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "key %q stored, encrypted, in %s\n", label, e.Path)
	if *utility {
		fmt.Fprintf(a.stderr, "Give it a grant (persona grant give --to %s ...) to put it under the key it acts for.\n", e.Npub())
	}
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
	if e.InSigner {
		return fmt.Errorf("%s's key is in %s, not here: copy it there", e.Label, signer.Name)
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
	return nil
}

func (a *app) keysImport(args []string) error {
	var c common
	fs := a.flags("keys import", &c)
	label := fs.String("label", "", "the label to keep it under")
	fs.Bool("utility", false, "ignored: where a key sits comes from its grants (kept for older scripts)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *label == "" {
		return errors.New("usage: persona keys import (FILE | -) --label LABEL")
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
	// Kept under the export's passphrase, so a machine's secret store
	// needs only that one.
	e, err := r.Create(*label, pass, rec)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "key %q stored in %s, under the export's passphrase.\n", e.Label, e.Path)
	fmt.Fprintln(a.stdout, e.Npub())
	return nil
}
