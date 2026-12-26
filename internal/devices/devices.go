// Package devices holds what the owner's other devices know (D006):
// which claims each of them signed, their names for keys, the keys they
// watch and their unfinished timestamp proofs. Records arrive as a file
// (Export on one device, Import on another), or through cindertunnel
// (Sharer, share.go).
//
// The rule everything here follows: a record from another device never
// silences a warning on this one, because that device may be the hacked
// one. So nothing imported is ever stored where persona keeps what this
// computer did (a key's ots folder, its watch list). It's kept apart in
// <root>/devices, shown with the device's name, and only the user's own
// answer here (Answer) settles anything:
//
//	self.json        this device's id and name
//	from/<id>.json   the records of another device, merged
//	answers.json     event id -> "me" or "not-me", answered here
//	proofs/          other devices' unfinished proofs (ots.UpgradeOlder)
//	share.json       sharing through cindertunnel, and the keys left out
//	requests.json    grants asked for (request.go)
//
// No private key or passphrase is ever exported.
package devices

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/watch"
)

// Version is the record file's format.
const Version = 1

// Limits on one device's records, so a bad file can't fill the disk or
// make the watch ask the relays about thousands of keys.
const (
	MaxFile   = 8 << 20
	maxSigned = 20000
	maxKeys   = 256
	maxWatch  = 64
	maxRelays = 32
	maxProofs = 1000
	maxName   = 40
	// maxStored bounds the unfinished proofs kept for all the other
	// devices together; maxPerVia the persona installations one
	// cindertunnel device can send for (a reinstalled one is new).
	maxStored = 2000
	maxPerVia = 3
)

// mu keeps this process's changes to the devices folder apart: the app
// shares in the background while the page answers.
var mu sync.Mutex

// Refused is why another device's records weren't taken: they're at
// fault, not this computer, so trying again won't help.
type Refused string

func (r Refused) Error() string { return "devices: " + string(r) }

// ProofWait is how long another device's proof is left for that device
// to finish before the app here does it.
const ProofWait = 24 * time.Hour

// Device names one device.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Key is a key on a device: its name there, and the older keys (archived
// generations) watched with it.
type Key struct {
	Key     string   `json:"key"` // hex public key
	Label   string   `json:"label"`
	Watched []string `json:"watched,omitempty"`
}

// Signed is one event a device signed.
type Signed struct {
	ID  string `json:"id"`
	Key string `json:"key"`
	At  int64  `json:"at"` // when that device noted it; informational
}

// Proof is a timestamp proof still waiting for a Bitcoin block.
type Proof struct {
	ID    string `json:"id"`
	Kind  int    `json:"kind"`
	Proof []byte `json:"proof"`
}

// Records is the file one device gives another.
type Records struct {
	Version int       `json:"persona_records"`
	Device  Device    `json:"device"`
	Made    time.Time `json:"made"`
	Keys    []Key     `json:"keys"`
	Signed  []Signed  `json:"signed"`
	Pending []Proof   `json:"pending"`
	Relays  []string  `json:"relays"`
	// Grants this device asks the others for, and which of theirs the
	// user declined on it (request.go). Older personas skip both.
	Requests []Request `json:"requests,omitempty"`
	Declined []string  `json:"declined,omitempty"`
	// Receipt asks the persona that reads this to confirm it (share.go);
	// never set in a file.
	Receipt bool `json:"receipt,omitempty"`
}

// Known is what's stored about another device.
type Known struct {
	Device
	Made     time.Time `json:"made"`     // the newest file's time
	Received time.Time `json:"received"` // when it was imported
	Keys     []Key     `json:"keys"`
	Signed   []Signed  `json:"signed"`
	Relays   []string  `json:"relays"`
	// Requests and Declined are the newest records'.
	Requests []Request `json:"requests,omitempty"`
	Declined []string  `json:"declined,omitempty"`
	// Via is the My devices id the records came from through
	// cindertunnel, and ViaName its name there; "" for a file.
	Via     string `json:"via,omitempty"`
	ViaName string `json:"via_name,omitempty"`
}

// Shown is the device's name, with the one from My devices when they
// differ: a device picks the first itself, and could pick another's.
func (k Known) Shown() string {
	if k.ViaName == "" || strings.EqualFold(k.ViaName, k.Name) {
		return k.Name
	}
	return k.Name + " (" + k.ViaName + " in cindertunnel)"
}

// Store is the devices folder under persona's config folder.
type Store struct{ Root string }

func (s Store) path(p ...string) string {
	return filepath.Join(append([]string{s.Root, "devices"}, p...)...)
}

// ProofDir holds other devices' unfinished proofs.
func (s Store) ProofDir() string { return s.path("proofs") }

