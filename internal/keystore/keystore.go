// Package keystore keeps a persona's private key on disk, encrypted
// under a passphrase with age's scrypt mode (filippo.io/age), the same
// scheme notevault uses. No new cryptography.
//
// The key may live in more than one store at once (this file and a
// field in notevault's vault, superplan T019 — the user's call,
// 2026-12-01), always encrypted. Every stored copy is a Record with a
// Generation counter and a Created date, so when copies disagree the
// newest generation wins and older ones can be discarded (Newest).
// The generation only moves when the key itself changes (A017's
// revoke-and-migrate); copies of the same key share a generation.
//
// The counter is a local hint for picking among the owner's own
// copies, not the authority on which key is current: after a theft,
// that's A017's public migration chain, which others can check.
package keystore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"

	"github.com/lnd3/persona/internal/identity"
)

// DefaultWorkFactor is age's scrypt work factor for real use: about a
// second per unlock on a laptop. Tests pass a lower one.
const DefaultWorkFactor = 18

// ErrWrongPassphrase means the file didn't open with the passphrase
// given. A file damaged in its header can read as this too.
var ErrWrongPassphrase = errors.New("keystore: wrong passphrase")

// ErrDamaged is a keystore (or pasted text) that was cut short or changed.
var ErrDamaged = errors.New("keystore: this file or text is incomplete or changed")

// ErrNotFound means no keystore exists yet.
var ErrNotFound = errors.New("keystore: no keystore yet (run `persona init`)")

// ErrExists means Create was asked to overwrite an existing keystore.
var ErrExists = errors.New("keystore: a keystore already exists here")

// ErrNotNewer means Replace was given a record whose generation isn't
// higher than the stored one's.
var ErrNotNewer = errors.New("keystore: record is not newer than the stored one")

// Record is one stored copy of a persona key.
type Record struct {
	Persona    identity.Persona
	Generation uint64    // 1 for a first key; +1 per migration (A017)
	Created    time.Time // when this generation was made
}

// NewRecord makes a generation-1 record for a fresh or imported key.
func NewRecord(p identity.Persona) Record {
	return Record{Persona: p, Generation: 1, Created: time.Now().UTC().Truncate(time.Second)}
}

// Newer reports whether r supersedes o: higher generation, or the same
// generation with a later Created date.
func (r Record) Newer(o Record) bool {
	if r.Generation != o.Generation {
		return r.Generation > o.Generation
	}
	return r.Created.After(o.Created)
}

// Newest picks the record that supersedes all others; the rest can be
// discarded. ok is false for an empty slice.
func Newest(rs ...Record) (best Record, ok bool) {
	for i, r := range rs {
		if i == 0 || r.Newer(best) {
			best = r
		}
	}
	return best, len(rs) > 0
}

// Store holds one persona key record, encrypted at rest.
type Store interface {
	// Create stores r under passphrase. It refuses to overwrite an
	// existing key: losing a key silently is the worst failure here.
	Create(passphrase []byte, r Record) error
	// Replace overwrites the stored record, only with a newer one.
	Replace(passphrase []byte, r Record) error
	// Unlock decrypts and returns the stored record.
	Unlock(passphrase []byte) (Record, error)
	// Exists reports whether a key is stored.
	Exists() bool
}

// FileStore is a Store backed by one age-encrypted file.
type FileStore struct {
	Path       string
	WorkFactor int // 0 means DefaultWorkFactor
}

type stored struct {
	Version    int    `json:"v"`
	PrivateKey string `json:"sk"`
	PublicKey  string `json:"pk"`
	Generation uint64 `json:"gen"`
	Created    int64  `json:"created"` // unix seconds
}

// DefaultPath is <user config dir>/persona/keystore.age.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "persona", "keystore.age"), nil
}

// DevPath is a development build's default instead:
// <user config dir>/persona-dev/keystore.age, so a build run by hand
// never touches the real keys unless pointed at them.
func DevPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "persona-dev", "keystore.age"), nil
}

func (f FileStore) Exists() bool {
	_, err := os.Stat(f.Path)
	return err == nil
}

func (f FileStore) Create(passphrase []byte, r Record) error {
	if f.Exists() {
		return ErrExists
	}
	data, err := f.encrypt(passphrase, r)
	if err != nil {
		return err
	}
	// os.Link fails rather than overwrite if another process created
	// the keystore meanwhile.
	return f.write(data, func(tmp string) error {
		if err := os.Link(tmp, f.Path); err != nil {
			if os.IsExist(err) {
				return ErrExists
			}
			return err
		}
		return nil
	})
}

