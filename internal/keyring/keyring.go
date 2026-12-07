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
//	<root>/keys/<label>/key.json   role (identity or utility), not secret
//
// The first identity stays where persona has always kept it, so nothing
// existing is moved. A label is the key's local name; it isn't
// published anywhere.
package keyring

import (
	"encoding/json"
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

// Roles.
const (
	Identity = "identity" // speaks for a person or an organisation; has guardians, can be succeeded
	Utility  = "utility"  // made to hold grants; disposable
)

// Ring is the keys under one root folder (persona's config folder).
type Ring struct {
	Root       string
	WorkFactor int // passed to each keystore; 0 means keystore's default
}

// Entry is one key in the ring. PubKey is the key last seen unlocked
// (from its watch list), "" if it has never been unlocked here.
type Entry struct {
	Label  string `json:"label"`
	Role   string `json:"role"`
	Path   string `json:"path"`
	PubKey string `json:"pubkey,omitempty"`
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

type meta struct {
	Role string `json:"role"`
}

// List returns every key in the ring, "main" first, then by label.
func (r Ring) List() ([]Entry, error) {
	var out []Entry
	if _, err := os.Stat(r.mainPath()); err == nil {
		out = append(out, r.entry(Main, Identity))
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
		if _, err := os.Stat(r.Path(d.Name())); err != nil {
			continue
		}
		role := Identity
		if raw, err := os.ReadFile(filepath.Join(r.dir(d.Name()), "key.json")); err == nil {
			var m meta
			if json.Unmarshal(raw, &m) == nil && (m.Role == Utility || m.Role == Identity) {
				role = m.Role
			}
		}
		rest = append(rest, r.entry(d.Name(), role))
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Label < rest[j].Label })
	return append(out, rest...), nil
}

func (r Ring) entry(label, role string) Entry {
	p := r.Path(label)
	return Entry{Label: label, Role: role, Path: p, PubKey: watch.Current(p)}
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
func (r Ring) Create(label, role string, passphrase []byte, rec keystore.Record) (Entry, error) {
	if !ValidLabel(label) {
		return Entry{}, fmt.Errorf("keyring: %q isn't a usable label (lowercase letters, digits and dashes, up to 32)", label)
	}
	if role != Identity && role != Utility {
		return Entry{}, fmt.Errorf("keyring: unknown role %q", role)
	}
	if label == Main && role != Identity {
		return Entry{}, errors.New("keyring: main is always an identity")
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
		raw, _ := json.Marshal(meta{Role: role})
		if err := os.WriteFile(filepath.Join(r.dir(label), "key.json"), append(raw, '\n'), 0o600); err != nil {
			return Entry{}, err
		}
	}
	s := keystore.FileStore{Path: r.Path(label), WorkFactor: r.WorkFactor}
	if err := s.Create(passphrase, rec); err != nil {
		return Entry{}, err
	}
	_ = watch.SaveKeys(s.Path, rec.Persona.PublicKey)
	return r.entry(label, role), nil
}

func (r Ring) listOrNil() []Entry {
	all, _ := r.List()
	return all
}
