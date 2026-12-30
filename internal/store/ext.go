package store

import (
	"context"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// OrgExt is the second half of the org repository: contacts, messages, payments,
// approvals, mandates, negotiation, legal, agent telemetry, safety and budgets.
// Implemented by *Org alongside OrgRepo. Kept separate so small fakes only have
// to implement the core surface.
type OrgExt interface {
	// --- contacts ---
	CreateContact(ctx context.Context, c types.DebtorContact) (types.DebtorContact, error)
	GetContact(ctx context.Context, id types.ID) (types.DebtorContact, error)
	ListContacts(ctx context.Context, debtorID types.ID) ([]types.DebtorContact, error)
	UpdateContactVerification(ctx context.Context, id types.ID, v types.Verification, confidence float64, at time.Time) error
	SetPrimaryContact(ctx context.Context, debtorID, contactID types.ID) error

	// --- playbook ---
	GetPlaybook(ctx context.Context) (types.Playbook, error)
	SavePlaybook(ctx context.Context, p types.Playbook) (types.Playbook, error)

	// --- messages ---
	CreateMessage(ctx context.Context, m types.Message) (types.Message, error)
	GetMessage(ctx context.Context, id types.ID) (types.Message, error)
	UpdateMessageStatus(ctx context.Context, id types.ID, status string) error
	ListMessages(ctx context.Context, caseID types.ID, limit int) ([]types.Message, error)
	FindMessageByHeader(ctx context.Context, headerID string) (types.Message, error)
	CreateInboundClass(ctx context.Context, c types.InboundClass) (types.InboundClass, error)
	ListInboundClasses(ctx context.Context, messageID types.ID) ([]types.InboundClass, error)

	// --- unmatched inbound ---
	CreateUnmatchedInbound(ctx context.Context, u types.UnmatchedInbound) (types.UnmatchedInbound, error)
	ListUnmatchedInbound(ctx context.Context, limit int) ([]types.UnmatchedInbound, error)
	DeleteUnmatchedInbound(ctx context.Context, id string) error

	// --- outbox ---
	EnqueueOutbox(ctx context.Context, o types.OutboxItem) (types.OutboxItem, error)
	ListPendingOutbox(ctx context.Context, limit int) ([]types.OutboxItem, error)
	MarkOutbox(ctx context.Context, id types.ID, state string, at time.Time) error

	// --- payments ---
	CreatePayment(ctx context.Context, p types.Payment) (types.Payment, error)
	ListPayments(ctx context.Context, invoiceID types.ID) ([]types.Payment, error)
	UpdateInvoiceTotals(ctx context.Context, invoiceID types.ID, paidCents, writtenOffCents int64, status string) error
	AllocatePayment(ctx context.Context, a types.PaymentAllocation) error
	ListAllocations(ctx context.Context, paymentID types.ID) ([]types.PaymentAllocation, error)

	// --- approvals ---
	CreateApproval(ctx context.Context, a types.Approval) (types.Approval, error)
	GetApproval(ctx context.Context, id types.ID) (types.Approval, error)
	ListApprovals(ctx context.Context, f types.ApprovalFilter) ([]types.Approval, error)
	DecideApproval(ctx context.Context, id types.ID, state, decidedBy, note string, at time.Time) (types.Approval, error)
	PendingApprovalForCase(ctx context.Context, caseID types.ID) (types.Approval, error)

	// --- mandates ---
	CreateMandate(ctx context.Context, m types.Mandate) (types.Mandate, error)
	CurrentMandate(ctx context.Context, caseID types.ID, now time.Time) (types.Mandate, error)
	ListMandates(ctx context.Context, caseID types.ID) ([]types.Mandate, error)

	// --- promises to pay ---
	CreatePTP(ctx context.Context, p types.PTP) (types.PTP, error)
	UpdatePTPState(ctx context.Context, id types.ID, state string) error
	ListPTPs(ctx context.Context, caseID types.ID) ([]types.PTP, error)
	OpenPTP(ctx context.Context, caseID types.ID) (types.PTP, error)

	// --- settlements ---
	CreateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error)
	GetSettlement(ctx context.Context, id types.ID) (types.Settlement, error)
	UpdateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error)
	ListSettlements(ctx context.Context, caseID types.ID) ([]types.Settlement, error)
	CreateInstallment(ctx context.Context, i types.Installment) (types.Installment, error)
	ListInstallments(ctx context.Context, settlementID types.ID) ([]types.Installment, error)
	UpdateInstallmentState(ctx context.Context, id types.ID, state string, paymentID types.ID) error

	// --- disputes / escalation / legal ---
	CreateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error)
	GetDispute(ctx context.Context, id types.ID) (types.Dispute, error)
	UpdateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error)
	ListDisputes(ctx context.Context, caseID types.ID) ([]types.Dispute, error)
	CreateEscalation(ctx context.Context, e types.Escalation) (types.Escalation, error)
	ListEscalations(ctx context.Context, caseID types.ID) ([]types.Escalation, error)
	CreateLegalDoc(ctx context.Context, d types.LegalDoc) (types.LegalDoc, error)
	GetLegalDoc(ctx context.Context, id types.ID) (types.LegalDoc, error)
	ListLegalDocs(ctx context.Context, caseID types.ID) ([]types.LegalDoc, error)
	CreateBundle(ctx context.Context, b types.EvidenceBundle) (types.EvidenceBundle, error)
	ListBundles(ctx context.Context, caseID types.ID) ([]types.EvidenceBundle, error)
	CreateInvoiceEvidence(ctx context.Context, e types.InvoiceEvidence) (types.InvoiceEvidence, error)
	ListInvoiceEvidence(ctx context.Context, invoiceID types.ID) ([]types.InvoiceEvidence, error)
	CreateDebtorLink(ctx context.Context, l types.DebtorLink) (types.DebtorLink, error)
	ListDebtorLinks(ctx context.Context, debtorID types.ID) ([]types.DebtorLink, error)

	// --- agent telemetry ---
	CreateAgentRun(ctx context.Context, r types.AgentRun) (types.AgentRun, error)
	FinishAgentRun(ctx context.Context, id types.ID, outcome string, modelCalls int, costMicro int64, errMsg string, at time.Time) error
	ListAgentRuns(ctx context.Context, caseID types.ID, limit int) ([]types.AgentRun, error)
	RecordLLMCall(ctx context.Context, c types.LLMCall) (types.LLMCall, error)
	ListLLMCalls(ctx context.Context, caseID types.ID, limit int) ([]types.LLMCall, error)
	RecordLookupCall(ctx context.Context, c types.LookupCall) (types.LookupCall, error)
	ListLookupCalls(ctx context.Context, caseID types.ID) ([]types.LookupCall, error)
	GetLookupCache(ctx context.Context, inputHash string) (types.LookupCacheEntry, error)
	PutLookupCache(ctx context.Context, e types.LookupCacheEntry) error
	GetBudget(ctx context.Context, scope, ref string) (types.Budget, error)
	SetBudget(ctx context.Context, b types.Budget) error
	AddBudgetSpend(ctx context.Context, scope, ref string, micro int64) error

	// --- safety ---
	AddDNC(ctx context.Context, e types.DNCEntry) (types.DNCEntry, error)
	IsDNC(ctx context.Context, scope, valueNorm string) (bool, error)
	ListDNC(ctx context.Context, limit, offset int) ([]types.DNCEntry, error)
	RecordFirewallBlock(ctx context.Context, b types.FirewallBlock) error
	ListFirewallBlocks(ctx context.Context, limit int) ([]types.FirewallBlock, error)

	// --- webhooks ---
	EnqueueWebhook(ctx context.Context, w types.WebhookOut) (types.WebhookOut, error)
	ListPendingWebhooks(ctx context.Context, limit int) ([]types.WebhookOut, error)
	MarkWebhook(ctx context.Context, id types.ID, state string, attempts int) error

	// --- case maintenance ---
	UpdateCase(ctx context.Context, c types.Case) (types.Case, error)
	ListCasesDue(ctx context.Context, now time.Time, limit int) ([]types.Case, error)

	// --- reporting ---
	ComputeMetrics(ctx context.Context) (types.Metrics, error)
	AgingBuckets(ctx context.Context, now time.Time) ([]types.AgingBucket, error)

	// --- org settings (key/value) ---
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
	ListSettings(ctx context.Context) (map[string]string, error)
}

// FullOrg is everything an org database exposes.
type FullOrg interface {
	OrgRepo
	OrgExt
}

// AsExt returns the extended surface when the repo provides it.
func AsExt(r OrgRepo) (OrgExt, bool) {
	e, ok := r.(OrgExt)
	return e, ok
}
