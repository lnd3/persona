package devices

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/watch"
)

var now = time.Unix(1_800_000_000, 0)

// pendingProof is a proof for id waiting at calendar, as Stamp makes it.
func pendingProof(id, calendar string) []byte {
	b, _ := hex.DecodeString("004f70656e54696d657374616d7073000050726f6f6600bf89e2e884e89294" + "01" + "08" + id + "0083dfe30d2ef90c8e")
	return append(append(b, byte(len(calendar)+1), byte(len(calendar))), calendar...)
}

func id(c string) string { return strings.Repeat(c, 64) }

// laptop is a persona folder with one key that signed two events, one
// still waiting for its timestamp.
func laptop(t *testing.T) (Store, keyring.Ring, string) {
	t.Helper()
	r := keyring.Ring{Root: t.TempDir(), WorkFactor: 10}
	p, _ := identity.New()
	e, err := r.Create("builds", []byte("secret words"), keystore.NewRecord(p))
	if err != nil {
		t.Fatal(err)
	}
	if err := watch.SaveKeys(e.Path, p.PublicKey, id("9")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(e.Path), "ots")
	if err := ots.MarkSigned(dir, id("a")); err != nil {
		t.Fatal(err)
	}
	if err := ots.Save(dir, &nostr.Event{ID: id("b"), Kind: 3300}, pendingProof(id("b"), ots.Calendars[0])); err != nil {
		t.Fatal(err)
	}
	s := Store{Root: r.Root}
	if _, err := s.SetName("laptop"); err != nil {
		t.Fatal(err)
	}
	return s, r, p.PublicKey
}

func export(t *testing.T, s Store, r keyring.Ring, at time.Time) []byte {
	t.Helper()
	all, _ := r.List()
	rec, err := s.Export(all, []string{"wss://relay.example"}, at)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rec)
	return raw
}

func TestShareAndAnswer(t *testing.T) {
	lap, ring, key := laptop(t)
	file := export(t, lap, ring, now)
	desk := Store{Root: t.TempDir()}
	got, err := desk.Import(bytes.NewReader(file), now)
	if err != nil || got.Device.Name != "laptop" || got.Signed != 2 || got.Proofs != 1 {
		t.Fatalf("import: %+v %v", got, err)
	}
	// Again: nothing new, nothing lost.
	if got, err = desk.Import(bytes.NewReader(file), now); err != nil || got.Signed != 0 || got.Proofs != 0 {
		t.Fatalf("second import: %+v %v", got, err)
	}
	sn, err := desk.Load()
	if err != nil {
		t.Fatal(err)
	}
	if sn.By(id("a")) != "laptop" || sn.By(id("c")) != "" {
		t.Fatalf("by: %q %q", sn.By(id("a")), sn.By(id("c")))
	}
	if w := sn.Watched(); len(w) != 2 || w[0] != key || w[1] != id("9") {
		t.Fatalf("watched %v", w)
	}
	// The report alone settles nothing; the answer does, and only for an
	// event a device reported.
	if k := sn.Confirmed(map[string]bool{}); len(k) != 0 {
		t.Fatalf("a device's word counted: %v", k)
	}
	if _, err := desk.Answer(id("c"), Mine); err == nil {
		t.Fatal("answered away an event no device reported")
	}
	if _, err := desk.Answer(id("a")[:12], Mine); err != nil {
		t.Fatal(err)
	}
	if _, err := desk.Answer(id("b"), NotMine); err != nil {
		t.Fatal(err)
	}
	sn, _ = desk.Load()
	if k := sn.Confirmed(map[string]bool{}); !k[id("a")] || k[id("b")] {
		t.Fatalf("confirmed %v", k)
	}
	// The laptop refuses its own file.
	if _, err := lap.Import(bytes.NewReader(file), now); err == nil {
		t.Fatal("imported its own records")
	}
	// Answers outlive the records; the warning about others returns.
	if _, err := desk.Forget("laptop"); err != nil {
		t.Fatal(err)
	}
	sn, _ = desk.Load()
	if len(sn.Devices) != 0 || sn.Answered(id("a")) != Mine {
		t.Fatalf("after forget: %+v", sn)
	}
}

// An older file read later adds records but doesn't bring old names back.
func TestOlderFileDoesntRename(t *testing.T) {
	lap, ring, _ := laptop(t)
	old := export(t, lap, ring, now)
	lap.SetName("travel laptop")
	fresh := export(t, lap, ring, now.Add(time.Hour))
	desk := Store{Root: t.TempDir()}
	for _, f := range [][]byte{fresh, old} {
		if _, err := desk.Import(bytes.NewReader(f), now); err != nil {
			t.Fatal(err)
		}
	}
	if l, _ := desk.List(); len(l) != 1 || l[0].Name != "travel laptop" {
		t.Fatalf("%+v", l)
	}
}

