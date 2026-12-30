package domain

import "github.com/colorlesspilgrimage/aran/internal/types"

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
	return PolicyResult{Blocked: "domain: policy not implemented"}
}
