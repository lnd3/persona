package release

import (
	"strings"
	"testing"
)

func rep(ok bool, signed ...Signed) Report {
	return Report{App: "persona", Tag: "v1", Files: map[string]string{"a": "00"}, OK: ok, Signed: signed}
}

func good(k string) Signed { return Signed{Signer: k, Valid: true, Match: true} }

func TestJudge(t *testing.T) {
	cases := []struct {
		name    string
		reps    []Report
		need    int
		ok      bool
		signers int
		problem string
	}{
		{"one creator, one signer", []Report{rep(true, good("u1"))}, 1, true, 1, ""},
		{"need 0 means 1", []Report{rep(true, good("u1"))}, 0, true, 1, ""},
		{"need 2, one signer", []Report{rep(true, good("u1"))}, 2, false, 1, "2 different signing keys; 1"},
		{"need 2, the same key twice", []Report{rep(true, good("u1"), good("u1"))}, 2, false, 1, "2 different"},
		{"need 2, two signers", []Report{rep(true, good("u1"), good("u2"))}, 2, true, 2, ""},
		// Claims that don't count, or don't match, aren't co-signatures.
		{"need 2, one invalid", []Report{rep(true, good("u1"), Signed{Signer: "u2", Match: true})}, 2, false, 1, "2 different"},
		{"need 2, one differs", []Report{rep(true, good("u1"), Signed{Signer: "u2", Valid: true})}, 2, false, 1, "2 different"},
		{"need 2, one pending", []Report{rep(true, good("u1"), Signed{Signer: "u2", Match: true, Pending: true})}, 2, false, 1, "2 different"},
		// A failed report (say, a conflicting claim) fails the verdict
		// whatever the count.
		{"enough signers, report not OK", []Report{rep(false, good("u1"), good("u2"))}, 2, false, 2, ""},
		// Several creators: each must check out.
		{"A and B both signed", []Report{rep(true, good("u1")), rep(true, good("u2"))}, 1, true, 2, ""},
		{"B didn't", []Report{rep(true, good("u1")), rep(false)}, 1, false, 1, "creator 2"},
		// One key granted by both A and B signs for each: one key.
		{"one shared signer, need 2", []Report{rep(true, good("u")), rep(true, good("u"))}, 2, false, 1, "2 different"},
		{"nothing", nil, 1, false, 0, ""},
	}
	for _, c := range cases {
		v := Judge(c.reps, c.need)
		if v.OK != c.ok || len(v.Signers) != c.signers {
			t.Errorf("%s: ok %v signers %v", c.name, v.OK, v.Signers)
		}
		if c.problem != "" && !strings.Contains(strings.Join(v.Problems, "|"), c.problem) {
			t.Errorf("%s: problems %q, want %q", c.name, v.Problems, c.problem)
		}
		if v.OK && len(v.Problems) > 0 {
			t.Errorf("%s: OK with problems %q", c.name, v.Problems)
		}
	}
}
