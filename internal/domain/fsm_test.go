package domain

import (
	"errors"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

var testNow = time.Date(2026, 1, 20, 12, 0, 0, 0, time.UTC)
var testDue = types.Date("2026-01-15")

var allEvents = []types.Event{
	types.EvPaymentFull,
	types.EvPartialPayment,
	types.EvDueDatePassed,
	types.EvHumanReply,
	types.EvPTPRecorded,
	types.EvPTPKept,
	types.EvPTPBroken,
	types.EvSettlementAgreed,
	types.EvSettlementMet,
	types.EvSettlementExpired,
	types.EvDisputeOpened,
	types.EvResolvedForCreditor,
	types.EvConceded,
	types.EvLadderExhausted,
	types.EvEscalate,
	types.EvHold,
	types.EvResume,
	types.EvContactFound,
	types.EvContactNotFound,
	types.EvNegotiating,
	types.EvRefused,
	types.EvContactSilent,
	types.EvReferred,
	types.EvRecovered,
	types.EvAbandon,
	types.EvVoid,
}

var allGuardNames = []string{
	"",
	GuardPaidOnTime,
	GuardPaidLate,
	GuardDueDatePassed,
	GuardPartialPayment,
	GuardHumanReply,
	GuardPTPInFuture,
	GuardWithinMandate,
	GuardDispute,
	GuardLadderExhausted,
	GuardEscalate,
	GuardContactVerified,
	GuardContactUnavailable,
	GuardRefusedOrHostile,
	GuardContactSilent,
	GuardRefused,
	GuardPTPDatePassed,
	GuardTermsMet,
	GuardTermsExpired,
	GuardResolvedForCreditor,
	GuardConceded,
	GuardReferred,
	GuardAbandon,
	GuardRecovered,
	GuardResume,
	GuardVoid,
}

var allGateStrings = []string{
	"",
	string(GateSettlementOutsideMandate),
	string(GateLegalDocSend),
	string(GateNonDebtorContact),
	string(GateWriteOff),
	string(GateLowConfidenceFirstContact),
	string(GateAmountOverThreshold),
	string(GateBudgetOverrun),
	string(GateReferral),
}

func hasRow(rows []Transition, from types.CaseState, ev types.Event, to types.CaseState) bool {
	for _, r := range rows {
		if r.From == from && r.Event == ev && r.To == to {
			return true
		}
	}
	return false
}

func TestTableIntegrity(t *testing.T) {
	rows := Table()
	if len(rows) == 0 {
		t.Fatal("Table() is empty")
	}

	knownStates := map[types.CaseState]bool{}
	for _, s := range allCaseStates {
		knownStates[s] = true
	}
	if len(knownStates) != 16 {
		t.Fatalf("expected 16 known states, got %d", len(knownStates))
	}
	knownGuards := map[string]bool{}
	for _, g := range allGuardNames {
		knownGuards[g] = true
	}
	knownGates := map[string]bool{}
	for _, g := range allGateStrings {
		knownGates[g] = true
	}
	knownEffects := map[Effect]bool{
		EffectIncrementRung:  true,
		EffectNoteBrokenPTP:  true,
		EffectClose:          true,
		EffectScheduleNext:   true,
		EffectStorePrevState: true,
	}

	fromCount := map[types.CaseState]int{}
	seen := map[[3]string]bool{}
	for i, r := range rows {
		if !knownStates[r.From] {
			t.Errorf("row %d: From %q is not a valid CaseState", i, r.From)
		}
		if !knownStates[r.To] {
			t.Errorf("row %d: To %q is not a valid CaseState", i, r.To)
		}
		if !knownGuards[r.Guard] {
			t.Errorf("row %d: unknown guard %q", i, r.Guard)
		}
		if !knownGates[r.Gate] {
			t.Errorf("row %d: unknown gate %q", i, r.Gate)
		}
		for _, e := range r.Effects {
			if !knownEffects[e] {
				t.Errorf("row %d: unknown effect %q", i, e)
			}
		}
		if r.From.Terminal() {
			t.Errorf("row %d: terminal state %q appears as From", i, r.From)
		}
		key := [3]string{string(r.From), string(r.Event), string(r.To)}
		if seen[key] {
			t.Errorf("row %d: duplicate transition %v", i, key)
		}
		seen[key] = true
		fromCount[r.From]++
	}

	for _, s := range allCaseStates {
		if s.Terminal() {
			if fromCount[s] != 0 {
				t.Errorf("terminal state %q has %d outgoing rows", s, fromCount[s])
			}
			continue
		}
		if fromCount[s] == 0 {
			t.Errorf("non-terminal state %q has no outgoing rows", s)
		}
	}

	// Every row of docs/01-implementation-plan.md §3 that maps to an Event const.
	required := []struct {
		from types.CaseState
		ev   types.Event
		to   types.CaseState
	}{
		{types.StateOpen, types.EvPaymentFull, types.StatePaidOnTime},
		{types.StateOpen, types.EvPaymentFull, types.StatePaidLate},
		{types.StateOpen, types.EvDueDatePassed, types.StatePastDue},
		{types.StateOpen, types.EvPartialPayment, types.StateOpen},
		{types.StatePastDue, types.EvPaymentFull, types.StatePaidLate},
		{types.StatePastDue, types.EvHumanReply, types.StateInContact},
		{types.StatePastDue, types.EvPTPRecorded, types.StatePTPActive},
		{types.StatePastDue, types.EvSettlementAgreed, types.StateSettlementPending},
		{types.StatePastDue, types.EvDisputeOpened, types.StateDisputed},
		{types.StatePastDue, types.EvLadderExhausted, types.StateContactDiscovery},
		{types.StatePastDue, types.EvEscalate, types.StateEscalated},
		{types.StatePastDue, types.EvHold, types.StateOnHold},
		{types.StateContactDiscovery, types.EvContactFound, types.StateInContact},
		{types.StateContactDiscovery, types.EvContactNotFound, types.StateEscalated},
		{types.StateInContact, types.EvNegotiating, types.StateNegotiating},
		{types.StateInContact, types.EvPTPRecorded, types.StatePTPActive},
		{types.StateInContact, types.EvSettlementAgreed, types.StateSettlementPending},
		{types.StateInContact, types.EvDisputeOpened, types.StateDisputed},
		{types.StateInContact, types.EvEscalate, types.StateEscalated},
		{types.StateInContact, types.EvContactSilent, types.StateContactDiscovery},
		{types.StateNegotiating, types.EvSettlementAgreed, types.StateSettlementPending},
		{types.StateNegotiating, types.EvPTPRecorded, types.StatePTPActive},
		{types.StateNegotiating, types.EvRefused, types.StateEscalated},
		{types.StateNegotiating, types.EvDisputeOpened, types.StateDisputed},
		{types.StatePTPActive, types.EvPTPKept, types.StatePaidLate},
		{types.StatePTPActive, types.EvPTPBroken, types.StatePastDue},
		{types.StatePTPActive, types.EvSettlementAgreed, types.StateSettlementPending},
		{types.StateSettlementPending, types.EvSettlementMet, types.StateSettled},
		{types.StateSettlementPending, types.EvSettlementExpired, types.StatePastDue},
		{types.StateDisputed, types.EvResolvedForCreditor, types.StatePastDue},
		{types.StateDisputed, types.EvConceded, types.StateWrittenOff},
		{types.StateDisputed, types.EvEscalate, types.StateEscalated},
		{types.StateEscalated, types.EvPaymentFull, types.StatePaidLate},
		{types.StateEscalated, types.EvSettlementAgreed, types.StateSettlementPending},
		{types.StateEscalated, types.EvReferred, types.StateReferred},
		{types.StateEscalated, types.EvAbandon, types.StateWrittenOff},
		{types.StateReferred, types.EvRecovered, types.StatePaidLate},
		{types.StateReferred, types.EvAbandon, types.StateWrittenOff},
		{types.StateOnHold, types.EvResume, types.StatePastDue},
	}
	for _, req := range required {
		if !hasRow(rows, req.from, req.ev, req.to) {
			t.Errorf("missing required row %s -%s-> %s", req.from, req.ev, req.to)
		}
	}
	for _, s := range allCaseStates {
		if s.Terminal() {
			continue
		}
		if !hasRow(rows, s, types.EvVoid, types.StateVoid) {
			t.Errorf("missing void row for non-terminal state %s", s)
		}
	}

	// Every named guard is actually used by at least one row.
	usedGuards := map[string]bool{}
	for _, r := range rows {
		usedGuards[r.Guard] = true
	}
	for _, g := range allGuardNames {
		if !usedGuards[g] {
			t.Errorf("guard %q is not used by any table row", g)
		}
	}

	// Table() must return an independent copy.
	rows[0].To = types.StateVoid
	if len(rows[0].Effects) > 0 {
		rows[0].Effects[0] = Effect("mutated")
	}
	again := Table()
	if again[0].To == types.StateVoid {
		t.Fatal("Table() did not isolate callers from the authoritative table")
	}
	for _, e := range again[0].Effects {
		if e == Effect("mutated") {
			t.Fatal("Table() shared the Effects slice")
		}
	}
}

func TestGuardEvaluation(t *testing.T) {
	paidOn := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)
	paidOnDueDay := time.Date(2026, 1, 15, 23, 0, 0, 0, time.UTC)
	paidLate := time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC)
	ptpPast := types.Date("2026-01-18")
	ptpToday := types.Date("2026-01-20")
	ptpFuture := types.Date("2026-01-25")

	cases := []struct {
		name string
		f    Facts
		want bool
	}{
		// GuardPaidOnTime / GuardPaidLate
		{GuardPaidOnTime, Facts{PaidAt: &paidOn, DueDate: testDue}, true},
		{GuardPaidOnTime, Facts{PaidAt: &paidOnDueDay, DueDate: testDue}, true},
		{GuardPaidOnTime, Facts{PaidAt: &paidLate, DueDate: testDue}, false},
		{GuardPaidOnTime, Facts{DueDate: testDue}, false},
		{GuardPaidLate, Facts{PaidAt: &paidLate, DueDate: testDue}, true},
		{GuardPaidLate, Facts{PaidAt: &paidOn, DueDate: testDue}, false},
		{GuardPaidLate, Facts{PaidAt: &paidLate}, false},
		// GuardDueDatePassed
		{GuardDueDatePassed, Facts{OutstandingCents: 100, DueDate: testDue, Now: testNow}, true},
		{GuardDueDatePassed, Facts{OutstandingCents: 0, DueDate: testDue, Now: testNow}, false},
		{GuardDueDatePassed, Facts{OutstandingCents: 100, DueDate: testDue, Now: time.Date(2026, 1, 15, 23, 0, 0, 0, time.UTC)}, false},
		{GuardDueDatePassed, Facts{OutstandingCents: 100, DueDate: testDue}, false},
		// GuardPartialPayment
		{GuardPartialPayment, Facts{PaidCents: 30, OutstandingCents: 70}, true},
		{GuardPartialPayment, Facts{PaidCents: 0, OutstandingCents: 70}, false},
		{GuardPartialPayment, Facts{PaidCents: 70, OutstandingCents: 0}, false},
		// GuardHumanReply
		{GuardHumanReply, Facts{ReplyHuman: true}, true},
		{GuardHumanReply, Facts{ReplyHuman: true, ReplyHostile: true}, false},
		{GuardHumanReply, Facts{ReplyHuman: true, OptOut: true}, false},
		{GuardHumanReply, Facts{ReplyHuman: true, Refused: true}, false},
		{GuardHumanReply, Facts{}, false},
		// GuardPTPInFuture
		{GuardPTPInFuture, Facts{PTPDate: &ptpFuture, Now: testNow}, true},
		{GuardPTPInFuture, Facts{PTPDate: &ptpToday, Now: testNow}, false},
		{GuardPTPInFuture, Facts{PTPDate: &ptpPast, Now: testNow}, false},
		{GuardPTPInFuture, Facts{Now: testNow}, false},
		{GuardPTPInFuture, Facts{PTPDate: &ptpFuture}, false},
		// GuardWithinMandate
		{GuardWithinMandate, Facts{WithinMandate: true}, true},
		{GuardWithinMandate, Facts{}, false},
		// GuardDispute
		{GuardDispute, Facts{Dispute: true}, true},
		{GuardDispute, Facts{}, false},
		// GuardLadderExhausted
		{GuardLadderExhausted, Facts{LadderExhausted: true}, true},
		{GuardLadderExhausted, Facts{LadderExhausted: true, ReplyHuman: true}, false},
		{GuardLadderExhausted, Facts{}, false},
		// GuardEscalate
		{GuardEscalate, Facts{EscalateThreshold: true}, true},
		{GuardEscalate, Facts{ReplyHostile: true}, true},
		{GuardEscalate, Facts{Refused: true}, true},
		{GuardEscalate, Facts{}, false},
		// GuardContactVerified
		{GuardContactVerified, Facts{ContactFound: true, ContactVerified: true}, true},
		{GuardContactVerified, Facts{ContactFound: true}, false},
		{GuardContactVerified, Facts{ContactVerified: true}, false},
		// GuardContactUnavailable
		{GuardContactUnavailable, Facts{}, true},
		{GuardContactUnavailable, Facts{ContactFound: true}, false},
		{GuardContactUnavailable, Facts{ContactFound: true, BudgetExhausted: true}, true},
		// GuardRefusedOrHostile
		{GuardRefusedOrHostile, Facts{Refused: true}, true},
		{GuardRefusedOrHostile, Facts{ReplyHostile: true}, true},
		{GuardRefusedOrHostile, Facts{}, false},
		// GuardContactSilent
		{GuardContactSilent, Facts{ContactSilent: true}, true},
		{GuardContactSilent, Facts{}, false},
		// GuardRefused
		{GuardRefused, Facts{Refused: true}, true},
		{GuardRefused, Facts{}, false},
		// GuardPTPDatePassed
		{GuardPTPDatePassed, Facts{PTPDate: &ptpPast, Now: testNow}, true},
		{GuardPTPDatePassed, Facts{PTPDate: &ptpToday, Now: testNow}, true},
		{GuardPTPDatePassed, Facts{PTPDate: &ptpFuture, Now: testNow}, false},
		{GuardPTPDatePassed, Facts{Now: testNow}, false},
		{GuardPTPDatePassed, Facts{PTPDate: &ptpPast}, false},
		// GuardTermsMet
		{GuardTermsMet, Facts{TermsMet: true}, true},
		{GuardTermsMet, Facts{}, false},
		// GuardTermsExpired
		{GuardTermsExpired, Facts{TermsExpired: true}, true},
		{GuardTermsExpired, Facts{}, false},
		// GuardResolvedForCreditor
		{GuardResolvedForCreditor, Facts{ResolvedForCreditor: true}, true},
		{GuardResolvedForCreditor, Facts{}, false},
		// GuardConceded
		{GuardConceded, Facts{Conceded: true}, true},
		{GuardConceded, Facts{}, false},
		// GuardReferred
		{GuardReferred, Facts{Referred: true}, true},
		{GuardReferred, Facts{}, false},
		// GuardAbandon
		{GuardAbandon, Facts{Abandon: true}, true},
		{GuardAbandon, Facts{}, false},
		// GuardRecovered
		{GuardRecovered, Facts{Recovered: true}, true},
		{GuardRecovered, Facts{}, false},
		// GuardResume
		{GuardResume, Facts{Resume: true}, true},
		{GuardResume, Facts{}, false},
		// GuardVoid
		{GuardVoid, Facts{Void: true}, true},
		{GuardVoid, Facts{}, false},
	}

	coveredTrue := map[string]bool{}
	coveredFalse := map[string]bool{}
	for _, tc := range cases {
		got := guardHolds(tc.name, tc.f)
		if got != tc.want {
			t.Errorf("guardHolds(%q, %+v) = %v, want %v", tc.name, tc.f, got, tc.want)
		}
		if tc.want {
			coveredTrue[tc.name] = true
		} else {
			coveredFalse[tc.name] = true
		}
	}
	for _, g := range allGuardNames {
		if g == "" {
			continue
		}
		if !coveredTrue[g] || !coveredFalse[g] {
			t.Errorf("guard %q lacks both true and false cases (true=%v false=%v)", g, coveredTrue[g], coveredFalse[g])
		}
	}

	// Unconditional guard and fail-closed unknown guard.
	if !guardHolds("", Facts{}) {
		t.Error("empty guard must be unconditional")
	}
	if guardHolds("no_such_guard", Facts{Void: true, Resume: true}) {
		t.Error("unknown guard must fail closed")
	}
}

