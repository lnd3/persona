package devices

// Asking another device for a grant (D006 stage 3): a new computer makes
// its own key, and the computer that holds the identity gives it a grant,
// so no identity key is copied.
//
// A request travels in the asking device's Records, through cindertunnel
// or as a file. It's only a wish: nothing is signed until the user looks
// at it on the device that holds the key, because the asking device may
// be the hacked one. The answer is the grant itself, on the relays. The
// asking device accepts it by itself only if it gives no more than was
// asked for (Fits).
//
//	requests.json    what this device asks for, and what was answered here

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/keyring"
)

const (
	maxRequests = 16  // open at once on one device
	maxCan      = 16  // permissions in one
	maxCanText  = 300 // characters of one permission
	maxDeclined = 256
	maxDays     = int(grant.MaxWindow / (24 * time.Hour))
	// answerSkew is how much older than the request its grant may look,
	// for computers whose clocks differ.
	answerSkew = time.Hour
	// windowSkew is what giving a grant adds to its days, likewise.
	windowSkew = 10 * time.Minute
)

// Request asks the holder of key From to let Key act for it.
type Request struct {
	ID   string    `json:"id"`
	Key  string    `json:"key"`  // hex: the asking device's key
	From string    `json:"from"` // hex: the key that would give the grant
	Can  []string  `json:"can"`  // as grant.ParseCapability reads them
	Days int       `json:"days"`
	Name string    `json:"name,omitempty"` // the grant's name for readers
	Made time.Time `json:"made"`
}

// Check refuses a request that no grant could answer, or that isn't
// plain text: it's shown where the user decides.
func (r Request) Check() error {
	if !idRE.MatchString(r.ID) || !hex64.MatchString(r.Key) || !hex64.MatchString(r.From) {
		return errors.New("a grant request's ids")
	}
	if r.Key == r.From {
		return errors.New("a key can't give a grant to itself")
	}
	if r.Days < 1 || r.Days > maxDays {
		return fmt.Errorf("a grant lasts 1 to %d days", maxDays)
	}
	if len(r.Can) > maxCan {
		return fmt.Errorf("a request names at most %d permissions", maxCan)
	}
	odd := func(s string) bool { return strings.ContainsFunc(s, func(c rune) bool { return !unicode.IsPrint(c) }) }
	if odd(r.Name) {
		return errors.New("the grant's name has unprintable characters")
	}
	v := grant.Value{NotBefore: 1, NotAfter: 1 + int64(r.Days)*86400, Label: r.Name}
	for _, c := range r.Can {
		if len(c) > maxCanText || odd(c) {
			return errors.New("a permission that's too long or has unprintable characters")
		}
		p, err := grant.ParseCapability(c)
		if err != nil {
			return err
		}
		v.Capabilities = append(v.Capabilities, p)
	}
	return v.Validate()
}

// Fits says why g isn't what r asked for, or nil: it's from the key and
// to the key r names, and gives no permission and no longer than asked.
func (r Request) Fits(g grant.Grant) error {
	if g.Grantor != r.From || g.Grantee != r.Key {
		return errors.New("it's between other keys")
	}
	var asked grant.Value
	for _, c := range r.Can {
		if p, err := grant.ParseCapability(c); err == nil {
			asked.Capabilities = append(asked.Capabilities, p)
		}
	}
	for _, c := range g.Value.Capabilities {
		if !asked.Has(c) {
			return fmt.Errorf("it also allows %s", c)
		}
	}
	from, until := g.Value.Window()
	if until.Sub(from) > time.Duration(r.Days)*24*time.Hour+windowSkew {
		return fmt.Errorf("it lasts longer than %d days", r.Days)
	}
	return nil
}

// Answers reports whether l can be r's answer, rather than an earlier
// grant between the same keys. An accepted one is, if it was accepted
// since r was made: both times are this device's own. One still to be
// accepted was dated by the other device, whose clock may differ.
func (r Request) Answers(l grant.Listed) bool {
	if l.Gave || l.Withdrawn || l.Expired || l.Grantor != r.From || l.Grantee != r.Key {
		return false
	}
	if l.Accepted {
		return !l.AcceptedAt.Before(r.Made)
	}
	return !l.Event.CreatedAt.Time().Before(r.Made.Add(-answerSkew))
}

// requests is requests.json. Settled is what the user did here with
// other devices' requests, by Asking.Ref.
type requests struct {
	Mine    []Request         `json:"mine"`
	Settled map[string]string `json:"settled"`
}

// What the user did with another device's request.
const (
	Given    = "given"
	Declined = "declined"
)

func (s Store) requests() (requests, error) {
	var x requests
	err := read(s.path("requests.json"), &x)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if x.Settled == nil {
		x.Settled = map[string]string{}
	}
	return x, err
}

func (s Store) changeRequests(f func(*requests) error) error {
	mu.Lock()
	defer mu.Unlock()
	x, err := s.requests()
	if err != nil {
		return err
	}
	if err := f(&x); err != nil {
		return err
	}
	return write(s.path("requests.json"), x)
}

// NewRequest fills in a request's id and time and checks it. From must
// be a key another device says it holds; without one nobody would answer.
func (s Store) NewRequest(r Request, now time.Time) (Request, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return r, err
	}
	r.ID, r.Made = hex.EncodeToString(b), now.UTC().Truncate(time.Second)
	r.Name = strings.TrimSpace(r.Name)
	r.Can = slices.DeleteFunc(slices.Clone(r.Can), func(c string) bool { return strings.TrimSpace(c) == "" })
	if err := r.Check(); err != nil {
		return r, errors.New("devices: " + strings.TrimPrefix(err.Error(), "grant: "))
	}
	all, err := s.List()
	if err != nil {
		return r, err
	}
	if !slices.ContainsFunc(all, func(k Known) bool { return k.holds(r.From) }) {
		return r, errors.New("devices: none of your other devices says it holds that key. Get its records first")
	}
	return r, nil
}

