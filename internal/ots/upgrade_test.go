package ots

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// calendar is a fake OpenTimestamps calendar: it takes any stamp, then
// answers upgrades with status (200 is a finished path), or not at all
// when hang is set.
func calendar(t *testing.T, status int, hang bool) string {
	t.Helper()
	attest := func(magic string, payload []byte) []byte {
		b, _ := hex.DecodeString("00" + magic)
		return append(append(b, byte(len(payload))), payload...)
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Write(attest("83dfe30d2ef90c8e", append([]byte{byte(len(srv.URL))}, srv.URL...)))
			return
		}
		if hang {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(status)
		if status == 200 {
			w.Write(attest("0588960d73d71901", []byte{100})) // block 100
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestUpgradeDirTellsWaitingFromFailing(t *testing.T) {
	id := strings.Repeat("ab", 32)
	relayDown := errors.New("no relay took it")
	for _, tc := range []struct {
		name       string
		status     []int // one calendar each; 0 never answers
		publishErr error
		complete   bool
		errHas     string
	}{
		{"all waiting", []int{404, 404}, nil, false, ""},
		{"one down, one waiting", []int{503, 404}, nil, false, "1 of 2 calendars"},
		{"all down", []int{503, 500}, nil, false, "2 of 2 calendars"},
		{"one down, one finished", []int{503, 200}, nil, true, ""},
		{"one hangs, one finished", []int{0, 200}, nil, true, ""},
		{"one hangs, one waiting", []int{0, 404}, nil, false, "1 of 2 calendars"},
		{"finished, relays down", []int{200}, relayDown, false, relayDown.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cals []string
			for _, s := range tc.status {
				cals = append(cals, calendar(t, s, s == 0))
			}
			proof, err := Stamp(context.Background(), id, cals)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := Save(dir, &nostr.Event{ID: id, Kind: 3300}, proof); err != nil {
				t.Fatal(err)
			}
			res, err := UpgradeDir(context.Background(), dir, 300*time.Millisecond, func(ctx context.Context, _ *nostr.Event) error {
				if ctx.Err() != nil {
					t.Error("a slow calendar used up the publishing time")
				}
				return tc.publishErr
			})
			if err != nil || len(res) != 1 {
				t.Fatalf("%+v %v", res, err)
			}
			got := res[0]
			if got.Complete != tc.complete || (got.Err != nil) != (tc.errHas != "") ||
				(got.Err != nil && !strings.Contains(got.Err.Error(), tc.errHas)) {
				t.Fatalf("got %+v", got)
			}
			if _, err := os.Stat(filepath.Join(dir, id+".ots")); (err != nil) != tc.complete {
				t.Fatalf("pending file: %v", err)
			}
		})
	}
}