func TestExportHasNoSecrets(t *testing.T) {
	lap, ring, _ := laptop(t)
	all, _ := ring.List()
	rec, err := ring.Store(all[0]).Unlock([]byte("secret words"))
	if err != nil {
		t.Fatal(err)
	}
	raw := string(export(t, lap, ring, now))
	nsec, _ := rec.Persona.Nsec()
	if strings.Contains(raw, rec.Persona.PrivateKey) || strings.Contains(raw, nsec) || strings.Contains(raw, "AGE ENCRYPTED") || strings.Contains(raw, "age-encryption") {
		t.Fatal("the export carries key material")
	}
}

// What a hacked device might send: refused whole, nothing stored.
func TestImportRefuses(t *testing.T) {
	lap, ring, _ := laptop(t)
	good := export(t, lap, ring, now)
	for name, change := range map[string]func(*Records){
		"newer version":      func(r *Records) { r.Version = 2 },
		"path as id":         func(r *Records) { r.Device.ID = "../../keystore" },
		"terminal escape":    func(r *Records) { r.Device.Name = "a\x1b[2Jb" },
		"right-to-left name": func(r *Records) { r.Device.Name = "a\u202eb" },
		"bad key name":       func(r *Records) { r.Keys[0].Label = "../x" },
		"bad event id":       func(r *Records) { r.Signed[0].ID = "zz" },
		"proof path":         func(r *Records) { r.Pending[0].ID = "../../../x" },
		"proof for another":  func(r *Records) { r.Pending[0].ID = id("d") },
		"unknown calendar":   func(r *Records) { r.Pending[0].Proof = pendingProof(id("b"), "http://127.0.0.1:8097") },
		"garbage proof":      func(r *Records) { r.Pending[0].Proof = []byte("x") },
		"relay not a relay":  func(r *Records) { r.Relays = []string{"javascript:alert(1)"} },
		"too many watch keys": func(r *Records) {
			r.Keys[0].Watched = make([]string, 0)
			for range maxWatch + 1 {
				r.Keys[0].Watched = append(r.Keys[0].Watched, id("1"))
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			var r Records
			if err := json.Unmarshal(good, &r); err != nil {
				t.Fatal(err)
			}
			change(&r)
			raw, _ := json.Marshal(r)
			desk := Store{Root: t.TempDir()}
			if got, err := desk.Import(bytes.NewReader(raw), now); err == nil {
				t.Fatalf("accepted: %+v", got)
			}
			if l, _ := desk.List(); len(l) != 0 {
				t.Fatal("stored something")
			}
			if _, err := os.Stat(desk.ProofDir()); err == nil {
				t.Fatal("stored a proof")
			}
		})
	}
	desk := Store{Root: t.TempDir()}
	for _, in := range []string{"", "not json", "{}", "[]"} {
		if _, err := desk.Import(strings.NewReader(in), now); err == nil {
			t.Fatalf("accepted %q", in)
		}
	}
}

// Another device's proof is left to that device for a day, then tried.
func TestSharedProofsWait(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(404) // not in a block yet
	}))
	defer srv.Close()
	was := ots.Calendars
	ots.Calendars = []string{srv.URL}
	defer func() { ots.Calendars = was }()

	lap, ring, _ := laptop(t)
	desk := Store{Root: t.TempDir()}
	if _, err := desk.Import(bytes.NewReader(export(t, lap, ring, now)), now); err != nil {
		t.Fatal(err)
	}
	publish := func(context.Context, *nostr.Event) error { return nil }
	try := func() []ots.Upgraded {
		res, err := ots.UpgradeOlder(context.Background(), desk.ProofDir(), time.Now().Add(-ProofWait), time.Second, publish)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := try(); len(res) != 0 || asked != 0 {
		t.Fatalf("touched a fresh proof: %+v", res)
	}
	old := time.Now().Add(-2 * ProofWait)
	if err := os.Chtimes(filepath.Join(desk.ProofDir(), id("b")+".ots"), old, old); err != nil {
		t.Fatal(err)
	}
	if res := try(); len(res) != 1 || res[0].Err != nil || asked != 1 {
		t.Fatalf("an old proof wasn't tried: %+v, asked %d", res, asked)
	}
}
