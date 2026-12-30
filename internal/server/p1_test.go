package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- fake OrgExt (embedded in fakeOrg) ---

type fakeOrgExt struct {
	store.OrgExt // satisfy the rest of the contract; unused methods panic if called

	contacts   map[types.ID]types.DebtorContact
	contactSeq []types.ID

	messages   map[types.ID]types.Message
	messageSeq []types.ID

	outbox      []types.OutboxItem
	outboxByKey map[string]types.OutboxItem

	payments   map[types.ID]types.Payment
	paymentSeq []types.ID

	approvals   map[types.ID]types.Approval
	approvalSeq []types.ID

	playbook *types.Playbook
	settings map[string]string

	ptps         []types.PTP
	mandates     map[types.ID]types.Mandate
	mandateSeq   []types.ID
	settlements  []types.Settlement
	installments []types.Installment
	disputes     []types.Dispute
	legalDocs    []types.LegalDoc
	bundles      []types.EvidenceBundle

	agentRuns  []types.AgentRun
	llmCalls   []types.LLMCall
	dncEntries []types.DNCEntry

	unmatched    map[types.ID]types.UnmatchedInbound
	unmatchedSeq []types.ID

	audit []audit.Event
}

func newFakeOrgExt() *fakeOrgExt {
	return &fakeOrgExt{
		contacts:    map[types.ID]types.DebtorContact{},
		messages:    map[types.ID]types.Message{},
		outboxByKey: map[string]types.OutboxItem{},
		payments:    map[types.ID]types.Payment{},
		approvals:   map[types.ID]types.Approval{},
		mandates:    map[types.ID]types.Mandate{},
		settings:    map[string]string{},
		unmatched:   map[types.ID]types.UnmatchedInbound{},
	}
}

var _ store.OrgExt = (*fakeOrg)(nil)

// contacts

func (o *fakeOrgExt) CreateContact(ctx context.Context, c types.DebtorContact) (types.DebtorContact, error) {
	if c.ID == "" {
		c.ID = types.NewID("con")
	}
	o.contacts[c.ID] = c
	o.contactSeq = append(o.contactSeq, c.ID)
	return c, nil
}

func (o *fakeOrgExt) GetContact(ctx context.Context, id types.ID) (types.DebtorContact, error) {
	c, ok := o.contacts[id]
	if !ok {
		return types.DebtorContact{}, errFakeNotFound
	}
	return c, nil
}

