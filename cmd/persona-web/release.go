package main

// The site's status table names persona's latest release. It's read
// from hearth's catalog, where releases are published, so the page
// follows a release without a redeploy. deploy.sh still writes the
// latest tag into the page; that stays until the catalog answers, and
// whenever it can't be reached.
//
// The catalog is a TUF repository: timestamp.json names the snapshot,
// the snapshot names targets.json, and targets lists every published
// file as PRODUCT/vX.Y.Z/FILE. Signatures aren't checked here: this is
// a version number on a web page, not an install. hearth checks them
// when it installs.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type latestRelease struct {
	catalog string // e.g. https://hearth.cinderapps.org
	product string
	client  *http.Client

	mu      sync.Mutex
	version string // "" until the catalog has answered
}

// Version is the latest published version, or "" if not known yet.
func (l *latestRelease) Version() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.version
}

// run refreshes the version now and then every interval, until ctx ends.
func (l *latestRelease) run(ctx context.Context, interval time.Duration) {
	for {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		v, err := l.fetch(c)
		cancel()
		if err != nil {
			log.Printf("persona-web: latest release: %v", err)
		} else if v != "" {
			l.mu.Lock()
			if v != l.version {
				log.Printf("persona-web: latest release %s", v)
			}
			l.version = v
			l.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

type tufMeta struct {
	Signed struct {
		Meta map[string]struct {
			Version int `json:"version"`
		} `json:"meta"`
		Targets map[string]json.RawMessage `json:"targets"`
	} `json:"signed"`
}

func (l *latestRelease) get(ctx context.Context, name string) (tufMeta, error) {
	var m tufMeta
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(l.catalog, "/")+"/"+name, nil)
	if err != nil {
		return m, err
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return m, fmt.Errorf("%s: %s", name, resp.Status)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&m)
	return m, err
}

// fetch walks timestamp -> snapshot -> targets and returns the highest
// vX.Y.Z the product has files under.
func (l *latestRelease) fetch(ctx context.Context) (string, error) {
	ts, err := l.get(ctx, "timestamp.json")
	if err != nil {
		return "", err
	}
	sv := ts.Signed.Meta["snapshot.json"].Version
	if sv <= 0 {
		return "", fmt.Errorf("timestamp.json names no snapshot")
	}
	snap, err := l.get(ctx, fmt.Sprintf("%d.snapshot.json", sv))
	if err != nil {
		return "", err
	}
	tv := snap.Signed.Meta["targets.json"].Version
	if tv <= 0 {
		return "", fmt.Errorf("snapshot names no targets")
	}
	tg, err := l.get(ctx, fmt.Sprintf("%d.targets.json", tv))
	if err != nil {
		return "", err
	}
	best, bestV := "", [3]int{-1}
	for name := range tg.Signed.Targets {
		parts := strings.SplitN(name, "/", 3)
		if len(parts) != 3 || parts[0] != l.product {
			continue
		}
		if v, ok := semver(parts[1]); ok && less(bestV, v) {
			best, bestV = parts[1], v
		}
	}
	return best, nil
}

var semverRE = regexp.MustCompile(`^v(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

func semver(s string) ([3]int, bool) {
	m := semverRE.FindStringSubmatch(s)
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// releaseSpanRE is the version in the page: deploy.sh writes the tag
// inside it.
var releaseSpanRE = regexp.MustCompile(`<span data-release>v\d+\.\d+\.\d+</span>`)

// withRelease puts version into page's release spans; an empty version
// leaves the page as deployed.
func withRelease(page []byte, version string) []byte {
	if version == "" {
		return page
	}
	return releaseSpanRE.ReplaceAll(page, []byte(`<span data-release>`+version+`</span>`))
}
