// Package engine is the worker: it moves cases through time (overdue, dunning
// ladder, promises to pay), delivers the outbox, ingests inbound mail, records
// payments and keeps the reports current. See docs/01-implementation-plan.md §4.1.
package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	netmail "net/mail"
	"strings"
	"sync"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
	"github.com/colorlesspilgrimage/aran/internal/webhook"
)

// ErrNotImplemented is returned by the contract stubs until the engine lands.
var ErrNotImplemented = errors.New("engine: not implemented")

// AgentRunner is the agent runtime hook. Nil means template-only mode.
type AgentRunner interface {
	Run(ctx context.Context, caseID types.ID, trigger string) error
}

// DiscoveryRunner is the contact-discovery hook.
type DiscoveryRunner interface {
	Discover(ctx context.Context, caseID types.ID) error
}

type Config struct {
	Repo            store.FullOrg
	Mail            mail.Transport
	Inbound         mail.Source
	Pack            *legal.Pack
	Now             func() time.Time
	FromAddress     string
	ReplyDomain     string
	OrgName         string
	CreditorAddress string
	DailySendCap    int
	Agent           AgentRunner
	Discovery       DiscoveryRunner
	OutDir          string
	Webhooks        *webhook.Dispatcher
}

type Engine struct {
	cfg Config

	mu          sync.Mutex
	sentKeys    map[string]bool
	lastInbound time.Time
	whErrs      []string
}

func New(cfg Config) *Engine {
	return &Engine{cfg: cfg, sentKeys: map[string]bool{}}
}

// Report summarizes one engine pass.
type Report struct {
	Jobs              int      `json:"jobs"`
	Overdue           int      `json:"overdue"`
	Reminders         int      `json:"reminders"`
	Escalated         int      `json:"escalated"`
	Sent              int      `json:"sent"`
	Inbound           int      `json:"inbound"`
	Unmatched         int      `json:"unmatched"`
	SendingPaused     bool     `json:"sending_paused,omitempty"`
	Payments          int      `json:"payments"`
	WebhooksDelivered int      `json:"webhooks_delivered"`
	WebhooksFailed    int      `json:"webhooks_failed"`
	Delivered         int      `json:"-"`
	Failed            int      `json:"-"`
	Errors            []string `json:"errors,omitempty"`
}

func (r *Report) addErr(msg string) {
	r.Errors = append(r.Errors, msg)
}

// PaymentImportReport summarizes a bank/statement CSV import.
type PaymentImportReport struct {
	Rows     int      `json:"rows"`
	Recorded int      `json:"recorded"`
	Skipped  int      `json:"skipped"`
	Errors   []string `json:"errors,omitempty"`
}

// ImportPaymentsCSV reads a statement CSV (columns: date, amount, reference,
// invoice_number; amount in dollars or c:<cents>) and records each matched
// row as a payment on the invoice with that number, closing the case when the
// invoice is paid in full. Unmatched rows are skipped and reported, never
// fatal. actor is recorded on the audit trail.
func (e *Engine) ImportPaymentsCSV(ctx context.Context, r io.Reader, actor string) (PaymentImportReport, error) {
	return e.importPaymentsCSV(ctx, r, actor)
}