func TestApplyTerminalStates(t *testing.T) {
	for _, s := range allCaseStates {
		if !s.Terminal() {
			continue
		}
		c := types.Case{State: s}
		for _, ev := range allEvents {
			d, err := Apply(c, ev, Facts{Void: true, Resume: true, PaidCents: 100, OutstandingCents: 0})
			if !errors.Is(err, ErrTerminalState) {
				t.Errorf("Apply(%s, %s) err = %v, want ErrTerminalState", s, ev, err)
			}
			if d.To != "" || len(d.Effects) != 0 || d.Gate != "" || d.Reason != "" {
				t.Errorf("Apply(%s, %s) returned non-zero decision for terminal state: %+v", s, ev, d)
			}
		}
	}
}

func TestApplyTransitions(t *testing.T) {
	paidOn := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)
	paidLate := time.Date(2026, 1, 16, 9, 0, 0, 0, time.UTC)

	type want struct {
		to      types.CaseState
		effects []Effect
		gate    string
	}
	cases := []struct {
		name  string
		c     types.Case
		ev    types.Event
		f     Facts
		want  want
		noRow bool
	}{
		{
			name: "open full payment on time",
			c:    types.Case{State: types.StateOpen},
			ev:   types.EvPaymentFull,
			f:    Facts{PaidAt: &paidOn, DueDate: testDue},
			want: want{to: types.StatePaidOnTime, effects: []Effect{EffectClose}},
		},
		{
			name: "open full payment late",
			c:    types.Case{State: types.StateOpen},
			ev:   types.EvPaymentFull,
			f:    Facts{PaidAt: &paidLate, DueDate: testDue},
			want: want{to: types.StatePaidLate, effects: []Effect{EffectClose}},
		},
		{
			name:  "open full payment without paid_at is no transition",
			c:     types.Case{State: types.StateOpen},
			ev:    types.EvPaymentFull,
			f:     Facts{DueDate: testDue},
			noRow: true,
		},
		{
			name: "open due date passed",
			c:    types.Case{State: types.StateOpen},
			ev:   types.EvDueDatePassed,
			f:    Facts{OutstandingCents: 5000, DueDate: testDue, Now: testNow},
			want: want{to: types.StatePastDue},
		},
		{
			name: "open partial payment stays open",
			c:    types.Case{State: types.StateOpen},
			ev:   types.EvPartialPayment,
			f:    Facts{PaidCents: 1000, OutstandingCents: 4000},
			want: want{to: types.StateOpen},
		},
		{
			name: "past_due full payment late",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvPaymentFull,
			f:    Facts{},
			want: want{to: types.StatePaidLate, effects: []Effect{EffectClose}},
		},
		{
			name: "past_due human reply",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvHumanReply,
			f:    Facts{ReplyHuman: true},
			want: want{to: types.StateInContact},
		},
		{
			name: "past_due ptp future",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvPTPRecorded,
			f:    Facts{PTPDate: datePtr("2026-01-25"), Now: testNow},
			want: want{to: types.StatePTPActive},
		},
		{
			name: "past_due settlement within mandate",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvSettlementAgreed,
			f:    Facts{WithinMandate: true},
			want: want{to: types.StateSettlementPending},
		},
		{
			name:  "past_due settlement outside mandate needs approval first",
			c:     types.Case{State: types.StatePastDue},
			ev:    types.EvSettlementAgreed,
			f:     Facts{WithinMandate: false},
			noRow: true,
		},
		{
			name: "past_due dispute opened",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvDisputeOpened,
			f:    Facts{Dispute: true},
			want: want{to: types.StateDisputed},
		},
		{
			name: "past_due ladder exhausted",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvLadderExhausted,
			f:    Facts{LadderExhausted: true},
			want: want{to: types.StateContactDiscovery},
		},
		{
			name: "past_due escalate by threshold",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvEscalate,
			f:    Facts{EscalateThreshold: true},
			want: want{to: types.StateEscalated, gate: string(GateLegalDocSend)},
		},
		{
			name: "past_due hold",
			c:    types.Case{State: types.StatePastDue},
			ev:   types.EvHold,
			f:    Facts{},
			want: want{to: types.StateOnHold},
		},
		{
			name: "contact discovery verified found",
			c:    types.Case{State: types.StateContactDiscovery},
			ev:   types.EvContactFound,
			f:    Facts{ContactFound: true, ContactVerified: true},
			want: want{to: types.StateInContact},
		},
		{
			name: "contact discovery not found escalates",
			c:    types.Case{State: types.StateContactDiscovery},
			ev:   types.EvContactNotFound,
			f:    Facts{ContactFound: false},
			want: want{to: types.StateEscalated, gate: string(GateLegalDocSend)},
		},
		{
			name: "in contact negotiating",
			c:    types.Case{State: types.StateInContact},
			ev:   types.EvNegotiating,
			f:    Facts{},
			want: want{to: types.StateNegotiating},
		},
		{
			name: "in contact silent",
			c:    types.Case{State: types.StateInContact},
			ev:   types.EvContactSilent,
			f:    Facts{ContactSilent: true},
			want: want{to: types.StateContactDiscovery},
		},
		{
			name: "negotiating refused",
			c:    types.Case{State: types.StateNegotiating},
			ev:   types.EvRefused,
			f:    Facts{Refused: true},
			want: want{to: types.StateEscalated, gate: string(GateLegalDocSend)},
		},
		{
			name: "ptp kept",
			c:    types.Case{State: types.StatePTPActive},
			ev:   types.EvPTPKept,
			f:    Facts{PTPDate: datePtr("2026-01-15"), Now: testNow},
			want: want{to: types.StatePaidLate, effects: []Effect{EffectClose}},
		},
		{
			name: "ptp broken increments rung and notes",
			c:    types.Case{State: types.StatePTPActive},
			ev:   types.EvPTPBroken,
			f:    Facts{PTPDate: datePtr("2026-01-15"), Now: testNow},
			want: want{to: types.StatePastDue, effects: []Effect{EffectIncrementRung, EffectNoteBrokenPTP}},
		},
		{
			name: "settlement met",
			c:    types.Case{State: types.StateSettlementPending},
			ev:   types.EvSettlementMet,
			f:    Facts{TermsMet: true},
			want: want{to: types.StateSettled, effects: []Effect{EffectClose}},
		},
		{
			name: "settlement expired",
			c:    types.Case{State: types.StateSettlementPending},
			ev:   types.EvSettlementExpired,
			f:    Facts{TermsExpired: true},
			want: want{to: types.StatePastDue, effects: []Effect{EffectIncrementRung}},
		},
		{
			name: "disputed resolved for creditor",
			c:    types.Case{State: types.StateDisputed},
			ev:   types.EvResolvedForCreditor,
			f:    Facts{ResolvedForCreditor: true},
			want: want{to: types.StatePastDue},
		},
		{
			name: "disputed conceded write off",
			c:    types.Case{State: types.StateDisputed},
			ev:   types.EvConceded,
			f:    Facts{Conceded: true},
			want: want{to: types.StateWrittenOff, effects: []Effect{EffectClose}, gate: string(GateWriteOff)},
		},
		{
			name: "disputed escalated",
			c:    types.Case{State: types.StateDisputed},
			ev:   types.EvEscalate,
			f:    Facts{},
			want: want{to: types.StateEscalated, gate: string(GateLegalDocSend)},
		},
		{
			name: "escalated payment",
			c:    types.Case{State: types.StateEscalated},
			ev:   types.EvPaymentFull,
			f:    Facts{},
			want: want{to: types.StatePaidLate, effects: []Effect{EffectClose}},
		},
		{
			name: "escalated referred",
			c:    types.Case{State: types.StateEscalated},
			ev:   types.EvReferred,
			f:    Facts{Referred: true},
			want: want{to: types.StateReferred, gate: string(GateReferral)},
		},
		{
			name: "escalated abandon",
			c:    types.Case{State: types.StateEscalated},
			ev:   types.EvAbandon,
			f:    Facts{Abandon: true},
			want: want{to: types.StateWrittenOff, effects: []Effect{EffectClose}, gate: string(GateWriteOff)},
		},
		{
			name: "referred recovered",
			c:    types.Case{State: types.StateReferred},
			ev:   types.EvRecovered,
			f:    Facts{Recovered: true},
			want: want{to: types.StatePaidLate, effects: []Effect{EffectClose}},
		},
		{
			name: "referred abandon",
			c:    types.Case{State: types.StateReferred},
			ev:   types.EvAbandon,
			f:    Facts{Abandon: true},
			want: want{to: types.StateWrittenOff, effects: []Effect{EffectClose}, gate: string(GateWriteOff)},
		},
		{
			name: "on hold resume restores previous state",
			c:    types.Case{State: types.StateOnHold, PrevState: types.StateInContact},
			ev:   types.EvResume,
			f:    Facts{Resume: true},
			want: want{to: types.StateInContact, effects: []Effect{EffectStorePrevState}},
		},
		{
			name: "on hold resume falls back to past_due without prev",
			c:    types.Case{State: types.StateOnHold},
			ev:   types.EvResume,
			f:    Facts{Resume: true},
			want: want{to: types.StatePastDue, effects: []Effect{EffectStorePrevState}},
		},
		{
			name: "on hold resume ignores terminal prev",
			c:    types.Case{State: types.StateOnHold, PrevState: types.StateSettled},
			ev:   types.EvResume,
			f:    Facts{Resume: true},
			want: want{to: types.StatePastDue, effects: []Effect{EffectStorePrevState}},
		},
		{
			name: "void closes any non-terminal",
			c:    types.Case{State: types.StateNegotiating},
			ev:   types.EvVoid,
			f:    Facts{Void: true},
			want: want{to: types.StateVoid, effects: []Effect{EffectClose}},
		},
		{
			name:  "void without fact is no transition",
			c:     types.Case{State: types.StateNegotiating},
			ev:    types.EvVoid,
			f:     Facts{},
			noRow: true,
		},
		{
			name:  "event with no row for state",
			c:     types.Case{State: types.StateOpen},
			ev:    types.EvResume,
			f:     Facts{Resume: true},
			noRow: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.c
			d, err := Apply(tc.c, tc.ev, tc.f)
			if !reflect.DeepEqual(tc.c, before) {
				t.Fatal("Apply mutated the case")
			}
			if tc.noRow {
				if !errors.Is(err, ErrNoTransition) {
					t.Fatalf("err = %v, want ErrNoTransition", err)
				}
				if d.To != "" || len(d.Effects) != 0 || d.Gate != "" || d.Reason != "" {
					t.Fatalf("unexpected decision %+v on error", d)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if d.To != tc.want.to {
				t.Errorf("To = %q, want %q", d.To, tc.want.to)
			}
			if !reflect.DeepEqual(d.Effects, tc.want.effects) {
				t.Errorf("Effects = %v, want %v", d.Effects, tc.want.effects)
			}
			if d.Gate != tc.want.gate {
				t.Errorf("Gate = %q, want %q", d.Gate, tc.want.gate)
			}
			if d.Reason == "" {
				t.Error("Reason is empty")
			}
		})
	}
}

