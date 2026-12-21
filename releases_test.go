package persona

import (
	"regexp"
	"testing"
)

// RELEASES.md ships inside every release, so it's published text: a
// coarse guard against internal references slipping in. It doesn't
// replace reading each new section before tagging.
func TestReleaseNotesStayPublic(t *testing.T) {
	bad := map[string]*regexp.Regexp{
		"a plan id":       regexp.MustCompile(`\b[PADIT]\d{3}\b`),
		"planning words":  regexp.MustCompile(`(?i)superplan|steering|inbox|shadow ledger`),
		"a server name":   regexp.MustCompile(`(?i)\bbh\d\b|/opt/|\.internal\b|localhost|127\.0\.0\.1`),
		"an IP address":   regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`),
		"an email":        regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.]+`),
		"a key or secret": regexp.MustCompile(`\b(nsec1|npub1)[02-9ac-hj-np-z]{20,}|\b[0-9a-f]{64}\b`),
	}
	for what, re := range bad {
		if m := re.FindString(ReleaseNotes); m != "" {
			t.Errorf("RELEASES.md has %s: %q", what, m)
		}
	}
	if !regexp.MustCompile(`(?m)^## v\d+\.\d+\.\d+ — \d{4}-\d{2}-\d{2}$`).MatchString(ReleaseNotes) {
		t.Error("RELEASES.md has no '## vX.Y.Z — YYYY-MM-DD' section")
	}
}
