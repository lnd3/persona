package main

// The relays persona uses (D005): several by default, so one relay
// going away can't stop persona. `persona relays` lists and checks
// them; `persona relays sync` copies your keys' claims and proofs to
// the relays that lack them.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/attestation"
	"github.com/lnd3/persona/internal/identity"
	"github.com/lnd3/persona/internal/relays"
)

const relaysUsage = `
Relays (several by default; $PERSONA_RELAYS or --relay to choose):
  persona relays                     the relays in use, each checked
  persona relays sync [--key LABEL|NPUB ...] [--dry-run]
                                     copy the claims by and about your keys (every key
                                     here, or those named: a key kept on another computer
                                     by its npub) and their Bitcoin proofs to the relays
                                     that lack them; nothing is re-signed
`

func (a *app) cmdRelays(args []string) error {
	if len(args) > 0 && args[0] == "sync" {
		return a.relaysSync(args[1:])
	}
	var c common
	fs := a.flags("relays", &c)
	timeout := fs.Duration("timeout", 20*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unknown relays command %q (sync, or nothing to list them)", fs.Arg(0))
	}
	urls := c.relayList()
	from := "the defaults"
	switch {
	case len(c.relays) > 0:
		from = "--relay"
	case len(c.envRelays) > 0:
		from = "$PERSONA_RELAYS"
	}
	fmt.Fprintf(a.stderr, "%d relays, from %s:\n", len(urls), from)
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	ok := 0
	for _, u := range urls {
		t := time.Now()
		got, err := relays.Fetch(ctx, nostr.Filter{Kinds: []int{attestation.Kind}, Limit: 1}, []string{u})
		if err != nil {
			fmt.Fprintf(a.stdout, "  fail  %s: %v\n", u, got.Results[0].Err)
			continue
		}
		ok++
		fmt.Fprintf(a.stdout, "  ok    %s (%.1fs)\n", u, time.Since(t).Seconds())
	}
	if ok == 0 {
		return relays.ErrNoRelay
	}
	return nil
}

// relaysSync copies events between the relays in use. Each relay is
// read on its own, so persona knows which lacks what; an event goes
// only to relays that answered and don't have it, one at a time.
func (a *app) relaysSync(args []string) error {
	var c common
	fs := a.flags("relays sync", &c)
	var named multi
	fs.Var(&named, "key", "a key whose claims to copy: a label here, or any npub (repeatable; default: every key here)")
	dry := fs.Bool("dry-run", false, "only say what would be copied")
	timeout := fs.Duration("timeout", 5*time.Minute, "overall network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	keys, err := a.syncKeys(&c, named)
	if err != nil {
		return err
	}
	urls := c.relayList()
	if len(urls) < 2 {
		return errors.New("sync needs two or more relays (see persona relays)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	// What each relay has.
	have := map[string]map[string]bool{} // relay -> event ids
	evs := map[string]*nostr.Event{}
	var up []string
	for _, u := range urls {
		got, err := syncRead(ctx, u, keys)
		if err != nil {
			fmt.Fprintf(a.stderr, "  skip  %s: %v\n", u, err)
			continue
		}
		up = append(up, u)
		have[u] = map[string]bool{}
		for _, e := range got {
			have[u][e.ID] = true
			evs[e.ID] = e
		}
	}
	if len(up) < 2 {
		return fmt.Errorf("only %d relay answered; nothing to copy between", len(up))
	}
	ids := make([]string, 0, len(evs))
	for id := range evs {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int { return int(evs[x].CreatedAt) - int(evs[y].CreatedAt) })

	copied, failed := map[string]int{}, 0
	for _, id := range ids {
		for _, u := range up {
			if have[u][id] {
				continue
			}
			if *dry {
				copied[u]++
				continue
			}
			if _, err := relays.Publish(ctx, evs[id], []string{u}); err != nil {
				failed++
				fmt.Fprintf(a.stderr, "  fail  %s %s: %v\n", u, id[:12], err)
				continue
			}
			copied[u]++
		}
	}
	verb := "copied"
	if *dry {
		verb = "would copy"
	}
	fmt.Fprintf(a.stdout, "%d events by or about %d keys, on %d relays that answered.\n", len(evs), len(keys), len(up))
	for _, u := range up {
		fmt.Fprintf(a.stdout, "  %s %d to %s\n", verb, copied[u], u)
	}
	if failed > 0 {
		return fmt.Errorf("%d copies failed", failed)
	}
	return nil
}

// syncKeys is the public keys to copy claims for: each --key (a label
// here, or an npub), or every key here that has been unlocked once.
func (a *app) syncKeys(c *common, named []string) ([]string, error) {
	r, err := a.ring(c)
	if err != nil {
		return nil, err
	}
	all, err := r.List()
	if err != nil {
		return nil, err
	}
	var out []string
	add := func(pk string) {
		if !slices.Contains(out, pk) {
			out = append(out, pk)
		}
	}
	if len(named) == 0 {
		for _, e := range all {
			if e.PubKey != "" {
				add(e.PubKey)
			}
		}
		if len(out) == 0 {
			return nil, errors.New("no keys to copy claims for (unlock a key once, or name one with --key NPUB)")
		}
		return out, nil
	}
	for _, k := range named {
		if e, err := r.Find(k); err == nil {
			if e.PubKey == "" {
				return nil, fmt.Errorf("%s hasn't been unlocked here yet, so its public key isn't known; give its npub", e.Label)
			}
			add(e.PubKey)
			continue
		}
		pk, err := identity.DecodeNpub(k)
		if err != nil {
			return nil, fmt.Errorf("--key %s: not a key here, nor an npub", k)
		}
		add(pk)
	}
	return out, nil
}

// syncRead is every claim by or about keys on one relay, and the
// Bitcoin proofs for them.
func syncRead(ctx context.Context, url string, keys []string) ([]*nostr.Event, error) {
	one := []string{url}
	var out []*nostr.Event
	seen := map[string]bool{}
	add := func(f nostr.Filter) error {
		got, err := relays.Fetch(ctx, f, one)
		if err != nil {
			return err
		}
		for _, e := range got.Events {
			if !seen[e.ID] {
				seen[e.ID] = true
				out = append(out, e)
			}
		}
		return nil
	}
	if err := add(nostr.Filter{Kinds: []int{attestation.Kind}, Authors: keys, Limit: 500}); err != nil {
		return nil, err
	}
	if err := add(nostr.Filter{Kinds: []int{attestation.Kind}, Tags: nostr.TagMap{"p": keys}, Limit: 500}); err != nil {
		return nil, err
	}
	var claims []string
	for _, e := range out {
		claims = append(claims, e.ID)
	}
	for chunk := range slices.Chunk(claims, 100) {
		if err := add(nostr.Filter{Kinds: []int{nostr.KindOpenTimestamps}, Tags: nostr.TagMap{"e": chunk}, Limit: 500}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// noAnswer says which relays didn't answer: what was printed can lack
// what only they hold.
func (a *app) noAnswer(missing []string) {
	if len(missing) > 0 {
		fmt.Fprintf(a.stderr, "  no answer from %s: something only kept there may be missing here\n", strings.Join(missing, ", "))
	}
}
