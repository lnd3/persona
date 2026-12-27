// Package relaytest is an in-memory Nostr relay for tests: it stores
// what it's sent and answers REQs with the stored events that match.
// It can also refuse every write, or (Blackhole) accept TCP and never
// answer, like a relay that has blocked you.
package relaytest

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nbd-wtf/go-nostr"
)

// Relay is a running test relay.
type Relay struct {
	URL      string
	Refuse   bool // answer every EVENT with OK false
	mu       sync.Mutex
	evs      []*nostr.Event
	srv      *httptest.Server
	Accepted int // EVENTs stored

	deny        string
	delay       time.Duration
	conns, open int // connections made; queries being answered
	most        int // the most queries at once
	asked       int
}

// Ways a relay leaves a query unanswered, for Deny. Any other text is
// the reason in a CLOSED.
const (
	Silence  = "(silence)"
	HangUp   = "(hang up)"
	Shout    = "(notice)" // a NOTICE "blocked: …" and nothing more
	HangUpOK = "(hang up on events)"
)

// Deny makes the relay leave every query unanswered in the way given;
// "" answers again. HangUpOK instead takes an EVENT and hangs up before
// saying OK, once.
func (r *Relay) Deny(how string) { r.mu.Lock(); r.deny = how; r.mu.Unlock() }

// Delay makes every query take d.
func (r *Relay) Delay(d time.Duration) { r.mu.Lock(); r.delay = d; r.mu.Unlock() }

// Counts are the connections made, the queries asked and the most of
// them open at once on one connection.
func (r *Relay) Counts() (conns, asked, most int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conns, r.asked, r.most
}

// Start runs a relay until the test ends.
func Start(t testing.TB) *Relay {
	r := &Relay{}
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	r.URL = "ws" + strings.TrimPrefix(r.srv.URL, "http")
	t.Cleanup(r.srv.Close)
	return r
}

// Add stores events as if they had been published.
func (r *Relay) Add(evs ...*nostr.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evs = append(r.evs, evs...)
}

// Has reports whether the relay holds the event with this id.
func (r *Relay) Has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.evs {
		if e.ID == id {
			return true
		}
	}
	return false
}

// Len is how many events the relay holds.
func (r *Relay) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.evs)
}

func (r *Relay) serve(w http.ResponseWriter, req *http.Request) {
	c, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := req.Context()
	r.mu.Lock()
	r.conns++
	r.mu.Unlock()
	send := func(v ...any) { b, _ := json.Marshal(v); _ = c.Write(ctx, websocket.MessageText, b) }
	for {
		_, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		var arr []json.RawMessage
		if json.Unmarshal(msg, &arr) != nil || len(arr) < 2 {
			continue
		}
		var typ string
		_ = json.Unmarshal(arr[0], &typ)
		switch typ {
		case "EVENT":
			var e nostr.Event
			if json.Unmarshal(arr[1], &e) != nil {
				continue
			}
			if r.Refuse {
				send("OK", e.ID, false, "blocked: test relay refuses writes")
				continue
			}
			if !r.Has(e.ID) {
				r.mu.Lock()
				r.evs = append(r.evs, &e)
				r.Accepted++
				r.mu.Unlock()
			}
			r.mu.Lock()
			hang := r.deny == HangUpOK
			if hang {
				r.deny = ""
			}
			r.mu.Unlock()
			if hang {
				return
			}
			send("OK", e.ID, true, "")
		case "REQ":
			var sub string
			_ = json.Unmarshal(arr[1], &sub)
			r.mu.Lock()
			deny, delay := r.deny, r.delay
			r.asked++
			r.open++
			r.most = max(r.most, r.open)
			r.mu.Unlock()
			answer := func() {
				for _, raw := range arr[2:] {
					var f nostr.Filter
					if json.Unmarshal(raw, &f) != nil {
						continue
					}
					r.mu.Lock()
					var out []*nostr.Event
					for _, e := range r.evs {
						if f.Matches(e) {
							out = append(out, e)
						}
					}
					r.mu.Unlock()
					for _, e := range out {
						send("EVENT", sub, e)
					}
				}
				r.mu.Lock()
				r.open--
				r.mu.Unlock()
				send("EOSE", sub)
			}
			switch deny {
			case "", HangUpOK:
				if delay == 0 {
					answer()
					continue
				}
				go func() { time.Sleep(delay); answer() }()
			case Silence:
			case HangUp:
				return
			case Shout:
				send("NOTICE", "blocked: Blocked by repeated reconnects (60/60 in 60s)")
			default:
				send("CLOSED", sub, deny)
			}
		}
	}
}

// Blackhole returns a ws:// URL whose server accepts TCP connections
// and never answers, like a relay that drops you. Closed with the test.
func Blackhole(t testing.TB) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		for _, c := range held {
			c.Close()
		}
		mu.Unlock()
	})
	return "ws://" + l.Addr().String()
}
