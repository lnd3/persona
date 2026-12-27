package keyring

// Keys kept in a signer (D007). Such a key has its folder like any
// other, with its watch list and timestamps, but a marker file instead
// of a keystore: its public key and its name in the signer. A keystore
// in the same folder wins over the marker, so a move that was cut short
// leaves the key as it was.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/signer"
	"github.com/lnd3/persona/internal/watch"
)

const markerFile = "signer-key.json"

// InSigner is a key kept in a signer.
type InSigner struct {
	PubKey string `json:"pubkey"`
	Name   string `json:"name,omitempty"` // in the signer
}

func markerPath(keystorePath string) string {
	return filepath.Join(filepath.Dir(keystorePath), markerFile)
}

// SignerKey is the key kept in a signer in place of the keystore at
// keystorePath, if that's so.
func SignerKey(keystorePath string) (InSigner, bool) {
	if (keystore.FileStore{Path: keystorePath}).Exists() {
		return InSigner{}, false
	}
	raw, err := os.ReadFile(markerPath(keystorePath))
	if err != nil {
		return InSigner{}, false
	}
	var k InSigner
	if json.Unmarshal(raw, &k) != nil || !nostr.IsValidPublicKey(k.PubKey) {
		return InSigner{}, false
	}
	return k, true
}

func writeMarker(keystorePath string, k InSigner) error {
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	path := markerPath(keystorePath)
	if err := os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// At is the key labelled label whose keystore is (or would be) at path.
func At(label, path string) (Entry, bool) {
	if (keystore.FileStore{Path: path}).Exists() {
		return Entry{Label: label, Path: path, PubKey: watch.Current(path)}, true
	}
	if k, ok := SignerKey(path); ok {
		return Entry{Label: label, Path: path, PubKey: k.PubKey, InSigner: true}, true
	}
	return Entry{}, false
}

// signerLabels are the labels to try for a key the signer calls name,
// best first. A signer that keeps several keys in one entry names them
// "ENTRY / KEY" (docs/signer.md): the key's own name is what the user
// calls it, and the whole name tells two apart.
func signerLabels(name, suffix string) []string {
	own := name
	if i := strings.LastIndex(name, " / "); i >= 0 && slug(name[i+3:], 32) != "" {
		own = name[i+3:]
	}
	if slug(own, 32) == "" {
		own = "key"
	}
	out := []string{slug(own, 32), slug(name, 32), slug(own, 31-len(suffix)) + "-" + suffix}
	for i := 2; i < 100; i++ {
		out = append(out, fmt.Sprintf("%s-%s%d", slug(own, 29-len(suffix)), suffix, i))
	}
	return out
}

// AddSigner adds a key the signer offers. Its label comes from the
// name it has there (signerLabels), with suffix added if that's taken;
// "main" is never used, being this computer's first key's. The folder it
// had before, if any, is used again.
func (r Ring) AddSigner(k InSigner, suffix string) (Entry, error) {
	for _, label := range signerLabels(k.Name, suffix) {
		if label == Main || !ValidLabel(label) {
			continue
		}
		path := r.Path(label)
		if _, err := os.Stat(r.dir(label)); err == nil && (exists(label, path) || watch.Current(path) != k.PubKey) {
			continue
		}
		if err := os.MkdirAll(r.dir(label), 0o700); err != nil {
			return Entry{}, err
		}
		if err := watch.SaveKeys(path, k.PubKey); err != nil {
			return Entry{}, err
		}
		if err := writeMarker(path, k); err != nil {
			return Entry{}, err
		}
		return r.entry(label), nil
	}
	return Entry{}, errors.New("keyring: no free name for the key " + k.Name)
}

// SyncSigner adds the keys a signer offers that aren't among entries (the
// keys here), and returns those it added. A key that is also kept here
// stays as it is.
func (r Ring) SyncSigner(entries []Entry, offered []signer.Key) ([]Entry, error) {
	var added []Entry
	for _, k := range offered {
		if slices.ContainsFunc(entries, func(e Entry) bool { return e.PubKey == k.PubKey }) {
			continue
		}
		e, err := r.AddSigner(InSigner{PubKey: k.PubKey, Name: k.Name}, signer.Name)
		if err != nil {
			return added, err
		}
		added = append(added, e)
	}
	return added, nil
}

func exists(label, path string) bool { _, ok := At(label, path); return ok }

// slug makes a label from a free-form name.
func slug(name string, max int) string {
	var b strings.Builder
	for _, c := range strings.ToLower(name) {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			b.WriteRune(c)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) > max {
		s = s[:max]
	}
	return strings.Trim(s, "-")
}

// MoveToSigner makes e a key kept in the signer and removes its keystore
// from this computer. The caller has made sure that the signer signs
// with that very key.
func MoveToSigner(e Entry, name string) error {
	if e.InSigner || e.PubKey == "" {
		return errors.New("keyring: this key isn't one kept here")
	}
	if err := writeMarker(e.Path, InSigner{PubKey: e.PubKey, Name: name}); err != nil {
		return err
	}
	return os.Remove(e.Path)
}

// ForgetSigner takes a key kept in a signer off the list. Its watch list
// and timestamps stay in its folder.
func ForgetSigner(e Entry) error {
	if !e.InSigner {
		return errors.New("keyring: this key is kept here")
	}
	return os.Remove(markerPath(e.Path))
}
