package ots

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/btcsuite/btcd/blockchain"
	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/btcsuite/btcd/wire"
)

// Chain is a reader's source of Bitcoin block data. Which source to
// trust is the reader's choice (D002: own node, an esplora instance…);
// there is no blessed oracle.
type Chain interface {
	// MerkleRoot returns the merkle root of the block at height.
	MerkleRoot(height int64) (chainhash.Hash, error)
	// TipHeight returns the current best height.
	TipHeight() (int64, error)
}

// DefaultEsplora is used when the reader names no header source. It
// only ever sees block heights and hashes, nothing about the user.
const DefaultEsplora = "https://mempool.space/api"

// Esplora reads headers from an esplora HTTP API, with timeouts, and
// checks each header's proof of work against its own difficulty bits
// and that it hashes to the hash the API claimed. A dishonest API can
// still lie about which block is at a height or about the tip, which
// is why the source is the reader's choice.
type Esplora struct {
	BaseURL string
	Client  *http.Client

	mu    sync.Mutex
	roots map[int64]chainhash.Hash
	times map[int64]time.Time
}

// BlockTimer is a Chain that also gives a block's time, from the same
// checked header. Grant windows (D003) are dates, proofs are heights.
type BlockTimer interface {
	BlockTime(height int64) (time.Time, error)
}

// NewEsplora returns an Esplora client with a 20s per-request timeout.
func NewEsplora(baseURL string) *Esplora {
	return &Esplora{BaseURL: strings.TrimRight(baseURL, "/"), Client: &http.Client{Timeout: 20 * time.Second},
		roots: map[int64]chainhash.Hash{}, times: map[int64]time.Time{}}
}

func (e *Esplora) get(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", e.BaseURL+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "persona")
	resp, err := e.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("esplora %s: HTTP %d", path, resp.StatusCode)
	}
	return strings.TrimSpace(string(body)), nil
}

func (e *Esplora) TipHeight() (int64, error) {
	s, err := e.get("/blocks/tip/height")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(s, 10, 64)
}

func (e *Esplora) MerkleRoot(height int64) (chainhash.Hash, error) {
	e.mu.Lock()
	if r, ok := e.roots[height]; ok {
		e.mu.Unlock()
		return r, nil
	}
	e.mu.Unlock()

	hashHex, err := e.get("/block-height/" + strconv.FormatInt(height, 10))
	if err != nil {
		return chainhash.Hash{}, err
	}
	want, err := chainhash.NewHashFromStr(hashHex)
	if err != nil {
		return chainhash.Hash{}, fmt.Errorf("esplora: bad block hash: %w", err)
	}
	hdrHex, err := e.get("/block/" + want.String() + "/header")
	if err != nil {
		return chainhash.Hash{}, err
	}
	raw, err := hex.DecodeString(hdrHex)
	if err != nil || len(raw) != 80 {
		return chainhash.Hash{}, errors.New("esplora: bad header")
	}
	var hdr wire.BlockHeader
	if err := hdr.Deserialize(bytes.NewReader(raw)); err != nil {
		return chainhash.Hash{}, err
	}
	if err := CheckHeader(&hdr, *want); err != nil {
		return chainhash.Hash{}, err
	}
	e.mu.Lock()
	e.roots[height] = hdr.MerkleRoot
	if e.times == nil {
		e.times = map[int64]time.Time{}
	}
	e.times[height] = hdr.Timestamp.UTC()
	e.mu.Unlock()
	return hdr.MerkleRoot, nil
}

// BlockTime is the timestamp in the block's checked header. Miners set
// it, within about two hours of the real time; good enough for windows
// measured in days.
func (e *Esplora) BlockTime(height int64) (time.Time, error) {
	e.mu.Lock()
	t, ok := e.times[height]
	e.mu.Unlock()
	if ok {
		return t, nil
	}
	if _, err := e.MerkleRoot(height); err != nil {
		return time.Time{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.times[height], nil
}

// CheckHeader checks that hdr hashes to want and that the hash meets
// the header's own difficulty target. Cheap, and it means a fake
// header costs real proof of work to make.
func CheckHeader(hdr *wire.BlockHeader, want chainhash.Hash) error {
	got := hdr.BlockHash()
	if got != want {
		return fmt.Errorf("ots: header hashes to %s, not %s", got, want)
	}
	target := blockchain.CompactToBig(hdr.Bits)
	if target.Sign() <= 0 || blockchain.HashToBig(&got).Cmp(target) > 0 {
		return errors.New("ots: header doesn't meet its own proof-of-work target")
	}
	return nil
}
