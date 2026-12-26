// Command persona is the installable persona app (plan/actions/A019):
// it holds a persona key encrypted at rest and signs, publishes,
// verifies and attests with it from the command line, and runs a local
// web UI with a tray icon that watches for revocation claims (ui.go).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"
	"golang.org/x/term"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/buildattest"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/signer"
	"github.com/lnd3/persona/internal/tray"
	"github.com/lnd3/persona/internal/watch"
)

const usage = `persona — a keypair-anchored identity, from the command line

Usage:
  persona help                       this text
  persona init [--import]            create (or import) your key, encrypted under a passphrase
  persona whoami                     print your npub
  persona version                    print the version
  persona sign [FILE|-]              sign an event given as JSON; print the signed event
  persona publish [FILE|-]           sign (if unsigned) and publish an event to relays
  persona verify [FILE|-]            check a signed event's id and signature
  persona verify --author NPUB [--kind N] [--tag k=v] [--limit N]
                                     fetch events from relays and print those that verify
  persona attest build --creator NPUB --app APP --tag TAG (--dir DIR | --artifact NAME=HEX ...)
         [--catalog-sha256 HEX] [--publish]
                                     attest that you rebuilt a release from source and got
                                     these hashes (--dir hashes every file in your rebuild
                                     folder except release.json); --publisher NPUB instead
                                     of --creator when the release names no creator

Common flags (after the subcommand):
  --as LABEL|NPUB         the key to act as (default: main; see persona keys)
  --keystore PATH         keystore file (default: $PERSONA_KEYSTORE or <config dir>/persona/keystore.age;
                          a development build uses <config dir>/persona-dev/ and port 8098 instead)
  --passphrase-file PATH  read the passphrase from a file instead of prompting
  --relay URL             relay to use; repeatable (default: $PERSONA_RELAYS, comma or
                          space separated, else several public relays: persona relays)

An unsigned event is JSON with at least "kind"; "content", "tags" and
"created_at" are optional (created_at defaults to now). The key is
never printed and never leaves this process.
`

// version is set at build time by build/build.sh (-X main.version).
var version = "dev"

func main() {
	setupConsole() // before anything reads os.Stdin or writes os.Stdout
	a := &app{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		stdinIsTerminal: term.IsTerminal(int(os.Stdin.Fd())),
		readPassword:    func() ([]byte, error) { return term.ReadPassword(int(os.Stdin.Fd())) },
		getenv:          os.Getenv, workFactor: keystore.DefaultWorkFactor,
		dev: version == "dev"}
	if err := a.run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "persona:", err)
		if len(os.Args) == 1 || (len(os.Args) == 2 && os.Args[1] == "--tray") {
			// Started from a shortcut or at login: the console, if any,
			// closes with the process, so say it where it can be seen.
			tray.Alert("persona couldn't start", err.Error())
		}
		os.Exit(1)
	}
}

type app struct {
	stdin           io.Reader
	stdout, stderr  io.Writer
	stdinIsTerminal bool
	readPassword    func() ([]byte, error)
	getenv          func(string) string
	workFactor      int
	// dev is a build without a release version: it keeps its keys in
	// persona-dev/ and its app on devUIAddr unless told otherwise.
	dev       bool
	devNotice sync.Once
	// mix makes a new key from the user's randomness (mixkey.go); tests
	// swap it. openTTY opens the terminal to type into when stdin isn't one.
	mix     func(purpose, why string) (identity.Persona, error)
	openTTY func() (*os.File, error)
	// grantSource answers `keys list`'s grant lookups; nil means the relays.
	grantSource grant.ListSource

	stdinBuf *bufio.Reader
}

func (a *app) in() *bufio.Reader {
	if a.stdinBuf == nil {
		a.stdinBuf = bufio.NewReader(a.stdin)
	}
	return a.stdinBuf
}

