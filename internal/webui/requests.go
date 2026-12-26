package webui

// Asking another of the owner's devices for a grant, and answering one
// (D006 stage 3). The request goes with this device's records; the
// answer is a grant on the relays, which the key here accepts by itself
// if it gives no more than was asked for.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lnd3/persona/internal/devices"
	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/keyring"
)

const (
	// The relays are asked for an answer every minute while a request is
	// new, then every slowAsk, and at once when a device's records come
	// in or a key is unlocked.
	newFor  = 30 * time.Minute
	slowAsk = 10 * time.Minute
)

// How a request of this device stands.
const (
	reqWaiting = "waiting"
	reqLocked  = "locked"  // the grant is there; the key must be unlocked to accept it
	reqSigner  = "signer"  // the grant is there; accepting it asks the key's signer
	reqDiffers = "differs" // it gives more than was asked for: the user accepts it, or not
)

type reqState struct{ state, why string }

// askingView is another device's request, for the user to answer here.
type askingView struct {
	Ref    string   `json:"ref"`
	Device string   `json:"device"`
	Label  string   `json:"label"` // the key's name on that device
	Npub   string   `json:"npub"`
	From   string   `json:"from"` // the key here that would give the grant
	Can    []string `json:"can"`
	Days   int      `json:"days"`
	Name   string   `json:"name"`
	Made   string   `json:"made"`
}

// askedView is a request of this device.
type askedView struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"` // the key here that asks
	Npub     string   `json:"npub"`
	From     string   `json:"from"` // what the other device calls the key asked
	Can      []string `json:"can"`
	Days     int      `json:"days"`
	Made     string   `json:"made"`
	State    string   `json:"state"`
	Why      string   `json:"why,omitempty"`
	Declined string   `json:"declined,omitempty"` // the devices that say so
}

// requestViews are both kinds, for the page's state.
func (s *Server) requestViews(entries []keyring.Entry) (asking []askingView, asked []askedView) {
	asking, asked = []askingView{}, []askedView{}
	name := func(key string) string {
		for _, e := range entries {
			if e.PubKey == key {
				return e.Label
			}
		}
		return ""
	}
	in, _ := s.devices().Asking(entries)
	for _, a := range in {
		asking = append(asking, askingView{Ref: a.Ref, Device: a.Device, Label: a.Label, Npub: npub(a.Key), From: name(a.From),
			Can: a.Can, Days: a.Days, Name: a.Name, Made: a.Made.Format(time.RFC3339)})
	}
	mine, _ := s.devices().Asked()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range mine {
		v := askedView{ID: r.ID, Label: name(r.Key), Npub: npub(r.Key), From: s.shared.KeyName(r.From), Can: r.Can, Days: r.Days,
			Made: r.Made.Format(time.RFC3339), State: reqWaiting, Declined: s.shared.DeclinedBy(r.ID)}
		if v.From == "" {
			v.From = npub(r.From)
		}
		if st, ok := s.reqStates[r.ID]; ok {
			v.State, v.Why = st.state, st.why
		}
		asked = append(asked, v)
	}
	return asking, asked
}

// wakeShare has RunShare go now.
func (s *Server) wakeShare() {
	select {
	case s.shareNow <- struct{}{}:
	default:
	}
}

// newRequest checks a request for a grant from the key fromNpub on
// another device; its Key comes later, when the key is made.
func (s *Server) newRequest(key, fromNpub string, can []string, days int, name string) (devices.Request, error) {
	from, err := parseNpub(strings.TrimSpace(fromNpub))
	if err != nil {
		return devices.Request{}, errors.New("pick the key on your other device to ask")
	}
	if e, ok := s.find(from); ok {
		return devices.Request{}, errors.New(e.Label + " is on this computer: give the grant from it here")
	}
	if days == 0 {
		days = int(grant.SuggestedWindow.Hours() / 24)
	}
	return s.devices().NewRequest(devices.Request{Key: key, From: from, Can: can, Days: days, Name: name}, s.cfg.Now())
}

