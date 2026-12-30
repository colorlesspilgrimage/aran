package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/agent"
	"github.com/colorlesspilgrimage/aran/internal/discovery"
	"github.com/colorlesspilgrimage/aran/internal/docgen"
	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/prompts"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// defaultNow is the fixed clock every golden scenario starts on.
var defaultNow = time.Date(2026, 3, 10, 14, 0, 0, 0, time.UTC)

type harness struct {
	t   *testing.T
	ctx context.Context

	ctrl  *store.Control
	repo  *store.Org
	org   types.Org
	owner types.User

	now time.Time

	pack     *legal.Pack
	packDir  string
	outDir   string
	mail     *mail.FakeMail
	provider *fakeDiscoveryProvider
	runner   *discovery.Runner
	engine   *engine.Engine
	docgen   *docgen.Generator
	prompts  *prompts.Registry
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	ctrl, err := store.OpenControl(ctx, filepath.Join(dir, "control.sqlite"))
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	now := defaultNow
	clock := func() time.Time { return now }
	ctrl.SetClock(clock)

	owner, err := ctrl.CreateUser(ctx, "owner@example.com", "Owner")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := ctrl.CreateOrg(ctx, "Acme Supply", owner.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	repo, err := ctrl.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrg: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	repo.SetClock(clock)

	if err := repo.SetSetting(ctx, "org_name", "Acme Supply LLC"); err != nil {
		t.Fatalf("setting org_name: %v", err)
	}
	if err := repo.SetSetting(ctx, "creditor_address", "100 Market St, Springfield, IL 62701"); err != nil {
		t.Fatalf("setting creditor_address: %v", err)
	}

	packDir := filepath.Join("..", "..", "packs", "us")
	pack, err := legal.LoadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		t.Fatalf("load pack: %v", err)
	}
	reg, err := prompts.Load()
	if err != nil {
		t.Fatalf("load prompts: %v", err)
	}

	h := &harness{
		t: t, ctx: ctx, ctrl: ctrl, repo: repo, org: org, owner: owner,
		now: now, pack: pack, packDir: packDir, outDir: t.TempDir(),
		mail: mail.NewFakeMail(), provider: &fakeDiscoveryProvider{}, prompts: reg,
	}
	h.runner = discovery.NewRunner(discovery.RunnerConfig{
		Repo:     repo,
		Provider: h.provider,
		Now:      h.clock,
	})
	h.engine = engine.New(engine.Config{
		Repo:            repo,
		Mail:            h.mail,
		Inbound:         h.mail,
		Pack:            pack,
		Now:             h.clock,
		FromAddress:     "billing@acme.test",
		ReplyDomain:     "mail.acme.test",
		OrgName:         "Acme Supply",
		CreditorAddress: "Acme Supply, 100 Market St, Springfield, IL 62701",
		DailySendCap:    25,
		Discovery:       discoveryAdapter{r: h.runner},
		OutDir:          h.outDir,
	})
	h.docgen = docgen.New(docgen.Config{
		Repo:    repo,
		Pack:    pack,
		PackDir: packDir,
		OutDir:  h.outDir,
		Now:     h.clock,
	})
	return h
}

func (h *harness) clock() time.Time { return h.now }

func (h *harness) setNow(t time.Time) { h.now = t.UTC() }

func (h *harness) advance(d time.Duration) { h.now = h.now.Add(d) }

type discoveryAdapter struct{ r *discovery.Runner }

func (a discoveryAdapter) Discover(ctx context.Context, caseID types.ID) error {
	_, err := a.r.Discover(ctx, caseID)
	return err
}

type agentEngineAdapter struct{ rt *agent.Runtime }

func (a agentEngineAdapter) Run(ctx context.Context, caseID types.ID, trigger string) error {
	_, err := a.rt.Run(ctx, caseID, agent.Trigger(trigger))
	return err
}