func write(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(raw, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func read(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("devices: %s is damaged: %w", path, err)
	}
	return nil
}

var idRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// CleanName checks a device name: printable text, up to 40 characters.
// Names come from other devices and are printed to terminals.
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", fmt.Errorf("devices: a device name is 1 to %d printable characters", maxName)
	}
	return name, nil
}

// Self is this device, given an id (and the computer's name) the first
// time.
func (s Store) Self() (Device, error) {
	mu.Lock()
	defer mu.Unlock()
	return s.self()
}

func (s Store) self() (Device, error) {
	var d Device
	err := read(s.path("self.json"), &d)
	if !errors.Is(err, os.ErrNotExist) {
		return d, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return d, err
	}
	d.ID = hex.EncodeToString(b)
	host, _ := os.Hostname()
	if d.Name, err = CleanName(host); err != nil {
		d.Name = "device " + d.ID[:6]
	}
	return d, write(s.path("self.json"), d)
}

// SetName renames this device.
func (s Store) SetName(name string) (Device, error) {
	mu.Lock()
	defer mu.Unlock()
	d, err := s.self()
	if err != nil {
		return d, err
	}
	if d.Name, err = CleanName(name); err != nil {
		return d, err
	}
	return d, write(s.path("self.json"), d)
}

// Export gathers this device's records for entries, the keys to share.
func (s Store) Export(entries []keyring.Entry, relays []string, now time.Time) (Records, error) {
	self, err := s.Self()
	if err != nil {
		return Records{}, err
	}
	out := Records{Version: Version, Device: self, Made: now.UTC().Truncate(time.Second),
		Keys: []Key{}, Signed: []Signed{}, Pending: []Proof{}, Relays: relays}
	for _, e := range entries {
		if e.PubKey == "" {
			continue // never unlocked here: its public key isn't known
		}
		k := Key{Key: e.PubKey, Label: e.Label}
		watched, err := watch.Keys(e.Path)
		if err != nil {
			return Records{}, err
		}
		for _, w := range watched {
			if w != e.PubKey {
				k.Watched = append(k.Watched, w)
			}
		}
		out.Keys = append(out.Keys, k)
		dir := filepath.Join(filepath.Dir(e.Path), "ots")
		for id, at := range ots.KnownAt(dir) {
			if hex64.MatchString(id) {
				out.Signed = append(out.Signed, Signed{ID: id, Key: e.PubKey, At: at.Unix()})
			}
		}
		pending, err := ots.Pending(dir)
		if err != nil {
			return Records{}, err
		}
		for _, p := range pending {
			if CheckProof(p.ID, p.Proof) == nil { // the other side would refuse it
				out.Pending = append(out.Pending, Proof(p))
			}
		}
	}
	sort.Slice(out.Signed, func(i, j int) bool { return out.Signed[i].ID < out.Signed[j].ID })
	if err := s.addRequests(&out); err != nil {
		return Records{}, err
	}
	return out, out.check()
}

// CheckProof is ots.CheckPending: the proof is for id and names only
// calendars persona uses.
func CheckProof(id string, proof []byte) error { return ots.CheckPending(proof, id) }

// check refuses anything malformed or over the limits. Every string in
// it may end up on a terminal or in the page.
func (r Records) check() error {
	bad := func(f string, a ...any) error { return Refused("not usable: " + fmt.Sprintf(f, a...)) }
	if r.Version != Version {
		return bad("records version %d, this persona reads %d", r.Version, Version)
	}
	if !idRE.MatchString(r.Device.ID) {
		return bad("no device id")
	}
	if n, err := CleanName(r.Device.Name); err != nil || n != r.Device.Name {
		return bad("the device's name")
	}
	watched := 0
	for _, k := range r.Keys {
		if !hex64.MatchString(k.Key) || !keyring.ValidLabel(k.Label) {
			return bad("a key or its name")
		}
		for _, w := range k.Watched {
			if !hex64.MatchString(w) {
				return bad("a watched key")
			}
			watched++
		}
	}
	for _, x := range r.Signed {
		if !hex64.MatchString(x.ID) || !hex64.MatchString(x.Key) {
			return bad("a signed event's id")
		}
	}
	for _, u := range r.Relays {
		if len(u) > 200 || !(strings.HasPrefix(u, "wss://") || strings.HasPrefix(u, "ws://")) ||
			strings.ContainsFunc(u, func(c rune) bool { return !unicode.IsPrint(c) }) {
			return bad("a relay address")
		}
	}
	if len(r.Keys) > maxKeys || watched > maxWatch || len(r.Signed) > maxSigned || len(r.Pending) > maxProofs || len(r.Relays) > maxRelays {
		return bad("more records than one device can share")
	}
	if err := r.checkRequests(); err != nil {
		return bad("%v", err)
	}
	for _, p := range r.Pending {
		if !hex64.MatchString(p.ID) {
			return bad("a proof's event id")
		}
		if err := CheckProof(p.ID, p.Proof); err != nil {
			return bad("the proof for %s…: %v", p.ID[:12], err)
		}
	}
	return nil
}

