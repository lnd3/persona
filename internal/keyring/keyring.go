// Package keyring holds several keys on one machine (D003): a person's
// own identity, an organisation's, and utility keys made to hold
// grants (a build machine's release key).
//
// Each key is an ordinary keystore file (internal/keystore), in its own
// folder, so everything that lives next to a keystore (the watch list,
// archived generations after a migration, pending timestamps) stays
// per key and works unchanged:
//
//	<root>/keystore.age            the first identity, labelled "main"
//	<root>/keys/<label>/keystore.age
//
// A key kept in a signer has signer-key.json there instead (insigner.go).
//
// A key has no stored kind. Where it sits (an identity at the top, or a
// key acting for another) comes from the grants it holds, so it can't
// be stored wrong (superplan's recommendation, 2026-12-11). A key.json
// left by an older persona is ignored.
//
// The first identity stays where persona has always kept it, so nothing
// existing is moved. A label is the key's local name; it isn't
// published anywhere.
package keyring

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr/nip19"

	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/watch"
)

// Main is the label of the key at <root>/keystore.age.
const Main = "main"

// Ring is the keys under one root folder (persona's config folder).
type Ring struct {
	Root       string
	WorkFactor int // passed to each keystore; 0 means keystore's default
}

// Entry is one key in the ring. PubKey is the key last seen unlocked
// (from its watch list), "" if it has never been unlocked here.
type Entry struct {
	Label  string `json:"label"`
	Path   string `json:"path"`
	PubKey string `json:"pubkey,omitempty"`
	// InSigner: the key is kept in a signer outside persona (D007). There
	// is no keystore at Path, but what belongs to the key is beside it.
	InSigner bool `json:"in_signer,omitempty"`
}

// Npub is the entry's npub, or "".
func (e Entry) Npub() string {
	if e.PubKey == "" {
		return ""
	}
	n, err := nip19.EncodePublicKey(e.PubKey)
	if err != nil {
		return ""
	}
	return n
}

// Store is the entry's keystore.
func (r Ring) Store(e Entry) keystore.FileStore {
	return keystore.FileStore{Path: e.Path, WorkFactor: r.WorkFactor}
}

var labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ValidLabel reports whether s can name a key: lowercase letters,
// digits and dashes, up to 32, starting with a letter or digit.
func ValidLabel(s string) bool { return labelRE.MatchString(s) }

func (r Ring) mainPath() string        { return filepath.Join(r.Root, "keystore.age") }
func (r Ring) dir(label string) string { return filepath.Join(r.Root, "keys", label) }

// Path is where the key labelled label is (or would be) stored.
func (r Ring) Path(label string) string {
	if label == Main {
		return r.mainPath()
	}
	return filepath.Join(r.dir(label), "keystore.age")
}

// List returns every key in the ring, "main" first, then by label.
func (r Ring) List() ([]Entry, error) {
	var out []Entry
	if e, ok := At(Main, r.mainPath()); ok {
		out = append(out, e)
	}
	dirs, err := os.ReadDir(filepath.Join(r.Root, "keys"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	var rest []Entry
	for _, d := range dirs {
		if !d.IsDir() || !ValidLabel(d.Name()) || d.Name() == Main {
			continue
		}
		if e, ok := At(d.Name(), r.Path(d.Name())); ok {
			rest = append(rest, e)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Label < rest[j].Label })
	return append(out, rest...), nil
}

func (r Ring) entry(label string) Entry {
	e, _ := At(label, r.Path(label))
	return e
}

// ErrNoKey means Find matched nothing.
var ErrNoKey = errors.New("keyring: no such key")

// Find returns the key named by sel: a label, an npub or a hex public
// key (matched against the key last unlocked in each keystore).
func (r Ring) Find(sel string) (Entry, error) {
	all, err := r.List()
	if err != nil {
		return Entry{}, err
	}
	pk := sel
	if strings.HasPrefix(sel, "npub1") {
		if _, v, err := nip19.Decode(sel); err == nil {
			pk, _ = v.(string)
		}
	}
	for _, e := range all {
		if e.Label == sel || (e.PubKey != "" && e.PubKey == pk) {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("%w: %q (see persona keys list)", ErrNoKey, sel)
}

// Create stores rec as a new key labelled label, encrypted under
// passphrase. "main" is created at the root; any other label in its own
// folder.
func (r Ring) Create(label string, passphrase []byte, rec keystore.Record) (Entry, error) {
	if !ValidLabel(label) {
		return Entry{}, fmt.Errorf("keyring: %q isn't a usable label (lowercase letters, digits and dashes, up to 32)", label)
	}
	for _, e := range r.listOrNil() {
		if e.Label == label {
			return Entry{}, fmt.Errorf("%w: %s", keystore.ErrExists, e.Path)
		}
		if e.PubKey != "" && e.PubKey == rec.Persona.PublicKey {
			return Entry{}, fmt.Errorf("keyring: this key is already here, as %q", e.Label)
		}
	}
	if label != Main {
		if err := os.MkdirAll(r.dir(label), 0o700); err != nil {
			return Entry{}, err
		}
	}
	s := keystore.FileStore{Path: r.Path(label), WorkFactor: r.WorkFactor}
	if err := s.Create(passphrase, rec); err != nil {
		return Entry{}, err
	}
	_ = watch.SaveKeys(s.Path, rec.Persona.PublicKey)
	return r.entry(label), nil
}

func (r Ring) listOrNil() []Entry {
	all, _ := r.List()
	return all
}
