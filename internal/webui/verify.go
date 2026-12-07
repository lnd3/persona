package webui

// "Verify a download" (A021): the page hashes the files in the browser
// and sends only names and SHA-256 hashes; the files never leave the
// page. The server runs the same check as `persona release verify`.

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"github.com/lnd3/persona/internal/grant"
	"github.com/lnd3/persona/internal/ots"
	"github.com/lnd3/persona/internal/release"
	"github.com/lnd3/persona/internal/revocation"
)

// VerifyFunc runs one release check; Config.Verify swaps it in tests.
type VerifyFunc func(ctx context.Context, creator, app, tag string, files map[string]string) (release.Report, error)

// RelayVerify checks against relays, with Bitcoin headers from esplora
// for the timestamps (as `persona release verify` does by default).
func RelayVerify(relayURLs []string, esplora string) VerifyFunc {
	return func(ctx context.Context, creator, app, tag string, files map[string]string) (release.Report, error) {
		r := revocation.Resolver{Source: revocation.RelaySource{URLs: relayURLs}, Chain: ots.NewEsplora(esplora)}
		chain, err := r.Resolve(ctx, creator)
		if err != nil {
			return release.Report{}, err
		}
		return release.Verify(ctx, release.Inputs{
			Source: r.Source,
			Chain:  chain,
			Heights: func(ctx context.Context, ids []string) (map[string]int64, error) {
				return r.ProvenHeights(ctx, ids, chain.Tip)
			},
			Granted: grant.Checker(r, chain.Tip),
		}, app, tag, files)
	}
}

const maxVerifyFiles = 64

var hashRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

type verifyReq struct {
	Creator string            `json:"creator"`
	App     string            `json:"app"`
	Tag     string            `json:"tag"`
	Files   map[string]string `json:"files"`
}

// verifyView is the report with keys as npubs, for the page.
type verifyView struct {
	OK         bool              `json:"ok"`
	App        string            `json:"app"`
	Tag        string            `json:"tag"`
	Creator    string            `json:"creator"`
	KeyState   string            `json:"key_state"`
	MovedTo    string            `json:"moved_to,omitempty"`
	FileCount  int               `json:"file_count"`
	Signed     []release.Signed  `json:"signed"`
	Rebuilds   []rebuildView     `json:"rebuilds"`
	Agreeing   int               `json:"agreeing"`
	Problems   []string          `json:"problems"`
	Notes      []string          `json:"notes"`
	Files      map[string]string `json:"files"`
	LimitNotes []string          `json:"limits"`
}

type rebuildView struct {
	Attester string   `json:"attester"`
	Agrees   bool     `json:"agrees"`
	Differs  []string `json:"differs,omitempty"`
}

// VerifyLimits is the honest limit (A021, hearth D006 §5), shown with
// every result.
var VerifyLimits = []string{
	"A rebuild shows the files match their published source, not that the source is safe.",
	"Someone who steals the creator's key can sign releases until the key is revoked.",
	"This lowers the risk of a tampered download; it doesn't remove it.",
}

func publicKey(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "npub1") {
		prefix, v, err := nip19.Decode(s)
		if err != nil || prefix != "npub" {
			return "", false
		}
		s, _ = v.(string)
	}
	return s, nostr.IsValidPublicKey(s)
}

func (s *Server) handleVerifyRelease(w http.ResponseWriter, r *http.Request) {
	var req verifyReq
	if err := readJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, "bad request")
		return
	}
	creator, ok := publicKey(req.Creator)
	if !ok {
		fail(w, http.StatusBadRequest, "The creator must be an npub (or 64-character hex key).")
		return
	}
	req.App, req.Tag = strings.TrimSpace(req.App), strings.TrimSpace(req.Tag)
	if req.App == "" || req.Tag == "" {
		fail(w, http.StatusBadRequest, "Give the app name and the release tag (for example persona and v0.1.2).")
		return
	}
	if len(req.Files) == 0 || len(req.Files) > maxVerifyFiles {
		fail(w, http.StatusBadRequest, "Choose between 1 and 64 files to check.")
		return
	}
	for name, h := range req.Files {
		if name == "" || len(name) > 255 || !hashRE.MatchString(h) {
			fail(w, http.StatusBadRequest, "bad file hash")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*s.cfg.Timeout)
	defer cancel()
	rep, err := s.cfg.Verify(ctx, creator, req.App, req.Tag, req.Files)
	if err != nil {
		fail(w, http.StatusBadGateway, "Couldn't check: "+err.Error())
		return
	}
	v := verifyView{OK: rep.OK, App: rep.App, Tag: rep.Tag, Creator: npub(creator), KeyState: string(rep.Chain.State),
		FileCount: len(rep.Files), Signed: rep.Signed, Rebuilds: []rebuildView{}, Agreeing: rep.Agreeing(),
		Problems: rep.Problems, Notes: rep.Notes, Files: rep.Files, LimitNotes: VerifyLimits}
	if rep.Chain.Current != "" && rep.Chain.Current != creator {
		v.MovedTo = npub(rep.Chain.Current)
	}
	for i := range v.Signed {
		v.Signed[i].Signer = npub(v.Signed[i].Signer)
	}
	for _, b := range rep.Rebuilds {
		v.Rebuilds = append(v.Rebuilds, rebuildView{Attester: npub(b.Attester), Agrees: b.Agrees, Differs: b.Differs})
	}
	if v.Problems == nil {
		v.Problems = []string{}
	}
	if v.Notes == nil {
		v.Notes = []string{}
	}
	writeJSON(w, http.StatusOK, v)
}
