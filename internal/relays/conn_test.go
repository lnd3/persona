package relays_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/relays/relaytest"
)

var all = nostr.Filter{Kinds: []int{3300}}

func quick(t *testing.T, query, refused, settled time.Duration) context.Context {
	t.Helper()
	q, r, s := relays.QueryTimeout, relays.RefusedFor, relays.Settled
	relays.QueryTimeout, relays.RefusedFor, relays.Settled = query, refused, settled
	t.Cleanup(func() { relays.QueryTimeout, relays.RefusedFor, relays.Settled = q, r, s })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// Many lookups at once share one connection and a few places on it.
func TestOneConnectionFewQueries(t *testing.T) {
	ctx := quick(t, 5*time.Second, time.Minute, time.Minute)
	r := relaytest.Start(t)
	r.Add(event(t, "x"))
	r.Delay(20 * time.Millisecond)
	var wg sync.WaitGroup
	for range 18 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, err := relays.Fetch(ctx, all, []string{r.URL}); err != nil || len(got.Events) != 1 {
				t.Errorf("%v, %d events", err, len(got.Events))
			}
		}()
	}
	wg.Wait()
	if conns, asked, most := r.Counts(); conns != 1 || asked != 18 || most > relays.MaxQueries || most < 2 {
		t.Fatalf("%d connections, %d queries, %d at once", conns, asked, most)
	}
}

// However a relay leaves a query unanswered, it's an error and never "no
// events", the other relays' answers stand, Track names it, and it isn't
// asked again for a while.
func TestUnansweredIsNotEmpty(t *testing.T) {
	for _, how := range []string{"blocked: go away", "rate-limited: slow down", relaytest.Silence, relaytest.HangUp, relaytest.Shout} {
		t.Run(how, func(t *testing.T) {
			ctx := quick(t, 300*time.Millisecond, 700*time.Millisecond, time.Minute)
			octx, outer := relays.Track(ctx)
			tctx, missing := relays.Track(octx)
			bad, good := relaytest.Start(t), relaytest.Start(t)
			good.Add(event(t, "x"))
			bad.Deny(how)
			if _, err := relays.Fetch(ctx, all, []string{bad.URL}); !errors.Is(err, relays.ErrNoRelay) {
				t.Fatalf("alone: %v", err)
			}
			got, err := relays.Fetch(tctx, all, []string{bad.URL, good.URL})
			if err != nil || len(got.Events) != 1 || got.Results[0].Err == nil {
				t.Fatalf("beside one that answers: %v %+v", err, got)
			}
			for _, m := range []*relays.Missing{missing, outer} {
				if u := m.Relays(); len(u) != 1 || u[0] != bad.URL {
					t.Fatalf("missing: %q", u)
				}
			}
			conns, asked, _ := bad.Counts()
			if conns != 1 || asked != 1 {
				t.Fatalf("asked again at once: %d connections, %d queries", conns, asked)
			}
			bad.Deny("")
			time.Sleep(750 * time.Millisecond)
			if _, err := relays.Fetch(ctx, all, []string{bad.URL}); err != nil {
				t.Fatalf("after the pause: %v", err)
			}
		})
	}
}

// A refusal of one query doesn't stop the others.
func TestRefusalOfOneQuery(t *testing.T) {
	ctx := quick(t, time.Second, time.Minute, time.Minute)
	r := relaytest.Start(t)
	r.Deny("unsupported: filter")
	if _, err := relays.Fetch(ctx, all, []string{r.URL}); err == nil {
		t.Fatal("a refusal passed for an empty answer")
	}
	r.Deny("")
	if _, err := relays.Fetch(ctx, all, []string{r.URL}); err != nil {
		t.Fatal(err)
	}
}

// A connection that had lasted and died unnoticed (the computer slept)
// is replaced at once.
func TestOldConnectionReplaced(t *testing.T) {
	ctx := quick(t, 300*time.Millisecond, time.Minute, 0)
	r := relaytest.Start(t)
	if _, err := relays.Fetch(ctx, all, []string{r.URL}); err != nil {
		t.Fatal(err)
	}
	r.Deny(relaytest.Silence)
	time.AfterFunc(150*time.Millisecond, func() { r.Deny("") })
	if _, err := relays.Fetch(ctx, all, []string{r.URL}); err != nil {
		t.Fatal(err)
	}
	if conns, _, _ := r.Counts(); conns != 2 {
		t.Fatalf("%d connections", conns)
	}
}

// The caller's own deadline isn't held against the relay.
func TestCallerGivesUp(t *testing.T) {
	ctx := quick(t, 5*time.Second, time.Minute, time.Minute)
	r := relaytest.Start(t)
	r.Deny(relaytest.Silence)
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := relays.Fetch(short, all, []string{r.URL}); err == nil {
		t.Fatal("running out of time passed for an empty answer")
	}
	r.Deny("")
	if _, err := relays.Fetch(ctx, all, []string{r.URL}); err != nil {
		t.Fatal(err)
	}
}

// A connection lost before the relay's OK isn't a published event: it's
// sent again.
func TestPublishLostConnection(t *testing.T) {
	ctx := quick(t, time.Second, time.Minute, time.Minute)
	r := relaytest.Start(t)
	r.Deny(relaytest.HangUpOK)
	res, err := relays.Publish(ctx, event(t, "x"), []string{r.URL})
	if err != nil || relays.Accepted(res) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if conns, _, _ := r.Counts(); conns != 2 {
		t.Fatalf("counted as published without the relay's word (%d connections)", conns)
	}
}
