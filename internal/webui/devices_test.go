package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/devices"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/revocation"
	"github.com/lnd3/persona/internal/tunnel/tunneltest"
)

// laptopFile is another device's records: it says it signed ids, and
// holds key.
func laptopFile(key string, ids ...string) string {
	r := devices.Records{Version: devices.Version, Device: devices.Device{ID: strings.Repeat("ab", 16), Name: "laptop"},
		Keys: []devices.Key{{Key: key, Label: "main"}}}
	for _, id := range ids {
		r.Signed = append(r.Signed, devices.Signed{ID: id, Key: key})
	}
	b, _ := json.Marshal(r)
	return string(b)
}

// A grant made on the owner's laptop stays a warning when the laptop
// says so, and goes only when the user says it was them.
func TestDeviceRecordsNeverSilence(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	me := e.s.actingKey(context.Background()).Persona
	other, _ := identity.New()
	mk := func(can string) string {
		g, err := grant.NewGrant(me, other.PublicKey, grant.Value{Capabilities: []grant.Capability{{Can: can}},
			NotBefore: e.now.Unix(), NotAfter: e.now.Unix() + 86400})
		if err != nil {
			t.Fatal(err)
		}
		e.src.publish(context.Background(), g)
		return g.ID
	}
	mine, theirs, unreported := mk("org.example.a"), mk("org.example.b"), mk("org.example.c")
	e.s.Check(context.Background())
	e.post("/api/devices/import", laptopFile(me.PublicKey, mine, theirs), 200)

	foreign := func() map[string]foreignView {
		out := map[string]foreignView{}
		for _, f := range e.state().Foreign {
			out[f.EventID] = f
		}
		return out
	}
	f := foreign()
	if len(f) != 3 || f[mine].Device != "laptop" || f[theirs].Device != "laptop" || f[unreported].Device != "" {
		t.Fatalf("after import: %+v", f)
	}
	e.post("/api/devices/answer", `{"id":"`+unreported+`","answer":"me"}`, 400)
	e.post("/api/devices/answer", `{"id":"`+mine+`","answer":"me"}`, 200)
	e.post("/api/devices/answer", `{"id":"`+theirs+`","answer":"not-me"}`, 200)
	e.s.Check(context.Background())
	f = foreign()
	if len(f) != 2 || f[theirs].Answer != devices.NotMine || f[unreported].EventID == "" {
		t.Fatalf("after answers: %+v", f)
	}
	// One notification for the three; answering doesn't notify again.
	if len(e.foreign) != 1 {
		t.Fatalf("notified %v", e.foreign)
	}
	// Nothing imported counts as signed on this computer.
	for _, en := range e.s.entries() {
		if k := ots.Known(otsDir(en)); len(k) != 0 {
			t.Fatalf("known here: %v", k)
		}
	}
}

// A hacked laptop lists the thief's key as its own: a succession to that
// key must stay an alert.
func TestDeviceKeysAreNotOurs(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	me := e.s.actingKey(context.Background()).Persona
	thief, _ := identity.New()
	v, _ := json.Marshal(map[string]string{"successor": thief.PublicKey, "reason": "retired"})
	rev, err := attestation.New(me, me.PublicKey, revocation.RevokeClaimType, string(v), "")
	if err != nil {
		t.Fatal(err)
	}
	e.src.publish(context.Background(), rev)
	e.post("/api/devices/import", laptopFile(thief.PublicKey, rev.ID), 200)
	e.s.Check(context.Background())
	st := e.state()
	if st.Report == nil || st.Report.Alerts != 1 || len(e.alerts) != 1 {
		t.Fatalf("the alert went away: %+v", st.Report)
	}
	if st.Report.Findings[0].Device != "laptop" {
		t.Fatalf("the finding doesn't name the device: %+v", st.Report.Findings)
	}
}

