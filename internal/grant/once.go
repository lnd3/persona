package grant

import (
	"context"
	"sync"

	"github.com/nbd-wtf/go-nostr"
)

// once remembers what a ListSource answered, so that walking one or more
// trees asks for each key's claims once. For one request only: it never
// asks again, also not after an error.
type once struct {
	ListSource
	mu   sync.Mutex
	seen map[string]*answer
}

type answer struct {
	done chan struct{}
	evs  []*nostr.Event
	err  error
}

// Once wraps src so that every lookup is made once, also when several
// ask for the same key side by side. Make a new one per request.
func Once(src ListSource) ListSource {
	if o, ok := src.(*once); ok {
		return o
	}
	return &once{ListSource: src, seen: map[string]*answer{}}
}

func (o *once) ask(name string, f func() ([]*nostr.Event, error)) ([]*nostr.Event, error) {
	o.mu.Lock()
	a, ok := o.seen[name]
	if !ok {
		a = &answer{done: make(chan struct{})}
		o.seen[name] = a
	}
	o.mu.Unlock()
	if ok {
		<-a.done
	} else {
		a.evs, a.err = f()
		close(a.done)
	}
	return a.evs, a.err
}

func (o *once) Authored(ctx context.Context, key string) ([]*nostr.Event, error) {
	return o.ask("by "+key, func() ([]*nostr.Event, error) { return o.ListSource.Authored(ctx, key) })
}

func (o *once) About(ctx context.Context, key string) ([]*nostr.Event, error) {
	return o.ask("of "+key, func() ([]*nostr.Event, error) { return o.ListSource.About(ctx, key) })
}

// Ahead asks for what each of keys signed, side by side, so that the
// walk that needs them one by one doesn't wait for each in turn. src must come from Once.
func Ahead(ctx context.Context, src ListSource, keys []string) {
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = src.Authored(ctx, k) // Once keeps the answer and any error
		}()
	}
	wg.Wait()
}
