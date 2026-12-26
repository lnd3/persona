package devices

// Sharing through cindertunnel (D006 stage 2): the same records as the
// file, sent between the owner's own devices in cindertunnel's My
// devices. Off until the user turns it on; without cindertunnel nothing
// else changes.
//
// A round (Round) runs every minute in the app while sharing is on. It
// reads what arrived, and sends each other device this one's records
// when they changed since it last got them. It always sends all of them,
// cut into items that each stand alone as a Records: they're small, a
// merge only adds, and a lost item is made up for by the next change.
// Nothing more is queued for a device that hasn't fetched the last ones.
// cindertunnel's "delivered" only means the other computer's cindertunnel
// holds an item, so the persona there answers with a receipt; until then
// nobody is said to have the records.
//
// cindertunnel carries the items and says which device each came from.
// Whether that device is one of the owner's is checked here, from the
// signed My devices chain, and a group other than the one sharing was
// turned on with stops it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lnd3/persona/internal/keyring"
	"github.com/lnd3/persona/internal/tunnel"
)

const (
	// maxItem leaves room under cindertunnel's limit.
	maxItem = tunnel.MaxItem - 16<<10
	// retryAfter is the wait before records that failed are sent again.
	retryAfter = 10 * time.Minute
	// strangerWait is how long an item from an unknown friend stays: it
	// may be a new device this one hasn't heard of yet.
	strangerWait = time.Hour
	// readWait is how long the persona there may take to confirm before
	// the user is told to look: it reads every minute.
	readWait = 3 * time.Minute
	// askWait is how long the user has to answer in cindertunnel.
	askWait = 10 * time.Minute
	// reads goes up when this persona reads more of the records than the
	// last did, so it asks for them again: 2 reads grant requests.
	reads = 2
)

// ask is the message for "send me all your records": from a device that
// turns sharing on, or reads a newer record format than before.
type ask struct {
	Ask int `json:"persona_ask"` // reads, above; any number is answered
}

// receipt says which items of records persona read, and why it didn't
// take them if it didn't. It goes only to a device whose records ask for
// it (Records.Receipt): older personas don't know it.
type receipt struct {
	Got     []string `json:"persona_got"`
	Problem string   `json:"problem,omitempty"`
}

// sharing is share.json. Token lets whoever reads it use persona's
// channel in cindertunnel; the file is the user's alone (0600).
type sharing struct {
	On      bool             `json:"on"`
	Host    bool             `json:"host"`
	Token   string           `json:"token,omitempty"`
	Group   string           `json:"group,omitempty"`
	Peers   map[string]*peer `json:"peers,omitempty"` // by My devices id
	LeftOut []string         `json:"left_out,omitempty"`
}

// peer is what was sent to one device.
type peer struct {
	Hash      string    `json:"hash,omitempty"` // of the records last sent
	Items     []string  `json:"items,omitempty"`
	Sent      time.Time `json:"sent"`
	Delivered bool      `json:"delivered,omitempty"`
	Asked     int       `json:"asked,omitempty"` // the version asked for its records with
	AskItem   string    `json:"ask_item,omitempty"`
	Read      []string  `json:"read,omitempty"`    // of Items, those persona there confirmed
	Refused   string    `json:"refused,omitempty"` // why it didn't take them
	Owed      []string  `json:"owed,omitempty"`    // its items to confirm
	OwedWhy   string    `json:"owed_why,omitempty"`
}

// resend has everything sent again.
func (p *peer) resend() {
	p.Hash, p.Items, p.Sent, p.Delivered, p.Read, p.Refused = "", nil, time.Time{}, false, nil, ""
}

// state says how far the records sent last got, once cindertunnel
// delivered them.
func (p *peer) state(now time.Time) string {
	switch {
	case p.Refused != "":
		return "didn't take your records: " + p.Refused
	case !slices.ContainsFunc(p.Items, func(id string) bool { return !slices.Contains(p.Read, id) }):
		return "has this device's latest records"
	case now.Sub(p.Sent) < readWait:
		return "is reading your latest records"
	}
	return "hasn't confirmed your latest records. They reached cindertunnel there, but maybe not persona: " +
		"check that persona runs there, is up to date, and has sharing on under Your devices"
}

