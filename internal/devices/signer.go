package devices

import (
	"context"
	"errors"
	"os"

	"github.com/lnd3/persona/internal/signer"
)

// What a signer (D007) says about which computer signed an event. Its
// record is another source for the name in a warning, no more: like a
// device's own word, it never clears one (D006).

// said is the signer's word about one event, kept so the name still
// shows while the signer is locked or stopped.
type said struct {
	Signer string `json:"signer"`
	Device string `json:"device"`
}

const thisComputer = "this computer"

// AskSigner asks c which computers signed events, ids by public key, and
// keeps the answers. Those it named before aren't asked again. added
// says whether it named any now.
func (s Store) AskSigner(ctx context.Context, c signer.Client, events map[string][]string) (added bool, err error) {
	have, err := s.signerSaid()
	if err != nil {
		return false, err
	}
	got := map[string]said{}
	var failed error
	for key, ids := range events {
		var ask []string
		for _, id := range ids {
			if _, ok := have[id]; !ok {
				ask = append(ask, id)
			}
		}
		if len(ask) == 0 {
			continue
		}
		signed, err := c.Signed(ctx, key, ask)
		if errors.Is(err, signer.ErrNotOffered) {
			continue // not its key, or a signer without this call
		}
		if err != nil {
			failed = err
			break
		}
		for _, x := range signed {
			name := x.DeviceName
			if x.This {
				name = thisComputer
			}
			got[x.ID] = said{signer.Name, name}
		}
	}
	if len(got) == 0 {
		return false, failed
	}
	mu.Lock()
	defer mu.Unlock()
	if have, err = s.signerSaid(); err != nil {
		return false, err
	}
	for id, x := range got {
		have[id] = x
	}
	if err := write(s.path("signer.json"), have); err != nil {
		return false, err
	}
	return true, failed
}

func (s Store) signerSaid() (map[string]said, error) {
	out := map[string]said{}
	if err := read(s.path("signer.json"), &out); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return out, nil
}
