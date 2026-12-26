package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/keystore"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/relays/relaytest"
	"github.com/lnd3/persona/internal/revocation"
)

// A build machine gets its own key and a grant from the identity on the
// desktop, with nothing but the records file going back and forth.
func TestDevicesAskForAGrant(t *testing.T) {
	cal := httptest.NewServer(http.NotFoundHandler()) // no timestamps: only a warning
	defer cal.Close()
	was := ots.Calendars
	ots.Calendars = []string{cal.URL}
	defer func() { ots.Calendars = was }()
	relay := relaytest.Start(t)
	setup := func(label string) (map[string]string, identity.Persona) {
		dir, p := t.TempDir(), mustID(t)
		ring := keyring.Ring{Root: dir, WorkFactor: 10}
		for _, l := range []string{"main", label} {
			rec := p
			if l == "main" {
				rec = mustID(t)
			}
			if _, err := ring.Create(l, []byte("pass"), keystore.NewRecord(rec)); err != nil {
				t.Fatal(err)
			}
		}
		// PERSONA_AS must not decide which key signs.
		return map[string]string{"PERSONA_KEYSTORE": filepath.Join(dir, "keystore.age"), "PERSONA_RELAYS": relay.URL, "PERSONA_AS": "main"}, p
	}
	desk, identityKey := setup("cinderapps")
	build, buildKey := setup("builds")
	fails := func(env map[string]string, want string, args ...string) {
		t.Helper()
		if out, errOut, err := ringRun(t, env, "pass\n", append([]string{"devices"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: %v\n%s%s", args, err, out, errOut)
		}
	}
	run := func(env map[string]string, stdin string, args ...string) string {
		t.Helper()
		out, errOut, err := ringRun(t, env, stdin, append([]string{"devices"}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, out, errOut)
		}
		return out
	}
	send := func(from, to map[string]string) { run(to, run(from, "", "export"), "import", "-") }
	ask := []string{"ask", "builds", "--from", "cinderapps", "--can", "org.cinderapps.hearth.software.release:app=persona", "--days", "30"}

	run(desk, "", "name", "desktop")
	run(build, "", "name", "buildbox")
	fails(build, "none of your other devices", ask...)
	send(desk, build)
	fails(build, "usage", "ask", "builds")
	fails(build, "is on this computer", "ask", "builds", "--from", npubOf(mainKeyOf(t, build)), "--can", "org.example.a")
	id := strings.TrimSpace(run(build, "", ask...))
	fails(build, "still waiting", "accept")
	if out := run(build, "", "asks"); !strings.Contains(out, "cinderapps on desktop") || !strings.Contains(out, npubOf(buildKey.PublicKey)) {
		t.Fatal(out)
	}
	send(build, desk)
	if out := run(desk, "", "asks"); !strings.Contains(out, "buildbox asks cinderapps") || !strings.Contains(out, npubOf(buildKey.PublicKey)) ||
		!strings.Contains(out, "app=persona") || !strings.Contains(out, "30 days") {
		t.Fatal(out)
	}
	fails(desk, "no open request", "give", id[:4])
	if relay.Len() != 0 {
		t.Fatal("something was published before the user gave it")
	}
	run(desk, "pass\n", "give", id[:8])
	fails(desk, "no open request", "give", id[:8])
	if out := run(build, "pass\n", "accept"); !strings.Contains(out, "builds holds its grant") {
		t.Fatal(out)
	}
	list, err := grant.List(context.Background(), revocation.RelaySource{URLs: []string{relay.URL}}, buildKey.PublicKey, time.Now())
	if err != nil || len(list) != 1 || !list[0].Active() || list[0].Grantor != identityKey.PublicKey {
		t.Fatalf("%+v %v", list, err)
	}
	if out := run(build, "", "asks"); !strings.Contains(out, "No open requests") {
		t.Fatal(out)
	}

	// Declined on the desktop, and the build machine says so.
	id = strings.TrimSpace(run(build, "", append(ask, "--label", "again")...))
	send(build, desk)
	run(desk, "", "decline", id)
	time.Sleep(1100 * time.Millisecond) // records are dated to the second
	send(desk, build)
	if out := run(build, "", "asks"); !strings.Contains(out, "desktop says you declined") {
		t.Fatal(out)
	}
	run(build, "", "unask", id[:8])
	fails(build, "no open request", "unask", id[:8])
}

func mainKeyOf(t *testing.T, env map[string]string) string {
	all, err := keyring.Ring{Root: filepath.Dir(env["PERSONA_KEYSTORE"])}.List()
	if err != nil {
		t.Fatal(err)
	}
	return all[0].PubKey
}