func (s Store) sharing() (sharing, error) {
	var x sharing
	err := read(s.path("share.json"), &x)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if x.Peers == nil {
		x.Peers = map[string]*peer{}
	}
	return x, err
}

func (s Store) changeSharing(f func(*sharing)) error {
	mu.Lock()
	defer mu.Unlock()
	x, err := s.sharing()
	if err != nil {
		return err
	}
	f(&x)
	return write(s.path("share.json"), x)
}

// LeaveOut leaves a key (hex public key) out of what this device shares
// from now on, or takes it in again. What was shared already can't be
// taken back.
func (s Store) LeaveOut(key string, out bool) error {
	if !hex64.MatchString(key) {
		return errors.New("devices: that key's public key isn't known here: unlock it once first")
	}
	return s.changeSharing(func(x *sharing) {
		x.LeftOut = slices.DeleteFunc(x.LeftOut, func(k string) bool { return k == key })
		if out {
			x.LeftOut = append(x.LeftOut, key)
		}
	})
}

// LeftOut lists the keys left out.
func (s Store) LeftOut() ([]string, error) {
	x, err := s.sharing()
	return x.LeftOut, err
}

// Shared is entries without the keys left out.
func (s Store) Shared(entries []keyring.Entry) ([]keyring.Entry, error) {
	out, err := s.LeftOut()
	if err != nil {
		return nil, err // rather than share a key that was left out
	}
	return slices.DeleteFunc(slices.Clone(entries), func(e keyring.Entry) bool { return slices.Contains(out, e.PubKey) }), nil
}

// Sharer shares a Store's records through cindertunnel.
type Sharer struct {
	Store Store
	URL   string // cindertunnel's address; "" is its default
	// Entries lists the keys here; Relays are the ones persona uses.
	Entries func() []keyring.Entry
	Relays  []string
	Now     func() time.Time
	// OnImport is called after a round took in records.
	OnImport func()

	again  atomic.Bool
	round  sync.Mutex // one round, or one change of the switch, at a time
	mu     sync.Mutex // the rest
	cancel context.CancelFunc
	status Status
}

// PeerStatus is another device in My devices.
type PeerStatus struct {
	Name    string `json:"name"`
	State   string `json:"state"`   // a sentence part: "has your latest records"
	Problem string `json:"problem"` // its records weren't taken, and why
}

// Status is what the app shows about sharing.
type Status struct {
	On      bool         `json:"on"`
	Host    bool         `json:"host"`
	Asking  bool         `json:"asking"` // waiting for the user in cindertunnel
	Problem string       `json:"problem"`
	Checked string       `json:"checked"` // the last round without a problem
	Peers   []PeerStatus `json:"peers"`
}

// Status says how sharing is going, without asking cindertunnel.
func (s *Sharer) Status() Status {
	x, err := s.Store.sharing()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.On, st.Host, st.Asking = x.On && x.Token != "", x.Host, s.cancel != nil
	st.Peers = append([]PeerStatus{}, st.Peers...)
	switch {
	case err != nil:
		st.Problem = strings.TrimPrefix(err.Error(), "devices: ")
	case x.On && x.Token == "" && !st.Asking && st.Problem == "":
		st.Problem = tunnel.ErrNotAllowed.Error() + ": turn sharing on again"
	}
	return st
}

func (s *Sharer) setProblem(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.Problem = ""
	if err != nil {
		s.status.Problem = strings.TrimPrefix(err.Error(), "devices: ")
		return
	}
	s.status.Checked = s.Now().UTC().Format(time.RFC3339)
}

// TurnOn asks cindertunnel's user to allow persona, waits for the
// answer, and runs the first round. host makes this device the one that
// hosts the name, which needs a cindertunnel license.
func (s *Sharer) TurnOn(ctx context.Context, host bool) error {
	ctx, cancel := context.WithTimeout(ctx, askWait)
	defer cancel()
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return errors.New("persona is already asking: answer it in cindertunnel, under Apps")
	}
	s.cancel, s.status.Problem = cancel, ""
	s.mu.Unlock()
	err := s.turnOn(ctx, host)
	s.mu.Lock()
	s.cancel = nil
	s.mu.Unlock()
	if errors.Is(err, context.Canceled) {
		return nil // turned off meanwhile
	}
	if err != nil {
		s.setProblem(err)
		return err
	}
	return s.Round(ctx)
}

