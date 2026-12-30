package agent

import (
	"context"
	"errors"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/prompts"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

var ErrNotImplemented = errors.New("agent: not implemented")

type Trigger string

const (
	TriggerScheduler Trigger = "scheduler"
	TriggerInbound   Trigger = "inbound_message"
	TriggerApproval  Trigger = "approval_granted"
	TriggerPayment   Trigger = "payment_received"
	TriggerManual    Trigger = "manual"
)

// ActionName is the closed set of actions the planner may propose.
type ActionName string

const (
	ActionSendMessage       ActionName = "send_message"
	ActionRequestApproval   ActionName = "request_approval"
	ActionDiscoverContact   ActionName = "discover_contact"
	ActionRecordPTP         ActionName = "record_ptp"
	ActionProposeSettlement ActionName = "propose_settlement"
	ActionAcceptSettlement  ActionName = "accept_settlement"
	ActionEscalate          ActionName = "escalate"
	ActionWait              ActionName = "wait"
	ActionClose             ActionName = "close"
	ActionHold              ActionName = "hold"
)

type Draft struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type Installment struct {
	AmountCents int64      `json:"amount_cents"`
	DueDate     types.Date `json:"due_date"`
}

type Terms struct {
	AmountCents  int64         `json:"amount_cents"`
	Installments []Installment `json:"installments,omitempty"`
}

// ActionProposal is the structured output of a planner call. Unknown fields are rejected.
type ActionProposal struct {
	Action       ActionName `json:"action"`
	Reason       string     `json:"reason"`
	EvidenceIDs  []types.ID `json:"evidence_ids,omitempty"`
	ContactID    types.ID   `json:"contact_id,omitempty"`
	TemplateID   string     `json:"template_id,omitempty"`
	Draft        *Draft     `json:"draft,omitempty"`
	Terms        *Terms     `json:"terms,omitempty"`
	NextActionAt *time.Time `json:"next_action_at,omitempty"`
}

type RunResult struct {
	Outcome    string          `json:"outcome"` // sent | approval_requested | wait | escalated | closed | error | blocked
	CaseState  types.CaseState `json:"case_state"`
	CostMicro  int64           `json:"cost_micro"`
	ModelCalls int             `json:"model_calls"`
	Detail     string          `json:"detail"`
}

// Config describes one org's agent runtime.
type Config struct {
	Repo             store.FullOrg
	Gateway          providers.Gateway // nil = template-only mode, no model calls
	Pack             *legal.Pack
	Prompts          *prompts.Registry
	Mail             mail.Transport
	Discovery        DiscoveryRunner
	Now              func() time.Time
	OrgName          string
	FromAddress      string
	ReplyDomain      string
	OutDir           string
	MaxModelCalls    int   // per run, default 3
	RunBudgetMicro   int64 // per run, default 250_000 ($0.25)
	DailyBudgetMicro int64 // per org per day, default 2_000_000 ($2.00)
	DefaultAutonomy  types.Autonomy
}

// DiscoveryRunner is the contact-discovery hook (internal/discovery.Runner).
type DiscoveryRunner interface {
	Discover(ctx context.Context, caseID types.ID) error
}

// Runtime executes agent runs for one org.
type Runtime struct{ cfg Config }

// New validates the config and returns a runtime.
func New(cfg Config) (*Runtime, error) { return &Runtime{cfg: cfg}, nil }

// Run executes one agent run for a case. See docs/01-implementation-plan.md §4.1.
func (r *Runtime) Run(ctx context.Context, caseID types.ID, trigger Trigger) (RunResult, error) {
	return RunResult{}, ErrNotImplemented
}
