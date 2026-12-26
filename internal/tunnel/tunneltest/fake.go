// Package tunneltest stands in for several computers running
// cindertunnel, for tests. It follows the parts of its app API persona
// uses, as read from cinder's internal/tunnelapi (v0.3.71): tokens and
// scopes, a signed My devices chain, one friend id per pair of devices,
// hosted names with a license, and channel items that wait while a
// device is offline.
package tunneltest

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lnd3/persona/internal/tunnel"
)

// Net is the computers and the group they're in.
type Net struct {
	mu    sync.Mutex
	pcs   []*PC
	Chain []tunnel.ChainEntry
	group string
	head  string
	n     int
	Now   func() time.Time
}

// PC is one computer's cindertunnel.
type PC struct {
	net  *Net
	Name string
	ID   string // its My devices id
	URL  string
	priv ed25519.PrivateKey

	// Set through Set.
	Licensed, Lapsed, Offline bool
	Answer                    string // what the user says to a request: "approved" (default), "denied", "pending"

	// Lies makes it list every friend as one of the owner's devices,
	// whatever the signed chain says.
	Lies bool

	Requests int // access requests made
	Calls    int // every request that reached it
	tokens   map[string][]string
	hosting  bool
	attached map[string]bool // friend ids
	inbox    []tunnel.Item
	sent     []sent
}

type sent struct {
	tunnel.Sent
	data []byte
}

// New makes a net whose group has the named computers.
func New(t testing.TB, now func() time.Time, names ...string) (*Net, []*PC) {
	n := &Net{Now: now}
	for i, name := range names {
		n.Add(t, name)
		n.Join(n.pcs[i])
	}
	return n, n.pcs
}

// Add adds a computer that is everyone's friend but not in the group.
func (n *Net) Add(t testing.TB, name string) *PC {
	seed := sha256.Sum256([]byte(name))
	p := &PC{net: n, Name: name, priv: ed25519.NewKeyFromSeed(seed[:]), tokens: map[string][]string{}, attached: map[string]bool{}}
	p.ID = hash(p.pub(), 16)
	s := httptest.NewServer(p)
	t.Cleanup(s.Close)
	p.URL = s.URL
	n.mu.Lock()
	n.pcs = append(n.pcs, p)
	n.mu.Unlock()
	return p
}

func hash(b []byte, n int) string {
	s := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(s[:n])
}

func (p *PC) pub() ed25519.PublicKey { return p.priv.Public().(ed25519.PublicKey) }

func (n *Net) entry(op string, subject *PC, signers ...*PC) {
	raw, _ := json.Marshal(map[string]any{"v": 1, "group": n.group, "seq": len(n.Chain), "prev": n.head, "op": op, "at": 1,
		"device": map[string]string{"id": subject.ID, "pub": base64.RawURLEncoding.EncodeToString(subject.pub()), "name": subject.Name}})
	e := tunnel.ChainEntry{Body: base64.StdEncoding.EncodeToString(raw)}
	for _, s := range signers {
		e.Sigs = append(e.Sigs, struct {
			By  string `json:"by"`
			Sig string `json:"sig"`
		}{s.ID, base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.priv, raw))})
	}
	n.Chain = append(n.Chain, e)
	n.head = hash(raw, 32)
	if len(n.Chain) == 1 {
		n.group = n.head
	}
}

// Join adds p to the group; the first makes it.
func (n *Net) Join(p *PC) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch len(n.Chain) {
	case 0:
		n.entry("create", p, p)
	case 1:
		n.entry("add", p, n.pcs[0])
	default:
		n.entry("add", p, n.pcs[0], n.pcs[1])
	}
}

// Remove takes p out of the group; it stays a friend.
func (n *Net) Remove(p *PC) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.entry("remove", p, n.pcs[0])
}

// NewGroup starts another group with the same first computers.
func (n *Net) NewGroup(pcs ...*PC) {
	n.mu.Lock()
	n.Chain, n.group, n.head = nil, "", ""
	for i, p := range pcs {
		if i == 0 {
			n.entry("create", p, p)
		} else {
			n.entry("add", p, pcs[0])
		}
	}
	n.mu.Unlock()
}

