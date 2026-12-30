package engine

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

type fakeRepo struct {
	store.FullOrg

	now      time.Time
	playbook types.Playbook

	debtors   map[types.ID]types.Debtor
	invoices  map[types.ID]types.Invoice
	cases     map[types.ID]types.Case
	contacts  map[types.ID][]types.DebtorContact // debtor id -> contacts
	trans     []types.CaseTransition
	messages  map[types.ID]types.Message
	msgOrder  []types.ID
	outbox    map[types.ID]types.OutboxItem
	obxOrder  []types.ID
	obxByKey  map[string]types.ID
	payments  map[types.ID]types.Payment
	allocs    []types.PaymentAllocation
	approvals map[types.ID]types.Approval
	aprByKey  map[string]types.ID
	ptps      map[types.ID]types.PTP
	classes   []types.InboundClass
	unmatched []types.UnmatchedInbound
	dnc       []types.DNCEntry
	jobs      map[types.ID]types.Job
	jobOrder  []types.ID
	jobByKey  map[string]types.ID
	metrics   types.Metrics
	buckets   []types.AgingBucket
	settings  map[string]string
	webhooks  map[types.ID]types.WebhookOut
	whOrder   []types.ID
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		debtors:   map[types.ID]types.Debtor{},
		invoices:  map[types.ID]types.Invoice{},
		cases:     map[types.ID]types.Case{},
		contacts:  map[types.ID][]types.DebtorContact{},
		messages:  map[types.ID]types.Message{},
		outbox:    map[types.ID]types.OutboxItem{},
		obxByKey:  map[string]types.ID{},
		payments:  map[types.ID]types.Payment{},
		approvals: map[types.ID]types.Approval{},
		aprByKey:  map[string]types.ID{},
		ptps:      map[types.ID]types.PTP{},
		jobs:      map[types.ID]types.Job{},
		jobByKey:  map[string]types.ID{},
		settings:  map[string]string{},
		webhooks:  map[types.ID]types.WebhookOut{},
	}
}

func pbRow(t *testing.T, pb playbook.Playbook) types.Playbook {
	t.Helper()
	body, err := json.Marshal(pb)
	if err != nil {
		t.Fatal(err)
	}
	return types.Playbook{ID: types.NewID("pb"), Name: pb.Name, Version: 1, IsDefault: true, Body: body}
}

func newTestEngine(t *testing.T, now time.Time, pb playbook.Playbook) (*Engine, *fakeRepo, *mail.FakeMail) {
	t.Helper()
	f := newFakeRepo()
	f.now = now
	f.playbook = pbRow(t, pb)
	fm := mail.NewFakeMail()
	e := New(Config{
		Repo:        f,
		Mail:        fm,
		Inbound:     fm,
		Now:         func() time.Time { return now },
		FromAddress: "billing@acme.test",
		ReplyDomain: "mail.acme.test",
		OrgName:     "Acme Supply",
	})
	return e, f, fm
}

func seedCase(f *fakeRepo, caseID, invoiceID, debtorID, contactID types.ID, state types.CaseState, rung int, amount int64, due types.Date, email string) types.Case {
	debtor := types.Debtor{ID: debtorID, Kind: types.DebtorBusiness, Name: "Acme Debtor", LegalName: "Acme Debtor", CreatedAt: f.now}
	f.debtors[debtorID] = debtor
	if email != "" {
		ct := types.DebtorContact{
			ID:           contactID,
			DebtorID:     debtorID,
			Kind:         types.ContactEmail,
			Value:        email,
			Role:         "billing",
			Verification: types.VerifValid,
			IsPrimary:    true,
			CreatedAt:    f.now,
		}
		f.contacts[debtorID] = append(f.contacts[debtorID], ct)
	}
	inv := types.Invoice{
		ID:          invoiceID,
		Number:      "INV-1",
		DebtorID:    debtorID,
		AmountCents: amount,
		Currency:    "USD",
		IssueDate:   types.DateOf(f.now.AddDate(0, 0, -30)),
		DueDate:     due,
		Status:      "open",
		CreatedAt:   f.now,
	}
	f.invoices[invoiceID] = inv
	c := types.Case{
		ID:        caseID,
		InvoiceID: invoiceID,
		DebtorID:  debtorID,
		State:     state,
		Rung:      rung,
		Autonomy:  types.AutonomyApproveSensitive,
		OpenedAt:  f.now.AddDate(0, 0, -30),
	}
	f.cases[caseID] = c
	return c
}

