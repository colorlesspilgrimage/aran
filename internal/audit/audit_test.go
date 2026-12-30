package audit

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func chain(t *testing.T, n int) []Event {
	t.Helper()
	events := make([]Event, 0, n)
	prev := GenesisHash
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= n; i++ {
		e := Event{
			Seq:      int64(i),
			ID:       types.NewID("ev"),
			At:       base.Add(time.Duration(i) * time.Second),
			Actor:    "system",
			Kind:     "case.transition",
			CaseID:   "case_1",
			Payload:  json.RawMessage(`{"to":"past_due"}`),
			PrevHash: prev,
		}
		h, err := ComputeHash(prev, e)
		if err != nil {
			t.Fatalf("ComputeHash: %v", err)
		}
		e.Hash = h
		events = append(events, e)
		prev = h
	}
	return events
}

func TestVerifyOK(t *testing.T) {
	ev := chain(t, 5)
	if err := Verify(ev); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestVerifyDetectsTamper(t *testing.T) {
	ev := chain(t, 4)
	ev[2].Payload = json.RawMessage(`{"to":"paid_on_time"}`)
	err := Verify(ev)
	var broken *ErrChainBroken
	if !errors.As(err, &broken) {
		t.Fatalf("want ErrChainBroken, got %v", err)
	}
	if broken.Seq != 3 {
		t.Fatalf("want seq 3, got %d", broken.Seq)
	}
}

func TestVerifyDetectsGap(t *testing.T) {
	ev := chain(t, 4)
	gapped := []Event{ev[0], ev[1], ev[3]}
	if err := Verify(gapped); err == nil {
		t.Fatal("want error for non-contiguous chain")
	}
}

func TestCanonicalJSONStable(t *testing.T) {
	a, err := CanonicalJSON(map[string]any{"b": 1, "a": 2})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := CanonicalJSON(map[string]any{"a": 2, "b": 1})
	if string(a) != string(b) {
		t.Fatalf("not canonical: %s vs %s", a, b)
	}
	if string(a) != `{"a":2,"b":1}` {
		t.Fatalf("unexpected canonical form: %s", a)
	}
}
