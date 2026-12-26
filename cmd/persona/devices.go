package main

// The owner's other devices (D006): share what persona knows only on
// this computer, through a file or cindertunnel. `persona devices` and
// its subcommands.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lnd3/persona/internal/devices"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/keyring"
)

const devicesUsage = `
Your other devices (share what persona knows only on this computer; never a private key):
  persona devices                    this device, and those whose records are here
  persona devices name NAME          what this device is called on the others
  persona devices export [--key LABEL ...] [--out FILE]
                                     this device's records, for the others: what it signed,
                                     your names for keys, unfinished timestamps (every key, or
                                     those named). It links your keys together: keep it private
  persona devices import FILE|-      read another device's records
  persona devices share              share through cindertunnel now, and say how it goes (the
                                     app does it every minute)
  persona devices share on [--host]  start: asks you in cindertunnel. One device hosts it, and
                                     needs a cindertunnel license; all must be in its My devices
  persona devices share off          stop
  persona devices leave-out LABEL    never share this key's records (share-key LABEL: do again)
  persona devices mine EVENT-ID      you made this on another device: stop warning about it
  persona devices not-mine EVENT-ID  you didn't: keep warning
  persona devices upgrade            finish the other devices' timestamps now (the app does
                                     it after a day)
  persona devices forget NAME|ID     remove a device's records from here
A grant from a key on another device, instead of copying that key here:
  persona devices ask LABEL --from KEY --can CAP [--can CAP ...] [--days 90] [--label TEXT]
                                     ask for a grant to LABEL, a key here. KEY is the npub,
                                     or the key's name on the other device
  persona devices asks               open requests, from here and from the others
  persona devices give ID            give what a device asked for: signs and publishes the
                                     grant with the key it asked (decline ID: don't)
  persona devices accept             accept the grants asked for from here, once given (the
                                     app does it by itself)
  persona devices unask ID           stop asking
`

func (a *app) cmdDevices(args []string) error {
	sub := ""
	if len(args) > 0 && (args[0] == "" || args[0][0] != '-') {
		sub, args = args[0], args[1:]
	}
	var c common
	fs := a.flags("devices "+sub, &c)
	var keys multi
	out := new(string)
	timeout := new(time.Duration)
	host := new(bool)
	from, days, label := new(string), new(int), new(string)
	var can multi
	switch sub {
	case "export":
		fs.Var(&keys, "key", "a key to share records of, by label (repeatable; default: every key here)")
		out = fs.String("out", "", "write to this new file instead of printing")
	case "share":
		host = fs.Bool("host", false, "this device hosts the sharing (needs a cindertunnel license here)")
	case "ask":
		from = fs.String("from", "", "the key on another device to ask: its name there, or its npub")
		fs.Var(&can, "can", "a permission to ask for (repeatable)")
		days = fs.Int("days", int(grant.SuggestedWindow.Hours()/24), "how long the grant should last")
		label = fs.String("label", "", "a name for the grant, shown to readers")
	case "give", "accept":
		timeout = fs.Duration("timeout", 30*time.Second, "network timeout")
	case "upgrade":
		timeout = fs.Duration("timeout", 30*time.Second, "network timeout")
	}
	if err := parse(fs, args); err != nil {
		return err
	}
	want := map[string]int{"": 0, "name": 1, "export": 0, "import": 1, "mine": 1, "not-mine": 1, "upgrade": 0, "forget": 1,
		"share": 0, "leave-out": 1, "share-key": 1,
		"ask": 1, "asks": 0, "give": 1, "decline": 1, "accept": 0, "unask": 1}
	n, ok := want[sub]
	if !ok {
		return fmt.Errorf("unknown devices command %q (see persona help)", sub)
	}
	turn := ""
	if sub == "share" && fs.NArg() > 0 {
		turn = fs.Arg(0) // and nothing after it
		if err := parse(fs, fs.Args()[1:]); err != nil {
			return err
		}
		if turn != "on" && turn != "off" {
			return errors.New("persona devices share, share on or share off (see persona help)")
		}
	}
	if fs.NArg() != n {
		return fmt.Errorf("persona devices %s takes %d argument(s) (see persona help)", sub, n)
	}
	r, err := a.ring(&c)
	if err != nil {
		return err
	}
	st := devices.Store{Root: r.Root}
	switch sub {
	case "":
		return a.devicesList(st)
	case "name":
		d, err := st.SetName(fs.Arg(0))
		if err == nil {
			fmt.Fprintf(a.stderr, "This device is now %q. The others see it with the next export.\n", d.Name)
		}
		return err
	case "export":
		return a.devicesExport(st, r, &c, keys, *out)
	case "share":
		return a.devicesShare(st, r, &c, turn, *host)
	case "leave-out", "share-key":
		e, err := r.Find(fs.Arg(0))
		if err != nil {
			return err
		}
		if err := st.LeaveOut(e.PubKey, sub == "leave-out"); err != nil {
			return err
		}
		if sub == "leave-out" {
			fmt.Fprintf(a.stderr, "%s is left out from now on. What the other devices already have stays there.\n", e.Label)
		} else {
			fmt.Fprintf(a.stderr, "%s is shared again.\n", e.Label)
		}
		return nil
	case "ask":
		return a.devicesAsk(st, r, fs, *from, can, *days, *label)
	case "asks", "give", "decline", "accept":
		all, err := r.List()
		if err != nil {
			return err
		}
		switch sub {
		case "asks":
			return a.devicesAsks(st, all)
		case "accept":
			return a.devicesAccept(st, all, &c, *timeout)
		}
		return a.devicesAnswer(st, all, &c, fs.Arg(0), sub == "give", *timeout)
	case "unask":
		mine, err := st.Asked()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(mine, func(q devices.Request) bool { return len(fs.Arg(0)) >= 8 && strings.HasPrefix(q.ID, fs.Arg(0)) })
		if i < 0 {
			return fmt.Errorf("no open request %q (see persona devices asks)", fs.Arg(0))
		}
		return st.Unask(mine[i].ID)
	case "import":
		in := io.Reader(a.in())
		if fs.Arg(0) != "-" {
			f, err := os.Open(fs.Arg(0))
			if err != nil {
				return err
			}
			defer f.Close()
			in = f
		}
		got, err := st.Import(in, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stderr, "From %s: %d new signed event(s), %d unfinished timestamp(s).\n", got.Device.Name, got.Signed, got.Proofs)
		return nil
	case "mine", "not-mine":
		answer := devices.Mine
		if sub == "not-mine" {
			answer = devices.NotMine
		}
		id, err := st.Answer(fs.Arg(0), answer)
		if err != nil {
			return err
		}
		if answer == devices.Mine {
			fmt.Fprintf(a.stderr, "%s… counts as yours on this computer.\n", id[:12])
			return nil
		}
		fmt.Fprintf(a.stderr, "%s… stays a warning. If your key signed it and you didn't, the key is stolen, "+
			"and the device that reported it may be too: see 'A key was stolen' in docs/how-to.md.\n", id[:12])
		return nil
	case "upgrade":
		return a.upgradeProofs(&c, st.ProofDir(), *timeout, "persona devices upgrade")
	default: // forget
		d, err := st.Forget(fs.Arg(0))
		if err == nil {
			fmt.Fprintf(a.stderr, "Removed the records from %s (%s).\n", d.Name, d.ID[:6])
		}
		return err
	}
}

