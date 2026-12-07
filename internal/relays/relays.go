// Package relays publishes signed events to, and fetches verified
// events from, a set of Nostr relays. Every relay is tried
// independently and reported on separately: a relay that's down is a
// normal condition, not a fatal one. (A019.)
package relays

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/nbd-wtf/go-nostr"
)

// Default is used when the caller names no relays. relay.damus.io is
// deliberately absent: it caused repeated friction across this
// project (see A018's Log). relay.primal.net was removed by the user
// (2026-12-01) after it timed out on every publish that day (A019's Log).
var Default = []string{"wss://nos.lol"}

// Result is one relay's outcome.
type Result struct {
	Relay string
	Err   error
}

// Publish sends evt to every relay concurrently. It refuses an event
// that doesn't verify, so a malformed event never leaves the machine.
func Publish(ctx context.Context, evt *nostr.Event, urls []string) ([]Result, error) {
	if err := Check(evt); err != nil {
		return nil, err
	}
	if len(urls) == 0 {
		return nil, errors.New("relays: no relays given")
	}
	out := make([]Result, len(urls))
	var wg sync.WaitGroup
	for i, url := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = Result{Relay: url, Err: publishOne(ctx, evt, url)}
		}()
	}
	wg.Wait()
	return out, nil
}

func publishOne(ctx context.Context, evt *nostr.Event, url string) error {
	r, err := nostr.RelayConnect(ctx, url)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer r.Close()
	return r.Publish(ctx, *evt)
}

// Check verifies an event's id and signature.
func Check(evt *nostr.Event) error {
	if evt == nil {
		return errors.New("relays: nil event")
	}
	if !evt.CheckID() {
		return errors.New("event id doesn't match its contents")
	}
	ok, err := evt.CheckSignature()
	if err != nil {
		return fmt.Errorf("signature: %w", err)
	}
	if !ok {
		return errors.New("bad signature")
	}
	return nil
}

// Fetched is the result of querying several relays.
type Fetched struct {
	Events   []*nostr.Event // verified, deduplicated, newest first
	Rejected int            // events a relay returned that failed Check or the filter
	Results  []Result       // per-relay query outcome
}

// Fetch queries every relay concurrently and returns only events that
// verify and actually match the filter's authors and kinds — a relay
// is not trusted to have applied the filter honestly.
func Fetch(ctx context.Context, filter nostr.Filter, urls []string) (Fetched, error) {
	if len(urls) == 0 {
		return Fetched{}, errors.New("relays: no relays given")
	}
	var (
		mu   sync.Mutex
		seen = map[string]*nostr.Event{}
		f    = Fetched{Results: make([]Result, len(urls))}
		wg   sync.WaitGroup
	)
	for i, url := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			evs, err := queryOne(ctx, filter, url)
			mu.Lock()
			defer mu.Unlock()
			f.Results[i] = Result{Relay: url, Err: err}
			for _, e := range evs {
				if Check(e) != nil || !filter.Matches(e) {
					f.Rejected++
					continue
				}
				seen[e.ID] = e
			}
		}()
	}
	wg.Wait()
	for _, e := range seen {
		f.Events = append(f.Events, e)
	}
	sort.Slice(f.Events, func(i, j int) bool {
		if f.Events[i].CreatedAt != f.Events[j].CreatedAt {
			return f.Events[i].CreatedAt > f.Events[j].CreatedAt
		}
		return f.Events[i].ID < f.Events[j].ID
	})
	return f, nil
}

func queryOne(ctx context.Context, filter nostr.Filter, url string) ([]*nostr.Event, error) {
	r, err := conn(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	return r.QuerySync(ctx, filter)
}

// One connection per relay, reused while it stays up. A check (a
// release with grants, a revocation chain) makes a dozen queries; a
// new websocket for each gets public relays to answer 429.
var (
	connMu sync.Mutex
	conns  = map[string]*nostr.Relay{}
)

func conn(ctx context.Context, url string) (*nostr.Relay, error) {
	connMu.Lock()
	r, ok := conns[url]
	connMu.Unlock()
	if ok && r.IsConnected() {
		return r, nil
	}
	r, err := nostr.RelayConnect(ctx, url)
	if err != nil {
		return nil, err
	}
	connMu.Lock()
	defer connMu.Unlock()
	if old, ok := conns[url]; ok && old != r && old.IsConnected() {
		r.Close() // another query connected first
		return old, nil
	}
	conns[url] = r
	return r, nil
}
