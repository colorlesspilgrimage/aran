package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestApprovedSettlementOutsideMandateExecutes(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StateInContact, types.AutonomyApproveSensitive)
	setTestMandate(f, types.Mandate{Version: 1, FloorCents: 8000, MaxInstallments: 2, MaxTermDays: 30})
	payload, _ := json.Marshal(map[string]any{
		"proposal": map[string]any{"kind": "lump", "total_cents": 5000},
		"reasons":  []string{"below floor"},
	})
	f.approvals = append(f.approvals, types.Approval{
		ID: "apr_approved", CaseID: testCaseID, Kind: GateSettlementOutsideMandate,
		State: "approved", Payload: payload,
	})
	gw := &fakeGateway{responses: []providers.Response{
		jsonResp(`{"action":"accept_settlement","reason":"approved by human","terms":{"amount_cents":5000,"installments":[]}}`, 500),
	}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerApproval)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "settlement_accepted" {
		t.Fatalf("outcome = %q detail = %q", res.Outcome, res.Detail)
	}
	if len(f.settlements) != 1 {
		t.Fatalf("settlements = %+v", f.settlements)
	}
	s := f.settlements[0]
	if s.State != "agreed" || s.TotalCents != 5000 || s.WrittenOffCents != 5000 {
		t.Fatalf("settlement = %+v", s)
	}
	if f.cases[testCaseID].State != types.StateSettlementPending {
		t.Fatalf("case state = %s", f.cases[testCaseID].State)
	}
}

func TestBudgetOverrunPausesCase(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	c := seedAgentCase(f, types.StatePastDue, types.AutonomyApproveSensitive)
	future := now.AddDate(0, 0, 2)
	c.NextActionAt = &future
	c.NextActionKind = "reminder_2"
	f.cases[testCaseID] = c
	f.budgets["org|"+string(types.DateOf(now))] = 1000
	gw := &fakeGateway{}
	rt := newAgentRuntime(t, f, gw, func(cfg *Config) { cfg.DailyBudgetMicro = 1000 })
	res, err := rt.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "approval_requested" || len(gw.requests) != 0 {
		t.Fatalf("result = %+v requests=%d", res, len(gw.requests))
	}
	got := f.cases[testCaseID]
	if got.NextActionKind != "budget_overrun" || got.NextActionAt != nil {
		t.Fatalf("case not paused: %+v", got)
	}
	if len(f.approvals) != 1 || f.approvals[0].Kind != "budget_overrun" {
		t.Fatalf("approvals = %+v", f.approvals)
	}
}