func (k Known) holds(key string) bool {
	return slices.ContainsFunc(k.Keys, func(x Key) bool { return x.Key == key })
}

// Ask sends r (from NewRequest) with this device's records from now on.
// It replaces an open request between the same keys.
func (s Store) Ask(r Request) error {
	left, err := s.LeftOut()
	if err != nil {
		return err
	}
	if slices.Contains(left, r.Key) {
		return errors.New("devices: that key is left out of sharing, so the request wouldn't be sent. Share it first")
	}
	return s.changeRequests(func(x *requests) error {
		x.Mine = slices.DeleteFunc(x.Mine, func(o Request) bool { return o.Key == r.Key && o.From == r.From })
		if len(x.Mine) >= maxRequests {
			return fmt.Errorf("devices: %d requests are open already; cancel one first", maxRequests)
		}
		x.Mine = append(x.Mine, r)
		return nil
	})
}

// Asked lists this device's open requests.
func (s Store) Asked() ([]Request, error) {
	x, err := s.requests()
	return x.Mine, err
}

// Unask closes a request of this device: answered, or given up.
func (s Store) Unask(id string) error {
	return s.changeRequests(func(x *requests) error {
		n := len(x.Mine)
		x.Mine = slices.DeleteFunc(x.Mine, func(r Request) bool { return r.ID == id })
		if len(x.Mine) == n {
			return errors.New("devices: no open request with that id")
		}
		return nil
	})
}

// Asking is another device's request, waiting for the user here.
type Asking struct {
	Request
	Device string // its name, as Known.Shown gives it
	Label  string // what the key is called there
	// Ref names the request here: the device's id with its own, since a
	// device can copy the id of another's request.
	Ref string
}

// Asking lists the open requests for a grant from one of the keys in
// entries: only the device that holds the key can answer.
func (s Store) Asking(entries []keyring.Entry) ([]Asking, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	x, err := s.requests()
	if err != nil {
		return nil, err
	}
	var out []Asking
	for _, k := range all {
		for _, r := range k.Requests {
			a := Asking{Request: r, Device: k.Shown(), Ref: k.ID + "-" + r.ID}
			if x.Settled[a.Ref] != "" || !slices.ContainsFunc(entries, func(e keyring.Entry) bool { return e.PubKey == r.From }) {
				continue
			}
			if i := slices.IndexFunc(k.Keys, func(y Key) bool { return y.Key == r.Key }); i >= 0 {
				a.Label = k.Keys[i].Label
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// Settle records what the user did with the request ref: Given or
// Declined. It isn't shown again, and the asking device is told of a
// Declined one with the next records.
func (s Store) Settle(ref, how string) error {
	if how != Given && how != Declined {
		return errors.New("devices: a request is given or declined")
	}
	return s.changeRequests(func(x *requests) error {
		all, err := s.List()
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(all, func(k Known) bool {
			return slices.ContainsFunc(k.Requests, func(r Request) bool { return k.ID+"-"+r.ID == ref })
		}) {
			return errors.New("devices: that request isn't open any more")
		}
		x.Settled[ref] = how
		return nil
	})
}

// DeclinedBy names the devices that say the user declined request id
// there. It's their word; a grant that arrives anyway still counts.
func (sn Snapshot) DeclinedBy(id string) string {
	var out []string
	for _, k := range sn.Devices {
		if slices.Contains(k.Declined, id) {
			out = append(out, k.Shown())
		}
	}
	return strings.Join(out, ", ")
}

// KeyName is what another device calls key, with the device's name.
func (sn Snapshot) KeyName(key string) string {
	for _, d := range sn.Devices {
		for _, k := range d.Keys {
			if k.Key == key {
				return k.Label + " on " + d.Shown()
			}
		}
	}
	return ""
}

// addRequests puts this device's requests for the keys being shared into
// out, and which of the others' the user declined here.
func (s Store) addRequests(out *Records) error {
	x, err := s.requests()
	if err != nil {
		return err
	}
	for _, r := range x.Mine {
		if slices.ContainsFunc(out.Keys, func(k Key) bool { return k.Key == r.Key }) {
			out.Requests = append(out.Requests, r)
		}
	}
	all, err := s.List()
	if err != nil {
		return err
	}
	for _, k := range all {
		for _, r := range k.Requests {
			if x.Settled[k.ID+"-"+r.ID] == Declined && len(out.Declined) < maxDeclined {
				out.Declined = append(out.Declined, r.ID)
			}
		}
	}
	return nil
}

func (r Records) checkRequests() error {
	if len(r.Requests) > maxRequests || len(r.Declined) > maxDeclined {
		return errors.New("more requests than one device can have open")
	}
	for _, q := range r.Requests {
		if err := q.Check(); err != nil {
			return fmt.Errorf("a grant request: %w", err)
		}
		if !slices.ContainsFunc(r.Keys, func(k Key) bool { return k.Key == q.Key }) {
			return errors.New("a grant request for a key that isn't that device's")
		}
	}
	for _, id := range r.Declined {
		if !idRE.MatchString(id) {
			return errors.New("a declined request's id")
		}
	}
	return nil
}