// Imported says what an import added.
type Imported struct {
	Device Device `json:"device"`
	Signed int    `json:"signed"` // events not known from that device before
	Proofs int    `json:"proofs"`
}

// Import merges another device's records from a file. It only adds: a
// later file can rename keys, but never withdraws a record.
func (s Store) Import(in io.Reader, now time.Time) (Imported, error) {
	return s.merge(in, now, "", "")
}

// ImportFrom is Import for records that came through cindertunnel from
// the My devices member via, named viaName there. A member speaks only
// for itself: once a device's records came from one member, no other
// can add to them.
func (s Store) ImportFrom(in io.Reader, now time.Time, via, viaName string) (Imported, error) {
	if via == "" {
		return Imported{}, Refused("the sender isn't known")
	}
	name, err := CleanName(viaName)
	if err != nil {
		name = "device " + via[:min(6, len(via))]
	}
	return s.merge(in, now, via, name)
}

func (s Store) merge(in io.Reader, now time.Time, via, viaName string) (Imported, error) {
	raw, err := io.ReadAll(io.LimitReader(in, MaxFile+1))
	if err != nil {
		return Imported{}, err
	}
	if len(raw) > MaxFile {
		return Imported{}, Refused("the file is too large to be persona records")
	}
	var r Records
	if err := json.Unmarshal(raw, &r); err != nil || r.Version == 0 {
		return Imported{}, Refused("this isn't a persona records file (persona devices export makes one)")
	}
	if err := r.check(); err != nil {
		return Imported{}, err
	}
	mu.Lock()
	defer mu.Unlock()
	self, err := s.self()
	if err != nil {
		return Imported{}, err
	}
	if r.Device.ID == self.ID {
		return Imported{}, Refused("these are this device's own records. Import them on another device " +
			"(if that one was set up by copying this persona folder, delete devices/self.json there first)")
	}
	file := s.path("from", r.Device.ID+".json")
	var k Known
	if err := read(file, &k); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Imported{}, err
	}
	if via != "" {
		if k.Via != "" && k.Via != via {
			return Imported{}, Refused(fmt.Sprintf("%s sent records for %s, which another of your devices sends. "+
				"If cindertunnel was set up again there, remove %s from this list first", viaName, k.Shown(), k.Name))
		}
		all, err := s.List()
		if err != nil {
			return Imported{}, err
		}
		n := 0
		for _, o := range all {
			if o.Via == via && o.ID != r.Device.ID {
				n++
			}
		}
		if n >= maxPerVia {
			return Imported{}, Refused(fmt.Sprintf("%s sent records for more than %d persona installations. Remove the old ones from this list first", viaName, maxPerVia))
		}
		k.Via, k.ViaName = via, viaName
	}
	out := Imported{Device: r.Device}
	newer := !r.Made.Before(k.Made)
	if newer {
		k.Device, k.Made, k.Relays, k.Requests, k.Declined = r.Device, r.Made, r.Relays, r.Requests, r.Declined
	}
	k.Received = now.UTC().Truncate(time.Second)
	k.Keys = mergeKeys(k.Keys, r.Keys, newer)
	have := map[string]bool{}
	for _, x := range k.Signed {
		have[x.ID] = true
	}
	for _, x := range r.Signed {
		if !have[x.ID] {
			have[x.ID] = true
			k.Signed = append(k.Signed, x)
			out.Signed++
		}
	}
	watched := 0
	for _, x := range k.Keys {
		watched += len(x.Watched)
	}
	if len(k.Signed) > maxSigned || len(k.Keys) > maxKeys || watched > maxWatch {
		return Imported{}, Refused("more records than one device can share")
	}
	stored, _ := filepath.Glob(filepath.Join(s.ProofDir(), "*.ots"))
	for _, p := range r.Pending {
		if len(stored)+out.Proofs >= maxStored {
			break // the device that made it still finishes it
		}
		added, err := ots.SaveShared(s.ProofDir(), ots.PendingProof(p))
		if err != nil {
			return Imported{}, err
		}
		if added {
			out.Proofs++
		}
	}
	return out, write(file, k)
}

func mergeKeys(have, in []Key, newer bool) []Key {
	for _, k := range in {
		i := slices.IndexFunc(have, func(h Key) bool { return h.Key == k.Key })
		if i < 0 {
			have = append(have, k)
			continue
		}
		if newer {
			have[i].Label = k.Label
		}
		for _, w := range k.Watched {
			if !slices.Contains(have[i].Watched, w) {
				have[i].Watched = append(have[i].Watched, w)
			}
		}
	}
	return have
}

