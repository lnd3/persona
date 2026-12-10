package main

import (
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/release"
)

func TestResignValue(t *testing.T) {
	old, _ := identity.New()
	creator, _ := identity.New()
	v := func(h string) release.Value {
		return release.Value{App: "persona", Tag: "v1", Commit: strings.Repeat("a", 40), Artifacts: map[string]string{"x": strings.Repeat(h, 64)}}
	}
	sign := func(val release.Value) *nostr.Event {
		e, err := release.NewFor(old, creator.PublicKey, val)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	mine, theirs := sign(v("1")), sign(v("2"))
	evs := []*nostr.Event{mine, theirs}

	got, elsewhere, why := resignValue(evs, old.PublicKey, creator.PublicKey, "persona", "v1", map[string]bool{mine.ID: true})
	if why != "" || elsewhere != 1 || got.Artifacts["x"] != strings.Repeat("1", 64) {
		t.Fatalf("got %+v %d %q", got, elsewhere, why)
	}
	// Nothing signed here: never copy the other one (it may be the thief's).
	if _, _, why := resignValue(evs, old.PublicKey, creator.PublicKey, "persona", "v1", nil); !strings.Contains(why, "none signed on this computer") {
		t.Fatalf("why %q", why)
	}
	// Two different versions signed here: refuse.
	if _, _, why := resignValue(evs, old.PublicKey, creator.PublicKey, "persona", "v1", map[string]bool{mine.ID: true, theirs.ID: true}); !strings.Contains(why, "different versions") {
		t.Fatalf("why %q", why)
	}
	if _, _, why := resignValue(evs, old.PublicKey, creator.PublicKey, "persona", "v2", nil); why != "no release claim by that key found" {
		t.Fatalf("why %q", why)
	}
}
