package webui

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/tunnel/tunneltest"
)

const relCan = `["org.cinderapps.hearth.software.release:app=persona"]`

// twoDevices are a desktop holding the identity and a new laptop, on the
// same relays, that have each other's records.
func twoDevices(t *testing.T) (desk, lap *env, identity string) {
	desk, lap = newEnv(t), newEnv(t)
	lap.s.cfg.Events, lap.s.cfg.Publish = desk.src, desk.src.publish
	lap.now, desk.now = time.Now(), time.Now()
	for _, e := range []*env{desk, lap} {
		e.login()
		e.post("/api/create", `{"passphrase":"correct horse"}`, 200)
	}
	desk.post("/api/devices/name", `{"name":"desktop"}`, 200)
	lap.post("/api/devices/name", `{"name":"laptop"}`, 200)
	sendRecords(desk, lap)
	return desk, lap, npub(desk.s.actingKey(context.Background()).Persona.PublicKey)
}

func sendRecords(from, to *env) {
	from.now = from.now.Add(time.Second)
	to.post("/api/devices/import", from.do(http.MethodGet, "/api/devices/export", "", nil).Body.String(), 200)
}

func (e *env) check() { e.s.checkRequests(context.Background(), true) }

func TestNewDeviceGetsAGrant(t *testing.T) {
	desk, lap, id := twoDevices(t)
	var told []string
	desk.s.cfg.OnRequest = func(d string) { told = append(told, d) }
	// Refused before a key is made: a key nobody holds, nothing asked for.
	other := strings.Replace(newKey(`"laptop-builds"`, id), id, npub(strings.Repeat("ab", 32)), 1)
	lap.post("/api/keys/new", other, 400)
	lap.post("/api/keys/new", strings.Replace(newKey(`"laptop-builds"`, id), relCan, "[]", 1), 400)
	if len(lap.state().Keys) != 1 {
		t.Fatal("a refused request made a key")
	}
	lap.post("/api/keys/new", newKey(`"laptop-builds"`, id), 200)
	st := lap.state()
	if len(st.Asked) != 1 || st.Asked[0].State != reqWaiting || st.Asked[0].From != "main on desktop" || st.Asked[0].Label != "laptop-builds" {
		t.Fatalf("asked %+v", st.Asked)
	}
	lap.check()

	sendRecords(lap, desk)
	desk.check()
	desk.check()
	if len(told) != 1 || told[0] != "laptop" {
		t.Fatalf("told %v", told)
	}
	in := desk.state().Asking
	if len(in) != 1 || in[0].Device != "laptop" || in[0].Label != "laptop-builds" || in[0].Npub != st.Asked[0].Npub || in[0].From != "main" || in[0].Days != 30 {
		t.Fatalf("asking %+v", in)
	}
	// Nothing is signed by a request arriving.
	if n := len(desk.src.evs); n != 0 {
		t.Fatalf("%d events before the user answered", n)
	}
	body := `{"to":"` + in[0].Npub + `","can":` + relCan + `,"days":30,"label":"x","request":"` + in[0].Ref + `"}`
	// Answering it with another key, or for another grantee, is refused.
	desk.post("/api/grant", strings.Replace(body, in[0].Npub, npub("79be667ef9dcbbac55a06295ce870b07029bfcdb2dce28d959f2815b16f81798"), 1), 409)
	desk.post("/api/keys/new", `{"label":"other","passphrase":"correct horse"}`, 200)
	desk.post("/api/grant", body, 409)
	desk.post("/api/act-as", `{"label":"main"}`, 200)
	desk.post("/api/grant", body, 200)
	if n := desk.state().Asking; len(n) != 0 {
		t.Fatalf("still asking: %+v", n)
	}
	desk.post("/api/grant", body, 409) // once

	// The laptop's key is locked: it waits for that, and says so.
	lap.post("/api/lock", "{}", 204)
	lap.check()
	if a := lap.state().Asked; len(a) != 1 || a[0].State != reqLocked {
		t.Fatalf("locked: %+v", a)
	}
	lap.post("/api/unlock", `{"passphrase":"correct horse"}`, 200)
	lap.check()
	if a := lap.state().Asked; len(a) != 0 {
		t.Fatalf("still waiting: %+v", a)
	}
	list, err := grant.List(context.Background(), desk.src, lapKey(lap, "laptop-builds"), lap.now)
	if err != nil || len(list) != 1 || !list[0].Active() {
		t.Fatalf("grants %+v %v", list, err)
	}
	n := len(desk.src.evs)
	lap.check()
	if len(desk.src.evs) != n {
		t.Fatal("accepted twice")
	}
}

func newKey(label, ask string) string {
	return `{"label":` + label + `,"passphrase":"correct horse","ask":"` + ask + `","grant":{"can":` + relCan + `,"days":30,"label":"x"}}`
}

func lapKey(e *env, label string) string {
	en, _ := e.s.entry(label)
	return en.PubKey
}