func (a *app) run(args []string) error {
	if len(args) == 0 {
		return a.launch(false)
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(a.stdout, usage+revocationUsage+releaseUsage+uiUsage+keysUsage+grantUsage+relaysUsage+devicesUsage+signerUsage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "--tray":
		return a.launch(true)
	case "ui", "serve":
		return a.cmdUI(rest)
	case "open":
		return a.cmdOpen(rest)
	case "quit":
		return a.cmdQuit(rest)
	case "version", "--version":
		fmt.Fprintln(a.stdout, "persona", version)
		return nil
	case "keys":
		return a.cmdKeys(rest)
	case "relays":
		return a.cmdRelays(rest)
	case "devices":
		return a.cmdDevices(rest)
	case "signer":
		return a.cmdSigner(rest)
	case "grant":
		return a.cmdGrant(rest)
	case "init":
		return a.cmdInit(rest)
	case "whoami":
		return a.cmdWhoami(rest)
	case "sign":
		return a.cmdSign(rest)
	case "publish":
		return a.cmdPublish(rest)
	case "verify":
		return a.cmdVerify(rest)
	case "revoke":
		return a.cmdRevoke(rest)
	case "migrate":
		return a.cmdMigrate(rest)
	case "successor":
		return a.cmdSuccessor(rest)
	case "guardian":
		return a.cmdGuardian(rest)
	case "resolve":
		return a.cmdResolve(rest)
	case "watch":
		return a.cmdWatch(rest)
	case "ots":
		return a.cmdOTS(rest)
	case "release":
		return a.cmdRelease(rest)
	case "attest":
		if len(rest) == 0 || rest[0] != "build" {
			return errors.New("usage: persona attest build ... (see persona help)")
		}
		return a.cmdAttestBuild(rest[1:])
	default:
		return fmt.Errorf("unknown command %q (see persona help)", cmd)
	}
}

// common holds the flags every subcommand shares.
type common struct {
	keystore       string
	as             string
	passphraseFile string
	relays         multi
	envRelays      []string // $PERSONA_RELAYS
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func (a *app) flags(name string, c *common) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.StringVar(&c.keystore, "keystore", "", "keystore file")
	fs.StringVar(&c.as, "as", "", "the key to act as: a label from `persona keys list`, or an npub")
	fs.StringVar(&c.passphraseFile, "passphrase-file", "", "read the passphrase from this file")
	fs.Var(&c.relays, "relay", "relay URL (repeatable)")
	c.envRelays = relays.Parse(a.getenv("PERSONA_RELAYS"))
	return fs
}

// relayList is --relay if given, else $PERSONA_RELAYS, else the
// defaults (D005).
func (c *common) relayList() []string {
	switch {
	case len(c.relays) > 0:
		return c.relays
	case len(c.envRelays) > 0:
		return c.envRelays
	}
	return relays.Default
}

// store is the keystore a command acts on: --keystore if given, else
// the key --as names (or $PERSONA_AS), else the main key.
func (a *app) store(c *common) (keystore.FileStore, error) {
	as := c.as
	if as == "" {
		as = a.getenv("PERSONA_AS")
	}
	if c.keystore != "" {
		if c.as != "" {
			return keystore.FileStore{}, errors.New("give --keystore or --as, not both")
		}
		return keystore.FileStore{Path: c.keystore, WorkFactor: a.workFactor}, nil
	}
	if as != "" && as != keyring.Main {
		r, err := a.ring(c)
		if err != nil {
			return keystore.FileStore{}, err
		}
		e, err := r.Find(as)
		if err != nil {
			return keystore.FileStore{}, err
		}
		return r.Store(e), nil
	}
	path, err := a.mainPath()
	if err != nil {
		return keystore.FileStore{}, err
	}
	return keystore.FileStore{Path: path, WorkFactor: a.workFactor}, nil
}

// noKey explains a missing keystore s. When it's the main key that's
// missing but other keys are here (a build machine holds only its own
// key), it names them for --as rather than saying there are no keys.
func (a *app) noKey(c *common, s keystore.FileStore) error {
	if c.keystore != "" || (c.as != "" && c.as != keyring.Main) || (c.as == "" && a.getenv("PERSONA_AS") != "") {
		return keystore.ErrNotFound
	}
	r, err := a.ring(c)
	if err != nil {
		return keystore.ErrNotFound
	}
	all, _ := r.List()
	var labels []string
	for _, e := range all {
		if e.Label != keyring.Main {
			labels = append(labels, e.Label)
		}
	}
	if len(labels) == 0 {
		return keystore.ErrNotFound
	}
	return fmt.Errorf("there's no main key on this machine (%s), but there are other keys: %s. Pick one with --as LABEL (or $PERSONA_AS)",
		s.Path, strings.Join(labels, ", "))
}

// mainPath is the main key's keystore: $PERSONA_KEYSTORE, or
// keystore.age in persona's config folder.
func (a *app) mainPath() (string, error) {
	if p := a.getenv("PERSONA_KEYSTORE"); p != "" {
		return p, nil
	}
	if a.dev {
		p, err := keystore.DevPath()
		if err == nil {
			a.devNotice.Do(func() {
				fmt.Fprintf(a.stderr, "persona: development build: keys in %s (set PERSONA_KEYSTORE or --keystore for others)\n", filepath.Dir(p))
			})
		}
		return p, err
	}
	return keystore.DefaultPath()
}

// ring is every key on this machine, in the main key's folder.
// ring is the keyring: next to --keystore when it's given (so a
// command never reaches past the keystore it was pointed at), else next
// to $PERSONA_KEYSTORE or the default.
func (a *app) ring(c *common) (keyring.Ring, error) {
	if c != nil && c.keystore != "" {
		return keyring.Ring{Root: filepath.Dir(c.keystore), WorkFactor: a.workFactor}, nil
	}
	p, err := a.mainPath()
	if err != nil {
		return keyring.Ring{}, err
	}
	return keyring.Ring{Root: filepath.Dir(p), WorkFactor: a.workFactor}, nil
}

// secret reads one secret line: from --passphrase-file if given, from
// the terminal (no echo) if stdin is one, or else from the next line
// of stdin. stdinBusy means stdin carries other input (an event), so
// it can't also carry the passphrase.
func (a *app) secret(prompt, file string, stdinBusy bool) ([]byte, error) {
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		return []byte(strings.TrimRight(string(b), "\r\n")), nil
	}
	if a.stdinIsTerminal {
		fmt.Fprint(a.stderr, prompt)
		b, err := a.readPassword()
		fmt.Fprintln(a.stderr)
		return b, err
	}
	if stdinBusy {
		return nil, errors.New("stdin is in use (for the event or the key), so give the passphrase with --passphrase-file")
	}
	line, err := a.in().ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return nil, errors.New("no passphrase on stdin")
	}
	return []byte(strings.TrimRight(line, "\r\n")), nil
}

