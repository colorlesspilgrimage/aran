package domain

import (
	"fmt"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Gate is an action kind that may require human approval regardless of autonomy level.
type Gate string

const (
	GateSettlementOutsideMandate  Gate = "settlement_outside_mandate"
	GateLegalDocSend              Gate = "legal_doc_send"
	GateNonDebtorContact          Gate = "non_debtor_contact"
	GateWriteOff                  Gate = "write_off"
	GateLowConfidenceFirstContact Gate = "low_confidence_first_contact"
	GateAmountOverThreshold       Gate = "amount_over_threshold"
	GateBudgetOverrun             Gate = "budget_overrun"
	// GateReferral is the approval kind for escalating a case to an
	// attorney/agency (FSM row escalated -> referred).
	GateReferral Gate = "referral"
)

// PolicyInput is everything the deterministic policy check needs.
type PolicyInput struct {
	Autonomy       types.Autonomy
	Gate           Gate
	AmountCents    int64
	ThresholdCents int64
	WithinMandate  bool
}

// PolicyResult says whether the action may execute now, needs approval, or is blocked.
type PolicyResult struct {
	Allowed       bool
	NeedsApproval Gate
	Blocked       string
}

// CheckPolicy decides an action under the autonomy level and the gate rules.
// autonomous_within_mandate allows everything except the always-gated kinds;
// approve_sensitive gates the always-gated kinds plus amount thresholds;
// draft_only gates everything.
func CheckPolicy(in PolicyInput) PolicyResult {
	switch in.Autonomy {
	case types.AutonomyDraftOnly:
		// Every action is drafted for human approval; the kind is passed
		// through unchanged (possibly empty for an untyped draft).
		return PolicyResult{NeedsApproval: in.Gate}
	case types.AutonomyApproveSensitive:
		if alwaysGated(in) {
			return PolicyResult{NeedsApproval: in.Gate}
		}
		if in.AmountCents > in.ThresholdCents {
			return PolicyResult{NeedsApproval: GateAmountOverThreshold}
		}
		return PolicyResult{Allowed: true}
	case types.AutonomyAutonomousWithinMandate:
		if alwaysGated(in) {
			return PolicyResult{NeedsApproval: in.Gate}
		}
		return PolicyResult{Allowed: true}
	default:
		return PolicyResult{Blocked: fmt.Sprintf("unknown autonomy level %q", string(in.Autonomy))}
	}
}

// alwaysGated reports whether the gate kind itself requires approval at every
// autonomy level (draft_only is handled before this is consulted).
// settlement_outside_mandate is only gated when the terms fall outside the
// mandate; within the mandate it is ordinary. An unknown non-empty gate kind
// fails closed as needing approval.
func alwaysGated(in PolicyInput) bool {
	switch in.Gate {
	case "":
		return false
	case GateSettlementOutsideMandate:
		return !in.WithinMandate
	case GateLegalDocSend,
		GateNonDebtorContact,
		GateWriteOff,
		GateLowConfidenceFirstContact,
		GateAmountOverThreshold,
		GateBudgetOverrun,
		GateReferral:
		return true
	default:
		return true
	}
}