// A grant that gives more than was asked for is never accepted unseen.
func TestWiderGrantWaitsForTheUser(t *testing.T) {
	desk, lap, id := twoDevices(t)
	lap.post("/api/devices/ask", `{"label":"nobody","from":"`+id+`","can":`+relCan+`}`, 400)
	lap.post("/api/devices/ask", `{"label":"main","from":"`+lap.keyView("main").Npub+`","can":`+relCan+`}`, 400) // it's here
	lap.post("/api/devices/ask", `{"label":"main","from":"`+id+`","can":`+relCan+`,"days":30}`, 200)
	me := lap.keyView("main").Npub
	desk.post("/api/grant", `{"to":"`+me+`","can":["org.example.other"],"days":30}`, 200)
	n := len(desk.src.evs)
	lap.check()
	a := lap.state().Asked
	if len(desk.src.evs) != n || len(a) != 1 || a[0].State != reqDiffers || !strings.Contains(a[0].Why, "org.example.other") {
		t.Fatalf("%+v, %d new events", a, len(desk.src.evs)-n)
	}
	// Accepted by hand, it's the answer.
	lap.post("/api/grant/accept", `{"id":"`+desk.src.evs[n-1].ID+`"}`, 200)
	lap.check()
	if a := lap.state().Asked; len(a) != 0 {
		t.Fatalf("still asking: %+v", a)
	}
}

func TestDeclineAndUnask(t *testing.T) {
	desk, lap, id := twoDevices(t)
	ask := `{"label":"main","from":"` + id + `","can":` + relCan + `}`
	lap.post("/api/devices/ask", ask, 200)
	sendRecords(lap, desk)
	desk.post("/api/devices/decline", `{"ref":"nope"}`, 400)
	desk.post("/api/devices/decline", `{"ref":"`+desk.state().Asking[0].Ref+`"}`, 200)
	sendRecords(desk, lap)
	a := lap.state().Asked
	if len(a) != 1 || a[0].Declined != "desktop" || a[0].Days != 90 {
		t.Fatalf("%+v", a)
	}
	lap.post("/api/devices/unask", `{"id":"`+a[0].ID+`"}`, 200)
	lap.post("/api/devices/unask", `{"id":"`+a[0].ID+`"}`, 400)
	if len(lap.state().Asked) != 0 {
		t.Fatal("still asking")
	}
}

// The relays aren't asked every minute for a request nobody answers.
func TestRequestChecksSlowDown(t *testing.T) {
	desk, lap, id := twoDevices(t)
	lap.post("/api/devices/ask", `{"label":"main","from":"`+id+`","can":`+relCan+`}`, 200)
	c := &counting{fakeSource: desk.src}
	lap.s.cfg.Events = c
	for range 180 { // three hours of minutes
		lap.s.checkRequests(context.Background(), false)
		lap.now = lap.now.Add(time.Minute)
	}
	if c.n < 40 || c.n > 50 {
		t.Fatalf("asked %d times in three hours", c.n)
	}
}

type counting struct {
	*fakeSource
	n int
}

func (c *counting) About(ctx context.Context, k string) (out []*nostr.Event, err error) {
	c.n++
	return c.fakeSource.About(ctx, k)
}

// Through cindertunnel, with the loop the app runs, nothing by hand but
// the ask and the grant.
func TestGrantThroughCindertunnel(t *testing.T) {
	desk, lap, id := twoDevices(t)
	_, pcs := tunneltest.New(t, time.Now, "Desktop", "Laptop")
	pcs[0].Licensed = true
	desk.s.sharer.URL, lap.s.sharer.URL = pcs[0].URL, pcs[1].URL
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i, e := range []*env{desk, lap} {
		if err := e.s.sharer.TurnOn(ctx, i == 0); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	for _, e := range []*env{desk, lap} {
		go func() { e.s.RunShare(ctx); done <- struct{}{} }()
	}
	defer func() { cancel(); <-done; <-done }()
	until := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; !ok(); i++ {
			if i > 1000 {
				t.Fatal(what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	lap.post("/api/keys/new", newKey(`"laptop-builds"`, id), 200)
	until("the desktop never heard", func() bool { desk.s.wakeShare(); return len(desk.state().Asking) == 1 })
	q := desk.state().Asking[0]
	desk.post("/api/grant", `{"to":"`+q.Npub+`","can":`+relCan+`,"days":7,"request":"`+q.Ref+`"}`, 200)
	until("the laptop never accepted", func() bool { lap.s.wakeShare(); return len(lap.state().Asked) == 0 })
	list, err := grant.List(ctx, desk.src, lapKey(lap, "laptop-builds"), time.Now())
	if err != nil || len(list) != 1 || !list[0].Active() {
		t.Fatalf("grants %+v %v", list, err)
	}
}

// Asking to renew: the earlier grant, still good, isn't the answer.
func TestEarlierGrantIsNotTheAnswer(t *testing.T) {
	desk, lap, id := twoDevices(t)
	me := lap.keyView("main").Npub
	desk.post("/api/grant", `{"to":"`+me+`","can":`+relCan+`,"days":30}`, 200)
	lap.post("/api/grant/accept", `{"id":"`+desk.src.evs[0].ID+`"}`, 200)
	time.Sleep(1100 * time.Millisecond) // events are dated to the second
	lap.now = time.Now()
	lap.post("/api/devices/ask", `{"label":"main","from":"`+id+`","can":`+relCan+`,"days":30}`, 200)
	lap.check()
	if a := lap.state().Asked; len(a) != 1 || a[0].State != reqWaiting {
		t.Fatalf("the earlier grant answered: %+v", a)
	}
}
