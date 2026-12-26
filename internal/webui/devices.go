package webui

// The owner's other devices (D006): their records come in as a file and
// are shown with the device's name. They never hide a warning; the
// user's answer here does.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lnd3/persona/internal/devices"
)

func (s *Server) devices() devices.Store { return devices.Store{Root: s.ring().Root} }

// loadShared rereads the other devices' records. If they can't be read
// it's as if there were none: every warning then stands.
func (s *Server) loadShared() devices.Snapshot {
	sn, err := s.devices().Load()
	if err != nil {
		sn = devices.Snapshot{}
	}
	s.mu.Lock()
	s.shared = sn
	s.mu.Unlock()
	return sn
}

type deviceView struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Made     string          `json:"made"`
	Received string          `json:"received"`
	Signed   int             `json:"signed"`
	Keys     []deviceKeyView `json:"keys"`
	Relays   []string        `json:"relays"`
}

type deviceKeyView struct {
	Label string `json:"label"`
	Npub  string `json:"npub"`
}

// sharedKeyView is a key here, and whether its records are shared.
type sharedKeyView struct {
	Label  string `json:"label"`
	Shared bool   `json:"shared"`
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	self, err := s.devices().Self()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	list, err := s.devices().List()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.loadShared()
	left, err := s.devices().LeftOut()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	keys := []sharedKeyView{}
	for _, e := range s.entries() {
		if e.PubKey != "" {
			keys = append(keys, sharedKeyView{Label: e.Label, Shared: !slices.Contains(left, e.PubKey)})
		}
	}
	out := []deviceView{}
	for _, d := range list {
		v := deviceView{ID: d.ID, Name: d.Shown(), Made: d.Made.Format(time.RFC3339), Received: d.Received.Format(time.RFC3339),
			Signed: len(d.Signed), Keys: []deviceKeyView{}, Relays: d.Relays}
		for _, k := range d.Keys {
			v.Keys = append(v.Keys, deviceKeyView{Label: k.Label, Npub: npub(k.Key)})
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"self": self, "devices": out, "keys": keys, "share": s.sharer.Status()})
}

// handleDevicesExport is a download: this device's records.
func (s *Server) handleDevicesExport(w http.ResponseWriter, r *http.Request) {
	keys, err := s.devices().Shared(s.entries())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	rec, err := s.devices().Export(keys, s.cfg.Relays, s.cfg.Now())
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="persona-records-`+rec.Made.Format("2006-01-02")+`.json"`)
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleDevicesImport(w http.ResponseWriter, r *http.Request) {
	got, err := s.devices().Import(r.Body, s.cfg.Now())
	if err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "devices: "))
		return
	}
	s.loadShared()
	s.wakeShare()
	writeJSON(w, http.StatusOK, got)
}

// devicePost reads a one-value request, runs do, and answers with then.
func (s *Server) devicePost(w http.ResponseWriter, r *http.Request, do func(v map[string]string) error, then http.HandlerFunc) {
	var v map[string]string
	if err := readJSON(r, &v); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	if err := do(v); err != nil {
		fail(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "devices: "))
		return
	}
	s.loadShared()
	then(w, r)
}

func (s *Server) handleDevicesName(w http.ResponseWriter, r *http.Request) {
	s.devicePost(w, r, func(v map[string]string) error {
		_, err := s.devices().SetName(v["name"])
		return err
	}, s.handleDevices)
}

func (s *Server) handleDevicesForget(w http.ResponseWriter, r *http.Request) {
	s.devicePost(w, r, func(v map[string]string) error {
		_, err := s.devices().Forget(v["id"])
		return err
	}, s.handleDevices)
}

func (s *Server) handleDevicesAnswer(w http.ResponseWriter, r *http.Request) {
	s.devicePost(w, r, func(v map[string]string) error {
		_, err := s.devices().Answer(v["id"], v["answer"])
		return err
	}, s.handleState)
}

// RunShare shares with the owner's other devices through cindertunnel,
// every minute while that's on, until ctx ends. While it's off nothing
// contacts cindertunnel. Each time it also looks for answers to the
// grants asked for, which need no cindertunnel.
func (s *Server) RunShare(ctx context.Context) {
	t := time.NewTimer(3 * time.Second)
	defer t.Stop()
	for {
		woken := false
		select {
		case <-ctx.Done():
			return
		case <-s.shareNow:
			woken = true
		case <-t.C:
		}
		got := s.imports.Load()
		_ = s.sharer.Round(ctx) // the status keeps what went wrong
		s.checkRequests(ctx, woken || s.imports.Load() != got)
		t.Reset(time.Minute)
	}
}

func (s *Server) handleShareStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sharer.Status())
}

// handleShare turns sharing on or off, or shares now. Turning on waits
// for the user in cindertunnel, so it goes on after this answers; the
// page follows the status.
func (s *Server) handleShare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Do   string `json:"do"` // on, off or now
		Host bool   `json:"host"`
	}
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	switch req.Do {
	case "on":
		if s.sharer.Status().Asking {
			fail(w, http.StatusConflict, "persona is already asking: answer it in cindertunnel, under Apps")
			return
		}
		go func() { _ = s.sharer.TurnOn(context.WithoutCancel(r.Context()), req.Host) }()
		// Long enough to say at once that cindertunnel isn't there.
		time.Sleep(300 * time.Millisecond)
	case "off":
		if err := s.sharer.TurnOff(r.Context()); err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "now":
		s.sharer.Again()
		s.wakeShare()
	default:
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	s.handleShareStatus(w, r)
}

func (s *Server) handleLeaveOut(w http.ResponseWriter, r *http.Request) {
	s.devicePost(w, r, func(v map[string]string) error {
		e, ok := s.entry(v["label"])
		if !ok {
			return errors.New("no such key here")
		}
		return s.devices().LeaveOut(e.PubKey, v["shared"] != "yes")
	}, s.handleDevices)
}