func (s *Sharer) turnOn(ctx context.Context, host bool) error {
	x, err := s.Store.sharing()
	if err != nil {
		return err
	}
	scopes := tunnel.Scopes(host)
	c := tunnel.Client{URL: s.URL, Token: x.Token}
	if x.Token != "" { // no need to ask twice for the same
		have, err := c.Granted(ctx)
		switch {
		case errors.Is(err, tunnel.ErrNotAllowed) || (err == nil && slices.ContainsFunc(scopes, func(w string) bool { return !slices.Contains(have, w) })):
			c.Token = ""
		case err != nil:
			return err
		}
	}
	if c.Token == "" {
		if c.Token, err = c.RequestAccess(ctx, scopes); err != nil {
			return err
		}
	}
	s.round.Lock()
	defer s.round.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if x.Host && !host {
		_ = c.Unhost(ctx) // an app without host: may not; Round says if two host
	}
	// The group is taken from cindertunnel now, and held to from here on.
	return s.Store.changeSharing(func(x *sharing) {
		x.On, x.Host, x.Token, x.Group, x.Peers = true, host, c.Token, "", map[string]*peer{}
	})
}

// TurnOff stops sharing. What was received stays. The token is kept, so
// turning it on again needs no new answer; removing persona in
// cindertunnel's Apps ends that.
func (s *Sharer) TurnOff(ctx context.Context) error {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.round.Lock()
	defer s.round.Unlock()
	x, err := s.Store.sharing()
	if err != nil {
		return err
	}
	if x.Host && x.Token != "" {
		_ = tunnel.Client{URL: s.URL, Token: x.Token}.Unhost(ctx) // not running: it hosts a name nobody uses
	}
	s.mu.Lock()
	s.status = Status{}
	s.mu.Unlock()
	return s.Store.changeSharing(func(x *sharing) { x.On, x.Group, x.Peers = false, "", nil })
}

// Again has the next round send everything again, and ask the others for
// all of theirs: records may have been removed on either side.
func (s *Sharer) Again() { s.again.Store(true) }

// Round receives and sends once. It does nothing while sharing is off.
func (s *Sharer) Round(ctx context.Context) error {
	s.round.Lock()
	defer s.round.Unlock()
	x, err := s.Store.sharing()
	if err == nil && (!x.On || x.Token == "") {
		return nil
	}
	if err == nil {
		err = s.run(ctx, x)
	}
	if errors.Is(err, tunnel.ErrNotAllowed) {
		if cerr := s.Store.changeSharing(func(y *sharing) {
			if y.Token == x.Token {
				y.Token = ""
			}
		}); cerr != nil {
			err = cerr
		} else {
			err = errors.New(tunnel.ErrNotAllowed.Error() + ": turn sharing on again")
		}
	}
	s.setProblem(err)
	return err
}

func (s *Sharer) run(ctx context.Context, x sharing) error {
	c := tunnel.Client{URL: s.URL, Token: x.Token}
	d, err := c.Devices(ctx)
	if err != nil {
		return err
	}
	if x.Group == "" {
		x.Group = d.Group.ID
	}
	if x.Group != d.Group.ID {
		return errors.New("cindertunnel's My devices is a new group since sharing was turned on. If you made it, turn sharing off and on again")
	}
	if x.Host {
		if err := s.host(ctx, c, d); err != nil {
			return err
		}
	}
	if s.again.Swap(false) {
		for _, p := range x.Peers {
			p.Hash, p.Asked = "", 0 // what is still queued isn't sent twice
		}
	}
	keep := func() error {
		return s.Store.changeSharing(func(y *sharing) {
			if y.On && y.Token == x.Token { // not turned off by another process meanwhile
				y.Group, y.Peers = x.Group, x.Peers
			}
		})
	}
	// Reading first: a device that asks is answered in the same round.
	problems, withheld, err := s.receive(ctx, c, d, &x)
	if err != nil {
		_ = keep() // what was read is gone from cindertunnel
		return err
	}
	states, sendErr := s.send(ctx, c, d, &x)
	if err := keep(); err != nil {
		return err
	}
	var peers []PeerStatus
	for id, name := range d.Group.Members {
		if id == d.Self {
			continue
		}
		if n, err := CleanName(name); err == nil {
			name = n
		} else {
			name = "device " + id[:6]
		}
		peers = append(peers, PeerStatus{Name: name, State: states[id], Problem: problems[id]})
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].Name < peers[j].Name })
	s.mu.Lock()
	s.status.Peers = peers
	s.mu.Unlock()
	if sendErr == nil && withheld > 0 {
		sendErr = errLapsed
	}
	return sendErr
}

