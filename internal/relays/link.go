package relays

// A relay's connection: just what persona needs of NIP-01, several
// queries and publishes at once over one websocket. go-nostr's own Relay
// isn't used: it reports a refused or cut-off query as an empty answer
// and an event as published when the connection drops before the relay's
// OK, and its goroutines race when a relay hangs up, which can crash.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/nbd-wtf/go-nostr"
)

const (
	pingEvery = 29 * time.Second
	pingWait  = 10 * time.Second
	readLimit = 32 << 20
)

type link struct {
	url  string
	ws   *websocket.Conn
	made time.Time
	life context.Context // done when the connection is
	end  func()          // closes it

	mu   sync.Mutex
	next int
	subs map[string]*sub         // queries waiting, by subscription id
	oks  map[string][]chan error // publishes waiting, by event id
}

type sub struct {
	evs  []*nostr.Event
	done chan error // nil: the relay said that was all
}

// open connects; ctx only limits the connecting.
func open(ctx context.Context, url string) (*link, error) {
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		CompressionMode: websocket.CompressionContextTakeover,
		HTTPHeader:      http.Header{"User-Agent": {"github.com/nbd-wtf/go-nostr"}},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(readLimit)
	l := &link{url: url, ws: ws, made: time.Now(), subs: map[string]*sub{}, oks: map[string][]chan error{}}
	l.life, l.end = context.WithCancel(context.Background())
	go l.read()
	go l.ping()
	return l, nil
}

func (l *link) up() bool { return l.life.Err() == nil }

func (l *link) read() {
	defer l.ws.CloseNow()
	defer l.end()
	for {
		_, msg, err := l.ws.Read(l.life)
		if err != nil {
			return
		}
		l.hear(msg)
	}
}

func (l *link) ping() {
	t := time.NewTicker(pingEvery)
	defer t.Stop()
	for {
		select {
		case <-l.life.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(l.life, pingWait)
			err := l.ws.Ping(ctx)
			cancel()
			if err != nil {
				l.end()
				return
			}
		}
	}
}

// hear handles one message. What isn't understood is ignored.
func (l *link) hear(msg []byte) {
	var arr []json.RawMessage
	if json.Unmarshal(msg, &arr) != nil || len(arr) < 2 {
		return
	}
	str := func(i int) (s string) {
		if i < len(arr) {
			_ = json.Unmarshal(arr[i], &s)
		}
		return s
	}
	kind, id := str(0), str(1)
	l.mu.Lock()
	defer l.mu.Unlock()
	switch kind {
	case "EVENT":
		s, e := l.subs[id], &nostr.Event{}
		if s != nil && len(arr) > 2 && json.Unmarshal(arr[2], e) == nil {
			s.evs = append(s.evs, e)
		}
	case "EOSE":
		l.finish(id, nil)
	case "CLOSED":
		l.finish(id, refusedError(str(2)))
	case "NOTICE":
		if !refuses(id) {
			log.Printf("%s says: %q", l.url, id)
			return
		}
		// It names no query, so it ends all that wait: in vain otherwise.
		no := refusedError(id)
		if hush(l.url, no) {
			log.Printf("%s refuses queries: %q; not asked again for %v", l.url, id, RefusedFor)
		}
		for s := range l.subs {
			l.finish(s, no)
		}
	case "OK":
		var ok bool
		if len(arr) > 2 {
			_ = json.Unmarshal(arr[2], &ok)
		}
		var err error
		if !ok {
			err = errors.New("refused: " + str(3))
		}
		for _, c := range l.oks[id] {
			c <- err
		}
		delete(l.oks, id)
	}
}

// finish ends a query. Called with l.mu held.
func (l *link) finish(id string, err error) {
	if s := l.subs[id]; s != nil {
		delete(l.subs, id)
		s.done <- err
	}
}

// send writes one message. It isn't tied to a caller's deadline: giving
// up halfway through a message would close the connection for everyone.
func (l *link) send(v ...any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(l.life, QueryTimeout)
	defer cancel()
	if err := l.ws.Write(ctx, websocket.MessageText, b); err != nil {
		l.end()
		return fmt.Errorf("%w (%v)", errLost, err)
	}
	return nil
}

// query returns every stored event the relay has for filter, or an error
// if it didn't say it was done.
func (l *link) query(ctx context.Context, filter nostr.Filter) ([]*nostr.Event, error) {
	s := &sub{done: make(chan error, 1)}
	l.mu.Lock()
	l.next++
	id := strconv.Itoa(l.next)
	l.subs[id] = s
	l.mu.Unlock()
	if err := l.send("REQ", id, filter); err != nil {
		return nil, err
	}
	t := time.NewTimer(QueryTimeout)
	defer t.Stop()
	var err error
	select {
	case err = <-s.done:
		if err == nil {
			_ = l.send("CLOSE", id) // no live events wanted
			return s.evs, nil
		}
		return nil, err // CLOSED, or refused in a NOTICE
	case <-l.life.Done():
		return nil, errLost
	case <-ctx.Done():
		err = ctx.Err()
	case <-t.C:
		err = errSilent
	}
	l.mu.Lock()
	delete(l.subs, id)
	l.mu.Unlock()
	_ = l.send("CLOSE", id)
	return nil, err
}

// publish sends evt and waits for the relay's word on it.
func (l *link) publish(ctx context.Context, evt *nostr.Event) error {
	c := make(chan error, 1)
	l.mu.Lock()
	l.oks[evt.ID] = append(l.oks[evt.ID], c)
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.oks[evt.ID] = slices.DeleteFunc(l.oks[evt.ID], func(x chan error) bool { return x == c }); len(l.oks[evt.ID]) == 0 {
			delete(l.oks, evt.ID)
		}
	}()
	if err := l.send("EVENT", evt); err != nil {
		return err
	}
	select {
	case err := <-c:
		return err
	case <-l.life.Done():
		return errLost
	case <-ctx.Done():
		return ctx.Err()
	}
}
