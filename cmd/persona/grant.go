package main

// Grants (D003, A023): decentralized permission control. One key grants
// another time-limited capabilities, the grantee accepts, and either
// side (or any grantor up the chain) can withdraw some or all of them.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/relays"
	"github.com/lnd3/persona/internal/watch"
)

const grantUsage = `
Grants (D003: time-limited capabilities, accepted by the grantee, withdrawable):
  persona grant --to NPUB|LABEL --can CAP [--can CAP ...] [--days 90] [--label TEXT] [--publish]
                                     let another key act for you (--as picks who grants).
                                     CAP is a claim type or an application's capability
                                     name, optionally narrowed: NAME:field=value,field=value.
                                     When the grantee is a key on this machine, its
                                     acceptance is signed and published too.
  persona grant accept (FILE | --id ID) [--publish]
                                     accept a grant made to you (--as picks which key)
  persona grant withdraw --id GRANT-ID [--can CAP ...] [--since-block N] [--publish]
                                     take back some (--can) or all of a grant; the grantor,
                                     any grantor above it, or the grantee may. A grantor's
                                     --since-block N also voids what was signed under it
                                     from block N on (a stolen build key)
  persona grant check (FILE | --id ID) --root NPUB [--json] [--esplora URL] [--no-chain]
                                     does this signed claim count as ROOT's?
  persona grant list                 grants this key gave and holds (--as picks the key)
A grant lasts at most a year (90 days suggested), and can never carry key
revocation, succession or recovery. A stolen grantee key can do what it
was granted until the grant ends or is withdrawn, and a withdrawal works
only for readers who see it: keep grants short.
`

func (a *app) cmdGrant(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "accept":
			return a.grantAccept(args[1:])
		case "withdraw":
			return a.grantWithdraw(args[1:])
		case "check":
			return a.grantCheck(args[1:])
		case "list":
			return a.grantList(args[1:])
		}
	}
	return a.grantGive(args)
}

func parseCap(s string) (grant.Capability, error) {
	c, err := grant.ParseCapability(s)
	if err != nil {
		return c, fmt.Errorf("--can: %w", err)
	}
	return c, nil
}

