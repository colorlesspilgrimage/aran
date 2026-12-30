// Package engine is the worker: it moves cases through time (overdue, dunning
// ladder, promises to pay), delivers the outbox, ingests inbound mail, records
// payments and keeps the reports current. See docs/01-implementation-plan.md §4.1.
package engine

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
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
	Repo         store.FullOrg
	Mail         mail.Transport
	Inbound      mail.Source
	Pack         *legal.Pack
	Now          func() time.Time
	FromAddress  string
	ReplyDomain  string
	OrgName      string
	DailySendCap int
	Agent        AgentRunner
	Discovery    DiscoveryRunner
	OutDir       string
}

type Engine struct {
	cfg Config
}

func New(cfg Config) *Engine { return &Engine{cfg: cfg} }

// Report summarizes one engine pass.
type Report struct {
	Jobs      int      `json:"jobs"`
	Overdue   int      `json:"overdue"`
	Reminders int      `json:"reminders"`
	Escalated int      `json:"escalated"`
	Sent      int      `json:"sent"`
	Inbound   int      `json:"inbound"`
	Payments  int      `json:"payments"`
	Errors    []string `json:"errors,omitempty"`
}

// Tick runs one scheduler pass: claim due jobs, move overdue cases to past_due,
// fire due dunning rungs, escalate by threshold, deliver the outbox, poll
// inbound mail. Idempotent: safe to call every minute.
func (e *Engine) Tick(ctx context.Context) (Report, error) { return Report{}, ErrNotImplemented }

// ProcessCase advances a single case immediately (manual "run now").
func (e *Engine) ProcessCase(ctx context.Context, caseID types.ID, actor string) (Report, error) {
	return Report{}, ErrNotImplemented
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
	return PaymentResult{}, ErrNotImplemented
}

type InboundResult struct {
	Matched    bool
	CaseID     types.ID
	Message    types.Message
	Intent     string
	Transition *types.CaseTransition
	DNCCreated bool
}

// RecordInbound stores an inbound message, matches it to a case, classifies it
// and applies the resulting transition.
func (e *Engine) RecordInbound(ctx context.Context, in mail.Inbound) (InboundResult, error) {
	return InboundResult{}, ErrNotImplemented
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
	return ImportReport{}, ErrNotImplemented
}

// Metrics returns org rollups and aging buckets.
func (e *Engine) Metrics(ctx context.Context) (types.Metrics, []types.AgingBucket, error) {
	return types.Metrics{}, nil, ErrNotImplemented
}
