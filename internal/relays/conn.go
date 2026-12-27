package relays

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// One connection per relay, shared by everything that asks at once and
// reused while it stays up. The app looks up a dozen keys side by side;
// a websocket for each gets public relays to answer 429 or "blocked by
// repeated reconnects" (and, kept up for days, gets an IP blocked: D005).
//
// A relay that can't be reached costs ConnectTimeout once: the failure
// is remembered for RetryAfter, so the rest of a command's queries
// skip it instead of each waiting. One that refuses queries, or stops
// answering them, isn't asked again for RefusedFor.
var (
	connMu sync.Mutex
	conns  = map[string]*link{}
	dials  = map[string]*dial{}
	failed = map[string]failure{} // couldn't connect
	quiet  = map[string]failure{} // connected, but doesn't answer queries
	slots  = map[string]chan struct{}{}

	ConnectTimeout = 8 * time.Second
	RetryAfter     = 5 * time.Minute
	QueryTimeout   = 8 * time.Second
	RefusedFor     = time.Minute
	// Settled is how old a connection must be for its loss to look like
	// ordinary wear (the computer slept, a router forgot it) rather than
	// the relay throwing us out: only then is a query tried again at once.
	Settled = time.Minute
)

// MaxQueries is how many queries one relay is asked at the same time.
const MaxQueries = 4

var (
	errLost   = errors.New("the connection was lost before the relay answered")
	errSilent = errors.New("the relay didn't answer in time")
)

// refusedError is a relay saying no to a query, in its own words.
type refusedError string

func (e refusedError) Error() string { return "refused: " + string(e) }

type failure struct {
	err error
	at  time.Time
}

type dial struct {
	done chan struct{}
	l    *link
	err  error
}

// refuses reports whether a relay's message says it won't answer us now,
// rather than something about one query.
func refuses(msg string) bool {
	m := strings.ToLower(msg)
	return strings.HasPrefix(m, "blocked:") || strings.HasPrefix(m, "rate-limited:") || strings.Contains(m, "too many")
}

// hush stops queries to url for RefusedFor; false if they had stopped.
func hush(url string, err error) bool {
	connMu.Lock()
	defer connMu.Unlock()
	if q, ok := quiet[url]; ok && time.Since(q.at) < RefusedFor {
		return false
	}
	quiet[url] = failure{err, time.Now()}
	return true
}

func hushed(url string) error {
	connMu.Lock()
	defer connMu.Unlock()
	if q, ok := quiet[url]; ok && time.Since(q.at) < RefusedFor {
		return q.err
	}
	return nil
}

// drop closes a connection that no longer works, so the next use opens
// a new one.
func drop(url string, l *link) {
	connMu.Lock()
	if conns[url] == l {
		delete(conns, url)
	}
	connMu.Unlock()
	l.end()
}

func conn(ctx context.Context, url string) (*link, error) {
	connMu.Lock()
	if l, ok := conns[url]; ok && l.up() {
		connMu.Unlock()
		return l, nil
	}
	if f, ok := failed[url]; ok && time.Since(f.at) < RetryAfter {
		connMu.Unlock()
		return nil, f.err
	}
	d, ok := dials[url]
	if !ok {
		d = &dial{done: make(chan struct{})}
		dials[url] = d
		// On its own time: whoever asked first may give up, the others
		// still want it.
		go d.run(url, ConnectTimeout)
	}
	connMu.Unlock()
	select {
	case <-d.done:
		return d.l, d.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (d *dial) run(url string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	l, err := open(ctx, url)
	connMu.Lock()
	defer connMu.Unlock()
	if err != nil {
		d.err = err
		failed[url] = failure{err, time.Now()}
	} else {
		d.l = l
		conns[url] = l
		delete(failed, url)
	}
	delete(dials, url)
	close(d.done)
}

// slot waits for one of url's MaxQueries places.
func slot(ctx context.Context, url string) (release func(), err error) {
	connMu.Lock()
	c, ok := slots[url]
	if !ok {
		c = make(chan struct{}, MaxQueries)
		slots[url] = c
	}
	connMu.Unlock()
	select {
	case c <- struct{}{}:
		return func() { <-c }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// queryOne asks one relay. No error means it said that was all it has:
// a refusal, a lost connection and silence are errors, never an empty or
// short answer, which would read as "there is nothing".
func queryOne(ctx context.Context, filter nostr.Filter, url string) ([]*nostr.Event, error) {
	release, err := slot(ctx, url)
	if err != nil {
		return nil, err
	}
	defer release()
	for try := 0; ; try++ {
		if err := hushed(url); err != nil {
			return nil, err
		}
		l, err := conn(ctx, url)
		if err != nil {
			return nil, fmt.Errorf("connect: %w", err)
		}
		evs, err := l.query(ctx, filter)
		var no refusedError
		switch {
		case err == nil:
			return evs, nil
		case ctx.Err() != nil:
			return nil, err // the caller's time ran out; says nothing about the relay
		case errors.As(err, &no):
			if refuses(string(no)) {
				hush(url, err)
			}
			return nil, err
		}
		drop(url, l)
		if try > 0 || time.Since(l.made) < Settled {
			hush(url, err)
			return nil, err
		}
	}
}

// Missing collects the relays that didn't answer the queries made with
// its context (Track).
type Missing struct {
	mu   sync.Mutex
	urls []string
	up   *Missing
}

type missingKey struct{}

// Track returns a context under which Fetch notes the relays that didn't
// answer. What they hold may be missing from the results, so "not found"
// isn't certain then.
func Track(ctx context.Context) (context.Context, *Missing) {
	up, _ := ctx.Value(missingKey{}).(*Missing)
	m := &Missing{up: up}
	return context.WithValue(ctx, missingKey{}, m), m
}

func missed(ctx context.Context, url string) {
	m, _ := ctx.Value(missingKey{}).(*Missing)
	for ; m != nil; m = m.up {
		m.mu.Lock()
		if !slices.Contains(m.urls, url) {
			m.urls = append(m.urls, url)
		}
		m.mu.Unlock()
	}
}

// Relays lists them, sorted; empty when every relay answered everything.
func (m *Missing) Relays() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]string{}, m.urls...)
	slices.Sort(out)
	return out
}
