package relays_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/relays/relaytest"
)

func event(t *testing.T, content string) *nostr.Event {
	t.Helper()
	e := &nostr.Event{Kind: 3300, CreatedAt: nostr.Now(), Content: content}
	if err := e.Sign(nostr.GeneratePrivateKey()); err != nil {
		t.Fatal(err)
	}
	return e
}

// Reads merge across relays; a relay that's down doesn't stop them,
// but every relay down is an error, never an empty answer.
func TestFetchSeveral(t *testing.T) {
	a, b := relaytest.Start(t), relaytest.Start(t)
	e1, e2 := event(t, "on a"), event(t, "on b")
	a.Add(e1)
	b.Add(e2, e1)
	down := "ws://127.0.0.1:1"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	got, err := relays.Fetch(ctx, nostr.Filter{Kinds: []int{3300}}, []string{a.URL, down, b.URL})
	if err != nil || len(got.Events) != 2 || got.Results[1].Err == nil {
		t.Fatalf("merge: %v %d events %+v", err, len(got.Events), got.Results)
	}
	if _, err := relays.Fetch(ctx, nostr.Filter{Kinds: []int{3300}}, []string{down, "ws://127.0.0.1:2"}); !errors.Is(err, relays.ErrNoRelay) {
		t.Fatalf("all down: %v", err)
	}
}

// A relay that accepts TCP and never answers costs ConnectTimeout once;
// later queries in the same run skip it.
func TestBlackholeSkipped(t *testing.T) {
	old, oldRetry := relays.ConnectTimeout, relays.RetryAfter
	relays.ConnectTimeout, relays.RetryAfter = 300*time.Millisecond, time.Minute
	t.Cleanup(func() { relays.ConnectTimeout, relays.RetryAfter = old, oldRetry })
	ok := relaytest.Start(t)
	ok.Add(event(t, "x"))
	hole := relaytest.Blackhole(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	got, err := relays.Fetch(ctx, nostr.Filter{Kinds: []int{3300}}, []string{hole, ok.URL})
	if err != nil || len(got.Events) != 1 || time.Since(start) > 3*time.Second {
		t.Fatalf("first: %v %d events in %v", err, len(got.Events), time.Since(start))
	}
	start = time.Now()
	for range 5 {
		if _, err := relays.Fetch(ctx, nostr.Filter{Kinds: []int{3300}}, []string{hole, ok.URL}); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 250*time.Millisecond {
		t.Fatalf("the blackholed relay was retried: 5 queries took %v", d)
	}
}

// Publishing succeeds when one relay takes the event and reports the
// others; nobody taking it is ErrNoRelay.
func TestPublishSeveral(t *testing.T) {
	a, no := relaytest.Start(t), relaytest.Start(t)
	no.Refuse = true
	e := event(t, "publish me")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := relays.Publish(ctx, e, []string{a.URL, no.URL})
	if err != nil || relays.Accepted(res) != 1 || res[1].Err == nil || !a.Has(e.ID) || no.Has(e.ID) {
		t.Fatalf("%v %+v", err, res)
	}
	// A second publish reuses the connection rather than opening one.
	if _, err := relays.Publish(ctx, event(t, "again"), []string{a.URL}); err != nil || a.Len() != 2 {
		t.Fatalf("again: %v, %d events", err, a.Len())
	}
	if _, err := relays.Publish(ctx, event(t, "nobody"), []string{no.URL}); !errors.Is(err, relays.ErrNoRelay) {
		t.Fatalf("refused everywhere: %v", err)
	}
	bad := event(t, "tampered")
	bad.Content = "changed"
	if _, err := relays.Publish(ctx, bad, []string{a.URL}); err == nil {
		t.Fatal("published an event that doesn't verify")
	}
}

func TestParse(t *testing.T) {
	got := relays.Parse(" wss://a, wss://b\twss://a,,wss://c ")
	if len(got) != 3 || got[0] != "wss://a" || got[2] != "wss://c" {
		t.Fatalf("%q", got)
	}
	if relays.Parse("  ") != nil {
		t.Fatal("blank should be none")
	}
}
