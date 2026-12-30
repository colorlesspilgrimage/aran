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

// Defaults applied by New when Config leaves a field unset.
const (
	defaultMaxModelCalls    = 3
	defaultRunBudgetMicro   = 250_000
	defaultDailyBudgetMicro = 2_000_000
)

// EventManualHold is the FSM event used when the agent holds a case.
const EventManualHold = types.EvHold

// ErrInvalidConfig reports a Config missing required fields.
var ErrInvalidConfig = errors.New("agent: invalid config")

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

// Approval gate kinds (docs/01-implementation-plan.md §3, §4.1).
const (
	GateSettlementOutsideMandate = "settlement_outside_mandate"
	GateLegalDocSend             = "legal_doc_send"
	GateNonDebtorContact         = "non_debtor_contact"
	GateWriteOff                 = "write_off"
	GateLowConfidenceFirst       = "low_confidence_first_contact"
	GateAmountOverThreshold      = "amount_over_threshold"
	GateBudgetOverrun            = "budget_overrun"
	GateFirewallBlock            = "firewall_block"
	GateSendMessage              = "send_message"
	GateCloseCase                = "close_case"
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
	Kind         string     `json:"kind,omitempty"` // optional approval kind for request_approval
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
func New(cfg Config) (*Runtime, error) {
	if cfg.Repo == nil {
		return nil, errors.Join(ErrInvalidConfig, errors.New("repo is required"))
	}
	if cfg.MaxModelCalls <= 0 {
		cfg.MaxModelCalls = defaultMaxModelCalls
	}
	if cfg.RunBudgetMicro <= 0 {
		cfg.RunBudgetMicro = defaultRunBudgetMicro
	}
	if cfg.DailyBudgetMicro <= 0 {
		cfg.DailyBudgetMicro = defaultDailyBudgetMicro
	}
	if cfg.DefaultAutonomy == "" {
		cfg.DefaultAutonomy = types.AutonomyApproveSensitive
	}
	return &Runtime{cfg: cfg}, nil
}

// Run executes one agent run for a case. See docs/01-implementation-plan.md §4.1.
func (r *Runtime) Run(ctx context.Context, caseID types.ID, trigger Trigger) (RunResult, error) {
	return r.run(ctx, caseID, trigger)
}