// Set changes a computer's fields, then delivers what can be.
func (p *PC) Set(f func(p *PC)) {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	f(p)
	p.net.deliver()
}

// Revoke removes persona from the computer's Apps.
func (p *PC) Revoke() { p.Set(func(p *PC) { p.tokens = map[string][]string{} }) }

// Put puts data in to's inbox as if p's persona had sent it.
func (p *PC) Put(to *PC, data []byte) {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	p.net.n++
	to.inbox = append(to.inbox, tunnel.Item{ID: fmt.Sprint("x", p.net.n), From: to.friend(p), ReceivedAt: p.net.Now(), Data: data})
}

// Waiting counts the items in the inbox, and those queued to go out.
func (p *PC) Waiting() (in, out int) {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	for _, s := range p.sent {
		if s.State == tunnel.Queued {
			out++
		}
	}
	return len(p.inbox), out
}

// SentItems counts everything p's persona ever sent.
func (p *PC) SentItems() int {
	p.net.mu.Lock()
	defer p.net.mu.Unlock()
	return len(p.sent)
}

// friend is the id p knows o by.
func (p *PC) friend(o *PC) string { return "f-" + hash([]byte(p.ID+o.ID), 6) }

func (n *Net) by(p *PC, friend string) *PC {
	for _, o := range n.pcs {
		if o != p && p.friend(o) == friend {
			return o
		}
	}
	return nil
}

// hosts lists the computers hosting the name for p.
func (n *Net) hosts(p *PC) []*PC {
	var out []*PC
	for _, o := range n.pcs {
		if o.hosting && (o == p || o.attached[o.friend(p)]) {
			out = append(out, o)
		}
	}
	return out
}

func (n *Net) deliver() {
	for _, p := range n.pcs {
		for i := range p.sent {
			s := &p.sent[i]
			to := n.by(p, s.To)
			if s.State != tunnel.Queued || p.Offline || to == nil || to.Offline {
				continue
			}
			s.State = tunnel.Delivered
			to.inbox = append(to.inbox, tunnel.Item{ID: s.ID, From: to.friend(p), ReceivedAt: n.Now(), Data: s.data})
		}
	}
}

