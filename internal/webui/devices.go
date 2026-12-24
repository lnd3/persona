package webui

// The owner's other devices (D006): their records come in as a file and
// are shown with the device's name. They never hide a warning; the
// user's answer here does.

import (
	"net/http"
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
	out := []deviceView{}
	for _, d := range list {
		v := deviceView{ID: d.ID, Name: d.Name, Made: d.Made.Format(time.RFC3339), Received: d.Received.Format(time.RFC3339),
			Signed: len(d.Signed), Keys: []deviceKeyView{}, Relays: d.Relays}
		for _, k := range d.Keys {
			v.Keys = append(v.Keys, deviceKeyView{Label: k.Label, Npub: npub(k.Key)})
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"self": self, "devices": out})
}

// handleDevicesExport is a download: this device's records.
func (s *Server) handleDevicesExport(w http.ResponseWriter, r *http.Request) {
	rec, err := s.devices().Export(s.entries(), s.cfg.Relays, s.cfg.Now())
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