func (a *app) unlock(c *common, stdinBusy bool) (identity.Persona, error) {
	s, err := a.store(c)
	if err != nil {
		return identity.Persona{}, err
	}
	if k, ok := keyring.SignerKey(s.Path); ok {
		return a.signerKey(s.Path, k)
	}
	if !s.Exists() {
		return identity.Persona{}, a.noKey(c, s)
	}
	pass, err := a.secret("Passphrase: ", c.passphraseFile, stdinBusy)
	if err != nil {
		return identity.Persona{}, err
	}
	defer clear(pass)
	rec, err := s.Unlock(pass)
	if err == nil {
		_ = watch.SaveKeys(s.Path, rec.Persona.PublicKey)
	}
	return rec.Persona, err
}

func (a *app) cmdInit(args []string) error {
	var c common
	fs := a.flags("init", &c)
	imp := fs.Bool("import", false, "import an existing nsec (or hex key) instead of generating one")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := a.store(&c)
	if err != nil {
		return err
	}
	if s.Exists() {
		return fmt.Errorf("%w: %s", keystore.ErrExists, s.Path)
	}
	if k, ok := keyring.SignerKey(s.Path); ok {
		return fmt.Errorf("your main key is kept in %s (%s); make another with persona keys new", signer.Name, npubOf(k.PubKey))
	}
	p, pass, err := a.newKey(&c, *imp, identity.PurposeIdentity, "your persona identity")
	if err != nil {
		return err
	}
	defer clear(pass)
	if err := s.Create(pass, keystore.NewRecord(p)); err != nil {
		return err
	}
	_ = watch.SaveKeys(s.Path, p.PublicKey)
	npub, _ := p.Npub()
	fmt.Fprintf(a.stderr, "Key stored, encrypted, in %s\n", s.Path)
	fmt.Fprintln(a.stdout, npub)
	return nil
}

// newKey makes (or, with imp, reads) a private key and asks for the
// passphrase to keep it under.
func (a *app) newKey(c *common, imp bool, purpose, why string) (identity.Persona, []byte, error) {
	var p identity.Persona
	var err error
	if imp {
		raw, err := a.secret("Private key (nsec or hex): ", "", false)
		if err != nil {
			return p, nil, err
		}
		p, err = parsePrivate(strings.TrimSpace(string(raw)))
		clear(raw)
		if err != nil {
			return p, nil, err
		}
	} else if p, err = a.makeKey(purpose, why); err != nil {
		return p, nil, err
	}
	pass, err := a.newPassphrase(c.passphraseFile)
	return p, pass, err
}

// newPassphrase asks for a new passphrase, twice at a terminal.
func (a *app) newPassphrase(file string) ([]byte, error) {
	pass, err := a.secret("New passphrase: ", file, false)
	if err != nil {
		return nil, err
	}
	if len(pass) == 0 {
		return nil, errors.New("empty passphrase")
	}
	if a.stdinIsTerminal && file == "" {
		again, err := a.secret("Repeat passphrase: ", "", false)
		if err != nil {
			clear(pass)
			return nil, err
		}
		defer clear(again)
		if string(again) != string(pass) {
			clear(pass)
			return nil, errors.New("passphrases don't match")
		}
	}
	return pass, nil
}

