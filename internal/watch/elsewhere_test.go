package watch

import (
	"context"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
)

func TestSignedElsewhere(t *testing.T) {
	k, _ := identity.New()
	other, _ := identity.New()
	mk := func(v string) *nostr.Event {
		e, err := attestation.New(k, other.PublicKey, "network.solemn.test.x", v, "x")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	mine1, mine2, theirs, pending := mk("1"), mk("2"), mk("3"), mk("4")
	evs := []*nostr.Event{mine1, mine2, theirs, pending}
	authored := func(context.Context, string) ([]*nostr.Event, error) { return evs, nil }
	known := map[string]bool{mine1.ID: true, mine2.ID: true}
	hs := map[string]int64{mine1.ID: 100, mine2.ID: 150, theirs.ID: 120}
	heights := func(_ context.Context, ids []string) (map[string]int64, error) { return hs, nil }

	got, err := SignedElsewhere(context.Background(), authored, []string{k.PublicKey}, known, heights, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Foreign) != 2 || got.LastKnown != 150 || got.Suggest != 120 {
		t.Fatalf("%+v", got)
	}

	// Only an unproven foreign claim: the block after your last one.
	delete(hs, theirs.ID)
	got, _ = SignedElsewhere(context.Background(), authored, []string{k.PublicKey}, known, heights, nil)
	if got.Suggest != 151 {
		t.Fatalf("suggest %d", got.Suggest)
	}

	// Nothing foreign: still the block after your last one.
	evs = []*nostr.Event{mine1, mine2}
	got, _ = SignedElsewhere(context.Background(), authored, []string{k.PublicKey}, known, heights, nil)
	if len(got.Foreign) != 0 || got.Suggest != 151 {
		t.Fatalf("%+v", got)
	}

	// Another key's events returned by a relay that doesn't filter are skipped.
	if got, _ := SignedElsewhere(context.Background(), authored, []string{other.PublicKey}, nil, heights, nil); len(got.Foreign) != 0 {
		t.Fatalf("%+v", got)
	}
}