// handleAsk asks another device for a grant to a key here.
func (s *Server) handleAsk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string   `json:"label"` // the key here
		From  string   `json:"from"`  // npub, held by another device
		Can   []string `json:"can"`
		Days  int      `json:"days"`
		Name  string   `json:"name"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	e, ok := s.entry(req.Label)
	if !ok || e.PubKey == "" {
		fail(w, http.StatusBadRequest, "pick a key here that has been unlocked once")
		return
	}
	q, err := s.newRequest(e.PubKey, req.From, req.Can, req.Days, req.Name)
	if err == nil {
		err = s.devices().Ask(q)
	}
	if err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "devices: "))
		return
	}
	s.wakeShare()
	s.handleState(w, r)
}

func (s *Server) handleUnask(w http.ResponseWriter, r *http.Request) {
	s.devicePost(w, r, func(v map[string]string) error {
		defer s.wakeShare()
		return s.devices().Unask(v["id"])
	}, s.handleState)
}

func (s *Server) handleDecline(w http.ResponseWriter, r *http.Request) {
	s.devicePost(w, r, func(v map[string]string) error {
		defer s.wakeShare()
		return s.devices().Settle(v["ref"], devices.Declined)
	}, s.handleState)
}

// asking finds the open request ref and checks that it's one the key
// from can answer, for the grantee to.
func (s *Server) asking(ref, from, to string) error {
	all, err := s.devices().Asking(s.entries())
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.Ref == ref {
			if a.From != from {
				return errors.New("that request asks another key for the grant")
			}
			if a.Key != to {
				return errors.New("that request is for another key")
			}
			return nil
		}
	}
	return errors.New("that request isn't open any more")
}

// checkRequests looks for answers to this device's requests and accepts
// what fits, and tells the tray about other devices' new requests. Only
// RunShare calls it, so it never runs twice at once.
func (s *Server) checkRequests(ctx context.Context, woken bool) {
	s.loadShared()
	entries := s.entries()
	if in, err := s.devices().Asking(entries); err == nil {
		for _, a := range in {
			if !slices.Contains(s.reqTold, a.Ref) {
				s.reqTold = append(s.reqTold, a.Ref)
				if s.cfg.OnRequest != nil {
					s.cfg.OnRequest(a.Device)
				}
			}
		}
	}
	mine, err := s.devices().Asked()
	if err != nil || len(mine) == 0 {
		return
	}
	now := s.cfg.Now()
	due := woken || now.Sub(s.reqChecked) >= slowAsk
	for _, r := range mine {
		due = due || now.Sub(r.Made) < newFor
	}
	if !due {
		return
	}
	s.reqChecked = now
	for _, r := range mine {
		st := s.checkRequest(ctx, r, entries)
		s.mu.Lock()
		s.reqStates[r.ID] = st
		s.mu.Unlock()
	}
}

func (s *Server) checkRequest(ctx context.Context, r devices.Request, entries []keyring.Entry) reqState {
	i := slices.IndexFunc(entries, func(e keyring.Entry) bool { return e.PubKey == r.Key })
	if i < 0 {
		return reqState{reqWaiting, "its key isn't here any more"}
	}
	c, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	list, err := grant.List(c, s.cfg.Events, r.Key, s.cfg.Now())
	cancel()
	if err != nil {
		return reqState{reqWaiting, "the relays couldn't be asked: " + err.Error()}
	}
	out := reqState{state: reqWaiting}
	for _, l := range list {
		if !r.Answers(l) {
			continue
		}
		if l.Accepted {
			_ = s.devices().Unask(r.ID) // done, here or by hand
			return out
		}
		if err := r.Fits(l.Grant); err != nil {
			if out.state == reqWaiting {
				out = reqState{reqDiffers, err.Error()}
			}
			continue
		}
		if entries[i].InSigner {
			// Its signer asks the user each time, so the user says when.
			out = reqState{reqSigner, ""}
			continue
		}
		key := s.key(ctx, entries[i])
		if key == nil {
			out = reqState{reqLocked, ""}
			continue
		}
		acc, err := grant.NewAccept(key.Persona, l.Event)
		if err == nil {
			_, err = s.sendSigned(ctx, entries[i], acc)
		}
		if err != nil {
			return reqState{reqWaiting, "the grant came, but accepting it failed: " + err.Error()}
		}
		_ = s.devices().Unask(r.ID)
		return out
	}
	return out
}