func (o *fakeOrgExt) ListContacts(ctx context.Context, debtorID types.ID) ([]types.DebtorContact, error) {
	out := []types.DebtorContact{}
	for _, id := range o.contactSeq {
		c := o.contacts[id]
		if c.DebtorID == debtorID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (o *fakeOrgExt) UpdateContactVerification(ctx context.Context, id types.ID, v types.Verification, confidence float64, at time.Time) error {
	c, ok := o.contacts[id]
	if !ok {
		return errFakeNotFound
	}
	c.Verification = v
	c.Confidence = confidence
	if !at.IsZero() {
		at = at.UTC()
		c.VerifiedAt = &at
	}
	o.contacts[id] = c
	return nil
}

func (o *fakeOrgExt) SetPrimaryContact(ctx context.Context, debtorID, contactID types.ID) error {
	if _, ok := o.contacts[contactID]; !ok {
		return errFakeNotFound
	}
	for _, id := range o.contactSeq {
		c := o.contacts[id]
		if c.DebtorID == debtorID {
			c.IsPrimary = id == contactID
			o.contacts[id] = c
		}
	}
	return nil
}

// playbook

func (o *fakeOrgExt) GetPlaybook(ctx context.Context) (types.Playbook, error) {
	if o.playbook == nil {
		return types.Playbook{}, errFakeNotFound
	}
	return *o.playbook, nil
}

func (o *fakeOrgExt) SavePlaybook(ctx context.Context, p types.Playbook) (types.Playbook, error) {
	if p.ID == "" {
		p.ID = types.NewID("pb")
	}
	if p.Version <= 0 {
		p.Version = 1
	}
	if o.playbook != nil && p.Version <= o.playbook.Version {
		p.Version = o.playbook.Version + 1
	}
	cp := p
	o.playbook = &cp
	return p, nil
}

// messages

func (o *fakeOrgExt) CreateMessage(ctx context.Context, m types.Message) (types.Message, error) {
	if m.ID == "" {
		m.ID = types.NewID("msg")
	}
	o.messages[m.ID] = m
	o.messageSeq = append(o.messageSeq, m.ID)
	return m, nil
}

func (o *fakeOrgExt) GetMessage(ctx context.Context, id types.ID) (types.Message, error) {
	m, ok := o.messages[id]
	if !ok {
		return types.Message{}, errFakeNotFound
	}
	return m, nil
}

func (o *fakeOrgExt) UpdateMessageStatus(ctx context.Context, id types.ID, status string) error {
	m, ok := o.messages[id]
	if !ok {
		return errFakeNotFound
	}
	m.Status = status
	o.messages[id] = m
	return nil
}

func (o *fakeOrgExt) ListMessages(ctx context.Context, caseID types.ID, limit int) ([]types.Message, error) {
	out := []types.Message{}
	for _, id := range o.messageSeq {
		m := o.messages[id]
		if m.CaseID != caseID {
			continue
		}
		out = append(out, m)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (o *fakeOrgExt) FindMessageByHeader(ctx context.Context, headerID string) (types.Message, error) {
	for _, id := range o.messageSeq {
		if o.messages[id].MessageIDHeader == headerID {
			return o.messages[id], nil
		}
	}
	return types.Message{}, errFakeNotFound
}

func (o *fakeOrgExt) CreateInboundClass(ctx context.Context, c types.InboundClass) (types.InboundClass, error) {
	if c.ID == "" {
		c.ID = types.NewID("ic")
	}
	return c, nil
}

func (o *fakeOrgExt) ListInboundClasses(ctx context.Context, messageID types.ID) ([]types.InboundClass, error) {
	return []types.InboundClass{}, nil
}

func (o *fakeOrgExt) CreateUnmatchedInbound(ctx context.Context, u types.UnmatchedInbound) (types.UnmatchedInbound, error) {
	if u.ID == "" {
		u.ID = types.NewID("unm")
	}
	o.unmatched[u.ID] = u
	o.unmatchedSeq = append(o.unmatchedSeq, u.ID)
	return u, nil
}

func (o *fakeOrgExt) ListUnmatchedInbound(ctx context.Context, limit int) ([]types.UnmatchedInbound, error) {
	if limit <= 0 {
		limit = 50
	}
	out := []types.UnmatchedInbound{}
	for i := len(o.unmatchedSeq) - 1; i >= 0; i-- {
		out = append(out, o.unmatched[o.unmatchedSeq[i]])
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (o *fakeOrgExt) DeleteUnmatchedInbound(ctx context.Context, id string) error {
	uid := types.ID(id)
	if _, ok := o.unmatched[uid]; !ok {
		return errFakeNotFound
	}
	delete(o.unmatched, uid)
	for i, x := range o.unmatchedSeq {
		if x == uid {
			o.unmatchedSeq = append(o.unmatchedSeq[:i], o.unmatchedSeq[i+1:]...)
			break
		}
	}
	return nil
}

// outbox

func (o *fakeOrgExt) EnqueueOutbox(ctx context.Context, it types.OutboxItem) (types.OutboxItem, error) {
	if it.IdempotencyKey != "" {
		if existing, ok := o.outboxByKey[it.IdempotencyKey]; ok {
			return existing, nil
		}
	}
	if it.ID == "" {
		it.ID = types.NewID("out")
	}
	if it.State == "" {
		it.State = "pending"
	}
	o.outbox = append(o.outbox, it)
	if it.IdempotencyKey != "" {
		o.outboxByKey[it.IdempotencyKey] = it
	}
	return it, nil
}

func (o *fakeOrgExt) ListPendingOutbox(ctx context.Context, limit int) ([]types.OutboxItem, error) {
	out := []types.OutboxItem{}
	for _, it := range o.outbox {
		if it.State == "pending" || it.State == "" {
			out = append(out, it)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (o *fakeOrgExt) MarkOutbox(ctx context.Context, id types.ID, state string, at time.Time) error {
	for i := range o.outbox {
		if o.outbox[i].ID == id {
			o.outbox[i].State = state
			if state == "sent" && !at.IsZero() {
				t := at.UTC()
				o.outbox[i].SentAt = &t
			}
			return nil
		}
	}
	return errFakeNotFound
}

// payments

func (o *fakeOrgExt) CreatePayment(ctx context.Context, p types.Payment) (types.Payment, error) {
	if p.ID == "" {
		p.ID = types.NewID("pay")
	}
	o.payments[p.ID] = p
	o.paymentSeq = append(o.paymentSeq, p.ID)
	return p, nil
}

func (o *fakeOrgExt) ListPayments(ctx context.Context, invoiceID types.ID) ([]types.Payment, error) {
	out := []types.Payment{}
	for _, id := range o.paymentSeq {
		p := o.payments[id]
		if p.InvoiceID == invoiceID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (o *fakeOrgExt) UpdateInvoiceTotals(ctx context.Context, invoiceID types.ID, paidCents, writtenOffCents int64, status string) error {
	return nil
}

func (o *fakeOrgExt) AllocatePayment(ctx context.Context, a types.PaymentAllocation) error {
	return nil
}

func (o *fakeOrgExt) ListAllocations(ctx context.Context, paymentID types.ID) ([]types.PaymentAllocation, error) {
	return []types.PaymentAllocation{}, nil
}

// approvals

func (o *fakeOrgExt) CreateApproval(ctx context.Context, a types.Approval) (types.Approval, error) {
	if a.ID == "" {
		a.ID = types.NewID("appr")
	}
	if a.State == "" {
		a.State = "pending"
	}
	o.approvals[a.ID] = a
	o.approvalSeq = append(o.approvalSeq, a.ID)
	return a, nil
}

func (o *fakeOrgExt) GetApproval(ctx context.Context, id types.ID) (types.Approval, error) {
	a, ok := o.approvals[id]
	if !ok {
		return types.Approval{}, errFakeNotFound
	}
	return a, nil
}

func (o *fakeOrgExt) ListApprovals(ctx context.Context, f types.ApprovalFilter) ([]types.Approval, error) {
	out := []types.Approval{}
	for _, id := range o.approvalSeq {
		a := o.approvals[id]
		if f.CaseID != "" && a.CaseID != f.CaseID {
			continue
		}
		if f.State != "" && a.State != f.State {
			continue
		}
		out = append(out, a)
	}
	if f.Offset > 0 {
		if f.Offset >= len(out) {
			out = []types.Approval{}
		} else {
			out = out[f.Offset:]
		}
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (o *fakeOrgExt) DecideApproval(ctx context.Context, id types.ID, state, decidedBy, note string, at time.Time) (types.Approval, error) {
	a, ok := o.approvals[id]
	if !ok {
		return types.Approval{}, errFakeNotFound
	}
	if a.State != "pending" {
		return types.Approval{}, errors.New("approval is not pending")
	}
	a.State = state
	a.DecidedBy = decidedBy
	a.DecisionNote = note
	t := at.UTC()
	a.DecidedAt = &t
	o.approvals[id] = a
	return a, nil
}

func (o *fakeOrgExt) PendingApprovalForCase(ctx context.Context, caseID types.ID) (types.Approval, error) {
	for _, id := range o.approvalSeq {
		a := o.approvals[id]
		if a.CaseID == caseID && a.State == "pending" {
			return a, nil
		}
	}
	return types.Approval{}, errFakeNotFound
}

// mandates

func (o *fakeOrgExt) CreateMandate(ctx context.Context, m types.Mandate) (types.Mandate, error) {
	if m.ID == "" {
		m.ID = types.NewID("man")
	}
	if m.Version == 0 {
		maxV := 0
		for _, existing := range o.mandates {
			if existing.CaseID == m.CaseID && existing.Version > maxV {
				maxV = existing.Version
			}
		}
		m.Version = maxV + 1
	}
	o.mandates[m.ID] = m
	o.mandateSeq = append(o.mandateSeq, m.ID)
	return m, nil
}
func (o *fakeOrgExt) CurrentMandate(ctx context.Context, caseID types.ID, now time.Time) (types.Mandate, error) {
	var best types.Mandate
	found := false
	for _, id := range o.mandateSeq {
		m := o.mandates[id]
		if m.CaseID != caseID {
			continue
		}
		if m.ExpiresAt != nil && !m.ExpiresAt.After(now) {
			continue
		}
		if !found || m.Version > best.Version {
			best = m
			found = true
		}
	}
	if !found {
		return types.Mandate{}, errFakeNotFound
	}
	return best, nil
}
func (o *fakeOrgExt) ListMandates(ctx context.Context, caseID types.ID) ([]types.Mandate, error) {
	out := []types.Mandate{}
	for _, id := range o.mandateSeq {
		m := o.mandates[id]
		if m.CaseID == caseID {
			out = append(out, m)
		}
	}
	return out, nil
}

// ptps

func (o *fakeOrgExt) CreatePTP(ctx context.Context, p types.PTP) (types.PTP, error) {
	if p.ID == "" {
		p.ID = types.NewID("ptp")
	}
	if p.State == "" {
		p.State = "open"
	}
	o.ptps = append(o.ptps, p)
	return p, nil
}
func (o *fakeOrgExt) UpdatePTPState(ctx context.Context, id types.ID, state string) error {
	for i := range o.ptps {
		if o.ptps[i].ID == id {
			o.ptps[i].State = state
			return nil
		}
	}
	return errFakeNotFound
}
func (o *fakeOrgExt) ListPTPs(ctx context.Context, caseID types.ID) ([]types.PTP, error) {
	out := []types.PTP{}
	for _, p := range o.ptps {
		if p.CaseID == caseID {
			out = append(out, p)
		}
	}
	return out, nil
}
func (o *fakeOrgExt) OpenPTP(ctx context.Context, caseID types.ID) (types.PTP, error) {
	for _, p := range o.ptps {
		if p.CaseID == caseID && p.State == "open" {
			return p, nil
		}
	}
	return types.PTP{}, errFakeNotFound
}

// settlements / installments

func (o *fakeOrgExt) CreateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error) {
	if s.ID == "" {
		s.ID = types.NewID("set")
	}
	if s.Version == 0 {
		s.Version = 1
	}
	o.settlements = append(o.settlements, s)
	return s, nil
}
func (o *fakeOrgExt) GetSettlement(ctx context.Context, id types.ID) (types.Settlement, error) {
	for _, s := range o.settlements {
		if s.ID == id {
			return s, nil
		}
	}
	return types.Settlement{}, errFakeNotFound
}
func (o *fakeOrgExt) UpdateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error) {
	for i := range o.settlements {
		if o.settlements[i].ID == s.ID {
			o.settlements[i] = s
			return s, nil
		}
	}
	return types.Settlement{}, errFakeNotFound
}
func (o *fakeOrgExt) ListSettlements(ctx context.Context, caseID types.ID) ([]types.Settlement, error) {
	out := []types.Settlement{}
	for _, s := range o.settlements {
		if s.CaseID == caseID {
			out = append(out, s)
		}
	}
	return out, nil
}
func (o *fakeOrgExt) CreateInstallment(ctx context.Context, i types.Installment) (types.Installment, error) {
	if i.ID == "" {
		i.ID = types.NewID("inst")
	}
	if i.State == "" {
		i.State = "due"
	}
	o.installments = append(o.installments, i)
	return i, nil
}
func (o *fakeOrgExt) ListInstallments(ctx context.Context, settlementID types.ID) ([]types.Installment, error) {
	out := []types.Installment{}
	for _, i := range o.installments {
		if i.SettlementID == settlementID {
			out = append(out, i)
		}
	}
	return out, nil
}
func (o *fakeOrgExt) UpdateInstallmentState(ctx context.Context, id types.ID, state string, paymentID types.ID) error {
	return nil
}

// disputes / escalation / legal

func (o *fakeOrgExt) CreateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error) {
	if d.ID == "" {
		d.ID = types.NewID("disp")
	}
	if d.State == "" {
		d.State = "open"
	}
	o.disputes = append(o.disputes, d)
	return d, nil
}
func (o *fakeOrgExt) GetDispute(ctx context.Context, id types.ID) (types.Dispute, error) {
	for _, d := range o.disputes {
		if d.ID == id {
			return d, nil
		}
	}
	return types.Dispute{}, errFakeNotFound
}
func (o *fakeOrgExt) UpdateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error) {
	for i := range o.disputes {
		if o.disputes[i].ID == d.ID {
			o.disputes[i] = d
			return d, nil
		}
	}
	return types.Dispute{}, errFakeNotFound
}
func (o *fakeOrgExt) ListDisputes(ctx context.Context, caseID types.ID) ([]types.Dispute, error) {
	out := []types.Dispute{}
	for _, d := range o.disputes {
		if d.CaseID == caseID {
			out = append(out, d)
		}
	}
	return out, nil
}
func (o *fakeOrgExt) CreateEscalation(ctx context.Context, e types.Escalation) (types.Escalation, error) {
	if e.ID == "" {
		e.ID = types.NewID("esc")
	}
	return e, nil
}
func (o *fakeOrgExt) ListEscalations(ctx context.Context, caseID types.ID) ([]types.Escalation, error) {
	return []types.Escalation{}, nil
}
func (o *fakeOrgExt) CreateLegalDoc(ctx context.Context, d types.LegalDoc) (types.LegalDoc, error) {
	if d.ID == "" {
		d.ID = types.NewID("doc")
	}
	o.legalDocs = append(o.legalDocs, d)
	return d, nil
}
func (o *fakeOrgExt) GetLegalDoc(ctx context.Context, id types.ID) (types.LegalDoc, error) {
	for _, d := range o.legalDocs {
		if d.ID == id {
			return d, nil
		}
	}
	return types.LegalDoc{}, errFakeNotFound
}
func (o *fakeOrgExt) ListLegalDocs(ctx context.Context, caseID types.ID) ([]types.LegalDoc, error) {
	out := []types.LegalDoc{}
	for _, d := range o.legalDocs {
		if d.CaseID == caseID {
			out = append(out, d)
		}
	}
	return out, nil
}
func (o *fakeOrgExt) CreateBundle(ctx context.Context, b types.EvidenceBundle) (types.EvidenceBundle, error) {
	if b.ID == "" {
		b.ID = types.NewID("bun")
	}
	o.bundles = append(o.bundles, b)
	return b, nil
}
func (o *fakeOrgExt) ListBundles(ctx context.Context, caseID types.ID) ([]types.EvidenceBundle, error) {
	out := []types.EvidenceBundle{}
	for _, b := range o.bundles {
		if b.CaseID == caseID {
			out = append(out, b)
		}
	}
	return out, nil
}
func (o *fakeOrgExt) CreateInvoiceEvidence(ctx context.Context, e types.InvoiceEvidence) (types.InvoiceEvidence, error) {
	if e.ID == "" {
		e.ID = types.NewID("evd")
	}
	return e, nil
}
func (o *fakeOrgExt) ListInvoiceEvidence(ctx context.Context, invoiceID types.ID) ([]types.InvoiceEvidence, error) {
	return []types.InvoiceEvidence{}, nil
}
func (o *fakeOrgExt) CreateDebtorLink(ctx context.Context, l types.DebtorLink) (types.DebtorLink, error) {
	if l.ID == "" {
		l.ID = types.NewID("lnk")
	}
	return l, nil
}
func (o *fakeOrgExt) ListDebtorLinks(ctx context.Context, debtorID types.ID) ([]types.DebtorLink, error) {
	return []types.DebtorLink{}, nil
}

// agent telemetry

func (o *fakeOrgExt) CreateAgentRun(ctx context.Context, r types.AgentRun) (types.AgentRun, error) {
	if r.ID == "" {
		r.ID = types.NewID("run")
	}
	o.agentRuns = append(o.agentRuns, r)
	return r, nil
}
func (o *fakeOrgExt) FinishAgentRun(ctx context.Context, id types.ID, outcome string, modelCalls int, costMicro int64, errMsg string, at time.Time) error {
	for i := range o.agentRuns {
		if o.agentRuns[i].ID == id {
			o.agentRuns[i].Outcome = outcome
			o.agentRuns[i].ModelCalls = modelCalls
			o.agentRuns[i].CostMicro = costMicro
			o.agentRuns[i].Error = errMsg
			t := at.UTC()
			o.agentRuns[i].FinishedAt = &t
			return nil
		}
	}
	return errFakeNotFound
}
func (o *fakeOrgExt) ListAgentRuns(ctx context.Context, caseID types.ID, limit int) ([]types.AgentRun, error) {
	out := []types.AgentRun{}
	for _, r := range o.agentRuns {
		if r.CaseID == caseID {
			out = append(out, r)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (o *fakeOrgExt) RecordLLMCall(ctx context.Context, c types.LLMCall) (types.LLMCall, error) {
	if c.ID == "" {
		c.ID = types.NewID("llm")
	}
	o.llmCalls = append(o.llmCalls, c)
	return c, nil
}
func (o *fakeOrgExt) ListLLMCalls(ctx context.Context, caseID types.ID, limit int) ([]types.LLMCall, error) {
	out := []types.LLMCall{}
	for _, c := range o.llmCalls {
		if c.CaseID == caseID {
			out = append(out, c)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (o *fakeOrgExt) RecordLookupCall(ctx context.Context, c types.LookupCall) (types.LookupCall, error) {
	if c.ID == "" {
		c.ID = types.NewID("lk")
	}
	return c, nil
}
func (o *fakeOrgExt) ListLookupCalls(ctx context.Context, caseID types.ID) ([]types.LookupCall, error) {
	return []types.LookupCall{}, nil
}
func (o *fakeOrgExt) GetLookupCache(ctx context.Context, inputHash string) (types.LookupCacheEntry, error) {
	return types.LookupCacheEntry{}, errFakeNotFound
}
func (o *fakeOrgExt) PutLookupCache(ctx context.Context, e types.LookupCacheEntry) error { return nil }
func (o *fakeOrgExt) GetBudget(ctx context.Context, scope, ref string) (types.Budget, error) {
	return types.Budget{}, errFakeNotFound
}
func (o *fakeOrgExt) SetBudget(ctx context.Context, b types.Budget) error { return nil }
func (o *fakeOrgExt) AddBudgetSpend(ctx context.Context, scope, ref string, micro int64) error {
	return nil
}

// safety

func (o *fakeOrgExt) AddDNC(ctx context.Context, e types.DNCEntry) (types.DNCEntry, error) {
	if e.ID == "" {
		e.ID = types.NewID("dnc")
	}
	o.dncEntries = append(o.dncEntries, e)
	return e, nil
}
func (o *fakeOrgExt) IsDNC(ctx context.Context, scope, valueNorm string) (bool, error) {
	for _, e := range o.dncEntries {
		if e.Scope == scope && e.ValueNorm == valueNorm {
			return true, nil
		}
	}
	return false, nil
}
func (o *fakeOrgExt) ListDNC(ctx context.Context, limit, offset int) ([]types.DNCEntry, error) {
	out := []types.DNCEntry{}
	if offset < 0 {
		offset = 0
	}
	if offset >= len(o.dncEntries) {
		return out, nil
	}
	rest := o.dncEntries[offset:]
	if limit > 0 && len(rest) > limit {
		rest = rest[:limit]
	}
	out = append(out, rest...)
	return out, nil
}
func (o *fakeOrgExt) RecordFirewallBlock(ctx context.Context, b types.FirewallBlock) error {
	return nil
}
func (o *fakeOrgExt) ListFirewallBlocks(ctx context.Context, limit int) ([]types.FirewallBlock, error) {
	return []types.FirewallBlock{}, nil
}

// webhooks

func (o *fakeOrgExt) EnqueueWebhook(ctx context.Context, w types.WebhookOut) (types.WebhookOut, error) {
	if w.ID == "" {
		w.ID = types.NewID("wh")
	}
	return w, nil
}
func (o *fakeOrgExt) ListPendingWebhooks(ctx context.Context, limit int) ([]types.WebhookOut, error) {
	return []types.WebhookOut{}, nil
}
func (o *fakeOrgExt) MarkWebhook(ctx context.Context, id types.ID, state string, attempts int) error {
	return nil
}

// case maintenance / reporting

func (o *fakeOrgExt) UpdateCase(ctx context.Context, c types.Case) (types.Case, error) { return c, nil }
func (o *fakeOrgExt) ListCasesDue(ctx context.Context, now time.Time, limit int) ([]types.Case, error) {
	return []types.Case{}, nil
}
func (o *fakeOrgExt) ComputeMetrics(ctx context.Context) (types.Metrics, error) {
	return types.Metrics{}, nil
}
func (o *fakeOrgExt) AgingBuckets(ctx context.Context, now time.Time) ([]types.AgingBucket, error) {
	return []types.AgingBucket{}, nil
}

// settings

func (o *fakeOrgExt) GetSetting(ctx context.Context, key string) (string, error) {
	v, ok := o.settings[key]
	if !ok {
		return "", errFakeNotFound
	}
	return v, nil
}
func (o *fakeOrgExt) SetSetting(ctx context.Context, key, value string) error {
	o.settings[key] = value
	return nil
}
func (o *fakeOrgExt) ListSettings(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range o.settings {
		out[k] = v
	}
	return out, nil
}

// --- fake engine ---

type engineProcessCall struct {
	CaseID types.ID
	Actor  string
}

type engineImportCall struct {
	Body  string
	Actor string
}

type fakeEngine struct {
	mu sync.Mutex

	tickCalls  int
	tickReport engine.Report
	tickErr    error

	processCalls  []engineProcessCall
	processReport engine.Report
	processErr    error

	paymentCalls  []engine.PaymentInput
	paymentResult *engine.PaymentResult
	paymentErr    error

	importCalls  []engineImportCall
	importReport engine.ImportReport
	importErr    error

	paymentImportCalls  []engineImportCall
	paymentImportReport engine.PaymentImportReport
	paymentImportErr    error

	metrics    types.Metrics
	aging      []types.AgingBucket
	metricsErr error
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{
		tickReport:    engine.Report{Jobs: 1},
		processReport: engine.Report{Jobs: 1},
		importReport:  engine.ImportReport{Rows: 1, Created: 1},
		aging:         []types.AgingBucket{},
	}
}

var _ Engine = (*fakeEngine)(nil)

func (f *fakeEngine) Tick(ctx context.Context) (engine.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tickCalls++
	return f.tickReport, f.tickErr
}

func (f *fakeEngine) ProcessCase(ctx context.Context, caseID types.ID, actor string) (engine.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.processCalls = append(f.processCalls, engineProcessCall{CaseID: caseID, Actor: actor})
	return f.processReport, f.processErr
}

func (f *fakeEngine) RecordPayment(ctx context.Context, in engine.PaymentInput) (engine.PaymentResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paymentCalls = append(f.paymentCalls, in)
	if f.paymentErr != nil {
		return engine.PaymentResult{}, f.paymentErr
	}
	if f.paymentResult != nil {
		return *f.paymentResult, nil
	}
	return engine.PaymentResult{
		Payment: types.Payment{
			ID:          types.NewID("pay"),
			InvoiceID:   in.InvoiceID,
			AmountCents: in.AmountCents,
			PaidAt:      in.PaidAt,
			Method:      in.Method,
			Reference:   in.Reference,
			Source:      in.Source,
			MatchedBy:   in.MatchedBy,
			CreatedAt:   in.PaidAt,
		},
		Invoice: types.Invoice{ID: in.InvoiceID, PaidCents: in.AmountCents, Status: "paid"},
		Case:    types.Case{ID: in.CaseID, State: types.StatePaidOnTime},
	}, nil
}

func (f *fakeEngine) ImportInvoicesCSV(ctx context.Context, r io.Reader, actor string) (engine.ImportReport, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return engine.ImportReport{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.importCalls = append(f.importCalls, engineImportCall{Body: string(b), Actor: actor})
	if f.importErr != nil {
		return engine.ImportReport{}, f.importErr
	}
	return f.importReport, nil
}

func (f *fakeEngine) ImportPaymentsCSV(ctx context.Context, r io.Reader, actor string) (engine.PaymentImportReport, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return engine.PaymentImportReport{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paymentImportCalls = append(f.paymentImportCalls, engineImportCall{Body: string(b), Actor: actor})
	if f.paymentImportErr != nil {
		return engine.PaymentImportReport{}, f.paymentImportErr
	}
	return f.paymentImportReport, nil
}

func (f *fakeEngine) Metrics(ctx context.Context) (types.Metrics, []types.AgingBucket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.metricsErr != nil {
		return types.Metrics{}, nil, f.metricsErr
	}
	return f.metrics, f.aging, nil
}

// --- P1 test helpers ---

type p1Fixture struct {
	env     *testEnv
	owner   types.User
	org     types.Org
	cookie  *http.Cookie
	base    string
	debtor  string
	invoice string
	c       string
	repo    *fakeOrg
}

func newP1Fixture(t *testing.T) *p1Fixture {
	t.Helper()
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)

	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "Debtor Co"}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create debtor = %d body %s", rec.Code, rec.Body.String())
	}
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 10000, "due_date": "2026-01-01",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invoice = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	invID := body["invoice"].(map[string]any)["id"].(string)
	caseID := body["case"].(map[string]any)["id"].(string)
	repo, ok := e.fc.repos[org.ID]
	if !ok {
		t.Fatalf("missing fake repo for org %s", org.ID)
	}
	return &p1Fixture{
		env: e, owner: owner, org: org, cookie: cookie, base: base,
		debtor: debtorID, invoice: invID, c: caseID, repo: repo,
	}
}

func TestMetricsEndpoint(t *testing.T) {
	f := newP1Fixture(t)
	f.env.eng.metrics = types.Metrics{InvoicesTotal: 2, InvoicesOpen: 1, OutstandingCents: 5000}
	f.env.eng.aging = []types.AgingBucket{{Label: "1-30", MinDays: 1, MaxDays: 30, Count: 1, TotalCents: 5000}}

	rec := f.env.do(http.MethodGet, f.base+"/metrics", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	m := body["metrics"].(map[string]any)
	if m["invoices_total"].(float64) != 2 || m["outstanding_cents"].(float64) != 5000 {
		t.Fatalf("metrics = %v", m)
	}
	aging, ok := body["aging"].([]any)
	if !ok || len(aging) != 1 {
		t.Fatalf("aging = %v", body["aging"])
	}
	b := aging[0].(map[string]any)
	for _, k := range []string{"label", "min_days", "max_days", "count", "total_cents"} {
		if _, ok := b[k]; !ok {
			t.Fatalf("aging bucket missing %q: %v", k, b)
		}
	}
	if b["label"] != "1-30" || b["count"].(float64) != 1 || b["total_cents"].(float64) != 5000 {
		t.Fatalf("aging bucket = %v", b)
	}
}

func TestCaseDetailIncludesP1Arrays(t *testing.T) {
	f := newP1Fixture(t)
	ctx := context.Background()
	now := f.env.fc.now()

	if _, err := f.repo.CreateContact(ctx, types.DebtorContact{
		DebtorID: types.ID(f.debtor), Kind: types.ContactEmail, Value: "ap@debtor.test", Source: "manual", Verification: types.VerifUnchecked,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateMessage(ctx, types.Message{
		CaseID: types.ID(f.c), Direction: "outbound", Channel: "email", Subject: "Hello", BodyText: "Body", Status: "sent", At: now.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreatePayment(ctx, types.Payment{
		InvoiceID: types.ID(f.invoice), AmountCents: 1000, PaidAt: now, Method: "bank", Source: "manual", MatchedBy: "manual",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateApproval(ctx, types.Approval{CaseID: types.ID(f.c), Kind: "legal_doc_send", State: "pending"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreatePTP(ctx, types.PTP{CaseID: types.ID(f.c), AmountCents: 5000, State: "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateSettlement(ctx, types.Settlement{CaseID: types.ID(f.c), Kind: "lump", TotalCents: 4000, State: "proposed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateDispute(ctx, types.Dispute{CaseID: types.ID(f.c), Reason: "wrong amount", State: "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateLegalDoc(ctx, types.LegalDoc{CaseID: types.ID(f.c), Kind: "demand_letter"}); err != nil {
		t.Fatal(err)
	}

	rec := f.env.do(http.MethodGet, f.base+"/cases/"+f.c, nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get case = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	for _, k := range []string{
		"case", "invoice", "transitions", "messages", "contacts", "payments",
		"approvals", "ptps", "settlements", "disputes", "legal_docs",
	} {
		if _, ok := body[k]; !ok {
			t.Fatalf("detail missing key %q: %s", k, rec.Body.String())
		}
	}
	checkLen := func(key string, want int) {
		t.Helper()
		arr, ok := body[key].([]any)
		if !ok || len(arr) != want {
			t.Fatalf("%s = %v, want len %d", key, body[key], want)
		}
	}
	checkLen("messages", 1)
	checkLen("contacts", 1)
	checkLen("payments", 1)
	checkLen("approvals", 1)
	checkLen("ptps", 1)
	checkLen("settlements", 1)
	checkLen("disputes", 1)
	checkLen("legal_docs", 1)
	checkLen("transitions", 0)
}

func TestCaseDetailWithoutExtReturnsP0Shape(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)
	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "D"}, cookie, "")
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 1000, "due_date": "2026-01-01",
	}, cookie, "")
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	// Swap the repo for a P0-only wrapper (OrgRepo only, no OrgExt).
	repo := e.fc.repos[org.ID]
	e.fc.orgRepos = map[types.ID]store.OrgRepo{org.ID: p0OrgOnly{OrgRepo: repo}}

	rec = e.do(http.MethodGet, base+"/cases/"+caseID, nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get case = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	for _, k := range []string{"messages", "contacts", "payments", "approvals", "ptps", "settlements", "disputes", "legal_docs"} {
		arr, ok := body[k].([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("%s = %v, want empty array", k, body[k])
		}
	}
}

type p0OrgOnly struct{ store.OrgRepo }

func TestRecordPaymentEndpoint(t *testing.T) {
	f := newP1Fixture(t)
	now := f.env.fc.now()
	tr := &types.CaseTransition{ID: "tr_1", CaseID: types.ID(f.c), From: types.StateOpen, To: types.StatePaidOnTime, Event: types.EvPaymentFull, Actor: "system", At: now}
	f.env.eng.paymentResult = &engine.PaymentResult{
		Payment:    types.Payment{ID: "pay_1", InvoiceID: types.ID(f.invoice), AmountCents: 5000, PaidAt: now, Method: "bank", Reference: "TX-1"},
		Invoice:    types.Invoice{ID: types.ID(f.invoice), PaidCents: 5000, Status: "paid"},
		Case:       types.Case{ID: types.ID(f.c), State: types.StatePaidOnTime},
		Transition: tr,
	}

	rec := f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/payments", map[string]any{
		"amount_cents": 5000, "paid_at": "2026-01-01", "method": "bank", "reference": "TX-1",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("payment = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	for _, k := range []string{"payment", "invoice", "case", "transition"} {
		if _, ok := body[k]; !ok {
			t.Fatalf("payment response missing %q: %s", k, rec.Body.String())
		}
	}
	if body["payment"].(map[string]any)["id"] != "pay_1" {
		t.Fatalf("payment = %v", body["payment"])
	}
	if body["transition"].(map[string]any)["id"] != "tr_1" {
		t.Fatalf("transition = %v", body["transition"])
	}
	if len(f.env.eng.paymentCalls) != 1 {
		t.Fatalf("paymentCalls = %d", len(f.env.eng.paymentCalls))
	}
	in := f.env.eng.paymentCalls[0]
	if in.CaseID != types.ID(f.c) || in.InvoiceID != types.ID(f.invoice) || in.AmountCents != 5000 {
		t.Fatalf("input ids/amount = %+v", in)
	}
	wantPaid := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if !in.PaidAt.Equal(wantPaid) {
		t.Fatalf("paid_at = %v, want %v", in.PaidAt, wantPaid)
	}
	if in.Method != "bank" || in.Reference != "TX-1" || in.Source != "manual" || in.MatchedBy != "manual" {
		t.Fatalf("input fields = %+v", in)
	}
	if in.Actor != "human:"+string(f.owner.ID) {
		t.Fatalf("actor = %q", in.Actor)
	}

	// Missing paid_at defaults to server now.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/payments", map[string]any{"amount_cents": 100}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("payment default date = %d body %s", rec.Code, rec.Body.String())
	}
	if got := f.env.eng.paymentCalls[1].PaidAt; !got.Equal(now) {
		t.Fatalf("default paid_at = %v, want %v", got, now)
	}

	// Non-positive amount rejected.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/payments", map[string]any{"amount_cents": 0}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_amount" {
		t.Fatalf("invalid amount code = %q", code)
	}
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/payments", map[string]any{"amount_cents": 100, "paid_at": "nope"}, f.cookie, "")
	wantError(t, rec, http.StatusBadRequest)
}

func TestManualMessageCreatesOutbox(t *testing.T) {
	f := newP1Fixture(t)
	rec := f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/messages", map[string]any{
		"subject": "Reminder", "body": "Please pay", "contact_id": "con_x",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create message = %d body %s", rec.Code, rec.Body.String())
	}
	msg := decodeBody(t, rec)["message"].(map[string]any)
	id, _ := msg["id"].(string)
	if id == "" || msg["direction"] != "outbound" || msg["status"] != "queued" || msg["channel"] != "email" {
		t.Fatalf("message = %v", msg)
	}
	if msg["subject"] != "Reminder" || msg["body_text"] != "Please pay" || msg["case_id"] != f.c {
		t.Fatalf("message fields = %v", msg)
	}
	if msg["contact_id"] != "con_x" {
		t.Fatalf("contact_id = %v", msg["contact_id"])
	}
	if len(f.repo.outbox) != 1 {
		t.Fatalf("outbox len = %d", len(f.repo.outbox))
	}
	ob := f.repo.outbox[0]
	if ob.MessageID != types.ID(id) || ob.IdempotencyKey != "manual:"+id || ob.State != "pending" {
		t.Fatalf("outbox item = %+v", ob)
	}
	if len(f.repo.audit) != 1 {
		t.Fatalf("audit len = %d", len(f.repo.audit))
	}
	if f.repo.audit[0].Actor != "human:"+string(f.owner.ID) || f.repo.audit[0].CaseID != types.ID(f.c) {
		t.Fatalf("audit = %+v", f.repo.audit[0])
	}

	// GET messages lists it.
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/messages", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list messages = %d body %s", rec.Code, rec.Body.String())
	}
	msgs := decodeBody(t, rec)["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["id"] != id {
		t.Fatalf("messages = %v", msgs)
	}

	// Empty body rejected.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/messages", map[string]any{"subject": "x", "body": "  "}, f.cookie, "")
	wantError(t, rec, http.StatusBadRequest)
}

func TestContactsEndpoints(t *testing.T) {
	f := newP1Fixture(t)

	rec := f.env.do(http.MethodPost, f.base+"/debtors/"+f.debtor+"/contacts", map[string]any{
		"kind": "email", "value": "ap@debtor.test", "role": "AP", "is_primary": true,
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create contact = %d body %s", rec.Code, rec.Body.String())
	}
	contact := decodeBody(t, rec)["contact"].(map[string]any)
	id, _ := contact["id"].(string)
	if id == "" || contact["kind"] != "email" || contact["value"] != "ap@debtor.test" || contact["debtor_id"] != f.debtor {
		t.Fatalf("contact = %v", contact)
	}
	if contact["is_primary"] != true {
		t.Fatalf("is_primary = %v", contact["is_primary"])
	}
	rec = f.env.do(http.MethodGet, f.base+"/debtors/"+f.debtor+"/contacts", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list contacts = %d body %s", rec.Code, rec.Body.String())
	}
	contacts := decodeBody(t, rec)["contacts"].([]any)
	if len(contacts) != 1 || contacts[0].(map[string]any)["id"] != id {
		t.Fatalf("contacts = %v", contacts)
	}
	// Bad kind.
	rec = f.env.do(http.MethodPost, f.base+"/debtors/"+f.debtor+"/contacts", map[string]any{"kind": "fax", "value": "1"}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_kind" {
		t.Fatalf("bad kind code = %q", code)
	}
	// Unknown debtor 404.
	rec = f.env.do(http.MethodGet, f.base+"/debtors/deb_missing/contacts", nil, f.cookie, "")
	wantError(t, rec, http.StatusNotFound)
}

func TestPlaybookGetPut(t *testing.T) {
	f := newP1Fixture(t)

	rec := f.env.do(http.MethodGet, f.base+"/playbook", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get playbook = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	pb, ok := body["playbook"].(map[string]any)
	if !ok {
		t.Fatalf("playbook response = %s", rec.Body.String())
	}
	if pb["name"] != "Default" || pb["jurisdiction"] != "US" {
		t.Fatalf("default playbook = %v", pb)
	}
	if _, ok := body["pack_reviewed"].(bool); !ok {
		t.Fatalf("pack_reviewed missing/not bool: %v", body["pack_reviewed"])
	}

	edited := playbook.Default(nil)
	edited.Name = "Mine"
	edited.Tone = "friendly"
	edited.DailySendCap = 7
	rec = f.env.do(http.MethodPut, f.base+"/playbook", map[string]any{"playbook": edited}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put playbook = %d body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)["playbook"].(map[string]any)
	if got["tone"] != "friendly" || got["daily_send_cap"].(float64) != 7 || got["name"] != "Mine" {
		t.Fatalf("saved playbook = %v", got)
	}
	if f.repo.playbook == nil || len(f.repo.playbook.Body) == 0 {
		t.Fatalf("playbook not stored: %+v", f.repo.playbook)
	}

	rec = f.env.do(http.MethodGet, f.base+"/playbook", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get saved playbook = %d, body %s", rec.Code, rec.Body.String())
	}
	pb = decodeBody(t, rec)["playbook"].(map[string]any)
	if pb["tone"] != "friendly" || pb["daily_send_cap"].(float64) != 7 {
		t.Fatalf("roundtrip playbook = %v", pb)
	}

	// Validation error.
	bad := map[string]any{
		"name": "Bad", "jurisdiction": "US", "tone": "loud", "default_autonomy": "approve_sensitive", "daily_send_cap": 5,
	}
	rec = f.env.do(http.MethodPut, f.base+"/playbook", map[string]any{"playbook": bad}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_playbook" {
		t.Fatalf("invalid playbook code = %q", code)
	}
}

func TestSettingsGetPut(t *testing.T) {
	f := newP1Fixture(t)

	rec := f.env.do(http.MethodGet, f.base+"/settings", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get settings = %d body %s", rec.Code, rec.Body.String())
	}
	settings := decodeBody(t, rec)["settings"].(map[string]any)
	if len(settings) != 0 {
		t.Fatalf("initial settings = %v", settings)
	}

	rec = f.env.do(http.MethodPut, f.base+"/settings", map[string]string{
		"org_name": "Acme LLC", "reply_domain": "acme.test",
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put settings = %d body %s", rec.Code, rec.Body.String())
	}
	settings = decodeBody(t, rec)["settings"].(map[string]any)
	if settings["org_name"] != "Acme LLC" || settings["reply_domain"] != "acme.test" {
		t.Fatalf("put settings response = %v", settings)
	}

	rec = f.env.do(http.MethodGet, f.base+"/settings", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get settings after put = %d", rec.Code)
	}
	settings = decodeBody(t, rec)["settings"].(map[string]any)
	if settings["org_name"] != "Acme LLC" || settings["reply_domain"] != "acme.test" {
		t.Fatalf("stored settings = %v", settings)
	}
}

func TestImportInvoicesCSVPassthrough(t *testing.T) {
	f := newP1Fixture(t)
	f.env.eng.importReport = engine.ImportReport{Rows: 2, Created: 2}
	const csv = "number,debtor_name,amount,due_date\nINV-2,D Co,12.34,2026-02-01\nINV-3,E Co,99.00,2026-02-01\n"

	req := httptest.NewRequest(http.MethodPost, f.base+"/import/invoices", strings.NewReader(csv))
	req.Header.Set("Content-Type", "text/csv; charset=utf-8")
	req.AddCookie(f.cookie)
	rec := httptest.NewRecorder()
	f.env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d body %s", rec.Code, rec.Body.String())
	}
	report := decodeBody(t, rec)["report"].(map[string]any)
	if report["rows"].(float64) != 2 || report["created"].(float64) != 2 {
		t.Fatalf("report = %v", report)
	}
	if len(f.env.eng.importCalls) != 1 {
		t.Fatalf("importCalls = %d", len(f.env.eng.importCalls))
	}
	call := f.env.eng.importCalls[0]
	if call.Body != csv {
		t.Fatalf("import body = %q, want %q", call.Body, csv)
	}
	if call.Actor != "human:"+string(f.owner.ID) {
		t.Fatalf("import actor = %q", call.Actor)
	}

	// Wrong content type.
	req = httptest.NewRequest(http.MethodPost, f.base+"/import/invoices", strings.NewReader(csv))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(f.cookie)
	rec = httptest.NewRecorder()
	f.env.h.ServeHTTP(rec, req)
	if code := wantError(t, rec, http.StatusUnsupportedMediaType); code != "unsupported_media_type" {
		t.Fatalf("content type error = %q", code)
	}
}

func TestEngineTickAndNilEngine(t *testing.T) {
	f := newP1Fixture(t)
	f.env.eng.tickReport = engine.Report{Jobs: 3, Sent: 2}
	rec := f.env.do(http.MethodPost, f.base+"/engine/tick", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tick = %d body %s", rec.Code, rec.Body.String())
	}
	report := decodeBody(t, rec)["report"].(map[string]any)
	if report["jobs"].(float64) != 3 || report["sent"].(float64) != 2 {
		t.Fatalf("tick report = %v", report)
	}
	if f.env.eng.tickCalls != 1 {
		t.Fatalf("tickCalls = %d", f.env.eng.tickCalls)
	}

	// Case run uses ProcessCase with human actor.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/run", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("case run = %d body %s", rec.Code, rec.Body.String())
	}
	if len(f.env.eng.processCalls) != 1 || f.env.eng.processCalls[0].CaseID != types.ID(f.c) ||
		f.env.eng.processCalls[0].Actor != "human:"+string(f.owner.ID) {
		t.Fatalf("processCalls = %+v", f.env.eng.processCalls)
	}

	// Nil engine => 503 engine_unavailable on engine-backed endpoints.
	e := newTestEnvNoEngine(t)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)
	rec = e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "D"}, cookie, "")
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 1000, "due_date": "2026-01-01",
	}, cookie, "")
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, base + "/engine/tick", nil},
		{http.MethodGet, base + "/metrics", nil},
		{http.MethodPost, base + "/cases/" + caseID + "/run", nil},
		{http.MethodPost, base + "/cases/" + caseID + "/payments", map[string]any{"amount_cents": 100}},
	} {
		rec = e.do(tc.method, tc.path, tc.body, cookie, "")
		if code := wantError(t, rec, http.StatusServiceUnavailable); code != "engine_unavailable" {
			t.Fatalf("%s %s code = %q", tc.method, tc.path, code)
		}
	}
}

func TestApprovalsListAndDecide(t *testing.T) {
	f := newP1Fixture(t)
	ctx := context.Background()
	a1, err := f.repo.CreateApproval(ctx, types.Approval{CaseID: types.ID(f.c), Kind: "settlement_outside_mandate", State: "pending"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateApproval(ctx, types.Approval{CaseID: types.ID(f.c), Kind: "write_off", State: "approved"}); err != nil {
		t.Fatal(err)
	}

	rec := f.env.do(http.MethodGet, f.base+"/approvals?state=pending", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list approvals = %d body %s", rec.Code, rec.Body.String())
	}
	list := decodeBody(t, rec)["approvals"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != string(a1.ID) {
		t.Fatalf("pending approvals = %v", list)
	}

	rec = f.env.do(http.MethodPost, f.base+"/approvals/"+string(a1.ID)+"/decide", map[string]any{
		"state": "approved", "note": "ok",
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("decide = %d body %s", rec.Code, rec.Body.String())
	}
	got := decodeBody(t, rec)["approval"].(map[string]any)
	if got["state"] != "approved" || got["decided_by"] != "human:"+string(f.owner.ID) || got["decision_note"] != "ok" {
		t.Fatalf("decided approval = %v", got)
	}

	rec = f.env.do(http.MethodPost, f.base+"/approvals/"+string(a1.ID)+"/decide", map[string]any{"state": "refused"}, f.cookie, "")
	if code := wantError(t, rec, http.StatusConflict); code != "already_decided" {
		t.Fatalf("already decided code = %q", code)
	}

	rec = f.env.do(http.MethodPost, f.base+"/approvals/"+string(a1.ID)+"/decide", map[string]any{"state": "maybe"}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_state" {
		t.Fatalf("invalid state code = %q", code)
	}
	rec = f.env.do(http.MethodPost, f.base+"/approvals/appr_missing/decide", map[string]any{"state": "approved"}, f.cookie, "")
	wantError(t, rec, http.StatusNotFound)
}

func TestCaseTimeline(t *testing.T) {
	f := newP1Fixture(t)
	ctx := context.Background()
	t0 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t0.Add(2 * time.Hour)

	if _, err := f.repo.RecordTransition(ctx, types.CaseTransition{
		ID: "tr_1", CaseID: types.ID(f.c), From: types.StateOpen, To: types.StatePastDue, Event: types.EvDueDatePassed,
		Actor: "system", At: t1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateMessage(ctx, types.Message{
		ID: "msg_1", CaseID: types.ID(f.c), Direction: "outbound", Channel: "email", Subject: "Late", BodyText: "pay", Status: "sent", At: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateMessage(ctx, types.Message{
		ID: "msg_2", CaseID: types.ID(f.c), Direction: "inbound", Channel: "email", Subject: "Re", BodyText: "ok", Status: "received", At: t2,
	}); err != nil {
		t.Fatal(err)
	}

	rec := f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/timeline", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("timeline = %d body %s", rec.Code, rec.Body.String())
	}
	items := decodeBody(t, rec)["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("timeline len = %d: %v", len(items), items)
	}
	wantKinds := []string{"message", "transition", "message"}
	wantIDs := []string{"msg_1", "tr_1", "msg_2"}
	for i, it := range items {
		m := it.(map[string]any)
		if m["kind"] != wantKinds[i] {
			t.Fatalf("item %d kind = %v, want %s", i, m["kind"], wantKinds[i])
		}
		if m["id"] != wantIDs[i] {
			t.Fatalf("item %d id = %v, want %s", i, m["id"], wantIDs[i])
		}
		if _, ok := m["at"]; !ok {
			t.Fatalf("item %d missing at: %v", i, m)
		}
	}
}

func TestP1RoleEnforcement(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	viewer := e.seedUser("viewer@example.com")
	approver := e.seedUser("approver@example.com")
	org := e.seedOrg("Acme", owner)
	ctx := context.Background()
	if err := e.fc.AddMembership(ctx, org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if err := e.fc.AddMembership(ctx, org.ID, approver.ID, types.RoleApprover); err != nil {
		t.Fatal(err)
	}
	ownerCookie := e.login("owner@example.com")
	viewerCookie := e.login("viewer@example.com")
	approverCookie := e.login("approver@example.com")
	base := "/api/orgs/" + string(org.ID)

	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "D"}, ownerCookie, "")
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 1000, "due_date": "2026-01-01",
	}, ownerCookie, "")
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	// Viewer read-only endpoints succeed.
	for _, path := range []string{
		base + "/metrics",
		base + "/cases/" + caseID,
		base + "/cases/" + caseID + "/messages",
		base + "/cases/" + caseID + "/timeline",
		base + "/debtors/" + debtorID + "/contacts",
		base + "/playbook",
		base + "/settings",
		base + "/approvals",
	} {
		rec = e.do(http.MethodGet, path, nil, viewerCookie, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("viewer GET %s = %d body %s", path, rec.Code, rec.Body.String())
		}
	}

	// Viewer cannot write any P1 endpoint.
	writes := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, base + "/cases/" + caseID + "/payments", map[string]any{"amount_cents": 100}},
		{http.MethodPost, base + "/cases/" + caseID + "/messages", map[string]any{"subject": "s", "body": "b"}},
		{http.MethodPost, base + "/cases/" + caseID + "/run", nil},
		{http.MethodPost, base + "/debtors/" + debtorID + "/contacts", map[string]any{"kind": "email", "value": "x@y.test"}},
		{http.MethodPut, base + "/playbook", map[string]any{"playbook": playbook.Default(nil)}},
		{http.MethodPut, base + "/settings", map[string]string{"k": "v"}},
		{http.MethodPost, base + "/import/invoices", map[string]any{}},
		{http.MethodPost, base + "/engine/tick", nil},
		{http.MethodPost, base + "/approvals/appr_x/decide", map[string]any{"state": "approved"}},
	}
	for _, w := range writes {
		rec = e.do(w.method, w.path, w.body, viewerCookie, "")
		if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
			t.Fatalf("viewer %s %s code = %q", w.method, w.path, code)
		}
	}

	// Approver can perform P1 writes.
	rec = e.do(http.MethodPost, base+"/debtors/"+debtorID+"/contacts", map[string]any{"kind": "email", "value": "ap@d.test"}, approverCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("approver create contact = %d body %s", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodPost, base+"/cases/"+caseID+"/payments", map[string]any{"amount_cents": 500}, approverCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("approver payment = %d body %s", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodPut, base+"/settings", map[string]string{"k": "v"}, approverCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("approver settings = %d body %s", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodPut, base+"/playbook", map[string]any{"playbook": playbook.Default(nil)}, approverCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("approver playbook = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestP1OrgIsolation404(t *testing.T) {
	e := newTestEnv(t, true)
	u1 := e.seedUser("a@example.com")
	u2 := e.seedUser("b@example.com")
	orgA := e.seedOrg("Org A", u1)
	_ = e.seedOrg("Org B", u2)
	c1 := e.login("a@example.com")
	c2 := e.login("b@example.com")
	baseA := "/api/orgs/" + string(orgA.ID)

	rec := e.do(http.MethodPost, baseA+"/debtors", map[string]any{"kind": "business", "name": "D"}, c1, "")
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, baseA+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 1000, "due_date": "2026-01-01",
	}, c1, "")
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	reqs := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, baseA + "/metrics", nil},
		{http.MethodGet, baseA + "/cases/" + caseID, nil},
		{http.MethodGet, baseA + "/cases/" + caseID + "/messages", nil},
		{http.MethodGet, baseA + "/cases/" + caseID + "/timeline", nil},
		{http.MethodPost, baseA + "/cases/" + caseID + "/payments", map[string]any{"amount_cents": 100}},
		{http.MethodPost, baseA + "/cases/" + caseID + "/run", nil},
		{http.MethodGet, baseA + "/debtors/" + debtorID + "/contacts", nil},
		{http.MethodGet, baseA + "/playbook", nil},
		{http.MethodPut, baseA + "/playbook", map[string]any{"playbook": playbook.Default(nil)}},
		{http.MethodGet, baseA + "/settings", nil},
		{http.MethodPut, baseA + "/settings", map[string]string{"k": "v"}},
		{http.MethodGet, baseA + "/approvals", nil},
		{http.MethodPost, baseA + "/engine/tick", nil},
		{http.MethodPost, baseA + "/import/invoices", nil},
	}
	for _, rq := range reqs {
		rec = e.do(rq.method, rq.path, rq.body, c2, "")
		wantError(t, rec, http.StatusNotFound)
	}
}
