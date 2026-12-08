// Package testmix makes real seedmix inputs for tests: pointer events
// that wander like a hand, spread over the pool's minimum time on the
// real clock (about 2.2 seconds; seedmix times the events itself).
package testmix

import (
	"encoding/json"
	mrand "math/rand"
	"time"

	"github.com/lnd3/seedmix"
)

// Batches returns the events of one wandering movement in posts as the
// app's page sends them (JSON arrays of [x, y, tMicros]), and how long to
// wait between posts.
func Batches(seed int64) ([][]byte, time.Duration) {
	r := mrand.New(mrand.NewSource(seed))
	x, y := int64(500), int64(300)
	var out [][]byte
	const posts, per = 11, 40
	for b := 0; b < posts; b++ {
		var evs [][3]int64
		for i := 0; i < per; i++ {
			x += int64(r.Intn(41) - 20)
			y += int64(r.Intn(41) - 20)
			evs = append(evs, [3]int64{x, y, int64(b*per+i) * 6_000})
		}
		j, _ := json.Marshal(evs)
		out = append(out, j)
	}
	return out, 220 * time.Millisecond
}

// Input makes a ready Input the slow, real way.
func Input(seed int64) (*seedmix.Input, error) {
	p := seedmix.NewPointerPool()
	posts, wait := Batches(seed)
	for i, b := range posts {
		if i > 0 {
			time.Sleep(wait)
		}
		if err := p.AddBrowserEvents(b); err != nil {
			return nil, err
		}
	}
	return p.Sum()
}
