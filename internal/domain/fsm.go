package domain

import (
	"errors"
	"fmt"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

var ErrNotImplemented = errors.New("domain: not implemented")

// ErrNoTransition means the (from, event) pair has no legal transition.
var ErrNoTransition = errors.New("domain: no legal transition")

// ErrTerminalState means Apply was called on a terminal case state.
var ErrTerminalState = errors.New("domain: terminal state")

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

// Named guards. Each is evaluated only from Facts; the comment on each const
// states exactly which facts must hold. An empty Guard on a row means "always".
//
// Callers fill the facts relevant to the event they are applying. In
// particular, events that name a classification (dispute_opened, conceded,
// referred, ...) are only legal when the matching boolean fact is set, so a
// zero Facts value fails those guards closed.
const (
	// GuardPaidOnTime: full payment made on or before the due date.
	// Requires PaidAt non-zero, a valid DueDate, DateOf(*PaidAt) <= DueDate.
	GuardPaidOnTime = "paid_on_time"
	// GuardPaidLate: full payment made after the due date.
	// Requires PaidAt non-zero, a valid DueDate, DateOf(*PaidAt) > DueDate.
	GuardPaidLate = "paid_late"
	// GuardDueDatePassed: the due date has passed with a balance still owed.
	// Requires OutstandingCents > 0, a valid DueDate, and DateOf(Now) > DueDate.
	GuardDueDatePassed = "due_date_passed"
	// GuardPartialPayment: some money was paid but a balance remains.
	// Requires PaidCents > 0 and OutstandingCents > 0.
	GuardPartialPayment = "partial_payment"
	// GuardHumanReply: an inbound reply that is human, non-hostile, not an
	// opt-out and not a refusal. Requires ReplyHuman && !ReplyHostile &&
	// !OptOut && !Refused. (A wrong-person reply is handled outside the FSM as
	// an opt-out, i.e. OptOut true.)
	GuardHumanReply = "human_reply"
	// GuardPTPInFuture: a promise-to-pay dated strictly after today.
	// Requires PTPDate non-nil/valid, Now non-zero, *PTPDate > DateOf(Now).
	GuardPTPInFuture = "ptp_in_future"
	// GuardWithinMandate: settlement terms are inside the current mandate or
	// have already been approved by a human (the caller sets WithinMandate once
	// approval is granted). Requires WithinMandate.
	GuardWithinMandate = "within_mandate"
	// GuardDispute: the inbound opens a dispute. Requires Dispute.
	GuardDispute = "dispute"
	// GuardLadderExhausted: the dunning ladder is exhausted and no human has
	// replied. Requires LadderExhausted && !ReplyHuman.
	GuardLadderExhausted = "ladder_exhausted"
	// GuardEscalate: amount/age threshold reached, or hostile reply/refusal.
	// Requires EscalateThreshold || ReplyHostile || Refused.
	GuardEscalate = "escalate"
	// GuardContactVerified: a contact was found and is verified (valid, or
	// explicitly approved). Requires ContactFound && ContactVerified.
	GuardContactVerified = "contact_verified"
	// GuardContactUnavailable: no contact found, or discovery budget exhausted.
	// Requires !ContactFound || BudgetExhausted.
	GuardContactUnavailable = "contact_unavailable"
	// GuardRefusedOrHostile: refusal or hostile reply (legal mention is mapped
	// to Refused by the caller). Requires Refused || ReplyHostile.
	GuardRefusedOrHostile = "refused_or_hostile"
	// GuardContactSilent: contact has been silent past the playbook's N days.
	// Requires ContactSilent.
	GuardContactSilent = "contact_silent"
	// GuardRefused: the debtor refused. Requires Refused.
	GuardRefused = "refused"
	// GuardPTPDatePassed: the promise-to-pay date has arrived or passed.
	// Requires PTPDate non-nil/valid, Now non-zero, DateOf(Now) >= *PTPDate.
	GuardPTPDatePassed = "ptp_date_passed"
	// GuardTermsMet: payment meeting the agreed settlement terms arrived.
	// Requires TermsMet.
	GuardTermsMet = "terms_met"
	// GuardTermsExpired: settlement terms expired unpaid. Requires TermsExpired.
	GuardTermsExpired = "terms_expired"
	// GuardResolvedForCreditor: dispute resolved in the creditor's favour.
	// Requires ResolvedForCreditor.
	GuardResolvedForCreditor = "resolved_for_creditor"
	// GuardConceded: dispute conceded by the creditor. Requires Conceded.
	GuardConceded = "conceded"
	// GuardReferred: case is referred to an attorney/agency. Requires Referred.
	GuardReferred = "referred"
	// GuardAbandon: case is abandoned / written off. Requires Abandon.
	GuardAbandon = "abandon"
	// GuardRecovered: referred case recovered money. Requires Recovered.
	GuardRecovered = "recovered"
	// GuardResume: held case is resumed. Requires Resume.
	GuardResume = "resume"
	// GuardVoid: case is voided. Requires Void.
	GuardVoid = "void"
)

var allCaseStates = []types.CaseState{
	types.StateOpen,
	types.StatePaidOnTime,
	types.StatePaidLate,
	types.StatePastDue,
	types.StateContactDiscovery,
	types.StateInContact,
	types.StateNegotiating,
	types.StatePTPActive,
	types.StateSettlementPending,
	types.StateDisputed,
	types.StateEscalated,
	types.StateReferred,
	types.StateSettled,
	types.StateWrittenOff,
	types.StateVoid,
	types.StateOnHold,
}

func isKnownState(s types.CaseState) bool {
	for _, k := range allCaseStates {
		if s == k {
			return true
		}
	}
	return false
}

// table is the immutable authoritative transition table. Gate choices:
//   - every transition into written_off carries GateWriteOff;
//   - every transition into escalated carries GateLegalDocSend, because
//     entering the escalation ladder is the legal-document step (§7: nothing
//     legal is sent or filed without approval(kind = legal_doc_send));
//   - escalated -> referred carries GateReferral (a separate approval kind);
//   - void carries no gate in the table: the plan says "approval if messages
//     sent" and Facts has no messages-sent input, so the caller decides that
//     condition via CheckPolicy;
//   - contact_discovery -> escalated on budget exhaustion is likewise decided
//     by the caller with GateBudgetOverrun through CheckPolicy.
//
// Effect choices: terminal entries carry EffectClose; broken PTP carries
// increment_rung + note_broken_ptp; settlement expiry carries increment_rung;
// resume carries store_prev_state. No other row has table-driven effects.
var table = []Transition{
	// open
	{From: types.StateOpen, Event: types.EvPaymentFull, To: types.StatePaidOnTime, Guard: GuardPaidOnTime, Effects: []Effect{EffectClose}},
	{From: types.StateOpen, Event: types.EvPaymentFull, To: types.StatePaidLate, Guard: GuardPaidLate, Effects: []Effect{EffectClose}},
	{From: types.StateOpen, Event: types.EvDueDatePassed, To: types.StatePastDue, Guard: GuardDueDatePassed},
	{From: types.StateOpen, Event: types.EvPartialPayment, To: types.StateOpen, Guard: GuardPartialPayment},

	// past_due
	{From: types.StatePastDue, Event: types.EvPaymentFull, To: types.StatePaidLate, Effects: []Effect{EffectClose}},
	{From: types.StatePastDue, Event: types.EvHumanReply, To: types.StateInContact, Guard: GuardHumanReply},
	{From: types.StatePastDue, Event: types.EvPTPRecorded, To: types.StatePTPActive, Guard: GuardPTPInFuture},
	{From: types.StatePastDue, Event: types.EvSettlementAgreed, To: types.StateSettlementPending, Guard: GuardWithinMandate},
	{From: types.StatePastDue, Event: types.EvDisputeOpened, To: types.StateDisputed, Guard: GuardDispute},
	{From: types.StatePastDue, Event: types.EvLadderExhausted, To: types.StateContactDiscovery, Guard: GuardLadderExhausted},
	{From: types.StatePastDue, Event: types.EvEscalate, To: types.StateEscalated, Guard: GuardEscalate, Gate: string(GateLegalDocSend)},
	{From: types.StatePastDue, Event: types.EvHold, To: types.StateOnHold},

	// contact_discovery
	{From: types.StateContactDiscovery, Event: types.EvContactFound, To: types.StateInContact, Guard: GuardContactVerified},
	{From: types.StateContactDiscovery, Event: types.EvContactNotFound, To: types.StateEscalated, Guard: GuardContactUnavailable, Gate: string(GateLegalDocSend)},

	// in_contact
	{From: types.StateInContact, Event: types.EvNegotiating, To: types.StateNegotiating},
	{From: types.StateInContact, Event: types.EvPTPRecorded, To: types.StatePTPActive},
	{From: types.StateInContact, Event: types.EvSettlementAgreed, To: types.StateSettlementPending},
	{From: types.StateInContact, Event: types.EvDisputeOpened, To: types.StateDisputed, Guard: GuardDispute},
	{From: types.StateInContact, Event: types.EvEscalate, To: types.StateEscalated, Guard: GuardRefusedOrHostile, Gate: string(GateLegalDocSend)},
	{From: types.StateInContact, Event: types.EvContactSilent, To: types.StateContactDiscovery, Guard: GuardContactSilent},

	// negotiating
	{From: types.StateNegotiating, Event: types.EvSettlementAgreed, To: types.StateSettlementPending, Guard: GuardWithinMandate},
	{From: types.StateNegotiating, Event: types.EvPTPRecorded, To: types.StatePTPActive},
	{From: types.StateNegotiating, Event: types.EvRefused, To: types.StateEscalated, Guard: GuardRefused, Gate: string(GateLegalDocSend)},
	{From: types.StateNegotiating, Event: types.EvDisputeOpened, To: types.StateDisputed, Guard: GuardDispute},

	// ptp_active
	{From: types.StatePTPActive, Event: types.EvPTPKept, To: types.StatePaidLate, Guard: GuardPTPDatePassed, Effects: []Effect{EffectClose}},
	{From: types.StatePTPActive, Event: types.EvPTPBroken, To: types.StatePastDue, Guard: GuardPTPDatePassed, Effects: []Effect{EffectIncrementRung, EffectNoteBrokenPTP}},
	{From: types.StatePTPActive, Event: types.EvSettlementAgreed, To: types.StateSettlementPending},

	// settlement_pending
	{From: types.StateSettlementPending, Event: types.EvSettlementMet, To: types.StateSettled, Guard: GuardTermsMet, Effects: []Effect{EffectClose}},
	{From: types.StateSettlementPending, Event: types.EvSettlementExpired, To: types.StatePastDue, Guard: GuardTermsExpired, Effects: []Effect{EffectIncrementRung}},

	// disputed
	{From: types.StateDisputed, Event: types.EvResolvedForCreditor, To: types.StatePastDue, Guard: GuardResolvedForCreditor},
	{From: types.StateDisputed, Event: types.EvConceded, To: types.StateWrittenOff, Guard: GuardConceded, Effects: []Effect{EffectClose}, Gate: string(GateWriteOff)},
	{From: types.StateDisputed, Event: types.EvEscalate, To: types.StateEscalated, Gate: string(GateLegalDocSend)},

	// escalated
	{From: types.StateEscalated, Event: types.EvPaymentFull, To: types.StatePaidLate, Effects: []Effect{EffectClose}},
	{From: types.StateEscalated, Event: types.EvSettlementAgreed, To: types.StateSettlementPending},
	{From: types.StateEscalated, Event: types.EvReferred, To: types.StateReferred, Guard: GuardReferred, Gate: string(GateReferral)},
	{From: types.StateEscalated, Event: types.EvAbandon, To: types.StateWrittenOff, Guard: GuardAbandon, Effects: []Effect{EffectClose}, Gate: string(GateWriteOff)},

	// referred
	{From: types.StateReferred, Event: types.EvRecovered, To: types.StatePaidLate, Guard: GuardRecovered, Effects: []Effect{EffectClose}},
	{From: types.StateReferred, Event: types.EvAbandon, To: types.StateWrittenOff, Guard: GuardAbandon, Effects: []Effect{EffectClose}, Gate: string(GateWriteOff)},

	// on_hold: To is the fallback previous state; Apply prefers Case.PrevState
	// when it is a known non-terminal state. EffectStorePrevState tells the
	// caller to restore the stored previous state.
	{From: types.StateOnHold, Event: types.EvResume, To: types.StatePastDue, Guard: GuardResume, Effects: []Effect{EffectStorePrevState}},

	// any non-terminal -> void
	{From: types.StateOpen, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StatePastDue, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateContactDiscovery, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateInContact, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateNegotiating, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StatePTPActive, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateSettlementPending, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateDisputed, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateEscalated, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateReferred, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
	{From: types.StateOnHold, Event: types.EvVoid, To: types.StateVoid, Guard: GuardVoid, Effects: []Effect{EffectClose}},
}

// Table returns a deep copy of the authoritative transition table so callers
// cannot mutate package state.
func Table() []Transition {
	out := make([]Transition, len(table))
	for i, tr := range table {
		tr.Effects = cloneEffects(tr.Effects)
		out[i] = tr
	}
	return out
}

func cloneEffects(in []Effect) []Effect {
	if len(in) == 0 {
		return nil
	}
	out := make([]Effect, len(in))
	copy(out, in)
	return out
}

// Apply picks the transition for (case state, event) whose guard holds and returns the decision.
// It does not mutate the case and performs no I/O.
func Apply(c types.Case, ev types.Event, f Facts) (Decision, error) {
	if c.State.Terminal() {
		return Decision{}, fmt.Errorf("%w: %s", ErrTerminalState, c.State)
	}
	for _, tr := range table {
		if tr.From != c.State || tr.Event != ev {
			continue
		}
		if !guardHolds(tr.Guard, f) {
			continue
		}
		to := tr.To
		// Resume restores the state stored before the hold. Fall back to the
		// table row's To when PrevState is unset, unknown, terminal or on_hold.
		if tr.From == types.StateOnHold && ev == types.EvResume {
			if isKnownState(c.PrevState) && !c.PrevState.Terminal() && c.PrevState != types.StateOnHold {
				to = c.PrevState
			}
		}
		return Decision{
			To:      to,
			Effects: cloneEffects(tr.Effects),
			Gate:    tr.Gate,
			Reason:  fmt.Sprintf("%s: %s -> %s", ev, c.State, to),
		}, nil
	}
	return Decision{}, ErrNoTransition
}

// validDue reports whether d is a parseable civil date.
func validDue(d types.Date) bool { return d != "" && d.Valid() }

// guardHolds evaluates a named guard against Facts. Unknown guard names fail
// closed (false); the empty name is the unconditional guard.
func guardHolds(name string, f Facts) bool {
	switch name {
	case "":
		return true
	case GuardPaidOnTime:
		return f.PaidAt != nil && !f.PaidAt.IsZero() && validDue(f.DueDate) && types.DateOf(*f.PaidAt) <= f.DueDate
	case GuardPaidLate:
		return f.PaidAt != nil && !f.PaidAt.IsZero() && validDue(f.DueDate) && types.DateOf(*f.PaidAt) > f.DueDate
	case GuardDueDatePassed:
		return f.OutstandingCents > 0 && validDue(f.DueDate) && !f.Now.IsZero() && types.DateOf(f.Now) > f.DueDate
	case GuardPartialPayment:
		return f.PaidCents > 0 && f.OutstandingCents > 0
	case GuardHumanReply:
		return f.ReplyHuman && !f.ReplyHostile && !f.OptOut && !f.Refused
	case GuardPTPInFuture:
		return f.PTPDate != nil && f.PTPDate.Valid() && !f.Now.IsZero() && *f.PTPDate > types.DateOf(f.Now)
	case GuardWithinMandate:
		return f.WithinMandate
	case GuardDispute:
		return f.Dispute
	case GuardLadderExhausted:
		return f.LadderExhausted && !f.ReplyHuman
	case GuardEscalate:
		return f.EscalateThreshold || f.ReplyHostile || f.Refused
	case GuardContactVerified:
		return f.ContactFound && f.ContactVerified
	case GuardContactUnavailable:
		return !f.ContactFound || f.BudgetExhausted
	case GuardRefusedOrHostile:
		return f.Refused || f.ReplyHostile
	case GuardContactSilent:
		return f.ContactSilent
	case GuardRefused:
		return f.Refused
	case GuardPTPDatePassed:
		return f.PTPDate != nil && f.PTPDate.Valid() && !f.Now.IsZero() && types.DateOf(f.Now) >= *f.PTPDate
	case GuardTermsMet:
		return f.TermsMet
	case GuardTermsExpired:
		return f.TermsExpired
	case GuardResolvedForCreditor:
		return f.ResolvedForCreditor
	case GuardConceded:
		return f.Conceded
	case GuardReferred:
		return f.Referred
	case GuardAbandon:
		return f.Abandon
	case GuardRecovered:
		return f.Recovered
	case GuardResume:
		return f.Resume
	case GuardVoid:
		return f.Void
	default:
		return false
	}
}