var errLapsed = errors.New("the cindertunnel license on the device that hosts the sharing has lapsed")

// host keeps the name hosted here and open to exactly the owner's other
// devices.
func (s *Sharer) host(ctx context.Context, c tunnel.Client, d tunnel.Devices) error {
	open, err := c.Host(ctx)
	if tunnel.Code(err) == http.StatusPaymentRequired {
		return errors.New("hosting the sharing needs a cindertunnel license on this computer. Get one there, or host on a device that has one")
	}
	if err != nil {
		return err
	}
	attached := map[string]bool{}
	for _, f := range open {
		if d.Group.Members[f.Device] != "" {
			attached[f.Device] = true
			continue
		}
		if f.ID != "" { // removed from My devices, but still a friend
			if err := c.Detach(ctx, f.ID); err != nil {
				return err
			}
		}
	}
	for dev, friend := range d.Friend {
		if !attached[dev] {
			if err := c.Attach(ctx, friend); err != nil {
				return err
			}
		}
	}
	return nil
}

// receive takes in what arrived. problems says, by device, why its
// records weren't taken.
func (s *Sharer) receive(ctx context.Context, c tunnel.Client, d tunnel.Devices, x *sharing) (problems map[string]string, withheld int, err error) {
	problems = map[string]string{}
	took := false
	defer func() {
		if took && s.OnImport != nil {
			s.OnImport()
		}
	}()
	for {
		items, held, err := c.Inbox(ctx)
		if err != nil {
			return problems, held, err
		}
		var done []string
		for _, it := range items {
			from := d.Device[it.From]
			var a ask
			var got receipt
			p := x.Peers[from]
			if p == nil && from != "" {
				p = &peer{}
				x.Peers[from] = p
			}
			switch {
			case from == "":
				if s.Now().Sub(it.ReceivedAt) < strangerWait {
					continue
				}
			case json.Unmarshal(it.Data, &a) == nil && a.Ask > 0:
				p.resend()
			case json.Unmarshal(it.Data, &got) == nil && len(got.Got) > 0:
				for _, id := range got.Got {
					if slices.Contains(p.Items, id) && !slices.Contains(p.Read, id) {
						p.Read = append(p.Read, id)
						if got.Problem != "" {
							p.Refused = tunnel.Clean(got.Problem)
						}
					}
				}
			default:
				_, err := s.Store.ImportFrom(bytes.NewReader(it.Data), s.Now(), from, d.Group.Members[from])
				var no Refused
				if errors.As(err, &no) {
					problems[from] = string(no)
				} else if err != nil {
					return problems, held, err // this computer's fault: keep the item
				} else {
					took = true
				}
				var want struct{ Receipt bool }
				if json.Unmarshal(it.Data, &want) == nil && want.Receipt {
					p.Owed = append(p.Owed, it.ID)
					if no != "" {
						p.OwedWhy = string(no)
					}
				}
			}
			done = append(done, it.ID)
		}
		if len(done) == 0 {
			return problems, held, nil
		}
		if err := c.Ack(ctx, done); err != nil {
			return problems, held, err
		}
	}
}

