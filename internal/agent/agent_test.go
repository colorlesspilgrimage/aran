package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- test doubles ---

type agentFakeRepo struct {
	store.FullOrg

	now         time.Time
	playbookRow types.Playbook

	debtors     map[types.ID]types.Debtor
	invoices    map[types.ID]types.Invoice
	cases       map[types.ID]types.Case
	contacts    map[types.ID][]types.DebtorContact
	mandates    map[types.ID][]types.Mandate
	messages    []types.Message
	classes     []types.InboundClass
	outbox      []types.OutboxItem
	outboxKeys  map[string]bool
	approvals   []types.Approval
	aprKeys     map[string]int
	fwBlocks    []types.FirewallBlock
	ptps        []types.PTP
	settlements []types.Settlement
	transitions []types.CaseTransition
	llmCalls    []types.LLMCall
	agentRuns   []types.AgentRun
	budgets     map[string]int64
	dnc         map[string]bool
}

func newAgentFakeRepo(now time.Time) *agentFakeRepo {
	return &agentFakeRepo{
		now:        now,
		debtors:    map[types.ID]types.Debtor{},
		invoices:   map[types.ID]types.Invoice{},
		cases:      map[types.ID]types.Case{},
		contacts:   map[types.ID][]types.DebtorContact{},
		mandates:   map[types.ID][]types.Mandate{},
		outboxKeys: map[string]bool{},
		aprKeys:    map[string]int{},
		budgets:    map[string]int64{},
		dnc:        map[string]bool{},
	}
}