func parsePrivate(s string) (identity.Persona, error) {
	if strings.HasPrefix(s, "nsec1") {
		prefix, v, err := nip19.Decode(s)
		if err != nil || prefix != "nsec" {
			return identity.Persona{}, errors.New("not a valid nsec")
		}
		s, _ = v.(string)
	}
	if len(s) != 64 {
		return identity.Persona{}, errors.New("not a valid private key")
	}
	return identity.FromPrivateKey(s)
}

func (a *app) cmdWhoami(args []string) error {
	var c common
	if err := parse(a.flags("whoami", &c), args); err != nil {
		return err
	}
	p, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	npub, err := p.Npub()
	if err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, npub)
	return nil
}

// readEvent reads an event from a file or stdin ("-" or no argument).
func (a *app) readEvent(fs *flag.FlagSet) (evt *nostr.Event, fromStdin bool, err error) {
	if fs.NArg() > 1 {
		return nil, false, errors.New("give at most one event file")
	}
	var data []byte
	if fs.NArg() == 0 || fs.Arg(0) == "-" {
		fromStdin = true
		data, err = io.ReadAll(a.in())
	} else {
		data, err = os.ReadFile(fs.Arg(0))
	}
	if err != nil {
		return nil, fromStdin, err
	}
	evt = &nostr.Event{}
	if err := json.Unmarshal(data, evt); err != nil {
		return nil, fromStdin, fmt.Errorf("event JSON: %w", err)
	}
	return evt, fromStdin, nil
}

func (a *app) signEvent(c *common, evt *nostr.Event, stdinBusy bool) error {
	if evt.Kind < 0 || evt.Kind > 65535 {
		return errors.New("kind out of range")
	}
	p, err := a.unlock(c, stdinBusy)
	if err != nil {
		return err
	}
	if evt.CreatedAt == 0 {
		evt.CreatedAt = nostr.Now()
	}
	if evt.Tags == nil {
		evt.Tags = nostr.Tags{}
	}
	evt.ID, evt.Sig = "", ""
	return p.Sign(evt)
}

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func (a *app) cmdSign(args []string) error {
	var c common
	fs := a.flags("sign", &c)
	if err := parse(fs, args); err != nil {
		return err
	}
	evt, fromStdin, err := a.readEvent(fs)
	if err != nil {
		return err
	}
	if err := a.signEvent(&c, evt, fromStdin); err != nil {
		return err
	}
	return a.printJSON(evt)
}