func (a *app) grantGive(args []string) error {
	var c common
	fs := a.flags("grant", &c)
	to := fs.String("to", "", "the grantee: an npub, or a key on this machine by label")
	days := fs.Int("days", int(grant.SuggestedWindow.Hours()/24), "how long the grant lasts, from now")
	label := fs.String("label", "", "a name for the grant, shown to readers")
	granteePass := fs.String("grantee-passphrase-file", "", "the local grantee's passphrase, for its acceptance")
	pub := fs.Bool("publish", false, "publish (and timestamp) as well as printing")
	timeout := fs.Duration("timeout", 30*time.Second, "overall publish timeout")
	var caps multi
	fs.Var(&caps, "can", "a capability (repeatable)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *to == "" || len(caps) == 0 || fs.NArg() > 0 {
		return errors.New("usage: persona grant --to NPUB|LABEL --can CAP [--can CAP ...] [--days N] [--label TEXT] [--publish]")
	}
	v := grant.Value{Label: *label}
	for _, s := range caps {
		cp, err := parseCap(s)
		if err != nil {
			return err
		}
		v.Capabilities = append(v.Capabilities, cp)
	}
	now := time.Now().UTC().Truncate(time.Second)
	v.NotBefore = now.Add(-5 * time.Minute).Unix() // clock skew between machines
	v.NotAfter = now.Add(time.Duration(*days) * 24 * time.Hour).Unix()

	// The grantee: a key here (by label or npub), or anyone's npub.
	var local *common
	grantee, err := parsePublic(*to)
	if r, rerr := a.ring(&c); rerr == nil {
		if e, ferr := r.Find(*to); ferr == nil {
			local = &common{as: e.Label, passphraseFile: *granteePass, relays: c.relays}
			if e.Label == "main" {
				local = &common{passphraseFile: *granteePass, relays: c.relays}
			}
			grantee = e.PubKey
			err = nil
			if grantee == "" {
				return fmt.Errorf("key %q hasn't been unlocked on this machine yet; unlock it once (persona whoami --as %s)", e.Label, e.Label)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("--to: %w", err)
	}

	grantor, err := a.unlock(&c, false)
	if err != nil {
		return err
	}
	g, err := grant.NewGrant(grantor, grantee, v)
	if err != nil {
		return err
	}
	evs := []*nostr.Event{g}
	if local != nil {
		fmt.Fprintln(a.stderr, "The grantee is a key on this machine; signing its acceptance too.")
		ge, err := a.unlock(local, false)
		if err != nil {
			return fmt.Errorf("unlocking the grantee: %w", err)
		}
		acc, err := grant.NewAccept(ge, g)
		if err != nil {
			return err
		}
		evs = append(evs, acc)
	} else {
		fmt.Fprintf(a.stderr, "Send the grantee this grant's id (%s); it counts once they run `persona grant accept --id %s`.\n", g.ID, g.ID)
	}
	for _, e := range evs {
		if err := a.emit(&c, e, *pub, *timeout); err != nil {
			return err
		}
	}
	return nil
}

// eventArg reads an event from FILE or stdin, or fetches it by id.
// fromStdin means stdin can't also carry a passphrase.
func (a *app) eventArg(c *common, fs *flag.FlagSet, id string, timeout time.Duration) (evt *nostr.Event, fromStdin bool, err error) {
	if id == "" {
		return a.readEvent(fs)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	got, err := relays.Fetch(ctx, nostr.Filter{IDs: []string{id}}, c.relayList())
	if err != nil {
		return nil, false, err
	}
	for _, e := range got.Events {
		if e.ID == id {
			return e, false, nil
		}
	}
	return nil, false, fmt.Errorf("event %s not found on %s", id, strings.Join(c.relayList(), ", "))
}

func (a *app) grantAccept(args []string) error {
	var c common
	fs := a.flags("grant accept", &c)
	id := fs.String("id", "", "fetch the grant by event id")
	pub := fs.Bool("publish", false, "publish (and timestamp) as well as printing")
	timeout := fs.Duration("timeout", 30*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	g, stdinBusy, err := a.eventArg(&c, fs, *id, *timeout)
	if err != nil {
		return err
	}
	pg, err := grant.ParseGrant(g)
	if err != nil {
		return err
	}
	a.describeGrant(pg)
	p, err := a.unlock(&c, stdinBusy)
	if err != nil {
		return err
	}
	acc, err := grant.NewAccept(p, g)
	if err != nil {
		return err
	}
	return a.emit(&c, acc, *pub, *timeout)
}

func (a *app) describeGrant(g grant.Grant) {
	nb, na := g.Value.Window()
	fmt.Fprintf(a.stderr, "Grant %s… from %s to %s\n", g.Event.ID[:12], npubOf(g.Grantor), npubOf(g.Grantee))
	if g.Value.Label != "" {
		fmt.Fprintf(a.stderr, "  label: %s\n", g.Value.Label)
	}
	for _, cp := range g.Value.Capabilities {
		fmt.Fprintf(a.stderr, "  may: %s\n", cp)
	}
	fmt.Fprintf(a.stderr, "  from %s until %s\n", nb.Format(time.RFC3339), na.Format(time.RFC3339))
}

func (a *app) grantWithdraw(args []string) error {
	var c common
	fs := a.flags("grant withdraw", &c)
	id := fs.String("id", "", "the grant's event id")
	pub := fs.Bool("publish", false, "publish (and timestamp) as well as printing")
	timeout := fs.Duration("timeout", 30*time.Second, "network timeout")
	var caps multi
	fs.Var(&caps, "can", "withdraw only this capability (repeatable); none means all")
	since := fs.Int64("since-block", 0, "also void what was done under it from this Bitcoin block on, even before now (grantors only; 1 = everything)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *since < 0 {
		return errors.New("--since-block: a block height, 1 or more")
	}
	g, stdinBusy, err := a.eventArg(&c, fs, *id, *timeout)
	if err != nil {
		return err
	}
	var cs []grant.Capability
	for _, s := range caps {
		cp, err := parseCap(s)
		if err != nil {
			return err
		}
		cs = append(cs, cp)
	}
	p, err := a.unlock(&c, stdinBusy)
	if err != nil {
		return err
	}
	if *since > 0 {
		if p.PublicKey == g.Tags.Find("p").Value() {
			return errors.New("--since-block: only a grantor can void what was done under a grant; as its holder you can give it up (without --since-block)")
		}
		fmt.Fprintf(a.stderr, "Withdrawing since block %d: everything signed under this grant (and grants below it) from then on stops counting, releases you signed included. Re-sign what you want kept.\n", *since)
	}
	w, err := grant.NewWithdrawSince(p, g, cs, *since)
	if err != nil {
		return err
	}
	return a.emit(&c, w, *pub, *timeout)
}

func (a *app) grantCheck(args []string) error {
	var c common
	fs := a.flags("grant check", &c)
	id := fs.String("id", "", "fetch the signed claim by event id")
	root := fs.String("root", "", "the identity (npub) it should count for")
	esplora := fs.String("esplora", ots.DefaultEsplora, "esplora API for Bitcoin block headers (your choice of source)")
	noChain := fs.Bool("no-chain", false, "don't check timestamps (then nothing is better than pending)")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	timeout := fs.Duration("timeout", 60*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *root == "" {
		return errors.New("usage: persona grant check (FILE | --id ID) --root NPUB")
	}
	rk, err := parsePublic(*root)
	if err != nil {
		return fmt.Errorf("--root: %w", err)
	}
	evt, _, err := a.eventArg(&c, fs, *id, *timeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	r := a.resolver(&c, *esplora, *noChain)
	var tip int64
	if r.Chain != nil {
		if tip, err = r.Chain.TipHeight(); err != nil {
			return fmt.Errorf("bitcoin tip: %w", err)
		}
	}
	res, err := grant.Check(ctx, grant.FromResolver(r, tip), evt, rk)
	if err != nil {
		return err
	}
	if *asJSON {
		if err := a.printJSON(res); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(a.stdout, "%s: %s\n", res.Status, res.Why)
		for i, h := range res.Path {
			label := h.Label
			if label == "" {
				label = h.Grant[:12] + "…"
			}
			fmt.Fprintf(a.stdout, "  %d. %s acts for %s under %q until %s\n", i+1, npubOf(h.Grantee), npubOf(h.Grantor), label,
				h.NotAfter.Format("2006-01-02"))
		}
	}
	if res.Status != grant.Valid {
		return fmt.Errorf("not valid for %s", npubOf(rk))
	}
	return nil
}

// grantList shows the grants a key gave and holds, as the relays have
// them. It doesn't judge timestamps or chains; grant check does.
func (a *app) grantList(args []string) error {
	var c common
	fs := a.flags("grant list", &c)
	timeout := fs.Duration("timeout", 30*time.Second, "network timeout")
	if err := parse(fs, args); err != nil {
		return err
	}
	s, err := a.store(&c)
	if err != nil {
		return err
	}
	me := watch.Current(s.Path)
	if me == "" {
		p, err := a.unlock(&c, false)
		if err != nil {
			return err
		}
		me = p.PublicKey
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	ctx, missing := relays.Track(ctx)
	list, err := grant.List(ctx, a.resolver(&c, "", true).Source, me, time.Now())
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	for _, l := range list {
		dir, who := "gave to", l.Grantee
		if !l.Gave {
			dir, who = "holds from", l.Grantor
		}
		_, until := l.Value.Window()
		caps := make([]string, len(l.Value.Capabilities))
		for i, cp := range l.Value.Capabilities {
			caps[i] = cp.String()
		}
		fmt.Fprintf(tw, "%s…\t%s %s\t%s\tuntil %s\t%s\t%s\n", l.Event.ID[:12], dir, npubOf(who), l.Value.Label,
			until.Format("2006-01-02"), l.State(), strings.Join(caps, "; "))
	}
	if len(list) == 0 {
		fmt.Fprintln(a.stdout, "No grants found on", strings.Join(c.relayList(), ", "))
	}
	a.noAnswer(missing.Relays())
	return tw.Flush()
}