// List is every device whose records were imported, by name.
func (s Store) List() ([]Known, error) {
	files, _ := filepath.Glob(s.path("from", "*.json"))
	out := []Known{}
	for _, f := range files {
		var k Known
		if err := read(f, &k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Forget removes a device's records, named by its name or id. Answers
// already given stay.
func (s Store) Forget(sel string) (Device, error) {
	mu.Lock()
	defer mu.Unlock()
	all, err := s.List()
	if err != nil {
		return Device{}, err
	}
	var hit []Device
	for _, k := range all {
		if k.Name == sel || (len(sel) >= 6 && strings.HasPrefix(k.ID, sel)) {
			hit = append(hit, k.Device)
		}
	}
	switch len(hit) {
	case 0:
		return Device{}, fmt.Errorf("devices: no records from %q here", sel)
	case 1:
		return hit[0], os.Remove(s.path("from", hit[0].ID+".json"))
	}
	return Device{}, fmt.Errorf("devices: %d devices match %q; give the id", len(hit), sel)
}

// The user's answers about a claim another device says it signed.
const (
	Mine    = "me"
	NotMine = "not-me"
)

// Snapshot is what the devices reported and the user answered, read
// once and used for lookups.
type Snapshot struct {
	Devices []Known
	by      map[string][]string // event id -> device names
	signer  map[string]said     // event id -> what the signer said
	answers map[string]string
}

// Load reads a Snapshot. With no devices folder it's empty.
func (s Store) Load() (Snapshot, error) {
	list, err := s.List()
	if err != nil {
		return Snapshot{}, err
	}
	sn := Snapshot{Devices: list, by: map[string][]string{}, answers: map[string]string{}}
	for _, k := range list {
		for _, x := range k.Signed {
			sn.by[x.ID] = append(sn.by[x.ID], k.Shown())
		}
	}
	if err := read(s.path("answers.json"), &sn.answers); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, err
	}
	if sn.signer, err = s.signerSaid(); err != nil {
		return Snapshot{}, err
	}
	return sn, nil
}

// Said is where event id was signed, and who says so: via names the
// signer (D007), or is "" when the devices themselves say it. Both are
// "" if nobody does. It's their word, not proof.
func (sn Snapshot) Said(id string) (device, via string) {
	if x, ok := sn.signer[id]; ok {
		return x.Device, x.Signer
	}
	return sn.By(id), ""
}

// By names the devices that say they signed event id, or "".
func (sn Snapshot) By(id string) string { return strings.Join(sn.by[id], ", ") }

// Answered is what the user said here about event id: Mine, NotMine or "".
func (sn Snapshot) Answered(id string) string { return sn.answers[id] }

// Confirmed adds the events the user said were theirs to known (what
// this computer signed), in place.
func (sn Snapshot) Confirmed(known map[string]bool) map[string]bool {
	for id, a := range sn.answers {
		if a == Mine {
			known[id] = true
		}
	}
	return known
}

// Watched is every key the devices hold or watch. They're worth
// watching here too, but never count as keys this device holds: a
// succession to one of them stays an alert.
func (sn Snapshot) Watched() []string {
	var out []string
	for _, d := range sn.Devices {
		for _, k := range d.Keys {
			for _, w := range append([]string{k.Key}, k.Watched...) {
				if !slices.Contains(out, w) {
					out = append(out, w)
				}
			}
		}
	}
	return out
}

// Answer records the user's answer about an event that some device, or
// the signer, says was signed on a device of theirs. id may be a prefix
// of 12 or more digits. An event nobody reported can't be answered away.
func (s Store) Answer(id, answer string) (string, error) {
	if answer != Mine && answer != NotMine {
		return "", errors.New("devices: answer me or not-me")
	}
	mu.Lock()
	defer mu.Unlock()
	sn, err := s.Load()
	if err != nil {
		return "", err
	}
	if len(id) < 12 {
		return "", errors.New("devices: give at least 12 digits of the event id")
	}
	var hit []string
	for x := range sn.by {
		if strings.HasPrefix(x, id) {
			hit = append(hit, x)
		}
	}
	for x := range sn.signer {
		if strings.HasPrefix(x, id) && !slices.Contains(hit, x) {
			hit = append(hit, x)
		}
	}
	if len(hit) == 0 {
		return "", errors.New("devices: none of your devices says it signed that event, so it stays a warning")
	}
	if len(hit) > 1 {
		return "", errors.New("devices: more than one event starts like that; give more digits")
	}
	sn.answers[hit[0]] = answer
	return hit[0], write(s.path("answers.json"), sn.answers)
}