func (f *fakeRepo) CreateDebtor(ctx context.Context, d types.Debtor) (types.Debtor, error) {
	if d.ID == "" {
		d.ID = types.NewID("deb")
	}
	f.debtors[d.ID] = d
	return d, nil
}
func (f *fakeRepo) GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error) {
	d, ok := f.debtors[id]
	if !ok {
		return types.Debtor{}, errors.New("debtor not found")
	}
	return d, nil
}
func (f *fakeRepo) ListDebtors(ctx context.Context, limit, offset int) ([]types.Debtor, error) {
	out := make([]types.Debtor, 0, len(f.debtors))
	for _, d := range f.debtors {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if offset < len(out) {
		out = out[offset:]
	} else {
		out = nil
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (f *fakeRepo) CreateInvoice(ctx context.Context, inv types.Invoice) (types.Invoice, error) {
	if inv.ID == "" {
		inv.ID = types.NewID("inv")
	}
	f.invoices[inv.ID] = inv
	return inv, nil
}
func (f *fakeRepo) GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error) {
	inv, ok := f.invoices[id]
	if !ok {
		return types.Invoice{}, errors.New("invoice not found")
	}
	return inv, nil
}
func (f *fakeRepo) ListInvoices(ctx context.Context, limit, offset int) ([]types.Invoice, error) {
	out := make([]types.Invoice, 0, len(f.invoices))
	for _, inv := range f.invoices {
		out = append(out, inv)
	}
	return out, nil
}
func (f *fakeRepo) CreateCase(ctx context.Context, c types.Case) (types.Case, error) {
	if c.ID == "" {
		c.ID = types.NewID("case")
	}
	f.cases[c.ID] = c
	return c, nil
}
func (f *fakeRepo) GetCase(ctx context.Context, id types.ID) (types.Case, error) {
	c, ok := f.cases[id]
	if !ok {
		return types.Case{}, errors.New("case not found")
	}
	return c, nil
}
func (f *fakeRepo) ListCases(ctx context.Context, filter types.CaseFilter) ([]types.Case, error) {
	out := make([]types.Case, 0, len(f.cases))
	for _, c := range f.cases {
		if len(filter.States) > 0 {
			found := false
			for _, s := range filter.States {
				if c.State == s {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if filter.Offset < len(out) && filter.Offset > 0 {
		out = out[filter.Offset:]
	}
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}
func (f *fakeRepo) RecordTransition(ctx context.Context, tr types.CaseTransition) (types.Case, error) {
	if tr.ID == "" {
		tr.ID = types.NewID("tr")
	}
	c, ok := f.cases[tr.CaseID]
	if !ok {
		return types.Case{}, errors.New("case not found")
	}
	if tr.EvidenceIDs == nil {
		tr.EvidenceIDs = []types.ID{}
	}
	if tr.At.IsZero() {
		tr.At = f.now
	}
	f.trans = append(f.trans, tr)
	c.State = tr.To
	if tr.To.Terminal() {
		at := tr.At
		c.ClosedAt = &at
		c.CloseReason = tr.Reason
	}
	f.cases[tr.CaseID] = c
	return c, nil
}
func (f *fakeRepo) ListTransitions(ctx context.Context, caseID types.ID) ([]types.CaseTransition, error) {
	var out []types.CaseTransition
	for _, tr := range f.trans {
		if tr.CaseID == caseID {
			out = append(out, tr)
		}
	}
	return out, nil
}
func (f *fakeRepo) UpdateCase(ctx context.Context, c types.Case) (types.Case, error) {
	f.cases[c.ID] = c
	return c, nil
}
func (f *fakeRepo) ListCasesDue(ctx context.Context, now time.Time, limit int) ([]types.Case, error) {
	return nil, nil
}
func (f *fakeRepo) GetPlaybook(ctx context.Context) (types.Playbook, error) {
	return f.playbook, nil
}
func (f *fakeRepo) CreateContact(ctx context.Context, c types.DebtorContact) (types.DebtorContact, error) {
	if c.ID == "" {
		c.ID = types.NewID("ct")
	}
	f.contacts[c.DebtorID] = append(f.contacts[c.DebtorID], c)
	return c, nil
}
func (f *fakeRepo) GetContact(ctx context.Context, id types.ID) (types.DebtorContact, error) {
	for _, list := range f.contacts {
		for _, c := range list {
			if c.ID == id {
				return c, nil
			}
		}
	}
	return types.DebtorContact{}, errors.New("contact not found")
}
func (f *fakeRepo) ListContacts(ctx context.Context, debtorID types.ID) ([]types.DebtorContact, error) {
	list := f.contacts[debtorID]
	out := make([]types.DebtorContact, len(list))
	copy(out, list)
	return out, nil
}
func (f *fakeRepo) CreateMessage(ctx context.Context, m types.Message) (types.Message, error) {
	if m.ID == "" {
		m.ID = types.NewID("msg")
	}
	if m.EvidenceIDs == nil {
		m.EvidenceIDs = []types.ID{}
	}
	f.messages[m.ID] = m
	f.msgOrder = append(f.msgOrder, m.ID)
	return m, nil
}
func (f *fakeRepo) GetMessage(ctx context.Context, id types.ID) (types.Message, error) {
	m, ok := f.messages[id]
	if !ok {
		return types.Message{}, errors.New("message not found")
	}
	return m, nil
}
func (f *fakeRepo) UpdateMessageStatus(ctx context.Context, id types.ID, status string) error {
	m, ok := f.messages[id]
	if !ok {
		return errors.New("message not found")
	}
	m.Status = status
	f.messages[id] = m
	return nil
}
func (f *fakeRepo) ListMessages(ctx context.Context, caseID types.ID, limit int) ([]types.Message, error) {
	var out []types.Message
	for _, id := range f.msgOrder {
		m := f.messages[id]
		if m.CaseID == caseID {
			out = append(out, m)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (f *fakeRepo) FindMessageByHeader(ctx context.Context, headerID string) (types.Message, error) {
	for _, id := range f.msgOrder {
		m := f.messages[id]
		if strings.TrimSpace(m.MessageIDHeader) == strings.TrimSpace(headerID) {
			return m, nil
		}
	}
	return types.Message{}, errors.New("message header not found")
}
func (f *fakeRepo) CreateInboundClass(ctx context.Context, c types.InboundClass) (types.InboundClass, error) {
	if c.ID == "" {
		c.ID = types.NewID("ic")
	}
	f.classes = append(f.classes, c)
	return c, nil
}
func (f *fakeRepo) CreateUnmatchedInbound(ctx context.Context, u types.UnmatchedInbound) (types.UnmatchedInbound, error) {
	if u.ID == "" {
		u.ID = types.NewID("unm")
	}
	f.unmatched = append(f.unmatched, u)
	return u, nil
}
func (f *fakeRepo) ListUnmatchedInbound(ctx context.Context, limit int) ([]types.UnmatchedInbound, error) {
	out := append([]types.UnmatchedInbound(nil), f.unmatched...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (f *fakeRepo) DeleteUnmatchedInbound(ctx context.Context, id string) error {
	for i, u := range f.unmatched {
		if string(u.ID) == id {
			f.unmatched = append(f.unmatched[:i], f.unmatched[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}
func (f *fakeRepo) EnqueueOutbox(ctx context.Context, o types.OutboxItem) (types.OutboxItem, error) {
	if o.IdempotencyKey != "" {
		if id, ok := f.obxByKey[o.IdempotencyKey]; ok {
			return f.outbox[id], nil
		}
	}
	if o.ID == "" {
		o.ID = types.NewID("obx")
	}
	f.outbox[o.ID] = o
	f.obxOrder = append(f.obxOrder, o.ID)
	if o.IdempotencyKey != "" {
		f.obxByKey[o.IdempotencyKey] = o.ID
	}
	return o, nil
}
func (f *fakeRepo) ListPendingOutbox(ctx context.Context, limit int) ([]types.OutboxItem, error) {
	var out []types.OutboxItem
	for _, id := range f.obxOrder {
		o := f.outbox[id]
		if o.State == "pending" {
			out = append(out, o)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (f *fakeRepo) MarkOutbox(ctx context.Context, id types.ID, state string, at time.Time) error {
	o, ok := f.outbox[id]
	if !ok {
		return errors.New("outbox not found")
	}
	o.State = state
	if state == "sent" {
		t := at
		o.SentAt = &t
	}
	f.outbox[id] = o
	return nil
}
func (f *fakeRepo) CreatePayment(ctx context.Context, p types.Payment) (types.Payment, error) {
	if p.ID == "" {
		p.ID = types.NewID("pay")
	}
	f.payments[p.ID] = p
	return p, nil
}
func (f *fakeRepo) AllocatePayment(ctx context.Context, a types.PaymentAllocation) error {
	f.allocs = append(f.allocs, a)
	return nil
}
func (f *fakeRepo) UpdateInvoiceTotals(ctx context.Context, invoiceID types.ID, paidCents, writtenOffCents int64, status string) error {
	inv, ok := f.invoices[invoiceID]
	if !ok {
		return errors.New("invoice not found")
	}
	inv.PaidCents = paidCents
	inv.WrittenOffCents = writtenOffCents
	inv.Status = status
	f.invoices[invoiceID] = inv
	return nil
}
func (f *fakeRepo) ListSettlements(ctx context.Context, caseID types.ID) ([]types.Settlement, error) {
	return nil, nil
}
func (f *fakeRepo) ListApprovals(ctx context.Context, filter types.ApprovalFilter) ([]types.Approval, error) {
	out := []types.Approval{}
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
func (f *fakeRepo) IsDNC(ctx context.Context, scope, valueNorm string) (bool, error) {
	return false, nil
}
func (f *fakeRepo) RecordFirewallBlock(ctx context.Context, b types.FirewallBlock) error { return nil }
func (f *fakeRepo) CreateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error) {
	if d.ID == "" {
		d.ID = types.NewID("dsp")
	}
	return d, nil
}
func (f *fakeRepo) ListDisputes(ctx context.Context, caseID types.ID) ([]types.Dispute, error) {
	return nil, nil
}
func (f *fakeRepo) OpenPTP(ctx context.Context, caseID types.ID) (types.PTP, error) {
	return types.PTP{}, errors.New("no open ptp")
}
func (f *fakeRepo) UpdatePTPState(ctx context.Context, id types.ID, state string) error { return nil }
func (f *fakeRepo) CreateApproval(ctx context.Context, a types.Approval) (types.Approval, error) {
	if a.IdempotencyKey != "" {
		if id, ok := f.aprByKey[a.IdempotencyKey]; ok {
			return f.approvals[id], nil
		}
	}
	if a.ID == "" {
		a.ID = types.NewID("apr")
	}
	f.approvals[a.ID] = a
	if a.IdempotencyKey != "" {
		f.aprByKey[a.IdempotencyKey] = a.ID
	}
	return a, nil
}
func (f *fakeRepo) CreatePTP(ctx context.Context, p types.PTP) (types.PTP, error) {
	if p.ID == "" {
		p.ID = types.NewID("ptp")
	}
	f.ptps[p.ID] = p
	return p, nil
}
func (f *fakeRepo) AddDNC(ctx context.Context, e types.DNCEntry) (types.DNCEntry, error) {
	if e.ID == "" {
		e.ID = types.NewID("dnc")
	}
	f.dnc = append(f.dnc, e)
	return e, nil
}
func (f *fakeRepo) EnqueueJob(ctx context.Context, j types.Job) error {
	if j.IdempotencyKey != "" {
		if _, ok := f.jobByKey[j.IdempotencyKey]; ok {
			return nil
		}
	}
	if j.ID == "" {
		j.ID = types.NewID("job")
	}
	if j.State == "" {
		j.State = "queued"
	}
	if len(j.Payload) == 0 {
		j.Payload = []byte("{}")
	}
	f.jobs[j.ID] = j
	f.jobOrder = append(f.jobOrder, j.ID)
	if j.IdempotencyKey != "" {
		f.jobByKey[j.IdempotencyKey] = j.ID
	}
	return nil
}
func (f *fakeRepo) ClaimDueJobs(ctx context.Context, now time.Time, limit int) ([]types.Job, error) {
	var out []types.Job
	for _, id := range f.jobOrder {
		j := f.jobs[id]
		if j.State != "queued" || j.RunAt.After(now) {
			continue
		}
		j.State = "running"
		f.jobs[id] = j
		out = append(out, j)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}
func (f *fakeRepo) CompleteJob(ctx context.Context, id types.ID, jobErr error) error {
	j, ok := f.jobs[id]
	if !ok {
		return errors.New("job not found")
	}
	if jobErr != nil {
		j.State = "failed"
		j.LastError = jobErr.Error()
	} else {
		j.State = "done"
	}
	f.jobs[id] = j
	return nil
}
func (f *fakeRepo) ComputeMetrics(ctx context.Context) (types.Metrics, error) {
	return f.metrics, nil
}
func (f *fakeRepo) AgingBuckets(ctx context.Context, now time.Time) ([]types.AgingBucket, error) {
	return f.buckets, nil
}

var _ store.FullOrg = (*fakeRepo)(nil)

func TestTickOverdueSweepSchedulesNextAction(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	due := types.Date("2026-02-07") // 3 days past due
	e, f, fm := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, due, "debtor@example.com")

	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.Overdue != 1 {
		t.Fatalf("Overdue = %d, want 1 (errors: %v)", rep.Overdue, rep.Errors)
	}
	got := f.cases[c.ID]
	if got.State != types.StatePastDue {
		t.Fatalf("state = %q, want past_due", got.State)
	}
	if got.Rung != 1 {
		t.Fatalf("rung = %d, want 1 after ladder catch-up", got.Rung)
	}
	wantNext := due.Time().AddDate(0, 0, 7)
	if got.NextActionAt == nil || !got.NextActionAt.Equal(wantNext) {
		t.Fatalf("NextActionAt = %v, want %v", got.NextActionAt, wantNext)
	}
	if len(f.trans) < 1 || f.trans[0].Event != types.EvDueDatePassed || f.trans[0].From != types.StateOpen || f.trans[0].To != types.StatePastDue {
		t.Fatalf("transitions = %+v, want first due_date_passed open->past_due", f.trans)
	}
	if len(fm.Sent()) != 1 {
		t.Fatalf("sent %d mails, want 1", len(fm.Sent()))
	}
}

func TestLadderSendsReminderOnceAndIncrementsRung(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	due := types.Date("2026-02-08") // 2 days past due
	e, f, fm := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 0, 10000, due, "debtor@example.com")

	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.Reminders != 1 || rep.Sent != 1 {
		t.Fatalf("Reminders=%d Sent=%d, want 1/1 (errors: %v)", rep.Reminders, rep.Sent, rep.Errors)
	}
	got := f.cases[c.ID]
	if got.Rung != 1 {
		t.Fatalf("rung = %d, want 1", got.Rung)
	}
	wantNext := due.Time().AddDate(0, 0, 7)
	if got.NextActionAt == nil || !got.NextActionAt.Equal(wantNext) {
		t.Fatalf("NextActionAt = %v, want %v", got.NextActionAt, wantNext)
	}
	sent := fm.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(sent))
	}
	if sent[0].To != "debtor@example.com" {
		t.Errorf("To = %q", sent[0].To)
	}
	if sent[0].ReplyTo != mail.ReplyAddress("case_1", "mail.acme.test") {
		t.Errorf("ReplyTo = %q", sent[0].ReplyTo)
	}
	if !strings.Contains(sent[0].Subject, "INV-1") {
		t.Errorf("Subject = %q, want invoice number", sent[0].Subject)
	}
	if !strings.Contains(sent[0].Body, "$100.00") {
		t.Errorf("Body missing amount: %q", sent[0].Body)
	}
	if strings.Contains(sent[0].Body, "Acme Supplies\nAcme Supplies") {
		t.Errorf("Body repeats the creditor name as its own address line: %q", sent[0].Body)
	}
	if strings.Contains(sent[0].Body, "\n\n\n") {
		t.Errorf("Body has a run of blank lines: %q", sent[0].Body)
	}
	if !strings.Contains(sent[0].Body, "automated assistant") {
		t.Errorf("Body missing automated-assistant disclosure: %q", sent[0].Body)
	}
	if !strings.Contains(strings.ToLower(sent[0].Body), "stop") {
		t.Errorf("Body missing opt-out line: %q", sent[0].Body)
	}
	var msg types.Message
	for _, m := range f.messages {
		if m.Direction == "outbound" {
			msg = m
		}
	}
	if msg.TemplateID != "reminder_1" || msg.Status != "sent" || msg.ThreadID != "case_1" {
		t.Errorf("message = %+v", msg)
	}
	var obx types.OutboxItem
	for _, o := range f.outbox {
		obx = o
	}
	if obx.State != "sent" || obx.IdempotencyKey != "case_1:1:reminder_1" {
		t.Errorf("outbox = %+v", obx)
	}

	// Second tick: next rung not due and next_action_at is in the future.
	rep2, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if rep2.Reminders != 0 || rep2.Sent != 0 {
		t.Fatalf("second tick Reminders=%d Sent=%d, want 0/0", rep2.Reminders, rep2.Sent)
	}
	if len(fm.Sent()) != 1 {
		t.Fatalf("sent after second tick = %d, want 1", len(fm.Sent()))
	}
	if f.cases[c.ID].Rung != 1 {
		t.Fatalf("rung after second tick = %d, want 1", f.cases[c.ID].Rung)
	}
}

func TestEscalationThresholdRaisesApprovalWhenGated(t *testing.T) {
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	due := types.Date("2026-01-01") // > 60 days past due
	e, f, fm := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 0, 500000, due, "debtor@example.com")

	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.Escalated != 1 || rep.Reminders != 0 || rep.Sent != 0 {
		t.Fatalf("Escalated=%d Reminders=%d Sent=%d, want 1/0/0 (errors: %v)", rep.Escalated, rep.Reminders, rep.Sent, rep.Errors)
	}
	if len(f.trans) != 0 {
		t.Fatalf("transitions = %+v, want none (gated)", f.trans)
	}
	if len(f.approvals) != 1 {
		t.Fatalf("approvals = %d, want 1", len(f.approvals))
	}
	for _, a := range f.approvals {
		if a.Kind != "legal_doc_send" {
			t.Errorf("approval kind = %q, want legal_doc_send", a.Kind)
		}
		if a.State != "pending" {
			t.Errorf("approval state = %q, want pending", a.State)
		}
	}
	got := f.cases[c.ID]
	if got.State != types.StatePastDue {
		t.Fatalf("state = %q, want past_due (not transitioned)", got.State)
	}
	if got.NextActionAt == nil || !got.NextActionAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("NextActionAt = %v, want %v", got.NextActionAt, now.Add(time.Hour))
	}
	if len(fm.Sent()) != 0 {
		t.Fatalf("sent %d mails, want 0", len(fm.Sent()))
	}
}

func TestOutboxDeliveryIsIdempotentAcrossTicks(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	e, f, fm := newTestEngine(t, now, playbook.Default(nil))
	due := types.Date("2026-02-10") // 0 days past due; ladder not due
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 0, 10000, due, "debtor@example.com")
	future := now.Add(48 * time.Hour)
	c.NextActionAt = &future
	f.cases[c.ID] = c

	msg := types.Message{
		ID:              "msg_1",
		CaseID:          c.ID,
		Direction:       "outbound",
		Channel:         "email",
		ContactID:       "ct_1",
		ThreadID:        string(c.ID),
		MessageIDHeader: "<msg_1@aran.local>",
		Subject:         "Payment reminder: invoice INV-1",
		BodyText:        "Please pay.",
		Status:          "queued",
		TemplateID:      "reminder_1",
		EvidenceIDs:     []types.ID{},
		At:              now,
	}
	f.messages[msg.ID] = msg
	f.msgOrder = append(f.msgOrder, msg.ID)
	item := types.OutboxItem{ID: "obx_1", MessageID: msg.ID, IdempotencyKey: "case_1:1:reminder_1", State: "pending", CreatedAt: now}
	f.outbox[item.ID] = item
	f.obxOrder = append(f.obxOrder, item.ID)
	f.obxByKey[item.IdempotencyKey] = item.ID

	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.Sent != 1 {
		t.Fatalf("Sent = %d, want 1 (errors: %v)", rep.Sent, rep.Errors)
	}
	if len(fm.Sent()) != 1 {
		t.Fatalf("fake mail sent = %d, want 1", len(fm.Sent()))
	}
	if f.outbox[item.ID].State != "sent" {
		t.Fatalf("outbox state = %q, want sent", f.outbox[item.ID].State)
	}
	if f.messages[msg.ID].Status != "sent" {
		t.Fatalf("message status = %q, want sent", f.messages[msg.ID].Status)
	}

	rep2, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if rep2.Sent != 0 {
		t.Fatalf("second tick Sent = %d, want 0", rep2.Sent)
	}
	if len(fm.Sent()) != 1 {
		t.Fatalf("fake mail sent after second tick = %d, want 1", len(fm.Sent()))
	}
}

func TestRecordPaymentFullOnTimeLateAndPartial(t *testing.T) {
	t.Run("full on time", func(t *testing.T) {
		now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
		e, f, _ := newTestEngine(t, now, playbook.Default(nil))
		seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, "2026-01-10", "d@example.com")
		res, err := e.RecordPayment(context.Background(), PaymentInput{
			CaseID: "case_1", InvoiceID: "inv_1", AmountCents: 10000,
			PaidAt: now, Method: "ach", Source: "manual",
		})
		if err != nil {
			t.Fatalf("RecordPayment: %v", err)
		}
		if res.Invoice.Status != "paid" || res.Invoice.PaidCents != 10000 || res.Invoice.OutstandingCents() != 0 {
			t.Fatalf("invoice = %+v", res.Invoice)
		}
		if res.Case.State != types.StatePaidOnTime {
			t.Fatalf("case state = %q, want paid_on_time", res.Case.State)
		}
		if res.Transition == nil || res.Transition.Event != types.EvPaymentFull || res.Transition.To != types.StatePaidOnTime {
			t.Fatalf("transition = %+v", res.Transition)
		}
		if res.Transition.Actor != "system" {
			t.Errorf("actor = %q, want system", res.Transition.Actor)
		}
		if len(f.allocs) != 1 || f.allocs[0].AmountCents != 10000 {
			t.Fatalf("allocations = %+v", f.allocs)
		}
	})

	t.Run("full late", func(t *testing.T) {
		now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
		e, f, _ := newTestEngine(t, now, playbook.Default(nil))
		seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, "2026-01-10", "d@example.com")
		res, err := e.RecordPayment(context.Background(), PaymentInput{
			CaseID: "case_1", InvoiceID: "inv_1", AmountCents: 10000,
			PaidAt: now, Method: "check", Actor: "human:usr_1",
		})
		if err != nil {
			t.Fatalf("RecordPayment: %v", err)
		}
		if res.Case.State != types.StatePaidLate {
			t.Fatalf("case state = %q, want paid_late", res.Case.State)
		}
		if res.Transition == nil || res.Transition.To != types.StatePaidLate || res.Transition.Actor != "human:usr_1" {
			t.Fatalf("transition = %+v", res.Transition)
		}
	})

	t.Run("partial", func(t *testing.T) {
		now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
		e, f, _ := newTestEngine(t, now, playbook.Default(nil))
		seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, "2026-01-10", "d@example.com")
		res, err := e.RecordPayment(context.Background(), PaymentInput{
			CaseID: "case_1", InvoiceID: "inv_1", AmountCents: 4000,
			PaidAt: now,
		})
		if err != nil {
			t.Fatalf("RecordPayment: %v", err)
		}
		if res.Invoice.PaidCents != 4000 || res.Invoice.OutstandingCents() != 6000 || res.Invoice.Status != "open" {
			t.Fatalf("invoice = %+v outstanding=%d", res.Invoice, res.Invoice.OutstandingCents())
		}
		if res.Case.State != types.StateOpen {
			t.Fatalf("case state = %q, want open", res.Case.State)
		}
		if res.Transition == nil || res.Transition.Event != types.EvPartialPayment || res.Transition.To != types.StateOpen {
			t.Fatalf("transition = %+v", res.Transition)
		}
		if len(f.allocs) != 1 || f.allocs[0].AmountCents != 4000 {
			t.Fatalf("allocations = %+v", f.allocs)
		}
	})
}

func TestRecordInboundPromiseToPayMatchesByReplyToken(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 1, 50000, "2026-01-10", "debtor@example.com")

	in := mail.Inbound{
		From:       "Debtor <debtor@example.com>",
		To:         "cases+case_1@mail.acme.test",
		Subject:    "Re: invoice INV-1",
		Body:       "I promise to pay $500.00 on 2026-02-20.",
		MessageID:  "<inbound-1@example.com>",
		ReceivedAt: now,
	}
	res, err := e.RecordInbound(context.Background(), in)
	if err != nil {
		t.Fatalf("RecordInbound: %v", err)
	}
	if !res.Matched || res.CaseID != c.ID {
		t.Fatalf("result = %+v, want matched case_1", res)
	}
	if res.Intent != "promise_to_pay" {
		t.Fatalf("intent = %q, want promise_to_pay", res.Intent)
	}
	if len(f.ptps) != 1 {
		t.Fatalf("ptps = %d, want 1", len(f.ptps))
	}
	for _, p := range f.ptps {
		if p.AmountCents != 50000 {
			t.Errorf("ptp amount = %d, want 50000", p.AmountCents)
		}
		if p.DueDate != types.Date("2026-02-20") {
			t.Errorf("ptp due = %q, want 2026-02-20", p.DueDate)
		}
		if p.CaseID != c.ID || p.SourceMessageID != res.Message.ID || p.State != "open" {
			t.Errorf("ptp = %+v", p)
		}
	}
	if res.Transition == nil || res.Transition.Event != types.EvPTPRecorded || res.Transition.To != types.StatePTPActive {
		t.Fatalf("transition = %+v, want ptp_recorded -> ptp_active", res.Transition)
	}
	if f.cases[c.ID].State != types.StatePTPActive {
		t.Fatalf("case state = %q, want ptp_active", f.cases[c.ID].State)
	}
	if res.Message.Direction != "inbound" || res.Message.Status != "received" || res.Message.MessageIDHeader != "<inbound-1@example.com>" {
		t.Errorf("message = %+v", res.Message)
	}
	if len(f.classes) != 1 {
		t.Fatalf("inbound classes = %d, want 1", len(f.classes))
	}
	var fields map[string]any
	if err := json.Unmarshal(f.classes[0].Fields, &fields); err != nil {
		t.Fatalf("unmarshal fields: %v", err)
	}
	if fields["due_date"] != "2026-02-20" {
		t.Errorf("fields = %+v, want due_date 2026-02-20", fields)
	}
}

func TestRecordInboundHumanReplyMovesToInContact(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 1, 50000, "2026-01-10", "debtor@example.com")
	res, err := e.RecordInbound(context.Background(), mail.Inbound{
		From:       "debtor@example.com",
		To:         "cases+case_1@mail.acme.test",
		Subject:    "Question about invoice",
		Body:       "Could you send me a copy of the invoice?",
		MessageID:  "<in-2@example.com>",
		ReceivedAt: now,
	})
	if err != nil {
		t.Fatalf("RecordInbound: %v", err)
	}
	if !res.Matched || res.CaseID != c.ID {
		t.Fatalf("result = %+v", res)
	}
	if res.Intent != "question" {
		t.Fatalf("intent = %q, want question", res.Intent)
	}
	if res.Transition == nil || res.Transition.To != types.StateInContact {
		t.Fatalf("transition = %+v, want in_contact", res.Transition)
	}
	if f.cases[c.ID].State != types.StateInContact {
		t.Fatalf("case state = %q, want in_contact", f.cases[c.ID].State)
	}
}

func TestRecordInboundOptOutCreatesDNCAndHoldsCase(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 1, 50000, "2026-01-10", "debtor@example.com")
	res, err := e.RecordInbound(context.Background(), mail.Inbound{
		From:       "Debtor <Debtor@Example.com>",
		To:         "cases+case_1@mail.acme.test",
		Subject:    "Re: invoice",
		Body:       "Please stop emailing me. Unsubscribe.",
		MessageID:  "<in-3@example.com>",
		ReceivedAt: now,
	})
	if err != nil {
		t.Fatalf("RecordInbound: %v", err)
	}
	if !res.Matched || !res.DNCCreated {
		t.Fatalf("result = %+v, want matched and DNCCreated", res)
	}
	if res.Intent != "opt_out" {
		t.Fatalf("intent = %q, want opt_out", res.Intent)
	}
	if len(f.dnc) != 1 {
		t.Fatalf("dnc entries = %d, want 1", len(f.dnc))
	}
	d := f.dnc[0]
	if d.Scope != "email" || d.ValueNorm != "debtor@example.com" || d.Reason != "opt_out" || d.CaseID != c.ID {
		t.Fatalf("dnc = %+v", d)
	}
	if res.Transition == nil || res.Transition.Event != types.EvHold || res.Transition.To != types.StateOnHold {
		t.Fatalf("transition = %+v, want hold -> on_hold", res.Transition)
	}
	if f.cases[c.ID].State != types.StateOnHold {
		t.Fatalf("case state = %q, want on_hold", f.cases[c.ID].State)
	}
	if len(f.ptps) != 0 {
		t.Fatalf("ptps = %d, want 0", len(f.ptps))
	}
}

func TestRecordInboundUnmatchedReturnsNotMatched(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 1, 50000, "2026-01-10", "debtor@example.com")
	before := len(f.messages)
	res, err := e.RecordInbound(context.Background(), mail.Inbound{
		From:       "stranger@example.com",
		To:         "someone@mail.acme.test",
		Subject:    "Hello",
		Body:       "Who is this?",
		MessageID:  "<in-4@example.com>",
		ReceivedAt: now,
	})
	if err != nil {
		t.Fatalf("RecordInbound: %v", err)
	}
	if res.Matched {
		t.Fatalf("Matched = true, want false (%+v)", res)
	}
	if len(f.messages) != before {
		t.Fatalf("messages stored = %d, want unchanged %d", len(f.messages), before)
	}
	if len(f.trans) != 0 {
		t.Fatalf("transitions = %d, want 0", len(f.trans))
	}
	if len(f.unmatched) != 1 {
		t.Fatalf("unmatched stored = %d, want 1", len(f.unmatched))
	}
	u := f.unmatched[0]
	if u.FromAddr != "stranger@example.com" || u.ToAddr != "someone@mail.acme.test" ||
		u.Subject != "Hello" || u.BodyText != "Who is this?" ||
		u.MessageID != "<in-4@example.com>" || u.Reason != "no matching case" {
		t.Fatalf("unmatched row = %+v", u)
	}
	if !res.Unmatched || res.UnmatchedMessage.ID != u.ID {
		t.Fatalf("result = %+v, want unmatched row %s", res, u.ID)
	}
}

func TestTickRecordsUnmatchedInboundAndCountsIt(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, fm := newTestEngine(t, now, playbook.Default(nil))
	seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 1, 50000, "2026-01-10", "debtor@example.com")
	fm.Inject(mail.Inbound{
		From:       "stranger@example.com",
		To:         "someone@mail.acme.test",
		Subject:    "Question",
		Body:       "No case for me",
		MessageID:  "<in-5@example.com>",
		ReceivedAt: now,
	})
	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.Unmatched != 1 {
		t.Fatalf("Unmatched = %d, want 1 (errors %v)", rep.Unmatched, rep.Errors)
	}
	if rep.Inbound != 0 {
		t.Fatalf("Inbound = %d, want 0", rep.Inbound)
	}
	if len(f.unmatched) != 1 || f.unmatched[0].Reason != "no matching case" {
		t.Fatalf("unmatched rows = %+v", f.unmatched)
	}
}

func TestImportInvoicesCSV(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	f.debtors["deb_existing"] = types.Debtor{ID: "deb_existing", Kind: types.DebtorBusiness, Name: "ACME CORP", CreatedAt: now}

	csvData := "number,debtor_name,debtor_kind,debtor_email,amount,due_date,issue_date,description,external_ref\n" +
		"INV-1,Acme Corp,business,billing@acme.test,1234.56,2026-02-01,2026-01-01,Widgets,PO-1\n" +
		"INV-BAD,Broken LLC,business,b@example.test,not-an-amount,2026-02-01,2026-01-01,Bad,PO-2\n" +
		"INV-2,Acme Corp,business,billing@acme.test,c:1234,2026-02-05,2026-01-02,Service,PO-3\n" +
		"INV-3,Other LLC,consumer,o@example.test,$50.00,2026-02-10,,,PO-4\n"

	rep, err := e.ImportInvoicesCSV(context.Background(), strings.NewReader(csvData), "human:usr_1")
	if err != nil {
		t.Fatalf("ImportInvoicesCSV: %v", err)
	}
	if rep.Rows != 4 {
		t.Fatalf("Rows = %d, want 4", rep.Rows)
	}
	if rep.Created != 3 {
		t.Fatalf("Created = %d, want 3 (errors: %v)", rep.Created, rep.Errors)
	}
	if len(rep.Errors) != 1 || !strings.Contains(rep.Errors[0], "invalid amount") {
		t.Fatalf("Errors = %v, want one invalid amount error", rep.Errors)
	}
	if len(f.debtors) != 2 {
		t.Fatalf("debtors = %d, want 2 (existing Acme reused + Other)", len(f.debtors))
	}
	if len(f.invoices) != 3 {
		t.Fatalf("invoices = %d, want 3", len(f.invoices))
	}
	if len(f.cases) != 3 {
		t.Fatalf("cases = %d, want 3", len(f.cases))
	}
	if len(f.jobs) != 3 {
		t.Fatalf("jobs = %d, want 3", len(f.jobs))
	}
	amounts := map[string]int64{}
	for _, inv := range f.invoices {
		amounts[inv.Number] = inv.AmountCents
		if inv.Status != "open" {
			t.Errorf("invoice %s status = %q, want open", inv.Number, inv.Status)
		}
		if inv.Number != "INV-3" && inv.DebtorID != "deb_existing" {
			t.Errorf("invoice %s debtor = %q, want reused deb_existing", inv.Number, inv.DebtorID)
		}
	}
	if amounts["INV-1"] != 123456 || amounts["INV-2"] != 1234 || amounts["INV-3"] != 5000 {
		t.Fatalf("amounts = %+v", amounts)
	}
	for _, c := range f.cases {
		if c.State != types.StateOpen {
			t.Errorf("case %s state = %q, want open", c.ID, c.State)
		}
		if c.Autonomy != types.AutonomyApproveSensitive {
			t.Errorf("case %s autonomy = %q, want approve_sensitive", c.ID, c.Autonomy)
		}
		j, ok := f.jobs[f.jobByKey["case-opened:"+string(c.ID)]]
		if !ok {
			t.Errorf("missing case.opened job for case %s", c.ID)
			continue
		}
		if j.Kind != "case.opened" || j.CaseID != c.ID || j.State != "queued" {
			t.Errorf("job = %+v", j)
		}
	}
}

func TestImportSeedsEmailAndAddressContacts(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))

	csvData := "number,debtor_name,debtor_email,debtor_address,debtor_state,amount,due_date\n" +
		"INV-9,Northwind Traders,ap@northwind.test,\"500 Congress Ave, Austin, TX 78701\",TX,100.00,2026-02-01\n"
	rep, err := e.ImportInvoicesCSV(context.Background(), strings.NewReader(csvData), "human:usr_1")
	if err != nil {
		t.Fatalf("ImportInvoicesCSV: %v", err)
	}
	if rep.Created != 1 {
		t.Fatalf("Created = %d, errors = %v", rep.Created, rep.Errors)
	}
	var debtorID types.ID
	for _, d := range f.debtors {
		debtorID = d.ID
	}
	var kinds []types.ContactKind
	for _, c := range f.contacts[debtorID] {
		kinds = append(kinds, c.Kind)
		if c.Kind == types.ContactAddress && c.Value != "500 Congress Ave, Austin, TX 78701" {
			t.Errorf("address contact = %q, want the address without a duplicated state", c.Value)
		}
	}
	hasEmail, hasAddr := false, false
	for _, k := range kinds {
		if k == types.ContactEmail {
			hasEmail = true
		}
		if k == types.ContactAddress {
			hasAddr = true
		}
	}
	if !hasEmail || !hasAddr {
		t.Fatalf("contact kinds = %v, want email and address", kinds)
	}

	// A state-only row still seeds an address contact carrying the state.
	csv2 := "number,debtor_name,debtor_state,amount,due_date\nINV-10,Solo State Co,CA,50.00,2026-02-01\n"
	if rep, err := e.ImportInvoicesCSV(context.Background(), strings.NewReader(csv2), "human:usr_1"); err != nil || rep.Created != 1 {
		t.Fatalf("second import: created=%d err=%v errors=%v", rep.Created, err, rep.Errors)
	}
	found := false
	for _, list := range f.contacts {
		for _, c := range list {
			if c.Kind == types.ContactAddress && c.Value == "CA" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("state-only row did not seed an address contact with CA")
	}
}

func TestImportPaymentsCSV(t *testing.T) {
	now := time.Date(2026, 1, 25, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 1, 125000, "2026-01-10", "d@example.com")
	f.invoices["inv_1"] = types.Invoice{
		ID: "inv_1", Number: "INV-800", DebtorID: "deb_1", AmountCents: 125000,
		Currency: "USD", IssueDate: "2026-01-01", DueDate: "2026-01-10", Status: "open",
	}
	f.cases["case_1"] = types.Case{
		ID: "case_1", InvoiceID: "inv_1", DebtorID: "deb_1", State: types.StatePastDue,
		Rung: 1, Autonomy: types.AutonomyApproveSensitive,
	}

	csvData := "date,amount,reference,invoice_number\n" +
		"2026-01-20,1250.00,WIRE-9001,INV-800\n" +
		"2026-01-20,99.00,NOISE-1,INV-999\n" +
		"2026-01-20,bad,NOPE,INV-800\n"
	rep, err := e.ImportPaymentsCSV(context.Background(), strings.NewReader(csvData), "human:usr_1")
	if err != nil {
		t.Fatalf("ImportPaymentsCSV: %v", err)
	}
	if rep.Rows != 3 || rep.Recorded != 1 || rep.Skipped != 2 {
		t.Fatalf("report = %+v, want rows 3 recorded 1 skipped 2", rep)
	}
	if len(rep.Errors) != 2 {
		t.Fatalf("errors = %v, want 2", rep.Errors)
	}
	c, err := f.GetCase(context.Background(), "case_1")
	if err != nil {
		t.Fatalf("GetCase: %v", err)
	}
	if c.State != types.StatePaidLate {
		t.Fatalf("case state = %q, want paid_late", c.State)
	}
	if len(f.payments) != 1 {
		t.Fatalf("payments = %d, want 1", len(f.payments))
	}
	for _, p := range f.payments {
		if p.AmountCents != 125000 || p.Reference != "WIRE-9001" || p.Source != "statement" {
			t.Fatalf("payment = %+v", p)
		}
	}
}

func TestMetricsPassthrough(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	f.metrics = types.Metrics{InvoicesTotal: 10, InvoicesOpen: 4, OutstandingCents: 12345, MessagesSent: 7}
	f.buckets = []types.AgingBucket{
		{Label: "1-30", MinDays: 1, MaxDays: 30, Count: 2, TotalCents: 5000},
		{Label: "31-60", MinDays: 31, MaxDays: 60, Count: 1, TotalCents: 3000},
	}
	m, b, err := e.Metrics(context.Background())
	if err != nil {
		t.Fatalf("Metrics: %v", err)
	}
	if !reflect.DeepEqual(m, f.metrics) {
		t.Fatalf("metrics = %+v, want %+v", m, f.metrics)
	}
	if !reflect.DeepEqual(b, f.buckets) {
		t.Fatalf("buckets = %+v, want %+v", b, f.buckets)
	}
}

func TestClassifyIntentAndUnknownTemplateFallback(t *testing.T) {
	intent, fields, conf := ClassifyIntent("Re: invoice", "I will pay $125.50 by 2026-03-01")
	if intent != "promise_to_pay" {
		t.Fatalf("intent = %q, want promise_to_pay", intent)
	}
	if fields["due_date"] != "2026-03-01" {
		t.Fatalf("fields = %+v", fields)
	}
	if conf < 0.8 {
		t.Fatalf("confidence = %v, want >= 0.8", conf)
	}
	text, resolved := templateText("no_such_template")
	if resolved != "reminder_1" || !strings.Contains(text, "{{debtor.name}}") {
		t.Fatalf("fallback resolved=%q text=%q", resolved, text)
	}
}