func datePtr(s string) *types.Date {
	d := types.Date(s)
	return &d
}

func randomFacts(r *rand.Rand) Facts {
	f := Facts{
		ReplyHuman:          r.Intn(2) == 0,
		ReplyHostile:        r.Intn(2) == 0,
		OptOut:              r.Intn(3) == 0,
		WithinMandate:       r.Intn(2) == 0,
		TermsMet:            r.Intn(2) == 0,
		TermsExpired:        r.Intn(2) == 0,
		ContactVerified:     r.Intn(2) == 0,
		ContactFound:        r.Intn(2) == 0,
		ContactSilent:       r.Intn(2) == 0,
		Refused:             r.Intn(2) == 0,
		Dispute:             r.Intn(2) == 0,
		LadderExhausted:     r.Intn(2) == 0,
		EscalateThreshold:   r.Intn(2) == 0,
		ResolvedForCreditor: r.Intn(2) == 0,
		Conceded:            r.Intn(2) == 0,
		Referred:            r.Intn(2) == 0,
		Recovered:           r.Intn(2) == 0,
		Abandon:             r.Intn(2) == 0,
		Resume:              r.Intn(2) == 0,
		Void:                r.Intn(4) == 0,
		BudgetExhausted:     r.Intn(2) == 0,
		Now:                 testNow,
	}
	if r.Intn(2) == 0 {
		f.DueDate = testDue
	}
	if r.Intn(2) == 0 {
		f.PaidCents = int64(r.Intn(100))
		f.OutstandingCents = int64(r.Intn(100))
	}
	if r.Intn(2) == 0 {
		t := time.Date(2026, 1, 1+r.Intn(30), 12, 0, 0, 0, time.UTC)
		f.PaidAt = &t
	}
	if r.Intn(2) == 0 {
		d := types.Date(time.Date(2026, 1, 1+r.Intn(30), 0, 0, 0, 0, time.UTC).Format(types.DateLayout))
		f.PTPDate = &d
	}
	return f
}