// send gives every other device this one's records, if they changed. It
// returns each one's state in words.
func (s *Sharer) send(ctx context.Context, c tunnel.Client, d tunnel.Devices, x *sharing) (map[string]string, error) {
	states := map[string]string{}
	entries, err := s.Store.Shared(s.Entries())
	if err != nil {
		return states, err
	}
	rec, err := s.Store.Export(entries, s.Relays, s.Now())
	if err != nil {
		return states, err
	}
	rec.Receipt = true
	items, hash, err := split(rec)
	if err != nil {
		return states, err
	}
	out, err := c.Outgoing(ctx)
	if err != nil {
		return states, err
	}
	for id := range x.Peers {
		if _, ok := d.Group.Members[id]; !ok {
			delete(x.Peers, id)
		}
	}
	for dev := range d.Group.Members {
		if dev == d.Self {
			continue
		}
		friend := d.Friend[dev]
		if friend == "" {
			states[dev] = "isn't connected to this computer in cindertunnel"
			continue
		}
		p := x.Peers[dev]
		if p == nil {
			p = &peer{}
			x.Peers[dev] = p
		}
		if out[p.AskItem].State == tunnel.Delivered {
			p.AskItem = "" // cindertunnel forgets it after a week; it did arrive
		}
		if len(p.Owed) > 0 {
			raw, _ := json.Marshal(receipt{p.Owed, p.OwedWhy})
			if _, err := c.Send(ctx, friend, raw); err != nil {
				return states, sendProblem(err)
			}
			p.Owed, p.OwedWhy = nil, ""
		}
		if (p.Asked != reads && (p.AskItem == "" || out[p.AskItem].State != tunnel.Queued)) || (p.AskItem != "" && lost(out, p.AskItem, friend) && s.Now().Sub(p.Sent) >= retryAfter) {
			raw, _ := json.Marshal(ask{reads})
			if p.AskItem, err = c.Send(ctx, friend, raw); err != nil {
				return states, sendProblem(err)
			}
			p.Asked = reads
		}
		waiting, failed, why := false, false, ""
		for _, id := range p.Items {
			if o := out[id]; o.State == tunnel.Queued && o.To == friend {
				waiting = true
			} else if !p.Delivered && lost(out, id, friend) {
				failed, why = true, o.Error
			}
		}
		if waiting {
			states[dev] = "gets your records when it's online"
			continue
		}
		if len(p.Items) > 0 && !failed {
			p.Delivered = true
			if p.Hash == hash {
				states[dev] = p.state(s.Now())
				continue
			}
		}
		if failed && s.Now().Sub(p.Sent) < retryAfter {
			states[dev] = "didn't take your records; trying again soon"
			if why != "" {
				states[dev] += " (" + why + ")"
			}
			continue
		}
		p.resend()
		p.Hash, p.Sent = hash, s.Now().UTC()
		for _, raw := range items {
			id, err := c.Send(ctx, friend, raw)
			if err != nil {
				p.Hash = "" // all of it again next time
				return states, sendProblem(err)
			}
			p.Items = append(p.Items, id)
		}
		states[dev] = "is being sent your latest records"
	}
	return states, nil
}

// lost reports whether item id won't reach friend: it failed, is waiting
// for a friend entry since replaced, or cindertunnel doesn't list it.
func lost(out map[string]tunnel.Sent, id, friend string) bool {
	o, ok := out[id]
	return !ok || o.State == tunnel.Failed || (o.State == tunnel.Queued && o.To != friend)
}

func sendProblem(err error) error {
	switch tunnel.Code(err) {
	case http.StatusPaymentRequired:
		return errLapsed
	case http.StatusConflict:
		if strings.Contains(err.Error(), "hosts here") {
			return errors.New("more than one of your devices hosts the sharing. Turn hosting off on all but one")
		}
		return errors.New("no device of yours hosts the sharing yet, or it hasn't been in touch. Turn sharing on with hosting on a device that has a cindertunnel license")
	}
	return err
}

// split cuts records into items under the size limit, each a Records of
// its own with the device and its keys, and hashes what they say (not
// when they were made).
func split(r Records) (items [][]byte, hash string, err error) {
	h := r
	h.Made = time.Time{}
	raw, err := json.Marshal(h)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	part := r
	part.Signed, part.Pending = []Signed{}, []Proof{}
	base, err := json.Marshal(part)
	if err != nil {
		return nil, "", err
	}
	if len(base) > maxItem/2 {
		return nil, "", errors.New("devices: too many keys here to share through cindertunnel")
	}
	size := len(base)
	flush := func() {
		var b []byte
		if b, err = json.Marshal(part); err == nil {
			items = append(items, b)
		}
		part.Signed, part.Pending, size = []Signed{}, []Proof{}, len(base)
	}
	// room starts a new item when v doesn't fit in this one.
	room := func(v any) {
		b, _ := json.Marshal(v)
		if size+len(b)+1 > maxItem {
			flush()
		}
		size += len(b) + 1
	}
	for _, x := range r.Signed {
		room(x)
		part.Signed = append(part.Signed, x)
	}
	for _, x := range r.Pending {
		room(x)
		part.Pending = append(part.Pending, x)
	}
	flush()
	return items, hex.EncodeToString(sum[:]), err
}