func (h *harness) newAgent(gw providers.Gateway, mutate func(*agent.Config)) *agent.Runtime {
	h.t.Helper()
	cfg := agent.Config{
		Repo:            h.repo,
		Gateway:         gw,
		Pack:            h.pack,
		Prompts:         h.prompts,
		Mail:            h.mail,
		Discovery:       discoveryAdapter{r: h.runner},
		Now:             h.clock,
		OrgName:         "Acme Supply",
		FromAddress:     "billing@acme.test",
		ReplyDomain:     "mail.acme.test",
		OutDir:          h.outDir,
		DefaultAutonomy: types.AutonomyApproveSensitive,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	rt, err := agent.New(cfg)
	if err != nil {
		h.t.Fatalf("agent.New: %v", err)
	}
	return rt
}

// --- scripted fakes ---

type fakeGateway struct {
	mu        sync.Mutex
	responses []providers.Response
	requests  []providers.Request
}

func (g *fakeGateway) Name() string                { return "fake" }
func (g *fakeGateway) Ready(context.Context) error { return nil }

func (g *fakeGateway) pushJSON(text string, cost int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.responses = append(g.responses, providers.Response{
		Text:         text,
		Provider:     "fake",
		Model:        "fake-model",
		InputTokens:  120,
		OutputTokens: 45,
		CostMicro:    cost,
		LatencyMS:    25,
	})
}

func (g *fakeGateway) Complete(ctx context.Context, req providers.Request) (providers.Response, error) {
	if err := ctx.Err(); err != nil {
		return providers.Response{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, req)
	if len(g.responses) == 0 {
		return providers.Response{}, fmt.Errorf("fake gateway: no scripted response")
	}
	resp := g.responses[0]
	g.responses = g.responses[1:]
	if resp.Provider == "" {
		resp.Provider = "fake"
	}
	if resp.Model == "" {
		resp.Model = "fake-model"
	}
	return resp, nil
}

func (g *fakeGateway) Requests() []providers.Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]providers.Request, len(g.requests))
	copy(out, g.requests)
	return out
}

type fakeDiscoveryProvider struct {
	mu         sync.Mutex
	result     discovery.Result
	findErr    error
	verdict    string
	verifyErr  error
	findCalls  int
	verifyCall int
}

func (p *fakeDiscoveryProvider) FindContacts(ctx context.Context, q discovery.Query) (discovery.Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.findCalls++
	if p.findErr != nil {
		return discovery.Result{}, p.findErr
	}
	return p.result, nil
}

func (p *fakeDiscoveryProvider) VerifyEmail(ctx context.Context, email string) (discovery.Verification, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.verifyCall++
	if p.verifyErr != nil {
		return discovery.Verification{}, p.verifyErr
	}
	v := p.verdict
	if v == "" {
		v = "valid"
	}
	return discovery.Verification{Verdict: v}, nil
}

func (p *fakeDiscoveryProvider) ResolveCompany(ctx context.Context, name, domain string) (discovery.CompanyInfo, error) {
	return discovery.CompanyInfo{}, errors.New("not implemented")
}

// --- seeding helpers ---

func (h *harness) seedDebtor(name, email string, verification types.Verification) (types.Debtor, *types.DebtorContact) {
	h.t.Helper()
	d, err := h.repo.CreateDebtor(h.ctx, types.Debtor{
		Kind:      types.DebtorBusiness,
		Name:      name,
		LegalName: name,
	})
	if err != nil {
		h.t.Fatalf("CreateDebtor: %v", err)
	}
	var ct *types.DebtorContact
	if email != "" {
		if verification == "" {
			verification = types.VerifValid
		}
		created, err := h.repo.CreateContact(h.ctx, types.DebtorContact{
			DebtorID:     d.ID,
			Kind:         types.ContactEmail,
			Value:        email,
			Role:         "billing",
			Source:       "manual",
			Verification: verification,
			IsPrimary:    true,
			CreatedAt:    h.now,
		})
		if err != nil {
			h.t.Fatalf("CreateContact: %v", err)
		}
		ct = &created
	}
	return d, ct
}

func (h *harness) seedInvoice(debtorID types.ID, number string, amount int64, issue, due types.Date) (types.Invoice, types.Case) {
	h.t.Helper()
	inv, err := h.repo.CreateInvoice(h.ctx, types.Invoice{
		Number:      number,
		DebtorID:    debtorID,
		AmountCents: amount,
		Currency:    "USD",
		IssueDate:   issue,
		DueDate:     due,
		Description: "Services",
		Status:      "open",
		CreatedAt:   h.now,
	})
	if err != nil {
		h.t.Fatalf("CreateInvoice: %v", err)
	}
	c, err := h.repo.CreateCase(h.ctx, types.Case{
		InvoiceID: inv.ID,
		DebtorID:  debtorID,
		State:     types.StateOpen,
		Autonomy:  types.AutonomyApproveSensitive,
		OpenedAt:  h.now,
	})
	if err != nil {
		h.t.Fatalf("CreateCase: %v", err)
	}
	return inv, c
}

func (h *harness) setCase(c types.Case, mutate func(*types.Case)) types.Case {
	h.t.Helper()
	mutate(&c)
	updated, err := h.repo.UpdateCase(h.ctx, c)
	if err != nil {
		h.t.Fatalf("UpdateCase: %v", err)
	}
	return updated
}

