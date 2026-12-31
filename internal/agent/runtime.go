package agent

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/format"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/prompts"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// callEstimateMicro is the conservative per-call reservation used by the
// pre-call budget check (docs/01-implementation-plan.md §4.8: reserve before,
// commit after).
const callEstimateMicro = 50_000

// runCtx holds the loaded, immutable inputs and mutable accounting for one run.
type runCtx struct {
	r     *Runtime
	ctx   context.Context
	now   time.Time
	runID types.ID

	c          types.Case
	inv        types.Invoice
	debtor     types.Debtor
	contacts   []types.DebtorContact
	messages   []types.Message
	approvals  []types.Approval
	ptp        types.PTP
	hasPTP     bool
	mandate    types.Mandate
	hasMandate bool
	pb         playbook.Playbook
	autonomy   types.Autonomy

	calls    int
	cost     int64
	runSpent int64
	orgSpent int64
	today    string

	inboundClass  *types.InboundClass
	planPromptVer string
	planModel     string
	planProvider  string
}

func (r *Runtime) now() time.Time {
	if r.cfg.Now != nil {
		if t := r.cfg.Now(); !t.IsZero() {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

func isNotFound(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, sql.ErrNoRows)
}

func (rc *runCtx) result(outcome, detail string) RunResult {
	return RunResult{
		Outcome:    outcome,
		CaseState:  rc.c.State,
		CostMicro:  rc.cost,
		ModelCalls: rc.calls,
		Detail:     detail,
	}
}

func (r *Runtime) run(ctx context.Context, caseID types.ID, trigger Trigger) (res RunResult, runErr error) {
	now := r.now()
	runID := types.NewID("run")
	if _, err := r.cfg.Repo.CreateAgentRun(ctx, types.AgentRun{
		ID:        runID,
		CaseID:    caseID,
		Trigger:   string(trigger),
		StartedAt: now,
	}); err != nil {
		return RunResult{Outcome: "error", Detail: err.Error()}, err
	}

	var finishErrMsg string
	defer func() {
		if res.Outcome == "" {
			res.Outcome = "error"
		}
		if res.Outcome == "error" {
			finishErrMsg = res.Detail
			if finishErrMsg == "" && runErr != nil {
				finishErrMsg = runErr.Error()
			}
		} else if runErr != nil && finishErrMsg == "" {
			finishErrMsg = runErr.Error()
		}
		_ = r.cfg.Repo.FinishAgentRun(ctx, runID, res.Outcome, res.ModelCalls, res.CostMicro, finishErrMsg, r.now())
	}()

	c, err := r.cfg.Repo.GetCase(ctx, caseID)
	if err != nil {
		res = RunResult{Outcome: "error", Detail: err.Error()}
		return res, err
	}
	if c.State.Terminal() {
		res = RunResult{Outcome: "skipped", CaseState: c.State, Detail: "case is terminal"}
		return res, nil
	}

	rc, err := r.loadRunCtx(ctx, runID, now, c)
	if err != nil {
		res = RunResult{Outcome: "error", CaseState: c.State, Detail: err.Error()}
		return res, err
	}

	if r.cfg.Gateway == nil {
		res, err = rc.runTemplateOnly()
		return res, err
	}
	res, err = rc.runAgent()
	if res.Outcome == "" && err != nil {
		res = rc.result("error", err.Error())
	}
	return res, err
}

func (r *Runtime) loadRunCtx(ctx context.Context, runID types.ID, now time.Time, c types.Case) (*runCtx, error) {
	rc := &runCtx{r: r, ctx: ctx, now: now, runID: runID, c: c, today: string(types.DateOf(now))}

	inv, err := r.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		return nil, fmt.Errorf("get invoice: %w", err)
	}
	rc.inv = inv

	debtor, err := r.cfg.Repo.GetDebtor(ctx, c.DebtorID)
	if err != nil {
		return nil, fmt.Errorf("get debtor: %w", err)
	}
	rc.debtor = debtor

	contacts, err := r.cfg.Repo.ListContacts(ctx, c.DebtorID)
	if err != nil {
		return nil, fmt.Errorf("list contacts: %w", err)
	}
	rc.contacts = contacts

	msgs, err := r.cfg.Repo.ListMessages(ctx, c.ID, 20)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	rc.messages = msgs

	approvals, err := r.cfg.Repo.ListApprovals(ctx, types.ApprovalFilter{CaseID: c.ID, State: "pending", Limit: 50})
	if err != nil && !isNotFound(err) {
		return nil, fmt.Errorf("list approvals: %w", err)
	}
	rc.approvals = approvals

	ptp, err := r.cfg.Repo.OpenPTP(ctx, c.ID)
	if err == nil {
		rc.ptp = ptp
		rc.hasPTP = true
	} else if !isNotFound(err) {
		return nil, fmt.Errorf("open ptp: %w", err)
	}

	mandate, err := r.cfg.Repo.CurrentMandate(ctx, c.ID, now)
	if err == nil {
		rc.mandate = mandate
		rc.hasMandate = true
	} else if !isNotFound(err) {
		return nil, fmt.Errorf("current mandate: %w", err)
	}

	pb, err := r.loadPlaybook(ctx)
	if err != nil {
		return nil, err
	}
	rc.pb = pb

	autonomy := c.Autonomy
	if autonomy == "" {
		autonomy = r.cfg.DefaultAutonomy
	}
	if autonomy == "" {
		autonomy = types.AutonomyApproveSensitive
	}
	rc.autonomy = autonomy
	return rc, nil
}

func (r *Runtime) loadPlaybook(ctx context.Context) (playbook.Playbook, error) {
	row, err := r.cfg.Repo.GetPlaybook(ctx)
	if err != nil {
		if isNotFound(err) {
			return playbook.Default(r.cfg.Pack), nil
		}
		return playbook.Playbook{}, fmt.Errorf("get playbook: %w", err)
	}
	if len(row.Body) == 0 {
		return playbook.Default(r.cfg.Pack), nil
	}
	pb, perr := playbook.Parse(row.Body, r.cfg.Pack)
	if perr != nil {
		return playbook.Default(r.cfg.Pack), nil
	}
	return pb, nil
}

// --- Template-only mode ---

func (rc *runCtx) runTemplateOnly() (RunResult, error) {
	days := format.DaysPastDue(rc.inv.DueDate, rc.now)
	rung, ok := rc.pb.NextRung(days, rc.c.Rung)
	if !ok {
		return rc.result("wait", "no rung due"), nil
	}

	contact, ok := primaryEmailContact(rc.contacts)
	if !ok {
		return rc.result("wait", "no primary email contact for debtor"), nil
	}

	tmpl, resolvedID := templateText(rung.Template)
	slots := rc.templateSlots()
	body, err := renderTemplate(tmpl, slots)
	if err != nil {
		return rc.result("error", fmt.Sprintf("render template %s: %v", resolvedID, err)), nil
	}
	subject := format.ReminderSubject(resolvedID, rc.inv)

	fw, err := rc.firewallInput(subject, body, slots, contact, 0)
	if err != nil {
		return rc.result("error", err.Error()), err
	}
	if violations := Check(fw); len(violations) > 0 {
		if err := rc.recordFirewallBlocks(violations, ""); err != nil {
			return rc.result("error", err.Error()), err
		}
		return rc.result("blocked", violationDetail(violations)), nil
	}

	channel := rung.Channel
	if channel == "" {
		channel = "email"
	}
	msgID := types.NewID("msg")
	msg := types.Message{
		ID:              msgID,
		CaseID:          rc.c.ID,
		Direction:       "outbound",
		Channel:         channel,
		ContactID:       contact.ID,
		ThreadID:        string(rc.c.ID),
		MessageIDHeader: "<" + string(msgID) + "@aran.local>",
		InReplyTo:       rc.latestOutboundHeader(),
		Subject:         subject,
		BodyText:        body,
		Status:          "queued",
		TemplateID:      resolvedID,
		EvidenceIDs:     []types.ID{},
		At:              rc.now,
	}
	created, err := rc.r.cfg.Repo.CreateMessage(rc.ctx, msg)
	if err != nil {
		return rc.result("error", fmt.Sprintf("create message: %v", err)), err
	}
	if created.ID == "" {
		created.ID = msgID
	}

	item := types.OutboxItem{
		ID:             types.NewID("obx"),
		MessageID:      created.ID,
		IdempotencyKey: fmt.Sprintf("%s:%d:%s", rc.c.ID, rung.Level, resolvedID),
		State:          "pending",
		CreatedAt:      rc.now,
	}
	if _, err := rc.r.cfg.Repo.EnqueueOutbox(rc.ctx, item); err != nil {
		return rc.result("error", fmt.Sprintf("enqueue outbox: %v", err)), err
	}

	rc.c.Rung = rung.Level
	if next, ok := rc.pb.RungAt(rung.Level + 1); ok {
		t := format.NextStepTime(rc.pb.ReminderDay(rc.inv.DueDate, next), rc.now)
		rc.c.NextActionAt = &t
		rc.c.NextActionKind = "reminder_" + next.Template
	} else {
		rc.c.NextActionAt = nil
		rc.c.NextActionKind = ""
	}
	if updated, err := rc.r.cfg.Repo.UpdateCase(rc.ctx, rc.c); err != nil {
		return rc.result("error", fmt.Sprintf("update case rung: %v", err)), err
	} else if updated.ID != "" {
		rc.c = updated
	}
	return rc.result("sent", resolvedID), nil
}

// --- LLM path ---

func (rc *runCtx) runAgent() (RunResult, error) {
	cfg := rc.r.cfg

	runSpent, err := rc.loadBudgetSpent("run", string(rc.runID))
	if err != nil {
		return rc.result("error", err.Error()), err
	}
	orgSpent, err := rc.loadBudgetSpent("org", rc.today)
	if err != nil {
		return rc.result("error", err.Error()), err
	}
	rc.runSpent = runSpent
	rc.orgSpent = orgSpent

	if rc.runSpent >= cfg.RunBudgetMicro || rc.orgSpent >= cfg.DailyBudgetMicro {
		scope := "run"
		spent, limit := rc.runSpent, cfg.RunBudgetMicro
		if rc.runSpent < cfg.RunBudgetMicro {
			scope, spent, limit = "org", rc.orgSpent, cfg.DailyBudgetMicro
		}
		if _, err := rc.raiseBudgetApproval(scope, spent, limit); err != nil {
			return rc.result("error", err.Error()), err
		}
		return rc.result("approval_requested", fmt.Sprintf("%s budget overrun: spent %d >= limit %d", scope, spent, limit)), nil
	}

	// Step 1: classify the newest unclassified inbound message, if any.
	msg, err := rc.pendingInboundMessage()
	if err != nil {
		return rc.result("error", err.Error()), err
	}
	if msg != nil {
		okCall, out, detail, err := rc.ensureCanCall()
		if err != nil {
			return rc.result("error", err.Error()), err
		}
		if !okCall {
			return rc.result(out, detail), nil
		}
		if err := rc.classifyInbound(msg); err != nil {
			return rc.result("error", err.Error()), nil
		}
	}

	// Step 2: plan the next action.
	okCall, out, detail, err := rc.ensureCanCall()
	if err != nil {
		return rc.result("error", err.Error()), err
	}
	if !okCall {
		return rc.result(out, detail), nil
	}
	proposal, err := rc.planNextAction()
	if err != nil {
		return rc.result("error", err.Error()), nil
	}
	if !knownAction(proposal.Action) {
		return rc.result("error", fmt.Sprintf("unknown action %q", string(proposal.Action))), nil
	}

	outcome, detail, err := rc.applyProposal(proposal)
	if err != nil {
		return rc.result("error", err.Error()), err
	}
	return rc.result(outcome, detail), nil
}

func (rc *runCtx) loadBudgetSpent(scope, ref string) (int64, error) {
	b, err := rc.r.cfg.Repo.GetBudget(rc.ctx, scope, ref)
	if err != nil {
		if isNotFound(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("get budget %s/%s: %w", scope, ref, err)
	}
	return b.SpentMicro, nil
}

func (rc *runCtx) raiseBudgetApproval(scope string, spent, limit int64) (types.Approval, error) {
	payload := map[string]any{
		"scope":           scope,
		"spent_micro":     spent,
		"limit_micro":     limit,
		"run_spent_micro": rc.runSpent,
		"run_limit_micro": rc.r.cfg.RunBudgetMicro,
		"org_spent_micro": rc.orgSpent,
		"org_limit_micro": rc.r.cfg.DailyBudgetMicro,
	}
	apr, err := rc.raiseApproval("budget_overrun", payload, "Model budget exhausted; review before continuing", nil)
	if err != nil {
		return apr, err
	}
	// Pause automated scheduling on the case until a human reviews the overrun.
	rc.c.NextActionAt = nil
	rc.c.NextActionKind = "budget_overrun"
	if updated, uerr := rc.r.cfg.Repo.UpdateCase(rc.ctx, rc.c); uerr == nil && updated.ID != "" {
		rc.c = updated
	}
	return apr, nil
}

// ensureCanCall enforces MaxModelCalls and the per-run/per-org budgets before a
// model call. A budget stop raises a budget_overrun approval.
func (rc *runCtx) ensureCanCall() (bool, string, string, error) {
	cfg := rc.r.cfg
	if rc.calls >= cfg.MaxModelCalls {
		return false, "wait", "max model calls reached", nil
	}
	if rc.runSpent+callEstimateMicro > cfg.RunBudgetMicro || rc.orgSpent+callEstimateMicro > cfg.DailyBudgetMicro {
		scope := "run"
		spent, limit := rc.runSpent, cfg.RunBudgetMicro
		if rc.runSpent+callEstimateMicro <= cfg.RunBudgetMicro {
			scope, spent, limit = "org", rc.orgSpent, cfg.DailyBudgetMicro
		}
		if _, err := rc.raiseBudgetApproval(scope, spent, limit); err != nil {
			return false, "error", err.Error(), err
		}
		return false, "approval_requested", fmt.Sprintf("%s budget overrun before model call", scope), nil
	}
	return true, "", "", nil
}

func (rc *runCtx) pendingInboundMessage() (*types.Message, error) {
	var inbound []types.Message
	for _, m := range rc.messages {
		if m.Direction == "inbound" {
			inbound = append(inbound, m)
		}
	}
	sort.SliceStable(inbound, func(i, j int) bool { return inbound[i].At.Before(inbound[j].At) })
	for i := len(inbound) - 1; i >= 0; i-- {
		classes, err := rc.r.cfg.Repo.ListInboundClasses(rc.ctx, inbound[i].ID)
		if err != nil {
			return nil, fmt.Errorf("list inbound classes: %w", err)
		}
		if len(classes) == 0 {
			m := inbound[i]
			return &m, nil
		}
	}
	return nil, nil
}

type inboundClassification struct {
	Intent       string  `json:"intent"`
	Confidence   float64 `json:"confidence"`
	AmountCents  *int64  `json:"amount_cents"`
	PromisedDate *string `json:"promised_date"`
	QuotedText   string  `json:"quoted_text"`
	Notes        string  `json:"notes"`
}

var allowedIntents = map[string]bool{
	"promise_to_pay": true,
	"dispute":        true,
	"proposal":       true,
	"part_payment":   true,
	"wrong_person":   true,
	"auto_reply":     true,
	"bounce":         true,
	"hostile":        true,
	"legal_mention":  true,
	"question":       true,
	"opt_out":        true,
	"other":          true,
}

func (rc *runCtx) classifyInbound(msg *types.Message) error {
	vars := map[string]string{
		"creditor_name":      rc.creditorName(),
		"debtor_name":        rc.debtorName(),
		"invoice_number":     rc.invoiceNumber(),
		"amount_outstanding": format.Cents(rc.inv.OutstandingCents()),
		"due_date":           string(rc.inv.DueDate),
		"case_state":         string(rc.c.State),
		"from":               rc.primaryEmail(),
		"subject":            msg.Subject,
		"body":               msg.BodyText,
	}
	prompt, rendered, err := rc.renderPrompt(prompts.TaskClassifyInbound, vars)
	if err != nil {
		return fmt.Errorf("render %s prompt: %w", prompts.TaskClassifyInbound, err)
	}
	emailJSON, _ := json.Marshal(map[string]any{
		"from":    rc.primaryEmail(),
		"subject": msg.Subject,
		"body":    msg.BodyText,
	})

	resp, err := rc.callModel(prompts.TaskClassifyInbound, providers.TaskClassifyReply, prompt, rendered, string(emailJSON))
	if err != nil {
		return fmt.Errorf("classify_inbound: %w", err)
	}

	var parsed inboundClassification
	if err := decodeStrict(responseRaw(resp), &parsed); err != nil {
		return fmt.Errorf("classify_inbound: parse response: %w", err)
	}
	if !allowedIntents[parsed.Intent] {
		return fmt.Errorf("classify_inbound: invalid intent %q", parsed.Intent)
	}
	if parsed.Confidence < 0 || parsed.Confidence > 1 {
		return fmt.Errorf("classify_inbound: confidence %v out of range", parsed.Confidence)
	}
	if parsed.AmountCents != nil && *parsed.AmountCents < 0 {
		return fmt.Errorf("classify_inbound: negative amount_cents")
	}
	if parsed.PromisedDate != nil {
		if _, derr := types.ParseDate(*parsed.PromisedDate); derr != nil {
			return fmt.Errorf("classify_inbound: promised_date: %w", derr)
		}
	}

	fields, err := json.Marshal(map[string]any{
		"amount_cents":  parsed.AmountCents,
		"promised_date": parsed.PromisedDate,
		"quoted_text":   parsed.QuotedText,
		"notes":         parsed.Notes,
	})
	if err != nil {
		return fmt.Errorf("classify_inbound: marshal fields: %w", err)
	}
	modelID := resp.Model
	if modelID == "" {
		modelID = resp.Provider
	}
	class, err := rc.r.cfg.Repo.CreateInboundClass(rc.ctx, types.InboundClass{
		ID:         types.NewID("ic"),
		MessageID:  msg.ID,
		Intent:     parsed.Intent,
		Fields:     fields,
		Confidence: parsed.Confidence,
		ModelID:    modelID,
		CreatedAt:  rc.r.now(),
	})
	if err != nil {
		return fmt.Errorf("create inbound class: %w", err)
	}
	rc.inboundClass = &class
	return nil
}

func (rc *runCtx) planNextAction() (ActionProposal, error) {
	vars := map[string]string{
		"case_id":            string(rc.c.ID),
		"case_state":         string(rc.c.State),
		"rung":               strconv.Itoa(rc.c.Rung),
		"creditor_name":      rc.creditorName(),
		"debtor_name":        rc.debtorName(),
		"debtor_kind":        string(rc.debtor.Kind),
		"invoice_number":     rc.invoiceNumber(),
		"amount_outstanding": format.Cents(rc.inv.OutstandingCents()),
		"amount_total":       format.Cents(rc.inv.AmountCents),
		"due_date":           string(rc.inv.DueDate),
		"days_past_due":      strconv.Itoa(format.DaysPastDue(rc.inv.DueDate, rc.now)),
		"autonomy":           string(rc.autonomy),
		"contacts":           rc.contactsSummary(),
		"mandate":            rc.mandateSummary(),
		"playbook":           rc.playbookSummary(),
		"history":            rc.historySummary(),
	}
	prompt, rendered, err := rc.renderPrompt(prompts.TaskPlanNextAction, vars)
	if err != nil {
		return ActionProposal{}, fmt.Errorf("render %s prompt: %w", prompts.TaskPlanNextAction, err)
	}
	resp, err := rc.callModel(prompts.TaskPlanNextAction, providers.TaskNegotiate, prompt, rendered, rc.historySummary())
	if err != nil {
		return ActionProposal{}, fmt.Errorf("plan_next_action: %w", err)
	}
	var proposal ActionProposal
	if err := decodeStrict(responseRaw(resp), &proposal); err != nil {
		return ActionProposal{}, fmt.Errorf("plan_next_action: parse response: %w", err)
	}
	rc.planPromptVer = prompt.Version
	rc.planModel = resp.Model
	rc.planProvider = resp.Provider
	return proposal, nil
}

func (rc *runCtx) callModel(task string, provTask providers.Task, prompt prompts.Prompt, system, user string) (providers.Response, error) {
	cfg := rc.r.cfg
	resp, callErr := cfg.Gateway.Complete(rc.ctx, providers.Request{
		Task:        provTask,
		System:      system,
		Messages:    []providers.Message{{Role: "user", Content: user}},
		MaxTokens:   1200,
		Temperature: 0.2,
	})
	rc.calls++
	rc.cost += resp.CostMicro
	rc.runSpent += resp.CostMicro
	rc.orgSpent += resp.CostMicro

	provider := resp.Provider
	if provider == "" {
		provider = cfg.Gateway.Name()
	}
	if err := cfg.Repo.AddBudgetSpend(rc.ctx, "run", string(rc.runID), resp.CostMicro); err != nil {
		return resp, fmt.Errorf("add run budget spend: %w", err)
	}
	if err := cfg.Repo.AddBudgetSpend(rc.ctx, "org", rc.today, resp.CostMicro); err != nil {
		return resp, fmt.Errorf("add org budget spend: %w", err)
	}
	if _, err := cfg.Repo.RecordLLMCall(rc.ctx, types.LLMCall{
		ID:            types.NewID("llm"),
		RunID:         rc.runID,
		CaseID:        rc.c.ID,
		Task:          task,
		Provider:      provider,
		Model:         resp.Model,
		PromptVersion: prompt.Version,
		InputTokens:   resp.InputTokens,
		OutputTokens:  resp.OutputTokens,
		CostMicro:     resp.CostMicro,
		LatencyMS:     int(resp.LatencyMS),
		At:            rc.r.now(),
	}); err != nil {
		return resp, fmt.Errorf("record llm call: %w", err)
	}
	if callErr != nil {
		return resp, callErr
	}
	return resp, nil
}

func (rc *runCtx) renderPrompt(task string, vars map[string]string) (prompts.Prompt, string, error) {
	reg := rc.r.cfg.Prompts
	if reg == nil {
		loaded, err := prompts.Load()
		if err != nil {
			return prompts.Prompt{}, "", err
		}
		reg = loaded
	}
	return reg.Render(task, "", vars)
}

func responseRaw(resp providers.Response) []byte {
	if len(bytes.TrimSpace(resp.JSON)) > 0 {
		return bytes.TrimSpace(resp.JSON)
	}
	return []byte(strings.TrimSpace(resp.Text))
}

func decodeStrict(raw []byte, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("empty response")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func knownAction(a ActionName) bool {
	switch a {
	case ActionSendMessage, ActionRequestApproval, ActionDiscoverContact, ActionRecordPTP,
		ActionProposeSettlement, ActionAcceptSettlement, ActionEscalate, ActionWait,
		ActionClose, ActionHold:
		return true
	}
	return false
}

// --- Context summaries for prompts ---

func (rc *runCtx) creditorName() string {
	name := strings.TrimSpace(rc.r.cfg.OrgName)
	if name == "" {
		name = "Accounts Receivable"
	}
	return name
}

func (rc *runCtx) debtorName() string {
	d := strings.TrimSpace(rc.debtor.Name)
	if d == "" {
		d = strings.TrimSpace(rc.debtor.LegalName)
	}
	if d == "" {
		d = "Customer"
	}
	return d
}

func (rc *runCtx) invoiceNumber() string {
	n := strings.TrimSpace(rc.inv.Number)
	if n == "" {
		n = string(rc.inv.ID)
	}
	return n
}

func (rc *runCtx) primaryEmail() string {
	if ct, ok := primaryEmailContact(rc.contacts); ok {
		return strings.TrimSpace(ct.Value)
	}
	return ""
}

func (rc *runCtx) contactsSummary() string {
	type contactView struct {
		ID           types.ID           `json:"id"`
		Kind         types.ContactKind  `json:"kind"`
		Value        string             `json:"value"`
		Role         string             `json:"role,omitempty"`
		Verification types.Verification `json:"verification,omitempty"`
		Primary      bool               `json:"primary"`
	}
	out := make([]contactView, 0, len(rc.contacts))
	for _, c := range rc.contacts {
		out = append(out, contactView{
			ID: c.ID, Kind: c.Kind, Value: c.Value, Role: c.Role,
			Verification: c.Verification, Primary: c.IsPrimary,
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (rc *runCtx) mandateSummary() string {
	if !rc.hasMandate {
		return "none"
	}
	b, err := json.Marshal(rc.mandate)
	if err != nil {
		return "none"
	}
	return string(b)
}

func (rc *runCtx) playbookSummary() string {
	b, err := json.Marshal(rc.pb)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func (rc *runCtx) historySummary() string {
	lines := make([]string, 0, len(rc.messages)+len(rc.approvals)+3)
	for _, m := range rc.messages {
		body := strings.Join(strings.Fields(m.BodyText), " ")
		if len(body) > 240 {
			body = body[:240] + "..."
		}
		lines = append(lines, fmt.Sprintf("- %s %s/%s %q: %s",
			m.At.UTC().Format(time.RFC3339), m.Direction, m.Channel, m.Subject, body))
	}
	if rc.inboundClass != nil {
		lines = append(lines, fmt.Sprintf("- inbound_class intent=%s confidence=%.2f",
			rc.inboundClass.Intent, rc.inboundClass.Confidence))
	}
	if rc.hasPTP {
		lines = append(lines, fmt.Sprintf("- open_ptp amount=%s due=%s state=%s",
			format.Cents(rc.ptp.AmountCents), rc.ptp.DueDate, rc.ptp.State))
	}
	for _, a := range rc.approvals {
		lines = append(lines, fmt.Sprintf("- pending_approval kind=%s created=%s",
			a.Kind, a.CreatedAt.UTC().Format(time.RFC3339)))
	}
	if len(lines) == 0 {
		return "No prior activity."
	}
	return strings.Join(lines, "\n")
}
