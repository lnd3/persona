package main

// Asking another of the owner's devices for a grant, and answering one
// (D006 stage 3): persona devices ask, asks, give, decline, unask, accept.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lnd3/persona/internal/devices"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/keyring"
)

// useKey is c with the key e, whatever --as, --keystore or PERSONA_AS say.
func useKey(c *common, e keyring.Entry) *common {
	k := *c
	if k.as = e.Label; k.keystore != "" {
		k.as, k.keystore = "", e.Path
	}
	return &k
}

func entryOf(all []keyring.Entry, key string) (keyring.Entry, bool) {
	i := slices.IndexFunc(all, func(e keyring.Entry) bool { return e.PubKey == key })
	if i < 0 {
		return keyring.Entry{}, false
	}
	return all[i], true
}

// deviceKey finds a key on the other devices by its name there or npub.
func deviceKey(st devices.Store, sel string) (string, error) {
	if k, err := parsePublic(sel); err == nil {
		return k, nil
	}
	all, err := st.List()
	if err != nil {
		return "", err
	}
	var hit []string
	for _, d := range all {
		for _, k := range d.Keys {
			if k.Label == sel && !slices.Contains(hit, k.Key) {
				hit = append(hit, k.Key)
			}
		}
	}
	switch len(hit) {
	case 0:
		return "", fmt.Errorf("none of your other devices has a key named %q (see persona devices)", sel)
	case 1:
		return hit[0], nil
	}
	return "", fmt.Errorf("your devices have %d different keys named %q; give the npub (see persona devices)", len(hit), sel)
}

func (a *app) devicesAsk(st devices.Store, r keyring.Ring, fs *flag.FlagSet, from string, can []string, days int, name string) error {
	if from == "" || len(can) == 0 {
		return errors.New("usage: persona devices ask LABEL --from KEY --can CAP [--can CAP ...] [--days N] [--label TEXT]")
	}
	e, err := r.Find(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("%w (make it first: persona keys new)", err)
	}
	if e.PubKey == "" {
		return fmt.Errorf("unlock %s here once first (persona whoami --as %s)", e.Label, e.Label)
	}
	key, err := deviceKey(st, from)
	if err != nil {
		return err
	}
	all, err := r.List()
	if err != nil {
		return err
	}
	if h, ok := entryOf(all, key); ok {
		return fmt.Errorf("%s is on this computer: persona grant --as %s --to %s gives the grant here", h.Label, h.Label, e.Label)
	}
	q, err := st.NewRequest(devices.Request{Key: e.PubKey, From: key, Can: can, Days: days, Name: name}, time.Now())
	if err != nil {
		return err
	}
	if err := st.Ask(q); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "Asked for a grant to %s (%s). It goes with this device's records: persona devices share, or export and import.\n"+
		"Give it on the other device, then here: persona devices accept (the app does that by itself).\n", e.Label, npubOf(e.PubKey))
	fmt.Fprintln(a.stdout, q.ID)
	return nil
}

func (a *app) describeRequest(q devices.Request) {
	if q.Name != "" {
		fmt.Fprintf(a.stdout, "    label: %s\n", q.Name)
	}
	for _, c := range q.Can {
		fmt.Fprintf(a.stdout, "    may: %s\n", c)
	}
	fmt.Fprintf(a.stdout, "    for %d days, asked %s\n", q.Days, q.Made.Local().Format("2006-01-02 15:04"))
}

func (a *app) devicesAsks(st devices.Store, all []keyring.Entry) error {
	in, err := st.Asking(all)
	if err != nil {
		return err
	}
	mine, err := st.Asked()
	if err != nil {
		return err
	}
	sn, err := st.Load()
	if err != nil {
		return err
	}
	for _, q := range in {
		e, _ := entryOf(all, q.From)
		fmt.Fprintf(a.stdout, "%s: %s asks %s for a grant to its key %s\n    %s\n", q.ID[:8], q.Device, e.Label, q.Label, npubOf(q.Key))
		a.describeRequest(q.Request)
	}
	if len(in) > 0 {
		fmt.Fprintln(a.stderr, "Give one only if you asked for it there and the npub is the one shown there: persona devices give ID (or decline ID).")
	}
	for _, q := range mine {
		e, _ := entryOf(all, q.Key)
		from := sn.KeyName(q.From)
		if from == "" {
			from = npubOf(q.From)
		}
		fmt.Fprintf(a.stdout, "%s: %s here waits for a grant from %s\n    %s\n", q.ID[:8], e.Label, from, npubOf(q.Key))
		a.describeRequest(q)
		if d := sn.DeclinedBy(q.ID); d != "" {
			fmt.Fprintf(a.stdout, "    %s says you declined it there\n", d)
		}
	}
	if len(in)+len(mine) == 0 {
		fmt.Fprintln(a.stdout, "No open requests.")
	}
	return nil
}

