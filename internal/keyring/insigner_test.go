package keyring

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/signer"
)

func TestSignerKeys(t *testing.T) {
	r := Ring{Root: t.TempDir(), WorkFactor: 10}
	key := func() identity.Persona { p, _ := identity.New(); return p }
	mine, a, b, c, d := key(), key(), key(), key(), key()
	if _, err := r.Create(Main, []byte("pw"), keystore.NewRecord(mine)); err != nil {
		t.Fatal(err)
	}
	offered := []signer.Key{{PubKey: mine.PublicKey, Name: "Mine too"}, {PubKey: a.PublicKey, Name: "main"},
		{PubKey: b.PublicKey, Name: "Cinder Apps! (publisher)"}, {PubKey: c.PublicKey, Name: "cinder apps publisher"},
		{PubKey: d.PublicKey, Name: "Åäö 日本 " + strings.Repeat("x", 60)}}
	sync := func(offered []signer.Key) []Entry {
		t.Helper()
		all, err := r.List()
		if err != nil {
			t.Fatal(err)
		}
		added, err := r.SyncSigner(all, offered)
		if err != nil {
			t.Fatal(err)
		}
		return added
	}
	added := sync(offered)
	if len(added) != 4 {
		t.Fatalf("added %+v", added)
	}
	want := []string{"main-notevault", "cinder-apps-publisher", "cinder-apps-publisher-notevault", strings.Repeat("x", 32)}
	for i, e := range added {
		if e.Label != want[i] || !e.InSigner || !ValidLabel(e.Label) {
			t.Errorf("%q, want %q: %+v", e.Label, want[i], e)
		}
	}
	if again := sync(offered); len(again) != 0 {
		t.Fatalf("added twice: %+v", again)
	}
	e, err := r.Find(b.PublicKey)
	if err != nil || e.Label != "cinder-apps-publisher" || !e.InSigner {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err := r.Create(e.Label, []byte("pw"), keystore.NewRecord(key())); err == nil {
		t.Fatal("a key was made over one in the signer")
	}
	if _, err := r.Create("copy", []byte("pw"), keystore.NewRecord(b)); err == nil {
		t.Fatal("a second copy of a key in the signer")
	}

	// Off the list and back: the same name, and what was signed is known.
	dir := filepath.Join(filepath.Dir(e.Path), "ots")
	if err := ots.MarkSigned(dir, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if err := ForgetSigner(e); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Find(e.Label); err == nil {
		t.Fatal("still listed")
	}
	// Meanwhile another key by that name doesn't get its folder.
	other := key()
	if got := sync([]signer.Key{{PubKey: other.PublicKey, Name: "cinder apps publisher"}}); len(got) != 1 || got[0].Label == e.Label {
		t.Fatalf("%+v", got)
	}
	if got := sync(offered); len(got) != 1 || got[0].Label != e.Label || len(ots.Known(dir)) != 1 {
		t.Fatalf("%+v", got)
	}

	// Moving main: the marker takes over once the keystore is gone, and a
	// keystore wins while it's there.
	m, _ := r.Find(Main)
	if err := MoveToSigner(m, "Mine too"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.Path); !os.IsNotExist(err) {
		t.Fatal("the keystore stayed")
	}
	all, _ := r.List()
	if all[0].Label != Main || !all[0].InSigner || all[0].PubKey != mine.PublicKey {
		t.Fatalf("%+v", all[0])
	}
	if err := (keystore.FileStore{Path: m.Path, WorkFactor: 10}).Create([]byte("pw"), keystore.NewRecord(mine)); err != nil {
		t.Fatal(err)
	}
	if _, ok := SignerKey(m.Path); ok {
		t.Fatal("the marker won over a keystore")
	}
	if ForgetSigner(m) == nil {
		t.Fatal("forgot a key kept here")
	}
}

// Several keys in one entry of the signer: each is called what the user
// called it, not cut-off pieces of both names.
func TestSignerLabels(t *testing.T) {
	r := Ring{Root: t.TempDir()}
	for _, c := range []struct{ name, want string }{
		{"Test1", "test1"},
		{"Test1 / Test2", "test2"},
		{"Persona Test Identities / Test3", "test3"},
		{"Other / Test3", "other-test3"},
		{"Other / test3", "test3-notevault"},
		{"OTHER / TEST3", "test3-notevault2"},
		{"Cinderapps / Main", "cinderapps-main"},
		{"main", "main-notevault"},
		{"Me / ", "me"},
		{"???", "key"},
		{"An entry with quite a long name", "an-entry-with-quite-a-long-name"},
		{"An entry with quite a long name", "an-entry-with-quite-a-notevault"},
	} {
		p, _ := identity.New()
		e, err := r.AddSigner(InSigner{PubKey: p.PublicKey, Name: c.name}, "notevault")
		if err != nil || e.Label != c.want {
			t.Errorf("%q: %q %v, want %q", c.name, e.Label, err, c.want)
		}
	}
}
