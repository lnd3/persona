package release

import (
	"fmt"
	"slices"
	"strings"
)

// The reader's policy (D003 "Thresholds"): how many signatures a release
// needs before this reader trusts it. It is never part of a grant or a
// claim: trust is relative to the viewer, so each reader sets their own.
//
//   - Every creator named must have a valid claim matching the files.
//     Naming several creators (A and B) guards against one of their
//     identity keys being stolen.
//   - Need is how many different keys must have signed such a claim,
//     across all the creators. Need 2 guards against one stolen
//     utility key (a build machine's). It doesn't guard against a stolen
//     identity key: that key can grant new keys and sign through them,
//     so name several creators for that.

// Verdict is the outcome of one policy over one report per creator.
type Verdict struct {
	App     string            `json:"app"`
	Tag     string            `json:"tag"`
	Files   map[string]string `json:"files"`
	Need    int               `json:"need"`
	Reports []Report          `json:"creators"`
	// Signers are the different keys with a valid claim matching every
	// file, for any creator named.
	Signers  []string `json:"signers"`
	OK       bool     `json:"ok"`
	Problems []string `json:"problems,omitempty"`
}

// Judge applies the policy: every report OK, and at least need
// different signing keys among them. need below 1 counts as 1.
func Judge(reps []Report, need int) Verdict {
	if need < 1 {
		need = 1
	}
	v := Verdict{Need: need, Reports: reps, Signers: []string{}, OK: len(reps) > 0}
	for _, r := range reps {
		v.App, v.Tag, v.Files = r.App, r.Tag, r.Files
		v.OK = v.OK && r.OK
		for _, s := range r.Signed {
			if s.Valid && s.Match && !slices.Contains(v.Signers, s.Signer) {
				v.Signers = append(v.Signers, s.Signer)
			}
		}
	}
	slices.Sort(v.Signers)
	if len(reps) > 1 {
		var short []int
		for i, r := range reps {
			if !r.OK {
				short = append(short, i+1)
			}
		}
		if len(short) > 0 {
			v.Problems = append(v.Problems, fmt.Sprintf("you named %d creators; not every one signed these files with a good key (see creator %s)", len(reps), joinInts(short)))
		}
	}
	if len(v.Signers) < need {
		v.OK = false
		v.Problems = append(v.Problems, fmt.Sprintf("you asked for %d different signing keys; %d signed these files with a good key", need, len(v.Signers)))
	}
	return v
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = fmt.Sprint(n)
	}
	return strings.Join(s, ", ")
}
