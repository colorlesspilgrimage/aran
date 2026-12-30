package types

import (
	"encoding/json"
	"time"
)

// Playbook is a stored, versioned collection of org collection settings. Body is
// JSON; internal/playbook parses it into a typed struct.
type Playbook struct {
	ID        ID        `json:"id"`
	Name      string    `json:"name"`
	Version   int       `json:"version"`
	IsDefault bool      `json:"is_default"`
	Body      []byte    `json:"body"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// UnmatchedInbound is an inbound message that did not match any case. It is
// persisted in a per-org queue instead of being dropped.
type UnmatchedInbound struct {
	ID         ID        `json:"id"`
	FromAddr   string    `json:"from_addr"`
	ToAddr     string    `json:"to_addr"`
	Subject    string    `json:"subject"`
	BodyText   string    `json:"body_text"`
	MessageID  string    `json:"message_id"`
	InReplyTo  string    `json:"in_reply_to"`
	ReceivedAt time.Time `json:"received_at"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// DebtorLink connects two debtors (officer, owner, parent, subsidiary, guarantor).
type DebtorLink struct {
	ID              ID        `json:"id"`
	DebtorID        ID        `json:"debtor_id"`
	RelatedDebtorID ID        `json:"related_debtor_id"`
	Relation        string    `json:"relation"`
	Source          string    `json:"source"`
	CreatedAt       time.Time `json:"created_at"`
}

// InvoiceEvidence is a supporting file attached to an invoice.
type InvoiceEvidence struct {
	ID        ID        `json:"id"`
	InvoiceID ID        `json:"invoice_id"`
	Kind      string    `json:"kind"`
	FilePath  string    `json:"file_path"`
	SHA256    string    `json:"sha256"`
	Note      string    `json:"note"`
	AddedAt   time.Time `json:"added_at"`
}

// Payment is money received against an invoice.
type Payment struct {
	ID          ID        `json:"id"`
	InvoiceID   ID        `json:"invoice_id"`
	AmountCents int64     `json:"amount_cents"`
	PaidAt      time.Time `json:"paid_at"`
	Method      string    `json:"method"`
	Reference   string    `json:"reference"`
	Source      string    `json:"source"`
	MatchedBy   string    `json:"matched_by"`
	CreatedAt   time.Time `json:"created_at"`
}

type PaymentAllocation struct {
	PaymentID   ID    `json:"payment_id"`
	InvoiceID   ID    `json:"invoice_id"`
	AmountCents int64 `json:"amount_cents"`
}

// Approval is a human decision request raised by the agent or the engine.
type Approval struct {
	ID             ID              `json:"id"`
	CaseID         ID              `json:"case_id"`
	Kind           string          `json:"kind"`
	RequestedByRun string          `json:"requested_by_run"`
	Payload        json.RawMessage `json:"payload"`
	Recommendation string          `json:"recommendation"`
	EvidenceIDs    []ID            `json:"evidence_ids"`
	MandateVersion *int            `json:"mandate_version,omitempty"`
	State          string          `json:"state"` // pending | approved | edited | refused | expired
	DecidedBy      string          `json:"decided_by"`
	DecidedAt      *time.Time      `json:"decided_at,omitempty"`
	DecisionNote   string          `json:"decision_note"`
	IdempotencyKey string          `json:"idempotency_key"`
	CreatedAt      time.Time       `json:"created_at"`
}

type ApprovalFilter struct {
	CaseID ID
	State  string
	Limit  int
	Offset int
}

// Message is one outbound or inbound email on a case thread.
type Message struct {
	ID              ID        `json:"id"`
	CaseID          ID        `json:"case_id"`
	Direction       string    `json:"direction"` // outbound | inbound
	Channel         string    `json:"channel"`   // email | sms | dm
	ContactID       ID        `json:"contact_id"`
	ThreadID        string    `json:"thread_id"`
	MessageIDHeader string    `json:"message_id_header"`
	InReplyTo       string    `json:"in_reply_to"`
	Subject         string    `json:"subject"`
	BodyText        string    `json:"body_text"`
	BodyHTML        string    `json:"body_html"`
	Status          string    `json:"status"` // draft | queued | sent | delivered | bounced | received | blocked
	PromptVersion   string    `json:"prompt_version"`
	ModelID         string    `json:"model_id"`
	TemplateID      string    `json:"template_id"`
	EvidenceIDs     []ID      `json:"evidence_ids"`
	MandateVersion  *int      `json:"mandate_version,omitempty"`
	ApprovalID      ID        `json:"approval_id"`
	CostMicro       int64     `json:"cost_micro"`
	At              time.Time `json:"at"`
}

// InboundClass is the quarantine extractor's typed reading of an inbound message.
type InboundClass struct {
	ID         ID              `json:"id"`
	MessageID  ID              `json:"message_id"`
	Intent     string          `json:"intent"`
	Fields     json.RawMessage `json:"fields"`
	Confidence float64         `json:"confidence"`
	ModelID    string          `json:"model_id"`
	CreatedAt  time.Time       `json:"created_at"`
}

// PTP is a promise to pay.
type PTP struct {
	ID              ID        `json:"id"`
	CaseID          ID        `json:"case_id"`
	AmountCents     int64     `json:"amount_cents"`
	DueDate         Date      `json:"due_date"`
	SourceMessageID ID        `json:"source_message_id"`
	State           string    `json:"state"` // open | kept | broken | cancelled
	CreatedAt       time.Time `json:"created_at"`
}

type Settlement struct {
	ID              ID              `json:"id"`
	CaseID          ID              `json:"case_id"`
	Version         int             `json:"version"`
	Kind            string          `json:"kind"` // lump | installments
	TotalCents      int64           `json:"total_cents"`
	WrittenOffCents int64           `json:"written_off_cents"`
	Terms           json.RawMessage `json:"terms"`
	State           string          `json:"state"` // proposed | agreed | active | completed | voided
	AgreementDocID  ID              `json:"agreement_doc_id"`
	AgreedAt        *time.Time      `json:"agreed_at,omitempty"`
	MandateVersion  *int            `json:"mandate_version,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
}

type Installment struct {
	ID           ID     `json:"id"`
	SettlementID ID     `json:"settlement_id"`
	Seq          int    `json:"seq"`
	AmountCents  int64  `json:"amount_cents"`
	DueDate      Date   `json:"due_date"`
	State        string `json:"state"` // due | paid | missed
	PaymentID    ID     `json:"payment_id"`
}

type Dispute struct {
	ID           ID         `json:"id"`
	CaseID       ID         `json:"case_id"`
	Reason       string     `json:"reason"`
	ClaimedCents int64      `json:"claimed_cents"`
	State        string     `json:"state"` // open | answered | resolved_creditor | conceded | escalated
	OpenedAt     time.Time  `json:"opened_at"`
	ClosedAt     *time.Time `json:"closed_at,omitempty"`
}

type Escalation struct {
	ID     ID        `json:"id"`
	CaseID ID        `json:"case_id"`
	Level  int       `json:"level"`
	PackID string    `json:"pack_id"`
	DocID  ID        `json:"doc_id"`
	State  string    `json:"state"`
	At     time.Time `json:"at"`
}

type LegalDoc struct {
	ID           ID        `json:"id"`
	CaseID       ID        `json:"case_id"`
	PackID       string    `json:"pack_id"`
	Kind         string    `json:"kind"`
	TemplateID   string    `json:"template_id"`
	RenderedPath string    `json:"rendered_path"`
	SHA256       string    `json:"sha256"`
	ApprovalID   ID        `json:"approval_id"`
	CreatedAt    time.Time `json:"created_at"`
}

type EvidenceBundle struct {
	ID        ID        `json:"id"`
	CaseID    ID        `json:"case_id"`
	Path      string    `json:"path"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

type AgentRun struct {
	ID         ID         `json:"id"`
	CaseID     ID         `json:"case_id"`
	Trigger    string     `json:"trigger"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Outcome    string     `json:"outcome"`
	ModelCalls int        `json:"model_calls"`
	CostMicro  int64      `json:"cost_micro"`
	Error      string     `json:"error"`
}

type LLMCall struct {
	ID            ID        `json:"id"`
	RunID         ID        `json:"run_id"`
	CaseID        ID        `json:"case_id"`
	Task          string    `json:"task"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	PromptVersion string    `json:"prompt_version"`
	InputTokens   int       `json:"input_tokens"`
	OutputTokens  int       `json:"output_tokens"`
	CostMicro     int64     `json:"cost_micro"`
	LatencyMS     int       `json:"latency_ms"`
	At            time.Time `json:"at"`
}

type LookupCall struct {
	ID        ID        `json:"id"`
	CaseID    ID        `json:"case_id"`
	ToolID    string    `json:"tool_id"`
	InputHash string    `json:"input_hash"`
	Params    string    `json:"params"`
	CostMicro int64     `json:"cost_micro"`
	CallID    string    `json:"call_id"`
	Outcome   string    `json:"outcome"`
	Verdict   string    `json:"verdict"`
	At        time.Time `json:"at"`
}

type LookupCacheEntry struct {
	InputHash string    `json:"input_hash"`
	Result    string    `json:"result"`
	Verdict   string    `json:"verdict"`
	At        time.Time `json:"at"`
}

type Budget struct {
	Scope      string     `json:"scope"` // case | org | period
	Ref        string     `json:"ref"`
	LimitMicro int64      `json:"limit_micro"`
	SpentMicro int64      `json:"spent_micro"`
	ResetsAt   *time.Time `json:"resets_at,omitempty"`
}

type DNCEntry struct {
	ID        ID        `json:"id"`
	Scope     string    `json:"scope"` // email | phone | person | domain
	ValueNorm string    `json:"value_norm"`
	Reason    string    `json:"reason"` // opt_out | treg_451 | human | complaint
	CaseID    ID        `json:"case_id"`
	CreatedAt time.Time `json:"created_at"`
}

type FirewallBlock struct {
	ID        ID        `json:"id"`
	MessageID ID        `json:"message_id"`
	Rule      string    `json:"rule"`
	Detail    string    `json:"detail"`
	At        time.Time `json:"at"`
}

type WebhookOut struct {
	ID        ID        `json:"id"`
	Event     string    `json:"event"`
	Payload   string    `json:"payload"`
	URL       string    `json:"url"`
	State     string    `json:"state"`
	Attempts  int       `json:"attempts"`
	CreatedAt time.Time `json:"created_at"`
}

type OutboxItem struct {
	ID             ID         `json:"id"`
	MessageID      ID         `json:"message_id"`
	IdempotencyKey string     `json:"idempotency_key"`
	State          string     `json:"state"` // pending | sent | failed | blocked
	CreatedAt      time.Time  `json:"created_at"`
	SentAt         *time.Time `json:"sent_at,omitempty"`
}

// Metrics is the org rollup shown on the dashboard.
type Metrics struct {
	InvoicesTotal      int     `json:"invoices_total"`
	InvoicesOpen       int     `json:"invoices_open"`
	InvoicesPaidOnTime int     `json:"invoices_paid_on_time"`
	InvoicesPaidLate   int     `json:"invoices_paid_late"`
	InvoicesSettled    int     `json:"invoices_settled"`
	InvoicesWrittenOff int     `json:"invoices_written_off"`
	OutstandingCents   int64   `json:"outstanding_cents"`
	OverdueCents       int64   `json:"overdue_cents"`
	RecoveredCents     int64   `json:"recovered_cents"`
	WrittenOffCents    int64   `json:"written_off_cents"`
	PaidOnTimePct      float64 `json:"paid_on_time_pct"`
	AvgDaysToPay       float64 `json:"avg_days_to_pay"`
	MessagesSent       int     `json:"messages_sent"`
	RepliesReceived    int     `json:"replies_received"`
	PTPsOpen           int     `json:"ptps_open"`
	PTPsKept           int     `json:"ptps_kept"`
	PTPsBroken         int     `json:"ptps_broken"`
	ApprovalsPending   int     `json:"approvals_pending"`
	FirewallBlocks     int     `json:"firewall_blocks"`
	LLMCostMicro       int64   `json:"llm_cost_micro"`
	LookupCostMicro    int64   `json:"lookup_cost_micro"`
	DiscoveryLookups   int     `json:"discovery_lookups"`
}

// AgingBucket is one row of the receivables aging report.
type AgingBucket struct {
	Label      string `json:"label"`
	MinDays    int    `json:"min_days"`
	MaxDays    int    `json:"max_days"`
	Count      int    `json:"count"`
	TotalCents int64  `json:"total_cents"`
}