func TestApplyRandomSequenceProperties(t *testing.T) {
	r := rand.New(rand.NewSource(20261230))
	nonTerminal := make([]types.CaseState, 0, len(allCaseStates))
	for _, s := range allCaseStates {
		if !s.Terminal() {
			nonTerminal = append(nonTerminal, s)
		}
	}

	const sequences = 250
	const steps = 40
	totalOK := 0
	totalErr := 0

	for seq := 0; seq < sequences; seq++ {
		c := types.Case{State: nonTerminal[r.Intn(len(nonTerminal))]}
		for step := 0; step < steps; step++ {
			before := c
			ev := allEvents[r.Intn(len(allEvents))]
			f := randomFacts(r)
			d, err := Apply(c, ev, f)

			if !reflect.DeepEqual(c, before) {
				t.Fatalf("seq %d step %d: Apply mutated the case: %+v -> %+v", seq, step, before, c)
			}

			// The resulting state never comes from a different From state and is
			// always a valid CaseState.
			if err != nil {
				totalErr++
				if c.State.Terminal() {
					if !errors.Is(err, ErrTerminalState) {
						t.Fatalf("seq %d step %d: terminal state %s gave err %v, want ErrTerminalState", seq, step, c.State, err)
					}
				} else if !errors.Is(err, ErrNoTransition) {
					t.Fatalf("seq %d step %d: non-terminal %s gave err %v, want ErrNoTransition", seq, step, c.State, err)
				}
				if d.To != "" {
					t.Fatalf("seq %d step %d: error returned non-empty To %q", seq, step, d.To)
				}
				continue
			}

			totalOK++
			if c.State.Terminal() {
				t.Fatalf("seq %d step %d: terminal state %s produced transition to %s", seq, step, c.State, d.To)
			}
			if !isKnownState(d.To) {
				t.Fatalf("seq %d step %d: invalid To state %q", seq, step, d.To)
			}
			if d.Reason == "" {
				t.Fatalf("seq %d step %d: empty Reason", seq, step)
			}

			// Find the actual table row matching From == current state, event and To.
			matched := false
			for _, tr := range table {
				if tr.From != c.State || tr.Event != ev || tr.To != d.To {
					continue
				}
				if !guardHolds(tr.Guard, f) {
					continue
				}
				matched = true
				break
			}
			// Resume may legitimately return PrevState instead of the row's To.
			if !matched && c.State == types.StateOnHold && ev == types.EvResume {
				for _, tr := range table {
					if tr.From == c.State && tr.Event == ev && guardHolds(tr.Guard, f) && isKnownState(c.PrevState) && !c.PrevState.Terminal() && c.PrevState != types.StateOnHold {
						matched = c.PrevState == d.To
						break
					}
				}
			}
			if !matched {
				t.Fatalf("seq %d step %d: decision %+v not backed by a table row from %s on %s", seq, step, d, c.State, ev)
			}

			c.State = d.To
			if c.State.Terminal() {
				break
			}
		}
	}
	if totalOK == 0 {
		t.Fatal("property test never produced a successful transition")
	}
	if totalErr == 0 {
		t.Fatal("property test never produced an error path")
	}
}