func (h *harness) caseState(caseID types.ID) types.Case {
	h.t.Helper()
	c, err := h.repo.GetCase(h.ctx, caseID)
	if err != nil {
		h.t.Fatalf("GetCase: %v", err)
	}
	return c
}

func (h *harness) tick() engine.Report {
	h.t.Helper()
	rep, err := h.engine.Tick(h.ctx)
	if err != nil {
		h.t.Fatalf("Tick: %v", err)
	}
	if len(rep.Errors) > 0 {
		h.t.Fatalf("Tick errors: %v", rep.Errors)
	}
	return rep
}

func (h *harness) pendingApproval(caseID types.ID, kind string) types.Approval {
	h.t.Helper()
	list, err := h.repo.ListApprovals(h.ctx, types.ApprovalFilter{CaseID: caseID, State: "pending", Limit: 50})
	if err != nil {
		h.t.Fatalf("ListApprovals: %v", err)
	}
	for _, a := range list {
		if kind == "" || a.Kind == kind {
			return a
		}
	}
	h.t.Fatalf("no pending approval for case %s kind %q (found %d approvals)", caseID, kind, len(list))
	return types.Approval{}
}

func (h *harness) approve(approvalID types.ID) types.Approval {
	h.t.Helper()
	apr, err := h.repo.DecideApproval(h.ctx, approvalID, "approved", "human:"+string(h.owner.ID), "ok", h.now)
	if err != nil {
		h.t.Fatalf("DecideApproval: %v", err)
	}
	return apr
}

func (h *harness) transitions(caseID types.ID) []types.CaseTransition {
	h.t.Helper()
	trs, err := h.repo.ListTransitions(h.ctx, caseID)
	if err != nil {
		h.t.Fatalf("ListTransitions: %v", err)
	}
	return trs
}

func (h *harness) auditEvents() []json.RawMessage {
	h.t.Helper()
	evs, err := h.repo.ListAudit(h.ctx, 0, 0)
	if err != nil {
		h.t.Fatalf("ListAudit: %v", err)
	}
	out := make([]json.RawMessage, 0, len(evs))
	for _, ev := range evs {
		out = append(out, ev.Payload)
	}
	return out
}

func (h *harness) verifyAudit() {
	h.t.Helper()
	if err := h.repo.VerifyAudit(h.ctx); err != nil {
		h.t.Fatalf("VerifyAudit: %v", err)
	}
}

func (h *harness) outboundMessages(caseID types.ID) []types.Message {
	h.t.Helper()
	msgs, err := h.repo.ListMessages(h.ctx, caseID, 1000)
	if err != nil {
		h.t.Fatalf("ListMessages: %v", err)
	}
	var out []types.Message
	for _, m := range msgs {
		if m.Direction == "outbound" {
			out = append(out, m)
		}
	}
	return out
}

func (h *harness) llmCalls(caseID types.ID) []types.LLMCall {
	h.t.Helper()
	calls, err := h.repo.ListLLMCalls(h.ctx, caseID, 1000)
	if err != nil {
		h.t.Fatalf("ListLLMCalls: %v", err)
	}
	return calls
}

func (h *harness) pendingOutbox() []types.OutboxItem {
	h.t.Helper()
	items, err := h.repo.ListPendingOutbox(h.ctx, 1000)
	if err != nil {
		h.t.Fatalf("ListPendingOutbox: %v", err)
	}
	return items
}

func (h *harness) seedQueuedMessage(c types.Case, contactID types.ID, channel, subject, body string) types.Message {
	h.t.Helper()
	msg, err := h.repo.CreateMessage(h.ctx, types.Message{
		CaseID:          c.ID,
		Direction:       "outbound",
		Channel:         channel,
		ContactID:       contactID,
		ThreadID:        string(c.ID),
		MessageIDHeader: "<queued-" + string(types.NewID("mid")) + "@aran.local>",
		Subject:         subject,
		BodyText:        body,
		Status:          "queued",
		EvidenceIDs:     []types.ID{},
		At:              h.now,
	})
	if err != nil {
		h.t.Fatalf("CreateMessage: %v", err)
	}
	if _, err := h.repo.EnqueueOutbox(h.ctx, types.OutboxItem{
		MessageID:      msg.ID,
		IdempotencyKey: "test-outbox:" + string(msg.ID),
		State:          "pending",
		CreatedAt:      h.now,
	}); err != nil {
		h.t.Fatalf("EnqueueOutbox: %v", err)
	}
	return msg
}

func (h *harness) fakeMessageID() string {
	return "<fake-in-" + string(types.NewID("mid")) + "@example.com>"
}

func containsString(haystack []string, needle string) bool {
	for _, s := range haystack {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