func (a *app) devicesList(st devices.Store) error {
	self, err := st.Self()
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "%s (%s): this device\n", self.Name, self.ID[:6])
	all, err := st.List()
	if err != nil {
		return err
	}
	for _, d := range all {
		fmt.Fprintf(a.stdout, "%s (%s): %d signed event(s), records from %s\n", d.Shown(), d.ID[:6], len(d.Signed), d.Made.Local().Format("2006-01-02 15:04"))
		for _, k := range d.Keys {
			fmt.Fprintf(a.stdout, "  %-20s %s\n", k.Label, npubOf(k.Key))
		}
		for _, u := range d.Relays {
			fmt.Fprintf(a.stdout, "  relay %s\n", u)
		}
	}
	return nil
}

func (a *app) devicesExport(st devices.Store, r keyring.Ring, c *common, keys []string, out string) error {
	all, err := r.List()
	if err != nil {
		return err
	}
	for _, k := range keys {
		if !slices.ContainsFunc(all, func(e keyring.Entry) bool { return e.Label == k }) {
			return fmt.Errorf("no key named %q here (see persona keys list)", k)
		}
	}
	left, err := st.LeftOut()
	if err != nil {
		return err
	}
	var share []keyring.Entry
	for _, e := range all {
		if len(keys) == 0 && slices.Contains(left, e.PubKey) {
			fmt.Fprintf(a.stderr, "Left out %s, as you chose (--key %s shares it in this file).\n", e.Label, e.Label)
			continue
		}
		if len(keys) > 0 && !slices.Contains(keys, e.Label) {
			continue
		}
		if e.PubKey == "" {
			fmt.Fprintf(a.stderr, "Left out %s: unlock it here once first.\n", e.Label)
			continue
		}
		share = append(share, e)
	}
	rec, err := st.Export(share, c.relayList(), time.Now())
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if out == "" {
		_, err := a.stdout.Write(raw)
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s exists already; pick another name", out)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		fmt.Fprintf(a.stderr, "Wrote %d signed event(s) of %d key(s) to %s. No private keys are in it, but it links your keys together: keep it private.\n",
			len(rec.Signed), len(rec.Keys), out)
	}
	return err
}

// devicesShare turns sharing through cindertunnel on or off, or runs
// one round, and says how it stands.
func (a *app) devicesShare(st devices.Store, r keyring.Ring, c *common, turn string, host bool) error {
	entries, err := r.List()
	if err != nil {
		return err
	}
	sh := &devices.Sharer{Store: st, URL: a.getenv("PERSONA_CINDERTUNNEL"), Now: time.Now, Relays: c.relayList(),
		Entries: func() []keyring.Entry { return entries }}
	ctx := context.Background()
	switch turn {
	case "off":
		if err := sh.TurnOff(ctx); err != nil {
			return err
		}
		fmt.Fprintln(a.stderr, "Sharing is off. What the other devices sent stays; so does what they got.")
		return nil
	case "on":
		fmt.Fprintln(a.stderr, "Allow persona in cindertunnel, under Apps (it waits up to 10 minutes)...")
		err = sh.TurnOn(ctx, host)
	default:
		if !sh.Status().On && sh.Status().Problem == "" {
			fmt.Fprintln(a.stdout, "Sharing through cindertunnel is off.")
			return nil
		}
		err = sh.Round(ctx)
	}
	s := sh.Status()
	if s.On {
		where := ""
		if s.Host {
			where = ", hosted on this device"
		}
		fmt.Fprintf(a.stdout, "Sharing through cindertunnel is on%s.\n", where)
	}
	for _, p := range s.Peers {
		if p.State != "" {
			fmt.Fprintf(a.stdout, "  %s %s\n", p.Name, p.State)
		}
		if p.Problem != "" {
			fmt.Fprintf(a.stdout, "  %s: its records weren't taken: %s\n", p.Name, p.Problem)
		}
	}
	if err == nil && s.Problem != "" {
		err = errors.New(s.Problem)
	}
	return err
}