func (p *PC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n := p.net
	n.mu.Lock()
	defer n.mu.Unlock()
	p.Calls++
	answer := func(code int, v map[string]any) {
		v["status"] = "ok"
		if code != 200 {
			v["status"] = "error"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	no := func(code int, detail string) { answer(code, map[string]any{"detail": detail}) }
	var in struct {
		Scopes   []string `json:"scopes"`
		To       string   `json:"to"`
		FriendID string   `json:"friend_id"`
		Data     []byte   `json:"data"`
		IDs      []string `json:"ids"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	switch r.URL.Path {
	case "/v1/apps/request":
		p.Requests++
		p.tokens[fmt.Sprintf("asked-%d", p.Requests)] = in.Scopes
		answer(200, map[string]any{"id": fmt.Sprint(p.Requests), "state": "pending"})
		return
	case "/v1/apps/request/wait":
		switch p.Answer {
		case "", "approved":
			tok := fmt.Sprintf("token-%s-%d", p.Name, p.Requests)
			p.tokens[tok] = p.tokens[fmt.Sprintf("asked-%d", p.Requests)]
			answer(200, map[string]any{"state": "approved", "token": tok})
		default:
			answer(200, map[string]any{"state": p.Answer})
		}
		return
	}
	scopes, ok := p.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		no(401, "unknown or revoked app token")
		return
	}
	need := func(any ...string) bool {
		for _, s := range any {
			if slices.Contains(scopes, s) {
				return true
			}
		}
		no(403, "this app wasn't granted "+any[0])
		return false
	}
	lapsed := func(o *PC) bool { return !o.Licensed || o.Lapsed }
	const dir, ch = "/v1/app/directories/persona/", "/v1/app/channels/persona/records/"
	action := r.URL.Path
	switch {
	case strings.HasPrefix(action, dir):
		if !need("host:persona") {
			return
		}
		action = strings.TrimPrefix(action, dir)
		if action != "host" && action != "unhost" && !need("attach:persona") {
			return
		}
	case strings.HasPrefix(action, ch):
		if !need("host:persona", "use:persona") {
			return
		}
	}
	g, _ := tunnel.CheckChain(n.Chain)
	dirs := func() map[string]any {
		friends := []map[string]string{}
		for f := range p.attached {
			dev := n.by(p, f).ID
			if g.Members[dev] == "" {
				dev = ""
			}
			friends = append(friends, map[string]string{"id": f, "device": dev})
		}
		if !p.hosting {
			return map[string]any{}
		}
		return map[string]any{"directories": []any{map[string]any{"name": "persona", "friends": friends}}}
	}
	switch action {
	case "/v1/app/whoami":
		answer(200, map[string]any{"scopes": scopes})
	case "/v1/app/devices":
		if !need("devices:read") {
			return
		}
		members := []map[string]any{}
		for _, o := range n.pcs {
			if g.Members[o.ID] == "" && !p.Lies {
				continue
			}
			m := map[string]any{"id": o.ID, "name": o.Name, "self": o == p}
			if o != p {
				m["friend_id"], m["friend_ids"] = p.friend(o), []string{p.friend(o)}
			}
			members = append(members, m)
		}
		answer(200, map[string]any{"self_id": p.ID, "members": members, "chain": n.Chain})
	case "host":
		if lapsed(p) {
			no(402, "hosting a directory needs a cindertunnel license on this device")
			return
		}
		p.hosting = true
		answer(200, dirs())
	case "unhost":
		p.hosting, p.attached = false, map[string]bool{}
		answer(200, dirs())
	case "attach":
		p.attached[in.FriendID] = true
		answer(200, dirs())
	case "detach":
		delete(p.attached, in.FriendID)
		answer(200, dirs())
	case ch + "send":
		hosts := n.hosts(p)
		switch {
		case len(in.Data) == 0 || len(in.Data) > tunnel.MaxItem:
			no(400, "an item must be 1 byte to 256 KiB")
		case n.by(p, in.To) == nil:
			no(400, "no such friend")
		case len(hosts) == 0:
			no(409, `this device neither hosts "persona" nor is attached to it`)
		case len(hosts) > 1:
			no(409, fmt.Sprintf(`"persona" has %d hosts here; say which with "host"`, len(hosts)))
		case lapsed(hosts[0]):
			no(402, "the host's cindertunnel license has lapsed")
		default:
			n.n++
			id := fmt.Sprint("i", n.n)
			p.sent = append(p.sent, sent{Sent: tunnel.Sent{ID: id, To: in.To, State: tunnel.Queued}, data: in.Data})
			n.deliver()
			answer(200, map[string]any{"id": id})
		}
	case ch + "inbox":
		if h := n.hosts(p); len(h) == 1 && lapsed(h[0]) {
			answer(200, map[string]any{"items": []any{}, "withheld": len(p.inbox)})
			return
		}
		answer(200, map[string]any{"items": p.inbox[:min(50, len(p.inbox))]})
	case ch + "ack":
		p.inbox = slices.DeleteFunc(p.inbox, func(it tunnel.Item) bool { return slices.Contains(in.IDs, it.ID) })
		w.WriteHeader(http.StatusNoContent)
	case ch + "outgoing":
		out := []tunnel.Sent{}
		for _, s := range p.sent {
			out = append(out, s.Sent)
		}
		answer(200, map[string]any{"outgoing": out})
	default:
		no(404, "no such app route")
	}
}

// Fail marks everything p sent as refused by the receiver.
func (p *PC) Fail(why string) {
	p.Set(func(p *PC) {
		for i := range p.sent {
			p.sent[i].State, p.sent[i].Error = tunnel.Failed, why
		}
	})
}

// ForgetSent drops the list of sent items, as cindertunnel does after a
// week.
func (p *PC) ForgetSent() { p.Set(func(p *PC) { p.sent = nil }) }