func (f *agentFakeRepo) GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error) {
	d, ok := f.debtors[id]
	if !ok {
		return types.Debtor{}, fmt.Errorf("%w: debtor %s", store.ErrNotFound, id)
	}
	return d, nil
}
func (f *agentFakeRepo) GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error) {
	inv, ok := f.invoices[id]
	if !ok {
		return types.Invoice{}, fmt.Errorf("%w: invoice %s", store.ErrNotFound, id)
	}
	return inv, nil
}
func (f *agentFakeRepo) GetCase(ctx context.Context, id types.ID) (types.Case, error) {
	c, ok := f.cases[id]
	if !ok {
		return types.Case{}, fmt.Errorf("%w: case %s", store.ErrNotFound, id)
	}
	return c, nil
}
func (f *agentFakeRepo) UpdateCase(ctx context.Context, c types.Case) (types.Case, error) {
	f.cases[c.ID] = c
	return c, nil
}
func (f *agentFakeRepo) RecordTransition(ctx context.Context, tr types.CaseTransition) (types.Case, error) {
	if tr.ID == "" {
		tr.ID = types.NewID("tr")
	}
	if tr.EvidenceIDs == nil {
		tr.EvidenceIDs = []types.ID{}
	}
	c, ok := f.cases[tr.CaseID]
	if !ok {
		return types.Case{}, fmt.Errorf("%w: case %s", store.ErrNotFound, tr.CaseID)
	}
	f.transitions = append(f.transitions, tr)
	c.State = tr.To
	if tr.To.Terminal() {
		at := tr.At
		c.ClosedAt = &at
		c.CloseReason = tr.Reason
	}
	f.cases[tr.CaseID] = c
	return c, nil
}
func (f *agentFakeRepo) ListContacts(ctx context.Context, debtorID types.ID) ([]types.DebtorContact, error) {
	list := f.contacts[debtorID]
	out := make([]types.DebtorContact, len(list))
	copy(out, list)
	return out, nil
}
func (f *agentFakeRepo) ListMessages(ctx context.Context, caseID types.ID, limit int) ([]types.Message, error) {
	var out []types.Message
	for _, m := range f.messages {
		if m.CaseID == caseID {
			out = append(out, m)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}
func (f *agentFakeRepo) CreateMessage(ctx context.Context, m types.Message) (types.Message, error) {
	if m.ID == "" {
		m.ID = types.NewID("msg")
	}
	if m.EvidenceIDs == nil {
		m.EvidenceIDs = []types.ID{}
	}
	if m.Status == "" {
		m.Status = "draft"
	}
	f.messages = append(f.messages, m)
	return m, nil
}
func (f *agentFakeRepo) EnqueueOutbox(ctx context.Context, o types.OutboxItem) (types.OutboxItem, error) {
	if o.IdempotencyKey != "" && f.outboxKeys[o.IdempotencyKey] {
		for _, existing := range f.outbox {
			if existing.IdempotencyKey == o.IdempotencyKey {
				return existing, nil
			}
		}
	}
	if o.ID == "" {
		o.ID = types.NewID("obx")
	}
	if o.State == "" {
		o.State = "pending"
	}
	f.outbox = append(f.outbox, o)
	if o.IdempotencyKey != "" {
		f.outboxKeys[o.IdempotencyKey] = true
	}
	return o, nil
}
func (f *agentFakeRepo) CreateInboundClass(ctx context.Context, c types.InboundClass) (types.InboundClass, error) {
	if c.ID == "" {
		c.ID = types.NewID("ic")
	}
	f.classes = append(f.classes, c)
	return c, nil
}
func (f *agentFakeRepo) ListInboundClasses(ctx context.Context, messageID types.ID) ([]types.InboundClass, error) {
	var out []types.InboundClass
	for _, c := range f.classes {
		if c.MessageID == messageID {
			out = append(out, c)
		}
	}
	return out, nil
}
func (f *agentFakeRepo) ListApprovals(ctx context.Context, filter types.ApprovalFilter) ([]types.Approval, error) {
	var out []types.Approval
	for _, a := range f.approvals {
		if filter.CaseID != "" && a.CaseID != filter.CaseID {
			continue
		}
		if filter.State != "" && a.State != filter.State {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}
func (f *agentFakeRepo) CreateApproval(ctx context.Context, a types.Approval) (types.Approval, error) {
	if a.IdempotencyKey != "" {
		if idx, ok := f.aprKeys[a.IdempotencyKey]; ok {
			return f.approvals[idx], nil
		}
	}
	if a.ID == "" {
		a.ID = types.NewID("apr")
	}
	if a.State == "" {
		a.State = "pending"
	}
	if a.EvidenceIDs == nil {
		a.EvidenceIDs = []types.ID{}
	}
	if len(a.Payload) == 0 {
		a.Payload = json.RawMessage("{}")
	}
	f.approvals = append(f.approvals, a)
	if a.IdempotencyKey != "" {
		f.aprKeys[a.IdempotencyKey] = len(f.approvals) - 1
	}
	return a, nil
}
func (f *agentFakeRepo) OpenPTP(ctx context.Context, caseID types.ID) (types.PTP, error) {
	for _, p := range f.ptps {
		if p.CaseID == caseID && p.State == "open" {
			return p, nil
		}
	}
	return types.PTP{}, fmt.Errorf("%w: open ptp", store.ErrNotFound)
}
func (f *agentFakeRepo) CreatePTP(ctx context.Context, p types.PTP) (types.PTP, error) {
	if p.ID == "" {
		p.ID = types.NewID("ptp")
	}
	f.ptps = append(f.ptps, p)
	return p, nil
}
func (f *agentFakeRepo) CreateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error) {
	if s.ID == "" {
		s.ID = types.NewID("stl")
	}
	f.settlements = append(f.settlements, s)
	return s, nil
}
func (f *agentFakeRepo) CurrentMandate(ctx context.Context, caseID types.ID, now time.Time) (types.Mandate, error) {
	list := f.mandates[caseID]
	for i := len(list) - 1; i >= 0; i-- {
		m := list[i]
		if m.ExpiresAt == nil || m.ExpiresAt.After(now) {
			return m, nil
		}
	}
	return types.Mandate{}, fmt.Errorf("%w: mandate", store.ErrNotFound)
}
func (f *agentFakeRepo) GetPlaybook(ctx context.Context) (types.Playbook, error) {
	if len(f.playbookRow.Body) == 0 {
		return types.Playbook{}, fmt.Errorf("%w: playbook", store.ErrNotFound)
	}
	return f.playbookRow, nil
}
func (f *agentFakeRepo) CreateAgentRun(ctx context.Context, r types.AgentRun) (types.AgentRun, error) {
	if r.ID == "" {
		r.ID = types.NewID("run")
	}
	f.agentRuns = append(f.agentRuns, r)
	return r, nil
}
func (f *agentFakeRepo) FinishAgentRun(ctx context.Context, id types.ID, outcome string, modelCalls int, costMicro int64, errMsg string, at time.Time) error {
	for i := range f.agentRuns {
		if f.agentRuns[i].ID == id {
			t := at
			f.agentRuns[i].FinishedAt = &t
			f.agentRuns[i].Outcome = outcome
			f.agentRuns[i].ModelCalls = modelCalls
			f.agentRuns[i].CostMicro = costMicro
			f.agentRuns[i].Error = errMsg
			return nil
		}
	}
	return fmt.Errorf("%w: agent run %s", store.ErrNotFound, id)
}
func (f *agentFakeRepo) RecordLLMCall(ctx context.Context, c types.LLMCall) (types.LLMCall, error) {
	if c.ID == "" {
		c.ID = types.NewID("llm")
	}
	f.llmCalls = append(f.llmCalls, c)
	return c, nil
}
func (f *agentFakeRepo) GetBudget(ctx context.Context, scope, ref string) (types.Budget, error) {
	spent, ok := f.budgets[scope+"|"+ref]
	if !ok {
		return types.Budget{}, fmt.Errorf("%w: budget", store.ErrNotFound)
	}
	return types.Budget{Scope: scope, Ref: ref, SpentMicro: spent}, nil
}
func (f *agentFakeRepo) AddBudgetSpend(ctx context.Context, scope, ref string, micro int64) error {
	f.budgets[scope+"|"+ref] += micro
	return nil
}
func (f *agentFakeRepo) IsDNC(ctx context.Context, scope, valueNorm string) (bool, error) {
	return f.dnc[scope+"|"+strings.ToLower(strings.TrimSpace(valueNorm))], nil
}
func (f *agentFakeRepo) RecordFirewallBlock(ctx context.Context, b types.FirewallBlock) error {
	if b.ID == "" {
		b.ID = types.NewID("blk")
	}
	f.fwBlocks = append(f.fwBlocks, b)
	return nil
}

type fakeGateway struct {
	name      string
	responses []providers.Response
	errs      []error
	requests  []providers.Request
	idx       int
}

func (g *fakeGateway) Name() string {
	if g.name == "" {
		return "fake"
	}
	return g.name
}
func (g *fakeGateway) Ready(ctx context.Context) error { return nil }
func (g *fakeGateway) Complete(ctx context.Context, req providers.Request) (providers.Response, error) {
	g.requests = append(g.requests, req)
	i := g.idx
	if i >= len(g.responses) {
		return providers.Response{}, fmt.Errorf("fake gateway: no scripted response %d", i)
	}
	g.idx++
	if i < len(g.errs) && g.errs[i] != nil {
		return providers.Response{}, g.errs[i]
	}
	resp := g.responses[i]
	if resp.Provider == "" {
		resp.Provider = "fake"
	}
	if resp.Model == "" {
		resp.Model = "fake-model"
	}
	return resp, nil
}

// --- helpers ---

func testAgentPack() *legal.Pack {
	return &legal.Pack{
		ID:           "us-test",
		Version:      1,
		Jurisdiction: "US",
		Reviewed:     true,
		QuietHours:   legal.QuietHours{Start: "08:00", End: "21:00", TZ: "debtor_local"},
		FrequencyCap: legal.FrequencyCap{Contacts: 7, Days: 7},
		EscalationLadder: []legal.LadderStep{
			{Level: 1, Kind: "demand_letter", Template: "demand_1", WaitDays: 0},
			{Level: 2, Kind: "pre_action", Template: "pre_action_1", WaitDays: 7},
		},
		Disclosures:   []string{"identify_creditor", "automated_assistant", "opt_out_line"},
		BannedPhrases: []string{"final warning"},
	}
}

func testAgentNow() time.Time {
	return time.Date(2026, 3, 10, 14, 0, 0, 0, time.UTC)
}

const (
	testCaseID    = types.ID("case_1")
	testInvoiceID = types.ID("inv_1")
	testDebtorID  = types.ID("deb_1")
	testContactID = types.ID("ct_1")
)

func setTestPlaybook(t *testing.T, f *agentFakeRepo, pb playbook.Playbook) {
	t.Helper()
	body, err := json.Marshal(pb)
	if err != nil {
		t.Fatal(err)
	}
	f.playbookRow = types.Playbook{ID: types.NewID("pb"), Name: pb.Name, Version: 1, IsDefault: true, Body: body}
}

func seedAgentCase(f *agentFakeRepo, state types.CaseState, autonomy types.Autonomy) types.Case {
	if len(f.playbookRow.Body) == 0 {
		body, _ := json.Marshal(playbook.Default(testAgentPack()))
		f.playbookRow = types.Playbook{ID: types.NewID("pb"), Name: "Default", Version: 1, IsDefault: true, Body: body}
	}
	f.debtors[testDebtorID] = types.Debtor{
		ID:        testDebtorID,
		Kind:      types.DebtorBusiness,
		Name:      "Acme Debtor",
		LegalName: "Acme Debtor LLC",
		CreatedAt: f.now.AddDate(0, 0, -40),
	}
	f.contacts[testDebtorID] = []types.DebtorContact{{
		ID:           testContactID,
		DebtorID:     testDebtorID,
		Kind:         types.ContactEmail,
		Value:        "debtor@example.com",
		Role:         "billing",
		Verification: types.VerifValid,
		IsPrimary:    true,
		CreatedAt:    f.now.AddDate(0, 0, -40),
	}}
	f.invoices[testInvoiceID] = types.Invoice{
		ID:          testInvoiceID,
		Number:      "INV-1",
		DebtorID:    testDebtorID,
		AmountCents: 10000,
		Currency:    "USD",
		IssueDate:   types.Date("2026-02-20"),
		DueDate:     types.Date("2026-03-08"),
		Status:      "open",
		CreatedAt:   f.now.AddDate(0, 0, -20),
	}
	c := types.Case{
		ID:        testCaseID,
		InvoiceID: testInvoiceID,
		DebtorID:  testDebtorID,
		State:     state,
		Rung:      0,
		Autonomy:  autonomy,
		OpenedAt:  f.now.AddDate(0, 0, -20),
	}
	f.cases[testCaseID] = c
	return c
}

func setTestMandate(f *agentFakeRepo, m types.Mandate) {
	m.CaseID = testCaseID
	if m.ID == "" {
		m.ID = types.NewID("mnd")
	}
	if m.Version == 0 {
		m.Version = 1
	}
	if m.Currency == "" {
		m.Currency = "USD"
	}
	f.mandates[testCaseID] = append(f.mandates[testCaseID], m)
}

func addTestInbound(f *agentFakeRepo, subject, body string) types.Message {
	msg := types.Message{
		ID:              types.NewID("msg"),
		CaseID:          testCaseID,
		Direction:       "inbound",
		Channel:         "email",
		ThreadID:        string(testCaseID),
		MessageIDHeader: "<inbound@example.com>",
		Subject:         subject,
		BodyText:        body,
		Status:          "received",
		EvidenceIDs:     []types.ID{},
		At:              f.now.Add(-time.Hour),
	}
	f.messages = append(f.messages, msg)
	return msg
}

func newAgentRuntime(t *testing.T, f *agentFakeRepo, gw providers.Gateway, mutate func(*Config)) *Runtime {
	t.Helper()
	cfg := Config{
		Repo:            f,
		Gateway:         gw,
		Pack:            testAgentPack(),
		Mail:            mail.NewFakeMail(),
		Now:             func() time.Time { return f.now },
		OrgName:         "Acme Supply",
		FromAddress:     "billing@acme.example",
		ReplyDomain:     "mail.acme.example",
		DefaultAutonomy: types.AutonomyApproveSensitive,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	rt, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return rt
}

func jsonResp(text string, cost int64) providers.Response {
	return providers.Response{
		Text:         text,
		Provider:     "fake",
		Model:        "fake-model",
		InputTokens:  120,
		OutputTokens: 45,
		CostMicro:    cost,
		LatencyMS:    25,
	}
}

const classifyPromiseJSON = `{"intent":"promise_to_pay","confidence":0.91,"amount_cents":10000,"promised_date":"2026-03-20","quoted_text":"I will pay on 2026-03-20","notes":"debtor promised payment"}`

func happyDraftJSON() string {
	return `{
  "action":"send_message",
  "reason":"Acknowledge the promise to pay",
  "evidence_ids":[],
  "contact_id":"",
  "template_id":"",
  "draft":{"subject":"Re: Invoice INV-1","body":"Hello Acme Debtor,\n\nThis is a payment reminder from Acme Supply about invoice INV-1 for $100.00, due 2026-03-08.\n\nThis message was sent by an automated assistant acting on behalf of Acme Supply. To stop receiving these messages, reply \"stop\".\n\nAcme Supply"},
  "terms":null,
  "next_action_at":null
}`
}

// --- tests ---

func TestTemplateOnlySendsRung1AndBlocksOnFirewall(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	setTestPlaybook(t, f, playbook.Default(testAgentPack()))
	seedAgentCase(f, types.StatePastDue, types.AutonomyApproveSensitive)

	rt := newAgentRuntime(t, f, nil, func(c *Config) { c.Prompts = nil })
	res, err := rt.Run(context.Background(), testCaseID, TriggerScheduler)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "sent" {
		t.Fatalf("Outcome = %q, want sent (detail %q)", res.Outcome, res.Detail)
	}
	if res.ModelCalls != 0 || res.CostMicro != 0 {
		t.Fatalf("ModelCalls=%d CostMicro=%d, want 0/0", res.ModelCalls, res.CostMicro)
	}
	var outMsg *types.Message
	for i := range f.messages {
		if f.messages[i].Direction == "outbound" {
			outMsg = &f.messages[i]
		}
	}
	if outMsg == nil {
		t.Fatal("no outbound message created")
	}
	if outMsg.TemplateID != "reminder_1" || outMsg.Status != "queued" || outMsg.ThreadID != string(testCaseID) {
		t.Fatalf("message = %+v", outMsg)
	}
	if !strings.Contains(outMsg.BodyText, "$100.00") || !strings.Contains(outMsg.BodyText, "automated assistant") {
		t.Fatalf("body = %q", outMsg.BodyText)
	}
	if len(f.outbox) != 1 || f.outbox[0].IdempotencyKey != "case_1:1:reminder_1" || f.outbox[0].State != "pending" {
		t.Fatalf("outbox = %+v", f.outbox)
	}
	if f.cases[testCaseID].Rung != 1 {
		t.Fatalf("case rung = %d, want 1", f.cases[testCaseID].Rung)
	}
	if len(f.llmCalls) != 0 || len(f.agentRuns) != 1 {
		t.Fatalf("llmCalls=%d agentRuns=%d", len(f.llmCalls), len(f.agentRuns))
	}
	run := f.agentRuns[0]
	if run.Outcome != "sent" || run.ModelCalls != 0 || run.CostMicro != 0 || run.FinishedAt == nil {
		t.Fatalf("agent run = %+v", run)
	}

	// Firewall violation blocks the send.
	f2 := newAgentFakeRepo(now)
	pack := testAgentPack()
	pack.BannedPhrases = append(pack.BannedPhrases, "payment reminder")
	setTestPlaybook(t, f2, playbook.Default(pack))
	seedAgentCase(f2, types.StatePastDue, types.AutonomyApproveSensitive)
	rt2 := newAgentRuntime(t, f2, nil, func(c *Config) {
		c.Pack = pack
		c.Prompts = nil
	})
	res2, err := rt2.Run(context.Background(), testCaseID, TriggerScheduler)
	if err != nil {
		t.Fatalf("Run blocked: %v", err)
	}
	if res2.Outcome != "blocked" {
		t.Fatalf("Outcome = %q, want blocked (detail %q)", res2.Outcome, res2.Detail)
	}
	for _, m := range f2.messages {
		if m.Direction == "outbound" {
			t.Fatalf("outbound message created despite firewall block: %+v", m)
		}
	}
	if len(f2.outbox) != 0 {
		t.Fatalf("outbox created despite firewall block: %+v", f2.outbox)
	}
	if len(f2.fwBlocks) == 0 || f2.fwBlocks[0].Rule != string(RuleBannedContent) {
		t.Fatalf("firewall blocks = %+v", f2.fwBlocks)
	}
	if f2.cases[testCaseID].Rung != 0 {
		t.Fatalf("rung changed on blocked send: %d", f2.cases[testCaseID].Rung)
	}
}

func TestBudgetOverrunRaisesApprovalWithZeroModelCalls(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StatePastDue, types.AutonomyApproveSensitive)
	addTestInbound(f, "Re: invoice", "I will pay soon")
	f.budgets["org|"+string(types.DateOf(now))] = 1000
	gw := &fakeGateway{responses: []providers.Response{jsonResp(classifyPromiseJSON, 100)}}
	rt := newAgentRuntime(t, f, gw, func(c *Config) {
		c.DailyBudgetMicro = 1000
	})
	res, err := rt.Run(context.Background(), testCaseID, TriggerInbound)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "approval_requested" {
		t.Fatalf("Outcome = %q, want approval_requested", res.Outcome)
	}
	if res.ModelCalls != 0 || res.CostMicro != 0 || len(gw.requests) != 0 {
		t.Fatalf("ModelCalls=%d CostMicro=%d requests=%d, want 0/0/0", res.ModelCalls, res.CostMicro, len(gw.requests))
	}
	if len(f.approvals) != 1 || f.approvals[0].Kind != "budget_overrun" {
		t.Fatalf("approvals = %+v", f.approvals)
	}
	var payload map[string]any
	if err := json.Unmarshal(f.approvals[0].Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload["spent_micro"].(float64) != 1000 || payload["limit_micro"].(float64) != 1000 {
		t.Fatalf("payload = %+v", payload)
	}
	if len(f.llmCalls) != 0 {
		t.Fatalf("llm calls recorded: %d", len(f.llmCalls))
	}

	// Per-run budget exhausted before the first call. New() only defaults
	// non-positive values, so a 1-micro limit remains.
	f2 := newAgentFakeRepo(now)
	seedAgentCase(f2, types.StatePastDue, types.AutonomyApproveSensitive)
	gw2 := &fakeGateway{responses: []providers.Response{jsonResp(happyDraftJSON(), 100)}}
	rt2 := newAgentRuntime(t, f2, gw2, func(c *Config) { c.RunBudgetMicro = 1 })
	res2, err := rt2.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run low budget: %v", err)
	}
	if res2.Outcome != "approval_requested" || res2.ModelCalls != 0 || len(gw2.requests) != 0 {
		t.Fatalf("low run budget: outcome=%q calls=%d requests=%d", res2.Outcome, res2.ModelCalls, len(gw2.requests))
	}
	if len(f2.approvals) != 1 || f2.approvals[0].Kind != "budget_overrun" {
		t.Fatalf("approvals = %+v", f2.approvals)
	}
}

func TestClassifyAndPlanHappyPathSendsMessage(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StatePastDue, types.AutonomyApproveSensitive)
	addTestInbound(f, "Re: invoice INV-1", "I will pay on 2026-03-20")

	planResp := jsonResp(happyDraftJSON(), 2300)
	planResp.JSON = json.RawMessage(happyDraftJSON())
	planResp.Text = ""
	gw := &fakeGateway{responses: []providers.Response{jsonResp(classifyPromiseJSON, 1200), planResp}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerInbound)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "sent" {
		t.Fatalf("Outcome = %q, want sent (detail %q)", res.Outcome, res.Detail)
	}
	if res.ModelCalls != 2 || res.CostMicro != 3500 {
		t.Fatalf("ModelCalls=%d CostMicro=%d, want 2/3500", res.ModelCalls, res.CostMicro)
	}
	if len(gw.requests) != 2 {
		t.Fatalf("gateway requests = %d, want 2", len(gw.requests))
	}
	if gw.requests[0].Task != providers.TaskClassifyReply || gw.requests[1].Task != providers.TaskNegotiate {
		t.Fatalf("request tasks = %q, %q", gw.requests[0].Task, gw.requests[1].Task)
	}
	if !strings.Contains(gw.requests[0].System, "classify") || !strings.Contains(gw.requests[1].System, "plan the next") {
		t.Fatalf("system prompts not rendered: %q / %q", gw.requests[0].System, gw.requests[1].System)
	}

	if len(f.classes) != 1 {
		t.Fatalf("inbound classes = %d, want 1", len(f.classes))
	}
	cls := f.classes[0]
	if cls.Intent != "promise_to_pay" || cls.Confidence != 0.91 {
		t.Fatalf("inbound class = %+v", cls)
	}
	var fields map[string]any
	if err := json.Unmarshal(cls.Fields, &fields); err != nil {
		t.Fatalf("class fields: %v", err)
	}
	if fields["amount_cents"].(float64) != 10000 || fields["promised_date"] != "2026-03-20" {
		t.Fatalf("fields = %+v", fields)
	}

	var outMsg *types.Message
	for i := range f.messages {
		if f.messages[i].Direction == "outbound" {
			outMsg = &f.messages[i]
		}
	}
	if outMsg == nil {
		t.Fatal("no outbound message")
	}
	if outMsg.Status != "queued" || outMsg.Channel != "email" || outMsg.ContactID != testContactID ||
		outMsg.ThreadID != string(testCaseID) || outMsg.PromptVersion != "v1" || outMsg.ModelID != "fake-model" {
		t.Fatalf("outbound message = %+v", outMsg)
	}
	if len(f.outbox) != 1 {
		t.Fatalf("outbox = %+v", f.outbox)
	}
	runID := f.agentRuns[0].ID
	if f.outbox[0].IdempotencyKey != "agent:"+string(runID) || f.outbox[0].MessageID != outMsg.ID {
		t.Fatalf("outbox = %+v, runID %s", f.outbox[0], runID)
	}

	if len(f.llmCalls) != 2 {
		t.Fatalf("llm calls = %d, want 2", len(f.llmCalls))
	}
	wantTasks := []string{"classify_inbound", "plan_next_action"}
	for i, c := range f.llmCalls {
		if c.Task != wantTasks[i] || c.PromptVersion != "v1" || c.Provider != "fake" || c.Model != "fake-model" ||
			c.RunID != runID || c.CaseID != testCaseID || c.CostMicro == 0 || c.InputTokens != 120 || c.OutputTokens != 45 || c.LatencyMS != 25 {
			t.Fatalf("llm call %d = %+v", i, c)
		}
	}
	if len(f.agentRuns) != 1 {
		t.Fatalf("agent runs = %d", len(f.agentRuns))
	}
	run := f.agentRuns[0]
	if run.Outcome != "sent" || run.ModelCalls != 2 || run.CostMicro != 3500 || run.Error != "" || run.FinishedAt == nil || run.Trigger != string(TriggerInbound) {
		t.Fatalf("agent run = %+v", run)
	}
	if f.budgets["run|"+string(runID)] != 3500 || f.budgets["org|2026-03-10"] != 3500 {
		t.Fatalf("budgets = %+v", f.budgets)
	}
}

func TestSettlementBelowMandateFloorRaisesApproval(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StateInContact, types.AutonomyApproveSensitive)
	setTestMandate(f, types.Mandate{Version: 2, FloorCents: 8000, MaxInstallments: 2, MaxTermDays: 30})
	plan := `{"action":"propose_settlement","reason":"debtor offered 50%","terms":{"amount_cents":5000,"installments":[]}}`
	gw := &fakeGateway{responses: []providers.Response{jsonResp(plan, 500)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "approval_requested" {
		t.Fatalf("Outcome = %q, want approval_requested (detail %q)", res.Outcome, res.Detail)
	}
	if len(f.settlements) != 0 {
		t.Fatalf("settlement created below floor: %+v", f.settlements)
	}
	if len(f.approvals) != 1 || f.approvals[0].Kind != "settlement_outside_mandate" {
		t.Fatalf("approvals = %+v", f.approvals)
	}
	if !strings.Contains(string(f.approvals[0].Payload), "below the mandate floor") {
		t.Fatalf("payload missing floor reason: %s", f.approvals[0].Payload)
	}
	if f.approvals[0].IdempotencyKey != "agent:"+string(f.agentRuns[0].ID) {
		t.Fatalf("idempotency key = %q", f.approvals[0].IdempotencyKey)
	}
	if f.agentRuns[0].Outcome != "approval_requested" || f.agentRuns[0].ModelCalls != 1 || f.agentRuns[0].CostMicro != 500 {
		t.Fatalf("agent run = %+v", f.agentRuns[0])
	}
}

// Settlement rule implemented here: under approve_sensitive and
// autonomous_within_mandate, a settlement that passes negotiate.CheckProposal
// executes immediately; it never raises an approval. Under draft_only every
// settlement needs approval. The test below documents the approve_sensitive
// happy path (proposal created, no approval row).
func TestSettlementWithinMandateExecutes(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StateInContact, types.AutonomyApproveSensitive)
	setTestMandate(f, types.Mandate{Version: 2, FloorCents: 8000, MaxInstallments: 2, MaxTermDays: 30})
	plan := `{"action":"propose_settlement","reason":"offer 90%","terms":{"amount_cents":9000,"installments":[]}}`
	gw := &fakeGateway{responses: []providers.Response{jsonResp(plan, 500)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "settlement_proposed" {
		t.Fatalf("Outcome = %q, want settlement_proposed (detail %q)", res.Outcome, res.Detail)
	}
	if len(f.approvals) != 0 {
		t.Fatalf("unexpected approvals: %+v", f.approvals)
	}
	if len(f.settlements) != 1 {
		t.Fatalf("settlements = %d, want 1", len(f.settlements))
	}
	s := f.settlements[0]
	if s.State != "proposed" || s.Kind != "lump" || s.TotalCents != 9000 || s.WrittenOffCents != 1000 {
		t.Fatalf("settlement = %+v", s)
	}
	if s.MandateVersion == nil || *s.MandateVersion != 2 {
		t.Fatalf("mandate version = %v, want 2", s.MandateVersion)
	}

	// accept_settlement marks the settlement agreed and applies the FSM event.
	f2 := newAgentFakeRepo(now)
	seedAgentCase(f2, types.StatePastDue, types.AutonomyApproveSensitive)
	setTestMandate(f2, types.Mandate{Version: 1, FloorCents: 8000, MaxInstallments: 2, MaxTermDays: 30})
	plan2 := `{"action":"accept_settlement","reason":"accept debtor offer","terms":{"amount_cents":9000,"installments":[]}}`
	gw2 := &fakeGateway{responses: []providers.Response{jsonResp(plan2, 500)}}
	rt2 := newAgentRuntime(t, f2, gw2, nil)
	res2, err := rt2.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run accept: %v", err)
	}
	if res2.Outcome != "settlement_accepted" {
		t.Fatalf("Outcome = %q, want settlement_accepted (detail %q)", res2.Outcome, res2.Detail)
	}
	if len(f2.settlements) != 1 || f2.settlements[0].State != "agreed" || f2.settlements[0].AgreedAt == nil {
		t.Fatalf("settlement = %+v", f2.settlements)
	}
	if len(f2.transitions) != 1 || f2.transitions[0].Event != types.EvSettlementAgreed ||
		f2.transitions[0].From != types.StatePastDue || f2.transitions[0].To != types.StateSettlementPending {
		t.Fatalf("transitions = %+v", f2.transitions)
	}
	if f2.cases[testCaseID].State != types.StateSettlementPending {
		t.Fatalf("case state = %q, want settlement_pending", f2.cases[testCaseID].State)
	}
}

func TestDraftOnlyTurnsSendIntoApproval(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StatePastDue, types.AutonomyDraftOnly)
	gw := &fakeGateway{responses: []providers.Response{jsonResp(happyDraftJSON(), 700)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerScheduler)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "approval_requested" {
		t.Fatalf("Outcome = %q, want approval_requested (detail %q)", res.Outcome, res.Detail)
	}
	if len(f.messages) != 0 || len(f.outbox) != 0 {
		t.Fatalf("messages=%d outbox=%d, want 0/0", len(f.messages), len(f.outbox))
	}
	if len(f.approvals) != 1 {
		t.Fatalf("approvals = %+v", f.approvals)
	}
	apr := f.approvals[0]
	if apr.Kind != "send_message" {
		t.Fatalf("approval kind = %q, want send_message", apr.Kind)
	}
	var payload struct {
		Draft     Draft  `json:"draft"`
		ContactID string `json:"contact_id"`
	}
	if err := json.Unmarshal(apr.Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload.Draft.Subject == "" || !strings.Contains(payload.Draft.Body, "Acme Supply") || payload.ContactID != string(testContactID) {
		t.Fatalf("payload = %+v", payload)
	}
	if f.agentRuns[0].Outcome != "approval_requested" {
		t.Fatalf("run = %+v", f.agentRuns[0])
	}
}

func TestUnknownActionReturnsErrorOutcome(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StatePastDue, types.AutonomyApproveSensitive)
	gw := &fakeGateway{responses: []providers.Response{jsonResp(`{"action":"launch_missiles","reason":"nope"}`, 300)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Outcome != "error" || !strings.Contains(res.Detail, "unknown action") {
		t.Fatalf("result = %+v, want error outcome with unknown action detail", res)
	}
	if res.ModelCalls != 1 || res.CostMicro != 300 {
		t.Fatalf("ModelCalls=%d CostMicro=%d", res.ModelCalls, res.CostMicro)
	}
	if len(f.agentRuns) != 1 || f.agentRuns[0].Outcome != "error" || !strings.Contains(f.agentRuns[0].Error, "unknown action") {
		t.Fatalf("agent run = %+v", f.agentRuns)
	}
	if len(f.messages) != 0 || len(f.outbox) != 0 || len(f.approvals) != 0 {
		t.Fatalf("side effects on error: messages=%d outbox=%d approvals=%d", len(f.messages), len(f.outbox), len(f.approvals))
	}
}

func TestModelNonJSONReturnsErrorOutcome(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StatePastDue, types.AutonomyApproveSensitive)
	gw := &fakeGateway{responses: []providers.Response{jsonResp("Sure! I would send a reminder.", 300)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if res.Outcome != "error" || !strings.Contains(res.Detail, "parse response") {
		t.Fatalf("result = %+v, want parse error outcome", res)
	}
	if len(f.llmCalls) != 1 || f.llmCalls[0].PromptVersion != "v1" {
		t.Fatalf("llm calls = %+v", f.llmCalls)
	}
	if len(f.messages) != 0 || len(f.outbox) != 0 {
		t.Fatalf("side effects on parse error: messages=%d outbox=%d", len(f.messages), len(f.outbox))
	}
	if f.agentRuns[0].Outcome != "error" || f.agentRuns[0].Error == "" {
		t.Fatalf("agent run = %+v", f.agentRuns[0])
	}
}

func TestTerminalCaseIsSkipped(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	seedAgentCase(f, types.StatePaidOnTime, types.AutonomyApproveSensitive)
	gw := &fakeGateway{responses: []providers.Response{jsonResp(happyDraftJSON(), 100)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerScheduler)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "skipped" || res.CaseState != types.StatePaidOnTime {
		t.Fatalf("result = %+v, want skipped paid_on_time", res)
	}
	if res.ModelCalls != 0 || res.CostMicro != 0 || len(gw.requests) != 0 {
		t.Fatalf("model used on terminal case: calls=%d requests=%d", res.ModelCalls, len(gw.requests))
	}
	if len(f.agentRuns) != 1 || f.agentRuns[0].Outcome != "skipped" || f.agentRuns[0].FinishedAt == nil {
		t.Fatalf("agent run = %+v", f.agentRuns)
	}
}

func TestEscalateRaisesLegalDocSendApproval(t *testing.T) {
	now := testAgentNow()
	f := newAgentFakeRepo(now)
	c := seedAgentCase(f, types.StateInContact, types.AutonomyAutonomousWithinMandate)
	c.EscalationLevel = 1
	f.cases[testCaseID] = c
	plan := `{"action":"escalate","reason":"debtor refused to pay"}`
	gw := &fakeGateway{responses: []providers.Response{jsonResp(plan, 400)}}
	rt := newAgentRuntime(t, f, gw, nil)
	res, err := rt.Run(context.Background(), testCaseID, TriggerManual)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Outcome != "approval_requested" {
		t.Fatalf("Outcome = %q, want approval_requested", res.Outcome)
	}
	if len(f.approvals) != 1 || f.approvals[0].Kind != "legal_doc_send" {
		t.Fatalf("approvals = %+v", f.approvals)
	}
	var payload map[string]any
	if err := json.Unmarshal(f.approvals[0].Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload["recommended_doc_kind"] != "pre_action" || payload["level"].(float64) != 2 || payload["case_id"] != string(testCaseID) {
		t.Fatalf("payload = %+v", payload)
	}
}

// Verify compile-time interface satisfaction of the fakes.
var (
	_ store.FullOrg     = (*agentFakeRepo)(nil)
	_ providers.Gateway = (*fakeGateway)(nil)
)