func TestDevicesExportImportOverHTTP(t *testing.T) {
	e, d := newEnv(t), newEnv(t)
	e.login()
	d.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	e.post("/api/devices/name", `{"name":"laptop"}`, 200)
	e.post("/api/devices/name", `{"name":"`+strings.Repeat("x", 41)+`"}`, 400)
	w := e.do(http.MethodGet, "/api/devices/export", "", nil)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", w.Code, w.Header())
	}
	if strings.Contains(w.Body.String(), e.s.actingKey(context.Background()).Persona.PrivateKey) {
		t.Fatal("the export has the private key")
	}
	d.post("/api/devices/import", w.Body.String(), 200)
	d.post("/api/devices/import", `{"nope":1}`, 400)
	// More than an ordinary request may carry.
	d.post("/api/devices/import", strings.Replace(w.Body.String(), "{", "{"+strings.Repeat(" ", 2*maxBody), 1), 200)
	got := d.do(http.MethodGet, "/api/devices", "", nil).Body.String()
	if !strings.Contains(got, `"name":"laptop"`) || !strings.Contains(got, npub(e.s.actingKey(context.Background()).Persona.PublicKey)) {
		t.Fatal(got)
	}
	d.post("/api/devices/forget", `{"id":"laptop"}`, 200)
	if l, _ := filepath.Glob(filepath.Join(d.s.ring().Root, "devices", "from", "*")); len(l) != 0 {
		t.Fatal("not forgotten")
	}
	// Needs a session like everything else.
	d.cookie = nil
	if w := d.do(http.MethodGet, "/api/devices/export", "", nil); w.Code != 403 {
		t.Fatalf("export without a session: %d", w.Code)
	}
}

// Sharing through cindertunnel over the page's API: the laptop's records
// arrive by themselves, name it on the warning, and still settle nothing.
func TestShareOverHTTP(t *testing.T) {
	e := newEnv(t)
	_, pcs := tunneltest.New(t, func() time.Time { return e.now }, "Desktop", "Laptop")
	pcs[0].Licensed = true
	e.s.sharer.URL = pcs[0].URL
	e.login()
	e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	me := e.s.actingKey(context.Background()).Persona
	other, _ := identity.New()
	g, err := grant.NewGrant(me, other.PublicKey, grant.Value{Capabilities: []grant.Capability{{Can: "org.example.a"}},
		NotBefore: e.now.Unix(), NotAfter: e.now.Unix() + 86400})
	if err != nil {
		t.Fatal(err)
	}
	e.src.publish(context.Background(), g)
	e.s.Check(context.Background())

	status := func() devices.Status {
		t.Helper()
		w := e.do(http.MethodGet, "/api/devices/share", "", nil)
		if strings.Contains(w.Body.String(), "token") {
			t.Fatal("the token reached the page")
		}
		var st devices.Status
		if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	e.post("/api/devices/share", `{"do":"dance"}`, 400)
	e.post("/api/devices/share", `{"do":"on","host":true}`, 200)
	for i := 0; !status().On || status().Asking; i++ {
		if i > 200 {
			t.Fatalf("never on: %+v", status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	pcs[1].Put(pcs[0], []byte(laptopFile(me.PublicKey, g.ID)))
	if err := e.s.sharer.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := e.state().Foreign
	if len(f) != 1 || f[0].Device != "laptop" || f[0].Answer != "" {
		t.Fatalf("the warning: %+v", f)
	}
	// "Share now" sends again what the laptop's cindertunnel took.
	n := pcs[0].SentItems()
	e.post("/api/devices/share", `{"do":"now"}`, 200)
	if err := e.s.sharer.Round(context.Background()); err != nil || pcs[0].SentItems() != n+2 {
		t.Fatalf("%v; sent %d items, want records and an ask", err, pcs[0].SentItems()-n)
	}
	e.post("/api/devices/leave-out", `{"label":"nobody"}`, 400)
	e.post("/api/devices/leave-out", `{"label":"main","shared":"no"}`, 200)
	if w := e.do(http.MethodGet, "/api/devices/export", "", nil); strings.Contains(w.Body.String(), me.PublicKey) {
		t.Fatal("the file has a key that was left out")
	}
	e.post("/api/devices/share", `{"do":"off"}`, 200)
	if status().On {
		t.Fatal("still on")
	}
}
