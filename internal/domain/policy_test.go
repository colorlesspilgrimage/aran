package domain

import (
	"testing"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestCheckPolicyTruthTable(t *testing.T) {
	autonomies := []types.Autonomy{
		types.AutonomyDraftOnly,
		types.AutonomyApproveSensitive,
		types.AutonomyAutonomousWithinMandate,
	}
	gates := []Gate{
		"",
		GateSettlementOutsideMandate,
		GateLegalDocSend,
		GateNonDebtorContact,
		GateWriteOff,
		GateLowConfidenceFirstContact,
		GateAmountOverThreshold,
		GateBudgetOverrun,
		GateReferral,
	}
	amounts := []struct {
		name           string
		amount, thresh int64
	}{
		{"under", 50, 100},
		{"equal", 100, 100},
		{"over", 150, 100},
	}
	mandates := []bool{false, true}

	alwaysGatedKinds := map[Gate]bool{
		GateLegalDocSend:              true,
		GateNonDebtorContact:          true,
		GateWriteOff:                  true,
		GateLowConfidenceFirstContact: true,
		GateAmountOverThreshold:       true,
		GateBudgetOverrun:             true,
		GateReferral:                  true,
	}

	gated := func(g Gate, within bool) bool {
		if g == GateSettlementOutsideMandate {
			return !within
		}
		return alwaysGatedKinds[g]
	}

	expected := func(in PolicyInput) PolicyResult {
		switch in.Autonomy {
		case types.AutonomyDraftOnly:
			return PolicyResult{NeedsApproval: in.Gate}
		case types.AutonomyApproveSensitive:
			if in.Gate != "" && gated(in.Gate, in.WithinMandate) {
				return PolicyResult{NeedsApproval: in.Gate}
			}
			if in.AmountCents > in.ThresholdCents {
				return PolicyResult{NeedsApproval: GateAmountOverThreshold}
			}
			return PolicyResult{Allowed: true}
		case types.AutonomyAutonomousWithinMandate:
			if in.Gate != "" && gated(in.Gate, in.WithinMandate) {
				return PolicyResult{NeedsApproval: in.Gate}
			}
			return PolicyResult{Allowed: true}
		default:
			return PolicyResult{Blocked: "blocked"}
		}
	}

	checked := 0
	for _, a := range autonomies {
		for _, g := range gates {
			for _, within := range mandates {
				for _, am := range amounts {
					in := PolicyInput{
						Autonomy:       a,
						Gate:           g,
						AmountCents:    am.amount,
						ThresholdCents: am.thresh,
						WithinMandate:  within,
					}
					got := CheckPolicy(in)
					want := expected(in)
					if want.Blocked != "" {
						if got.Blocked == "" {
							t.Errorf("%s/%q/within=%v/%s: Blocked empty, want non-empty", a, g, within, am.name)
						}
					} else {
						if got.Blocked != "" {
							t.Errorf("%s/%q/within=%v/%s: Blocked = %q, want empty", a, g, within, am.name, got.Blocked)
						}
						if got.Allowed != want.Allowed || got.NeedsApproval != want.NeedsApproval {
							t.Errorf("%s/%q/within=%v/%s: got %+v, want %+v", a, g, within, am.name, got, want)
						}
					}
					// Result shapes are mutually exclusive.
					if got.Allowed && (got.NeedsApproval != "" || got.Blocked != "") {
						t.Errorf("%s/%q/within=%v/%s: allowed result carries gate/block: %+v", a, g, within, am.name, got)
					}
					if got.Blocked != "" && got.NeedsApproval != "" {
						t.Errorf("%s/%q/within=%v/%s: blocked result carries approval: %+v", a, g, within, am.name, got)
					}
					checked++
				}
			}
		}
	}
	if checked != len(autonomies)*len(gates)*len(mandates)*len(amounts) {
		t.Fatalf("checked %d cases, want %d", checked, len(autonomies)*len(gates)*len(mandates)*len(amounts))
	}
}

func TestCheckPolicySpotChecks(t *testing.T) {
	cases := []struct {
		name string
		in   PolicyInput
		want PolicyResult
	}{
		{
			name: "draft_only gates an ordinary action with its gate kind",
			in:   PolicyInput{Autonomy: types.AutonomyDraftOnly, Gate: GateNonDebtorContact},
			want: PolicyResult{NeedsApproval: GateNonDebtorContact},
		},
		{
			name: "draft_only gates even an untyped action",
			in:   PolicyInput{Autonomy: types.AutonomyDraftOnly},
			want: PolicyResult{NeedsApproval: ""},
		},
		{
			name: "approve_sensitive allows routine under threshold",
			in:   PolicyInput{Autonomy: types.AutonomyApproveSensitive, AmountCents: 50, ThresholdCents: 100},
			want: PolicyResult{Allowed: true},
		},
		{
			name: "approve_sensitive gates over threshold",
			in:   PolicyInput{Autonomy: types.AutonomyApproveSensitive, AmountCents: 150, ThresholdCents: 100},
			want: PolicyResult{NeedsApproval: GateAmountOverThreshold},
		},
		{
			name: "approve_sensitive threshold boundary is not over",
			in:   PolicyInput{Autonomy: types.AutonomyApproveSensitive, AmountCents: 100, ThresholdCents: 100},
			want: PolicyResult{Allowed: true},
		},
		{
			name: "approve_sensitive settlement within mandate allowed",
			in: PolicyInput{
				Autonomy: types.AutonomyApproveSensitive, Gate: GateSettlementOutsideMandate,
				WithinMandate: true, AmountCents: 50, ThresholdCents: 100,
			},
			want: PolicyResult{Allowed: true},
		},
		{
			name: "approve_sensitive settlement outside mandate gated",
			in: PolicyInput{
				Autonomy: types.AutonomyApproveSensitive, Gate: GateSettlementOutsideMandate,
				WithinMandate: false, AmountCents: 50, ThresholdCents: 100,
			},
			want: PolicyResult{NeedsApproval: GateSettlementOutsideMandate},
		},
		{
			name: "approve_sensitive settlement within mandate over threshold hits threshold",
			in: PolicyInput{
				Autonomy: types.AutonomyApproveSensitive, Gate: GateSettlementOutsideMandate,
				WithinMandate: true, AmountCents: 150, ThresholdCents: 100,
			},
			want: PolicyResult{NeedsApproval: GateAmountOverThreshold},
		},
		{
			name: "approve_sensitive write_off gated before threshold",
			in: PolicyInput{
				Autonomy: types.AutonomyApproveSensitive, Gate: GateWriteOff,
				AmountCents: 150, ThresholdCents: 100,
			},
			want: PolicyResult{NeedsApproval: GateWriteOff},
		},
		{
			name: "autonomous settlement outside mandate gated",
			in: PolicyInput{
				Autonomy: types.AutonomyAutonomousWithinMandate, Gate: GateSettlementOutsideMandate,
				WithinMandate: false, AmountCents: 50, ThresholdCents: 100,
			},
			want: PolicyResult{NeedsApproval: GateSettlementOutsideMandate},
		},
		{
			name: "autonomous settlement within mandate allowed even over threshold",
			in: PolicyInput{
				Autonomy: types.AutonomyAutonomousWithinMandate, Gate: GateSettlementOutsideMandate,
				WithinMandate: true, AmountCents: 150, ThresholdCents: 100,
			},
			want: PolicyResult{Allowed: true},
		},
		{
			name: "autonomous ordinary action allowed over threshold",
			in: PolicyInput{
				Autonomy:    types.AutonomyAutonomousWithinMandate,
				AmountCents: 150, ThresholdCents: 100,
			},
			want: PolicyResult{Allowed: true},
		},
		{
			name: "autonomous always-gated legal doc",
			in: PolicyInput{
				Autonomy: types.AutonomyAutonomousWithinMandate, Gate: GateLegalDocSend,
				WithinMandate: true,
			},
			want: PolicyResult{NeedsApproval: GateLegalDocSend},
		},
		{
			name: "autonomous always-gated referral",
			in: PolicyInput{
				Autonomy: types.AutonomyAutonomousWithinMandate, Gate: GateReferral,
				WithinMandate: true,
			},
			want: PolicyResult{NeedsApproval: GateReferral},
		},
		{
			name: "autonomous explicit amount_over_threshold gate",
			in: PolicyInput{
				Autonomy: types.AutonomyAutonomousWithinMandate, Gate: GateAmountOverThreshold,
			},
			want: PolicyResult{NeedsApproval: GateAmountOverThreshold},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckPolicy(tc.in)
			if got != tc.want {
				t.Errorf("CheckPolicy(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestCheckPolicyUnknownAutonomyBlocked(t *testing.T) {
	for _, a := range []types.Autonomy{"", "manual", types.Autonomy("bogus")} {
		got := CheckPolicy(PolicyInput{Autonomy: a, Gate: GateWriteOff})
		if got.Allowed || got.NeedsApproval != "" || got.Blocked == "" {
			t.Errorf("autonomy %q: got %+v, want Blocked with no Allowed/NeedsApproval", a, got)
		}
	}
}