func (f FileStore) Replace(passphrase []byte, r Record) error {
	cur, err := f.Unlock(passphrase)
	if err != nil {
		return err
	}
	if !r.Newer(cur) {
		return ErrNotNewer
	}
	data, err := f.encrypt(passphrase, r)
	if err != nil {
		return err
	}
	return f.write(data, func(tmp string) error { return os.Rename(tmp, f.Path) })
}

func (f FileStore) encrypt(passphrase []byte, r Record) ([]byte, error) {
	if len(passphrase) == 0 {
		return nil, errors.New("keystore: empty passphrase")
	}
	if r.Generation == 0 {
		return nil, errors.New("keystore: generation must be at least 1")
	}
	// Re-derive the public key rather than trusting the caller's.
	p := r.Persona
	check, err := identity.FromPrivateKey(p.PrivateKey)
	if err != nil || check.PublicKey != p.PublicKey {
		return nil, errors.New("keystore: private and public key don't match")
	}
	plain, err := json.Marshal(stored{Version: 1, PrivateKey: p.PrivateKey, PublicKey: p.PublicKey,
		Generation: r.Generation, Created: r.Created.Unix()})
	if err != nil {
		return nil, err
	}
	defer clear(plain)

	rcpt, err := age.NewScryptRecipient(string(passphrase))
	if err != nil {
		return nil, err
	}
	wf := f.WorkFactor
	if wf == 0 {
		wf = DefaultWorkFactor
	}
	rcpt.SetWorkFactor(wf)
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, rcpt)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(plain); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// write puts data in a 0600 temp file next to Path and hands it to
// place; a crash leaves either the old file or the whole new one.
func (f FileStore) write(data []byte, place func(tmp string) error) error {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.Path), ".keystore-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return place(tmp.Name())
}

func (f FileStore) Unlock(passphrase []byte) (Record, error) {
	raw, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	return Open(raw, passphrase)
}

// Seal encrypts r under passphrase, as a keystore file holds it (binary
// age). workFactor 0 means DefaultWorkFactor.
func Seal(passphrase []byte, r Record, workFactor int) ([]byte, error) {
	return FileStore{WorkFactor: workFactor}.encrypt(passphrase, r)
}

// Open decrypts a keystore, binary or armored as text (Armor). Pasted
// text is forgiven its indentation, CRLF line ends and blank lines.
func Open(raw, passphrase []byte) (Record, error) {
	if text, ok := armored(raw); ok {
		var err error
		if raw, err = io.ReadAll(armor.NewReader(bytes.NewReader(text))); err != nil {
			return Record{}, ErrDamaged
		}
	}
	id, err := age.NewScryptIdentity(string(passphrase))
	if err != nil {
		return Record{}, err
	}
	r, err := age.Decrypt(bytes.NewReader(raw), id)
	if err != nil {
		var none *age.NoIdentityMatchError
		if errors.As(err, &none) {
			return Record{}, ErrWrongPassphrase
		}
		return Record{}, ErrDamaged
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return Record{}, ErrDamaged
	}
	defer clear(plain)
	var st stored
	if err := json.Unmarshal(plain, &st); err != nil || st.Version != 1 || st.Generation == 0 {
		return Record{}, fmt.Errorf("keystore: unreadable contents")
	}
	p, err := identity.FromPrivateKey(st.PrivateKey)
	if err != nil || p.PublicKey != st.PublicKey {
		return Record{}, fmt.Errorf("keystore: stored key is inconsistent")
	}
	return Record{Persona: p, Generation: st.Generation, Created: time.Unix(st.Created, 0).UTC()}, nil
}

// Armor turns a sealed keystore into text (-----BEGIN AGE ENCRYPTED
// FILE-----), still encrypted, for a vault that stores text.
func Armor(sealed []byte) []byte {
	var buf bytes.Buffer
	w := armor.NewWriter(&buf)
	_, _ = w.Write(sealed)
	_ = w.Close()
	buf.WriteByte('\n')
	return buf.Bytes()
}

// armored reports whether raw is armored text and, if so, returns it
// tidied for the armor reader: lines trimmed, blank ones and CRs gone.
func armored(raw []byte) ([]byte, bool) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.HasPrefix(trimmed, []byte(armor.Header)) {
		return nil, false
	}
	var out bytes.Buffer
	for _, line := range strings.Split(string(trimmed), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.Bytes(), true
}