// devicesAnswer gives or declines another device's request.
func (a *app) devicesAnswer(st devices.Store, all []keyring.Entry, c *common, id string, give bool, timeout time.Duration) error {
	in, err := st.Asking(all)
	if err != nil {
		return err
	}
	in = slices.DeleteFunc(in, func(q devices.Asking) bool { return len(id) < 8 || !strings.HasPrefix(q.ID, id) })
	switch len(in) {
	case 0:
		return fmt.Errorf("no open request %q (see persona devices asks)", id)
	case 1:
	default:
		return fmt.Errorf("%d devices sent a request with that id. One of them copied it: check those devices (persona devices asks), and give the grant with persona grant instead", len(in))
	}
	q := in[0]
	if !give {
		if err := st.Settle(q.Ref, devices.Declined); err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "Declined. %s is told with this device's next records.\n", q.Device)
		return nil
	}
	e, _ := entryOf(all, q.From)
	fmt.Fprintf(a.stderr, "%s gives its grant to %s on %s: %s\n", e.Label, q.Label, q.Device, npubOf(q.Key))
	v := grant.Value{Label: q.Name}
	for _, s := range q.Can {
		cp, err := grant.ParseCapability(s)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "  may: %s\n", cp)
		v.Capabilities = append(v.Capabilities, cp)
	}
	now := time.Now().UTC().Truncate(time.Second)
	v.NotBefore = now.Add(-5 * time.Minute).Unix() // clock skew between machines
	v.NotAfter = now.Add(time.Duration(q.Days) * 24 * time.Hour).Unix()
	fmt.Fprintf(a.stderr, "  until %s\n", time.Unix(v.NotAfter, 0).UTC().Format("2006-01-02"))
	k := useKey(c, e)
	p, err := a.unlock(k, false)
	if err != nil {
		return err
	}
	g, err := grant.NewGrant(p, q.Key, v)
	if err != nil {
		return err
	}
	if err := a.emit(k, g, true, timeout); err != nil {
		return err
	}
	if err := st.Settle(q.Ref, devices.Given); err != nil {
		return err
	}
	fmt.Fprintf(a.stderr, "Given. It counts once %s accepts it: the app there does that by itself, or persona devices accept.\n", q.Device)
	return nil
}

// devicesAccept looks for the grants this device asked for, and accepts
// those that give no more than that.
func (a *app) devicesAccept(st devices.Store, all []keyring.Entry, c *common, timeout time.Duration) error {
	mine, err := st.Asked()
	if err != nil {
		return err
	}
	if len(mine) == 0 {
		fmt.Fprintln(a.stdout, "This device isn't waiting for any grant.")
		return nil
	}
	waiting := 0
	for _, q := range mine {
		e, ok := entryOf(all, q.Key)
		if !ok {
			fmt.Fprintf(a.stderr, "%s: its key isn't here any more (persona devices unask %s)\n", q.ID[:8], q.ID[:8])
			waiting++
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		list, err := grant.List(ctx, a.resolver(c, "", true).Source, q.Key, time.Now())
		cancel()
		if err != nil {
			return err
		}
		done, more := false, ""
		for _, l := range list {
			if !q.Answers(l) {
				continue
			}
			if !l.Accepted {
				if err := q.Fits(l.Grant); err != nil {
					more = fmt.Sprintf("a grant came that isn't what was asked for (%v). To take it anyway: persona grant accept --as %s --id %s --publish", err, e.Label, l.Event.ID)
					continue
				}
				a.describeGrant(l.Grant)
				k := useKey(c, e)
				p, err := a.unlock(k, false)
				if err != nil {
					return err
				}
				acc, err := grant.NewAccept(p, l.Event)
				if err != nil {
					return err
				}
				if err := a.emit(k, acc, true, timeout); err != nil {
					return err
				}
			}
			done = true
			break
		}
		if done {
			if err := st.Unask(q.ID); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "%s holds its grant.\n", e.Label)
			continue
		}
		waiting++
		if more == "" {
			more = "no grant yet"
		}
		fmt.Fprintf(a.stdout, "%s: %s\n", e.Label, more)
	}
	if waiting > 0 {
		return fmt.Errorf("%d request(s) still waiting", waiting)
	}
	return nil
}
