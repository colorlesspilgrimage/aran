package domain

import (
	"errors"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

var ErrNotImplemented = errors.New("domain: not implemented")

// ErrNoTransition means the (from, event) pair has no legal transition.
var ErrNoTransition = errors.New("domain: no legal transition")

// Effect is a side effect the caller applies after a transition is recorded.
type Effect string

const (
	EffectIncrementRung  Effect = "increment_rung"
	EffectNoteBrokenPTP  Effect = "note_broken_ptp"
	EffectClose          Effect = "close"
	EffectScheduleNext   Effect = "schedule_next"
	EffectStorePrevState Effect = "store_prev_state"
)

// Facts are the guard inputs for Apply. Callers fill what they know; unset booleans are false.
type Facts struct {
	PaidCents           int64
	OutstandingCents    int64
	PaidAt              *time.Time
	DueDate             types.Date
	Now                 time.Time
	ReplyHuman          bool
	ReplyHostile        bool
	OptOut              bool
	PTPDate             *types.Date
	WithinMandate       bool
	TermsMet            bool
	TermsExpired        bool
	ContactVerified     bool
	ContactFound        bool
	ContactSilent       bool
	Refused             bool
	Dispute             bool
	LadderExhausted     bool
	EscalateThreshold   bool
	ResolvedForCreditor bool
	Conceded            bool
	Referred            bool
	Recovered           bool
	Abandon             bool
	Resume              bool
	Void                bool
	BudgetExhausted     bool
}

// Transition is one row of the authoritative table (docs/01-implementation-plan.md §3).
type Transition struct {
	From    types.CaseState
	Event   types.Event
	To      types.CaseState
	Guard   string // "" = always; otherwise a named guard the implementation evaluates from Facts
	Effects []Effect
	Gate    string // "" = not gated; otherwise the approval kind required before applying
}

// Decision is the outcome of Apply.
type Decision struct {
	To      types.CaseState
	Effects []Effect
	Gate    string
	Reason  string
}

// Table returns the authoritative transition table. The implementation owns its contents.
func Table() []Transition { return nil }

// Apply picks the transition for (case state, event) whose guard holds and returns the decision.
// It does not mutate the case and performs no I/O.
func Apply(c types.Case, ev types.Event, f Facts) (Decision, error) {
	return Decision{}, ErrNotImplemented
}