func (a *app) cmdPublish(args []string) error {
	var c common
	fs := a.flags("publish", &c)
	timeout := fs.Duration("timeout", 15*time.Second, "overall timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	evt, fromStdin, err := a.readEvent(fs)
	if err != nil {
		return err
	}
	if evt.Sig == "" {
		if err := a.signEvent(&c, evt, fromStdin); err != nil {
			return err
		}
	}
	return a.publish(&c, evt, *timeout)
}

func (a *app) publish(c *common, evt *nostr.Event, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	urls := c.relayList()
	res, err := relays.Publish(ctx, evt, urls)
	if res == nil {
		return err
	}
	for _, r := range res {
		if r.Err != nil {
			fmt.Fprintf(a.stderr, "  fail  %s: %v\n", r.Relay, r.Err)
		} else {
			fmt.Fprintf(a.stderr, "  ok    %s\n", r.Relay)
		}
	}
	if err := a.printJSON(evt); err != nil {
		return err
	}
	ok := relays.Accepted(res)
	if ok == 0 {
		return errors.New("no relay accepted the event")
	}
	// Others must find claims and proofs: one copy is one relay away
	// from being lost (D005).
	if ok == 1 && len(urls) > 1 && (evt.Kind == attestation.Kind || evt.Kind == nostr.KindOpenTimestamps) {
		fmt.Fprintln(a.stderr, "Only one relay took it. Publish it again later (`persona relays sync` copies it to the others).")
	}
	return nil
}

func (a *app) cmdVerify(args []string) error {
	var c common
	fs := a.flags("verify", &c)
	author := fs.String("author", "", "npub (or hex) whose events to fetch")
	kind := fs.Int("kind", -1, "event kind")
	limit := fs.Int("limit", 50, "maximum events to ask each relay for")
	timeout := fs.Duration("timeout", 15*time.Second, "overall timeout")
	var tags multi
	fs.Var(&tags, "tag", "single-letter tag filter k=v (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *author == "" {
		evt, _, err := a.readEvent(fs)
		if err != nil {
			return err
		}
		if err := relays.Check(evt); err != nil {
			return fmt.Errorf("does not verify: %w", err)
		}
		npub, _ := nip19.EncodePublicKey(evt.PubKey)
		fmt.Fprintf(a.stderr, "verified: kind %d by %s\n", evt.Kind, npub)
		return a.printJSON(evt)
	}

	pk, err := parsePublic(*author)
	if err != nil {
		return err
	}
	f := nostr.Filter{Authors: []string{pk}, Limit: *limit}
	if *kind >= 0 {
		f.Kinds = []int{*kind}
	}
	if len(tags) > 0 {
		f.Tags = nostr.TagMap{}
		for _, t := range tags {
			k, v, ok := strings.Cut(t, "=")
			if !ok || len(k) != 1 {
				return fmt.Errorf("--tag %q: want a single-letter key, k=v", t)
			}
			f.Tags[k] = append(f.Tags[k], v)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	got, err := relays.Fetch(ctx, f, c.relayList())
	if err != nil {
		return err
	}
	answered := 0
	for _, r := range got.Results {
		if r.Err != nil {
			fmt.Fprintf(a.stderr, "  fail  %s: %v\n", r.Relay, r.Err)
		} else {
			answered++
		}
	}
	for _, e := range got.Events {
		if err := a.printJSON(e); err != nil {
			return err
		}
	}
	fmt.Fprintf(a.stderr, "%d verified event(s) from %d/%d relay(s); %d rejected\n",
		len(got.Events), answered, len(got.Results), got.Rejected)
	if answered == 0 {
		return errors.New("no relay answered")
	}
	return nil
}

func parsePublic(s string) (string, error) {
	if strings.HasPrefix(s, "npub1") {
		return identity.DecodeNpub(s)
	}
	if !nostr.IsValidPublicKey(s) {
		return "", fmt.Errorf("%q is not an npub or hex public key", s)
	}
	return s, nil
}

func (a *app) cmdAttestBuild(args []string) error {
	var c common
	fs := a.flags("attest build", &c)
	creator := fs.String("creator", "", "npub (or hex) of the release's creator: the claim's subject")
	publisher := fs.String("publisher", "", "the catalog operator's npub, used as subject when the release names no creator")
	dir := fs.String("dir", "", "your rebuild's output folder: hash every file in it except release.json")
	appName := fs.String("app", "", "app name")
	tag := fs.String("tag", "", "release tag")
	catalog := fs.String("catalog-sha256", "", "optional SHA-256 of the signed catalog entry")
	pub := fs.Bool("publish", false, "publish the claim to relays as well as printing it")
	timeout := fs.Duration("timeout", 15*time.Second, "overall publish timeout")
	var artifacts multi
	fs.Var(&artifacts, "artifact", "NAME=SHA256 (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	subjectFlag, subject := "--creator", *creator
	switch {
	case *creator != "" && *publisher != "":
		return errors.New("give --creator or --publisher, not both (the subject is the creator when the release has one)")
	case *publisher != "":
		subjectFlag, subject = "--publisher", *publisher
	case *creator == "":
		return errors.New("--creator NPUB is required (or --publisher NPUB when the release names no creator)")
	}
	pk, err := parsePublic(subject)
	if err != nil {
		return fmt.Errorf("%s: %w", subjectFlag, err)
	}
	arts, err := artifactsFrom(artifacts, *dir)
	if err != nil {
		return err
	}
	v := buildattest.Value{App: *appName, Tag: *tag, CatalogSHA256: strings.ToLower(*catalog), Artifacts: arts}
	if _, err := v.Canonical(); err != nil { // fail before asking for a passphrase
		return err
	}
	p, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	evt, err := buildattest.New(p, pk, v)
	if err != nil {
		return err
	}
	if *pub {
		return a.publish(&c, evt, *timeout)
	}
	return a.printJSON(evt)
}

func identityNpub(hex string) (string, error) { return nip19.EncodePublicKey(hex) }

// parse is fs.Parse that also accepts flags after positional arguments
// ("persona resolve NPUB --relay URL"): Go's flag package stops at the
// first positional argument, so flags are moved in front of them first.
// "--" still ends flag parsing.
func parse(fs *flag.FlagSet, args []string) error {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if len(a) < 2 || a[0] != '-' {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue // fs.Parse reports it
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return fs.Parse(append(append(flags, "--"), pos...))
}