func (e *Engine) now() time.Time {
	if e.cfg.Now != nil {
		t := e.cfg.Now()
		if !t.IsZero() {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

func (e *Engine) resolvePlaybook(ctx context.Context) (playbook.Playbook, error) {
	if e.cfg.Repo != nil {
		p, err := e.cfg.Repo.GetPlaybook(ctx)
		if err == nil {
			if len(p.Body) == 0 {
				return playbook.Default(e.cfg.Pack), nil
			}
			pb, perr := playbook.Parse(p.Body, e.cfg.Pack)
			if perr == nil {
				return pb, nil
			}
			return playbook.Default(e.cfg.Pack), perr
		}
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
			// No playbook saved yet: the pack default is the org's playbook.
			return playbook.Default(e.cfg.Pack), nil
		}
		return playbook.Default(e.cfg.Pack), err
	}
	return playbook.Default(e.cfg.Pack), nil
}

func nonTerminalStates() []types.CaseState {
	return []types.CaseState{
		types.StateOpen,
		types.StatePastDue,
		types.StateContactDiscovery,
		types.StateInContact,
		types.StateNegotiating,
		types.StatePTPActive,
		types.StateSettlementPending,
		types.StateDisputed,
		types.StateEscalated,
		types.StateReferred,
		types.StateOnHold,
	}
}

// applyTransition evaluates the FSM and, when the decision is ungated, records
// the transition. A gated decision (dec.Gate != "") is returned without
// recording anything so the caller can raise an approval instead.
func (e *Engine) applyTransition(ctx context.Context, c types.Case, ev types.Event, f domain.Facts, actor, reason string, now time.Time) (domain.Decision, *types.CaseTransition, types.Case, error) {
	return e.applyTransitionGate(ctx, c, ev, f, actor, reason, now, false)
}

// applyTransitionApproved records a transition whose gate was cleared by an
// approved human decision.
func (e *Engine) applyTransitionApproved(ctx context.Context, c types.Case, ev types.Event, f domain.Facts, actor, reason string, now time.Time) (domain.Decision, *types.CaseTransition, types.Case, error) {
	return e.applyTransitionGate(ctx, c, ev, f, actor, reason, now, true)
}

func (e *Engine) applyTransitionGate(ctx context.Context, c types.Case, ev types.Event, f domain.Facts, actor, reason string, now time.Time, approved bool) (domain.Decision, *types.CaseTransition, types.Case, error) {
	dec, err := domain.Apply(c, ev, f)
	if err != nil {
		return domain.Decision{}, nil, c, err
	}
	if dec.Gate != "" && !approved {
		return dec, nil, c, nil
	}
	if actor == "" {
		actor = "system"
	}
	if now.IsZero() {
		now = e.now()
	}
	if reason == "" {
		reason = dec.Reason
	}
	tr := types.CaseTransition{
		ID:          types.NewID("tr"),
		CaseID:      c.ID,
		From:        c.State,
		To:          dec.To,
		Event:       ev,
		Actor:       actor,
		Reason:      reason,
		EvidenceIDs: []types.ID{},
		At:          now,
	}
	updated, err := e.cfg.Repo.RecordTransition(ctx, tr)
	if err != nil {
		return dec, nil, c, err
	}
	// Holds remember the state they can later resume to.
	if dec.To == types.StateOnHold && c.State != types.StateOnHold && updated.PrevState == "" {
		updated.PrevState = c.State
		if fixed, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr == nil {
			updated = fixed
		}
	}
	// Apply the table-driven effects of the decision.
	for _, eff := range dec.Effects {
		switch eff {
		case domain.EffectIncrementRung:
			updated.Rung++
			if fixed, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr == nil {
				updated = fixed
			}
		}
	}
	// A terminal case has nothing left to schedule.
	if updated.State.Terminal() && updated.NextActionAt != nil {
		updated.NextActionAt = nil
		updated.NextActionKind = ""
		if fixed, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr == nil {
			updated = fixed
		}
	}
	e.enqueueWebhook(ctx, webhookEventCaseMoved, updated.ID, map[string]any{
		"from":             string(c.State),
		"to":               string(updated.State),
		"transition_event": string(ev),
		"reason":           reason,
		"actor":            actor,
	})
	return dec, &tr, updated, nil
}

func isNoTransition(err error) bool {
	return errors.Is(err, domain.ErrNoTransition) || errors.Is(err, domain.ErrTerminalState)
}

func (e *Engine) createEscalationApproval(ctx context.Context, c types.Case, ev types.Event, gate, reason string, now time.Time) error {
	payload, err := json.Marshal(map[string]any{
		"case_id": string(c.ID),
		"event":   string(ev),
		"from":    string(c.State),
		"reason":  reason,
	})
	if err != nil {
		return err
	}
	apr := types.Approval{
		ID:             types.NewID("apr"),
		CaseID:         c.ID,
		Kind:           gate,
		RequestedByRun: "engine",
		Payload:        payload,
		Recommendation: "Review escalation before sending any legal document",
		EvidenceIDs:    []types.ID{},
		State:          "pending",
		IdempotencyKey: fmt.Sprintf("escalation:%s:%s", c.ID, ev),
		CreatedAt:      now,
	}
	if _, err := e.cfg.Repo.CreateApproval(ctx, apr); err != nil {
		return err
	}
	t := now.Add(time.Hour)
	c.NextActionAt = &t
	c.NextActionKind = "escalation_approval"
	if _, err := e.cfg.Repo.UpdateCase(ctx, c); err != nil {
		return err
	}
	return nil
}

// Tick runs one scheduler pass: claim due jobs, move overdue cases to past_due,
// fire due dunning rungs, escalate by threshold, deliver the outbox, poll
// inbound mail. Idempotent: safe to call every minute.
func (e *Engine) Tick(ctx context.Context) (Report, error) {
	now := e.now()
	var rep Report

	e.processJobs(ctx, now, &rep)

	pb, perr := e.resolvePlaybook(ctx)
	if perr != nil {
		rep.addErr(fmt.Sprintf("playbook: %v", perr))
	}

	e.sweepOverdue(ctx, pb, now, &rep)
	e.runLadder(ctx, pb, now, "system", &rep)
	e.processPTPs(ctx, now, &rep)
	e.processDisputes(ctx, now, &rep)
	e.processApprovals(ctx, now, &rep)
	e.processDiscovery(ctx, now, &rep)
	if e.cfg.Inbound != nil {
		e.pollInbound(ctx, now, &rep)
	}
	e.deliverOutbox(ctx, now, "", &rep)
	if e.cfg.Webhooks != nil {
		delivered, failed, werr := e.cfg.Webhooks.Dispatch(ctx, 50)
		rep.WebhooksDelivered = delivered
		rep.WebhooksFailed = failed
		rep.Delivered = delivered
		rep.Failed = failed
		if werr != nil {
			rep.addErr(fmt.Sprintf("webhooks: %v", werr))
		}
	}
	e.drainWebhookErrors(&rep)
	return rep, nil
}

func (e *Engine) processJobs(ctx context.Context, now time.Time, rep *Report) {
	if e.cfg.Repo == nil {
		return
	}
	jobs, err := e.cfg.Repo.ClaimDueJobs(ctx, now, 50)
	if err != nil {
		rep.addErr(fmt.Sprintf("claim jobs: %v", err))
		return
	}
	for _, j := range jobs {
		rep.Jobs++
		if err := e.cfg.Repo.CompleteJob(ctx, j.ID, nil); err != nil {
			rep.addErr(fmt.Sprintf("complete job %s: %v", j.ID, err))
		}
	}
}

// ProcessCase advances a single case immediately (manual "run now").
func (e *Engine) ProcessCase(ctx context.Context, caseID types.ID, actor string) (Report, error) {
	now := e.now()
	var rep Report
	if actor == "" {
		actor = "system"
	}
	c, err := e.cfg.Repo.GetCase(ctx, caseID)
	if err != nil {
		return rep, err
	}
	pb, perr := e.resolvePlaybook(ctx)
	if perr != nil {
		rep.addErr(fmt.Sprintf("playbook: %v", perr))
	}

	if err := e.sweepOverdueCase(ctx, pb, c, now, actor, &rep); err != nil {
		rep.addErr(fmt.Sprintf("case %s: %v", c.ID, err))
	}
	// Reload so the ladder sees the post-sweep state.
	if c2, gerr := e.cfg.Repo.GetCase(ctx, caseID); gerr == nil {
		c = c2
	}
	if c.State == types.StatePastDue || c.State == types.StateInContact {
		if err := e.processLadderCase(ctx, pb, c, now, actor, &rep); err != nil {
			rep.addErr(fmt.Sprintf("case %s: %v", c.ID, err))
		}
	}
	e.deliverOutbox(ctx, now, caseID, &rep)
	e.drainWebhookErrors(&rep)
	return rep, nil
}

type PaymentInput struct {
	CaseID      types.ID
	InvoiceID   types.ID
	AmountCents int64
	PaidAt      time.Time
	Method      string
	Reference   string
	Source      string
	MatchedBy   string
	Actor       string
}

type PaymentResult struct {
	Payment    types.Payment
	Invoice    types.Invoice
	Case       types.Case
	Transition *types.CaseTransition
}

// RecordPayment records a payment, updates the invoice totals and applies the
// payment events (partial, full on time/late, settlement/instalment) to the FSM.
func (e *Engine) RecordPayment(ctx context.Context, in PaymentInput) (PaymentResult, error) {
	now := e.now()
	if in.AmountCents <= 0 {
		return PaymentResult{}, fmt.Errorf("engine: payment amount must be positive, got %d", in.AmountCents)
	}
	c, err := e.cfg.Repo.GetCase(ctx, in.CaseID)
	if err != nil {
		return PaymentResult{}, err
	}
	invID := in.InvoiceID
	if invID == "" {
		invID = c.InvoiceID
	}
	inv, err := e.cfg.Repo.GetInvoice(ctx, invID)
	if err != nil {
		return PaymentResult{}, err
	}
	paidAt := in.PaidAt
	if paidAt.IsZero() {
		paidAt = now
	} else {
		paidAt = paidAt.UTC()
	}
	pay := types.Payment{
		ID:          types.NewID("pay"),
		InvoiceID:   inv.ID,
		AmountCents: in.AmountCents,
		PaidAt:      paidAt,
		Method:      in.Method,
		Reference:   in.Reference,
		Source:      in.Source,
		MatchedBy:   in.MatchedBy,
		CreatedAt:   now,
	}
	pay, err = e.cfg.Repo.CreatePayment(ctx, pay)
	if err != nil {
		return PaymentResult{}, err
	}
	e.enqueueWebhook(ctx, webhookEventPayment, c.ID, map[string]any{
		"payment_id":     string(pay.ID),
		"amount_cents":   pay.AmountCents,
		"method":         pay.Method,
		"reference":      pay.Reference,
		"invoice_number": inv.Number,
		"state":          string(c.State),
	})

	outstandingBefore := inv.OutstandingCents()
	alloc := in.AmountCents
	if alloc > outstandingBefore {
		alloc = outstandingBefore
	}
	if alloc > 0 {
		if err := e.cfg.Repo.AllocatePayment(ctx, types.PaymentAllocation{
			PaymentID:   pay.ID,
			InvoiceID:   inv.ID,
			AmountCents: alloc,
		}); err != nil {
			return PaymentResult{}, err
		}
	}

	newPaid := inv.PaidCents + in.AmountCents
	status := "open"
	outstanding := inv.AmountCents - newPaid - inv.WrittenOffCents
	if outstanding <= 0 {
		outstanding = 0
		status = "paid"
	}
	if err := e.cfg.Repo.UpdateInvoiceTotals(ctx, inv.ID, newPaid, inv.WrittenOffCents, status); err != nil {
		return PaymentResult{}, err
	}
	inv.PaidCents = newPaid
	inv.Status = status

	res := PaymentResult{Payment: pay, Invoice: inv, Case: c}
	if c.State.Terminal() {
		return res, nil
	}

	actor := in.Actor
	if actor == "" {
		actor = "system"
	}
	ev := types.EvPartialPayment
	facts := domain.Facts{
		PaidCents:        newPaid,
		OutstandingCents: outstanding,
		PaidAt:           &paidAt,
		DueDate:          inv.DueDate,
		Now:              now,
	}
	if outstanding == 0 {
		ev = types.EvPaymentFull
	}
	if c.State == types.StateSettlementPending {
		termsMet := outstanding == 0
		if ss, serr := e.cfg.Repo.ListSettlements(ctx, c.ID); serr == nil {
			for _, s := range ss {
				if s.State == "voided" {
					continue
				}
				if s.TotalCents > 0 && newPaid >= s.TotalCents {
					termsMet = true
				}
			}
		}
		if termsMet {
			ev = types.EvSettlementMet
			facts.TermsMet = true
		}
	}
	if c.State == types.StatePTPActive && ev == types.EvPaymentFull {
		if ptp, perr := e.cfg.Repo.OpenPTP(ctx, c.ID); perr == nil {
			ev = types.EvPTPKept
			facts.PTPDate = &ptp.DueDate
		}
	}

	dec, tr, updated, err := e.applyTransition(ctx, c, ev, facts, actor, "payment recorded", now)
	if err != nil {
		if isNoTransition(err) {
			return res, nil
		}
		return res, err
	}
	if dec.Gate != "" {
		return res, nil
	}
	// A promise kept is closed out once the payment transitions the case.
	if ev == types.EvPTPKept {
		if ptp, perr := e.cfg.Repo.OpenPTP(ctx, c.ID); perr == nil {
			_ = e.cfg.Repo.UpdatePTPState(ctx, ptp.ID, "kept")
		}
	}
	// A settlement met by payment writes off the agreed remainder and closes
	// the settlement out; the invoice has no balance left.
	if ev == types.EvSettlementMet && tr != nil {
		newWritten := inv.WrittenOffCents + outstanding
		if newWritten > inv.AmountCents {
			newWritten = inv.AmountCents
		}
		if uerr := e.cfg.Repo.UpdateInvoiceTotals(ctx, inv.ID, newPaid, newWritten, "paid"); uerr != nil {
			return res, uerr
		}
		inv.WrittenOffCents = newWritten
		inv.Status = "paid"
		res.Invoice = inv
		if ss, serr := e.cfg.Repo.ListSettlements(ctx, c.ID); serr == nil {
			for _, s := range ss {
				if s.State == "voided" {
					continue
				}
				if s.TotalCents > 0 && newPaid >= s.TotalCents {
					s.State = "completed"
					_, _ = e.cfg.Repo.UpdateSettlement(ctx, s)
				}
			}
		}
		res.Transition = tr
		res.Case = updated
		return res, nil
	}
	res.Transition = tr
	res.Case = updated
	return res, nil
}

type InboundResult struct {
	Matched          bool
	Unmatched        bool
	CaseID           types.ID
	Message          types.Message
	UnmatchedMessage types.UnmatchedInbound
	Intent           string
	Transition       *types.CaseTransition
	DNCCreated       bool
}

// RecordInbound stores an inbound message, matches it to a case, classifies it
// and applies the resulting transition.
func (e *Engine) RecordInbound(ctx context.Context, in mail.Inbound) (InboundResult, error) {
	return e.recordInbound(ctx, in)
}

type ImportReport struct {
	Rows    int      `json:"rows"`
	Created int      `json:"created"`
	Skipped int      `json:"skipped"`
	Errors  []string `json:"errors,omitempty"`
}

// ImportInvoicesCSV imports invoices from CSV, creating debtors as needed.
// Columns: number, debtor_name, debtor_kind, debtor_email, amount, due_date,
// issue_date, description, external_ref. Amount may be "1234.56" or cents if
// prefixed with "c:".
func (e *Engine) ImportInvoicesCSV(ctx context.Context, r io.Reader, actor string) (ImportReport, error) {
	return e.importInvoicesCSV(ctx, r, actor)
}

// Metrics returns org rollups and aging buckets.
func (e *Engine) Metrics(ctx context.Context) (types.Metrics, []types.AgingBucket, error) {
	m, err := e.cfg.Repo.ComputeMetrics(ctx)
	if err != nil {
		return types.Metrics{}, nil, err
	}
	b, err := e.cfg.Repo.AgingBuckets(ctx, e.now())
	if err != nil {
		return types.Metrics{}, nil, err
	}
	return m, b, nil
}

func netmailParse(s string) (string, error) {
	a, err := netmail.ParseAddress(s)
	if err != nil {
		return "", err
	}
	return a.Address, nil
}

// normalizeAddress returns a bare, lower-cased email address.
func normalizeAddress(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if a, err := netmailParse(s); err == nil {
		return strings.ToLower(strings.TrimSpace(a))
	}
	if i := strings.LastIndex(s, "<"); i >= 0 {
		if j := strings.Index(s[i:], ">"); j > 1 {
			return strings.ToLower(strings.TrimSpace(s[i+1 : i+j]))
		}
	}
	return strings.ToLower(strings.Trim(s, "<>\" "))
}

func formatCents(cents int64) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	whole := cents / 100
	frac := cents % 100
	ws := fmt.Sprintf("%d", whole)
	if len(ws) > 3 {
		var parts []string
		for len(ws) > 3 {
			parts = append([]string{ws[len(ws)-3:]}, parts...)
			ws = ws[:len(ws)-3]
		}
		parts = append([]string{ws}, parts...)
		ws = strings.Join(parts, ",")
	}
	sign := "$"
	if neg {
		sign = "-$"
	}
	return fmt.Sprintf("%s%s.%02d", sign, ws, frac)
}

func daysPastDue(due types.Date, now time.Time) int {
	if !due.Valid() {
		return 0
	}
	d := int(types.DateOf(now).Time().Sub(due.Time()).Hours() / 24)
	if d < 0 {
		return 0
	}
	return d
}
