package audit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

var ErrNotImplemented = errors.New("audit: not implemented")

// ErrChainBroken means verification failed at the given seq.
type ErrChainBroken struct {
	Seq    int64
	Reason string
}

func (e *ErrChainBroken) Error() string {
	return "audit: chain broken at seq " + itoa(e.Seq) + ": " + e.Reason
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// GenesisHash is the prev_hash of the first event in a chain.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Event is one append-only audit record. Hash covers prev_hash plus every field except Hash itself.
type Event struct {
	Seq      int64           `json:"seq"`
	ID       types.ID        `json:"id"`
	At       time.Time       `json:"at"`
	Actor    string          `json:"actor"`
	Kind     string          `json:"kind"`
	CaseID   types.ID        `json:"case_id,omitempty"`
	Payload  json.RawMessage `json:"payload"`
	PrevHash string          `json:"prev_hash"`
	Hash     string          `json:"hash"`
}

// CanonicalJSON marshals v deterministically: sorted object keys, no HTML escaping, no trailing newline.
func CanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

type hashInput struct {
	PrevHash string          `json:"prev_hash"`
	Seq      int64           `json:"seq"`
	ID       types.ID        `json:"id"`
	At       time.Time       `json:"at"`
	Actor    string          `json:"actor"`
	Kind     string          `json:"kind"`
	CaseID   types.ID        `json:"case_id,omitempty"`
	Payload  json.RawMessage `json:"payload"`
}

// ComputeHash returns the hex sha256 of prev_hash + the canonical event fields (Hash excluded).
func ComputeHash(prev string, e Event) (string, error) {
	in := hashInput{
		PrevHash: prev,
		Seq:      e.Seq,
		ID:       e.ID,
		At:       e.At.UTC(),
		Actor:    e.Actor,
		Kind:     e.Kind,
		CaseID:   e.CaseID,
		Payload:  e.Payload,
	}
	b, err := CanonicalJSON(in)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Verify checks a contiguous, ordered chain. events[0].PrevHash may be GenesisHash or, when
// events[0].Seq > 1, the hash the caller already verified up to. Every Hash must recompute and
// each event's PrevHash must equal the previous event's Hash.
func Verify(events []Event) error {
	var prev string
	for i, e := range events {
		if i == 0 {
			prev = e.PrevHash
			if prev == "" {
				prev = GenesisHash
			}
		} else {
			if e.Seq != events[i-1].Seq+1 {
				return &ErrChainBroken{Seq: e.Seq, Reason: "non-contiguous seq"}
			}
			if e.PrevHash != prev {
				return &ErrChainBroken{Seq: e.Seq, Reason: "prev_hash mismatch"}
			}
		}
		h, err := ComputeHash(prev, e)
		if err != nil {
			return err
		}
		if h != e.Hash {
			return &ErrChainBroken{Seq: e.Seq, Reason: "hash mismatch"}
		}
		prev = e.Hash
	}
	return nil
}
