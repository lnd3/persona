package main

// The owner's other devices (D006): share what persona knows only on
// this computer, through a file. `persona devices` and its subcommands.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/lnd3/persona/internal/devices"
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
  persona devices mine EVENT-ID      you made this on another device: stop warning about it
  persona devices not-mine EVENT-ID  you didn't: keep warning
  persona devices upgrade            finish the other devices' timestamps now (the app does
                                     it after a day)
  persona devices forget NAME|ID     remove a device's records from here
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
	switch sub {
	case "export":
		fs.Var(&keys, "key", "a key to share records of, by label (repeatable; default: every key here)")
		out = fs.String("out", "", "write to this new file instead of printing")
	case "upgrade":
		timeout = fs.Duration("timeout", 30*time.Second, "network timeout")
	}
	if err := parse(fs, args); err != nil {
		return err
	}
	want := map[string]int{"": 0, "name": 1, "export": 0, "import": 1, "mine": 1, "not-mine": 1, "upgrade": 0, "forget": 1}
	n, ok := want[sub]
	if !ok {
		return fmt.Errorf("unknown devices command %q (see persona help)", sub)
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
		fmt.Fprintf(a.stdout, "%s (%s): %d signed event(s), records from %s\n", d.Name, d.ID[:6], len(d.Signed), d.Made.Local().Format("2006-01-02 15:04"))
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
	var share []keyring.Entry
	for _, e := range all {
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
