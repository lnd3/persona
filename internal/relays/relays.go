// Package relays publishes signed events to, and fetches verified
// events from, a set of Nostr relays. Every relay is tried
// independently and reported on separately: a relay that's down is a
// normal condition, not a fatal one (A019). Several relays are used by
// default, so one relay going away can't stop persona (D005).
package relays

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// Default is used when the caller names no relays (D005). Chosen on
// 2026-12-22 by publishing a kind 3300 claim, a kind 1040 proof and a
// claim dated 30 days back, then reading them back by id, #p and #e,
// again a while later: a relay has to take old events and keep them to
// hold a copy of the history (persona relays sync). Left out:
// offchain.pub and nostr.bitcoiner.social (refuse old events),
// relay.snort.social (acknowledges events, then doesn't serve them),
// relay.damus.io (503 to many connections). nos.lol holds everything
// persona published before then.
var Default = []string{"wss://nos.lol", "wss://relay.primal.net", "wss://nostr.data.haus", "wss://relay.nostr.wirednet.jp"}

// Parse reads a relay list as $PERSONA_RELAYS gives it: URLs separated
// by commas or spaces. Empty means none (use the defaults).
func Parse(s string) []string {
	var out []string
	for _, u := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		if u != "" && !contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ErrNoRelay means no relay answered: an empty result would read as
// "nothing there", so it's an error instead.
var ErrNoRelay = errors.New("relays: no relay answered")

// noneAnswered returns ErrNoRelay with each relay's failure when every
// result failed, else nil.
func noneAnswered(rs []Result) error {
	var errs []string
	for _, r := range rs {
		if r.Err == nil {
			return nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", r.Relay, r.Err))
	}
	return fmt.Errorf("%w (%s)", ErrNoRelay, strings.Join(errs, "; "))
}

// Accepted counts the relays that took a published event.
func Accepted(rs []Result) int {
	n := 0
	for _, r := range rs {
		if r.Err == nil {
			n++
		}
	}
	return n
}

// Result is one relay's outcome.
type Result struct {
	Relay string
	Err   error
}

// Publish sends evt to every relay concurrently. It refuses an event
// that doesn't verify, so a malformed event never leaves the machine.
// The error is ErrNoRelay when no relay took it; the results say which
// relays did (Accepted counts them).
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
	return out, noneAnswered(out)
}

func publishOne(ctx context.Context, evt *nostr.Event, url string) error {
	r, err := conn(ctx, url)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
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
// is not trusted to have applied the filter honestly. Events are
// merged across relays. When no relay answered, the error is
// ErrNoRelay, never an empty result.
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
	return f, noneAnswered(f.Results)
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
// new websocket for each gets public relays to answer 429 (and, kept
// up for days, gets an IP blocked: D005).
//
// A relay that can't be reached costs ConnectTimeout once: the failure
// is remembered for RetryAfter, so the rest of a command's queries
// skip it instead of each waiting.
var (
	connMu sync.Mutex
	conns  = map[string]*nostr.Relay{}
	failed = map[string]failure{}

	ConnectTimeout = 8 * time.Second
	RetryAfter     = 5 * time.Minute
)

type failure struct {
	err error
	at  time.Time
}

func conn(ctx context.Context, url string) (*nostr.Relay, error) {
	connMu.Lock()
	r, ok := conns[url]
	f, down := failed[url]
	connMu.Unlock()
	if ok && r.IsConnected() {
		return r, nil
	}
	if down && time.Since(f.at) < RetryAfter {
		return nil, f.err
	}
	cctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	r, err := nostr.RelayConnect(cctx, url)
	cancel()
	if err != nil {
		if ctx.Err() == nil { // the relay's fault, not the caller's deadline
			connMu.Lock()
			failed[url] = failure{err, time.Now()}
			connMu.Unlock()
		}
		return nil, err
	}
	connMu.Lock()
	defer connMu.Unlock()
	if old, ok := conns[url]; ok && old != r && old.IsConnected() {
		r.Close() // another query connected first
		return old, nil
	}
	conns[url] = r
	delete(failed, url)
	return r, nil
}
