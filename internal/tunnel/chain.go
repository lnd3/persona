package tunnel

// My devices' membership chain (cinder D031), checked here rather than
// believed: a hash-linked list of entries, each signed over its exact
// body bytes. The rules, over the whole chain:
//
//	create      seq 0, signed by its own device
//	add         one member while the group only ever had one, then two
//	remove      one member
//	retag       one member; it can't change a device's key
//	record-key  signed like an add, its own device among the signers;
//	            it changes no membership
//
// An operation this file doesn't know makes the chain unusable, since it
// could change who is a member.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

// ChainEntry is one signed entry. Body is base64 of the signed bytes.
type ChainEntry struct {
	Body string `json:"body"`
	Sigs []struct {
		By  string `json:"by"`
		Sig string `json:"sig"`
	} `json:"sigs"`
}

type chainDevice struct {
	ID   string `json:"id"`
	Pub  string `json:"pub"`
	Name string `json:"name"`
}

type chainBody struct {
	V      int         `json:"v"`
	Group  string      `json:"group"`
	Seq    int         `json:"seq"`
	Prev   string      `json:"prev"`
	Op     string      `json:"op"`
	Device chainDevice `json:"device"`
}

// Group is what a valid chain says: the group's id (its first entry's
// hash) and its current members, device id to name.
type Group struct {
	ID      string
	Members map[string]string
}

func b64sum(b []byte, n int) string {
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:n])
}

func (d chainDevice) key() (ed25519.PublicKey, error) {
	pub, err := base64.RawURLEncoding.DecodeString(d.Pub)
	if err != nil || len(pub) != ed25519.PublicKeySize || b64sum(pub, 16) != d.ID {
		return nil, errors.New("a device's id doesn't match its key")
	}
	return pub, nil
}

// CheckChain checks every entry from the first and returns the group.
func CheckChain(chain []ChainEntry) (Group, error) {
	if len(chain) == 0 {
		return Group{}, errors.New("tunnel: no My devices group")
	}
	var g Group
	members := map[string]ed25519.PublicKey{}
	names := map[string]string{}
	head, hadTwo := "", false
	for i, e := range chain {
		bad := func(f string, a ...any) (Group, error) {
			return Group{}, fmt.Errorf("tunnel: the My devices list isn't valid (entry %d): %s", i, fmt.Sprintf(f, a...))
		}
		raw, err := base64.StdEncoding.DecodeString(e.Body)
		if err != nil {
			return bad("not base64")
		}
		var b chainBody
		if err := json.Unmarshal(raw, &b); err != nil {
			return bad("not readable")
		}
		if b.V != 1 {
			return bad("version %d", b.V)
		}
		pub, err := b.Device.key()
		if err != nil {
			return bad("%v", err)
		}
		if b.Seq != i || b.Prev != head || b.Group != g.ID {
			return bad("it doesn't follow the one before")
		}
		signers := members
		if i == 0 {
			if b.Op != "create" {
				return bad("it must create the group")
			}
			signers = map[string]ed25519.PublicKey{b.Device.ID: pub}
		}
		signed := map[string]bool{}
		for _, s := range e.Sigs {
			sig, err := base64.RawURLEncoding.DecodeString(s.Sig)
			k, ok := signers[s.By]
			if err != nil || !ok || signed[s.By] || !ed25519.Verify(k, raw, sig) {
				return bad("a signature isn't a member's")
			}
			signed[s.By] = true
		}
		need := 1
		if hadTwo && (b.Op == "add" || b.Op == "record-key") {
			need = 2
		}
		if len(signed) < need {
			return bad("%d signature(s), needs %d", len(signed), need)
		}
		old, member := members[b.Device.ID]
		switch {
		case i == 0:
			g.ID = b64sum(raw, sha256.Size)
			members[b.Device.ID], names[b.Device.ID] = pub, b.Device.Name
		case b.Op == "add" && !member:
			members[b.Device.ID], names[b.Device.ID] = pub, b.Device.Name
			hadTwo = true // the group has a member already, or nobody could sign
		case b.Op == "remove" && member:
			delete(members, b.Device.ID)
			delete(names, b.Device.ID)
		case b.Op == "retag" && member && old.Equal(pub):
			names[b.Device.ID] = b.Device.Name
		case b.Op == "record-key" && member && signed[b.Device.ID]:
		default:
			return bad("can't apply %q", b.Op)
		}
		head = b64sum(raw, sha256.Size)
	}
	g.Members = names
	return g, nil
}
