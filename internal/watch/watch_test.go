package watch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/relays/relaytest"
	"github.com/lnd3/persona/internal/revocation"
)

type src []*nostr.Event

func (s src) About(context.Context, string) ([]*nostr.Event, error) { return s, nil } // a relay may return anything

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestCheckSortsYoursFromAlerts(t *testing.T) {
	old, next, thief := must(identity.New()), must(identity.New()), must(identity.New())
	other := must(identity.New())
	mineRev := must(revocation.NewSelfRevoke(old, next.PublicKey, revocation.ReasonRetired))
	mineAcc := must(revocation.NewSuccessorAccept(next, old.PublicKey))
	thiefRev := must(revocation.NewSelfRevoke(old, thief.PublicKey, revocation.ReasonCompromised))
	thiefAcc := must(revocation.NewSuccessorAccept(thief, old.PublicKey))
	bareRev := must(revocation.NewSelfRevoke(old, "", revocation.ReasonLost)) // revoke with no successor: not ours
	aboutOther := must(revocation.NewSelfRevoke(other, thief.PublicKey, revocation.ReasonLost))
	unrelated := must(attestation.New(thief, old.PublicKey, "example.claim", "x", ""))
	forged := *thiefRev
	forged.Content = "changed"

	rep, err := Check(context.Background(), src{mineRev, mineAcc, thiefRev, thiefAcc, bareRev, aboutOther, unrelated, &forged},
		[]string{old.PublicKey, next.PublicKey}, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	mine := map[string]bool{}
	for _, f := range rep.Findings {
		mine[f.EventID] = f.Mine
	}
	want := map[string]bool{mineRev.ID: true, mineAcc.ID: true, thiefRev.ID: false, thiefAcc.ID: false, bareRev.ID: false}
	if len(mine) != len(want) {
		t.Fatalf("findings %v, want %v", mine, want)
	}
	for id, m := range want {
		if got, ok := mine[id]; !ok || got != m {
			t.Errorf("%s: mine=%v present=%v, want mine=%v", id[:8], got, ok, m)
		}
	}
	if rep.Alerts() != 3 || len(rep.AlertIDs()) != 3 {
		t.Fatalf("alerts %d", rep.Alerts())
	}
}

func TestSaveKeysOnlyGrows(t *testing.T) {
	ks := t.TempDir() + "/keystore.age"
	if k, err := Keys(ks); err != nil || len(k) != 0 {
		t.Fatal(k, err)
	}
	if err := SaveKeys(ks, "a"); err != nil {
		t.Fatal(err)
	}
	if err := SaveKeys(ks, "b", "a"); err != nil {
		t.Fatal(err)
	}
	if err := SaveKeys(ks, "b", "c"); err != nil {
		t.Fatal(err)
	}
	k, _ := Keys(ks)
	if len(k) != 3 || k[0] != "a" || k[1] != "b" || k[2] != "c" || Current(ks) != "b" {
		t.Fatalf("keys %v current %q", k, Current(ks))
	}
}

// A relay that doesn't answer is named in the report: what only it holds
// wasn't seen.
func TestMissingRelay(t *testing.T) {
	good, bad := relaytest.Start(t), relaytest.Start(t)
	bad.Deny("blocked: no")
	src := revocation.RelaySource{URLs: []string{good.URL, bad.URL}}
	rep, err := Check(context.Background(), src, []string{strings.Repeat("ab", 32), strings.Repeat("cd", 32)}, time.Now())
	if err != nil || len(rep.Missing) != 1 || rep.Missing[0] != bad.URL {
		t.Fatalf("%v %q", err, rep.Missing)
	}
}
