package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/lnd3/persona/internal/relays/relaytest"
	"github.com/lnd3/persona/internal/revocation"
)

// What the page says "not accepted" or "nothing unexpected" from names
// the relays that didn't answer, and with none answering there's no
// clean report at all.
func TestMissingRelaysNamed(t *testing.T) {
	e := newEnv(t)
	good, bad := relaytest.Start(t), relaytest.Start(t)
	bad.Deny("blocked: no")
	src := revocation.RelaySource{URLs: []string{good.URL, bad.URL}}
	e.s.cfg.Source, e.s.cfg.Events = src, src
	e.login()
	if w := e.do(http.MethodPost, "/api/create", `{"passphrase":"correct horse"}`, nil); w.Code != 200 {
		t.Fatal(w.Body)
	}
	for _, p := range []string{"/api/tree", "/api/grants"} {
		var d struct{ Missing []string }
		if err := json.Unmarshal(e.do(http.MethodGet, p, "", nil).Body.Bytes(), &d); err != nil || !slices.Equal(d.Missing, []string{bad.URL}) {
			t.Fatalf("%s: %v %q", p, err, d.Missing)
		}
	}
	e.s.Check(context.Background())
	if st := e.state(); st.Report == nil || !slices.Equal(st.Report.Missing, []string{bad.URL}) {
		t.Fatalf("watch: %+v %q", st.Report, st.WatchErr)
	}
	src.URLs = []string{bad.URL}
	e.s.cfg.Source, e.s.cfg.Events = src, src
	e.s.Check(context.Background())
	if e.state().WatchErr == "" {
		t.Fatal("no relay answered, yet the check passed")
	}
}
