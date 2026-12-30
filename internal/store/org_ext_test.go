package store

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func newExtOrg(t *testing.T) (*Org, *fakeClock) {
	t.Helper()
	c, _, clk := openTestControl(t)
	o, _, _ := newTestOrg(t, c, clk)
	return o, clk
}

func mustDebtor(t *testing.T, o *Org, name string) types.Debtor {
	t.Helper()
	d, err := o.CreateDebtor(testCtx(t), types.Debtor{Kind: types.DebtorBusiness, Name: name})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	return d
}

func mustInvoice(t *testing.T, o *Org, debtorID types.ID, number string, amount int64, issue, due string) types.Invoice {
	t.Helper()
	inv, err := o.CreateInvoice(testCtx(t), types.Invoice{
		Number:      number,
		DebtorID:    debtorID,
		AmountCents: amount,
		IssueDate:   types.Date(issue),
		DueDate:     types.Date(due),
	})
	if err != nil {
		t.Fatalf("CreateInvoice: %v", err)
	}
	return inv
}

func mustCaseFor(t *testing.T, o *Org, inv types.Invoice, state types.CaseState) types.Case {
	t.Helper()
	c, err := o.CreateCase(testCtx(t), types.Case{
		InvoiceID: inv.ID,
		DebtorID:  inv.DebtorID,
		State:     state,
	})
	if err != nil {
		t.Fatalf("CreateCase: %v", err)
	}
	return c
}

func TestContactsCRUDUpsertAndPrimary(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Acme")

	c1, err := o.CreateContact(ctx, types.DebtorContact{
		DebtorID: d.ID, Kind: types.ContactEmail, Value: "ap@acme.test",
		Role: "billing", Source: "import", Confidence: 0.4,
	})
	if err != nil {
		t.Fatalf("CreateContact: %v", err)
	}
	if c1.ID == "" || c1.Verification != types.VerifUnchecked || c1.Source != "import" || c1.IsPrimary || !c1.CreatedAt.Equal(baseTime()) {
		t.Fatalf("unexpected contact defaults: %+v", c1)
	}
	got, err := o.GetContact(ctx, c1.ID)
	if err != nil || got.Value != "ap@acme.test" || got.Confidence != 0.4 {
		t.Fatalf("GetContact: %+v err=%v", got, err)
	}

	// Same (debtor, kind, value) upserts and keeps identity, updating fields.
	clk.Advance(time.Hour)
	up, err := o.CreateContact(ctx, types.DebtorContact{
		DebtorID: d.ID, Kind: types.ContactEmail, Value: "ap@acme.test",
		Role: "owner", Source: "manual", Verification: types.VerifValid, Confidence: 0.9,
	})
	if err != nil {
		t.Fatalf("CreateContact upsert: %v", err)
	}
	if up.ID != c1.ID || !up.CreatedAt.Equal(c1.CreatedAt) {
		t.Fatalf("upsert should keep identity: old=%+v new=%+v", c1, up)
	}
	if up.Role != "owner" || up.Source != "manual" || up.Verification != types.VerifValid || up.Confidence != 0.9 {
		t.Fatalf("upsert did not update fields: %+v", up)
	}
	// Unchecked must not downgrade a verified contact.
	up2, err := o.CreateContact(ctx, types.DebtorContact{
		DebtorID: d.ID, Kind: types.ContactEmail, Value: "ap@acme.test",
		Role: "billing", Source: "agent", Verification: types.VerifUnchecked, Confidence: 0.5,
	})
	if err != nil {
		t.Fatalf("CreateContact weaker upsert: %v", err)
	}
	if up2.Verification != types.VerifValid || up2.Role != "billing" || up2.Confidence != 0.5 {
		t.Fatalf("weak upsert wrong: %+v", up2)
	}

	c2, err := o.CreateContact(ctx, types.DebtorContact{
		DebtorID: d.ID, Kind: types.ContactPhone, Value: "+15550100", Role: "main",
	})
	if err != nil {
		t.Fatalf("CreateContact 2: %v", err)
	}
	list, err := o.ListContacts(ctx, d.ID)
	if err != nil || len(list) != 2 || list[0].ID != c1.ID || list[1].ID != c2.ID {
		t.Fatalf("ListContacts: %+v err=%v", list, err)
	}

	at := baseTime().Add(2 * time.Hour)
	if err := o.UpdateContactVerification(ctx, c2.ID, types.VerifLive, 0.99, at); err != nil {
		t.Fatalf("UpdateContactVerification: %v", err)
	}
	got2, err := o.GetContact(ctx, c2.ID)
	if err != nil || got2.Verification != types.VerifLive || got2.Confidence != 0.99 || got2.VerifiedAt == nil || !got2.VerifiedAt.Equal(at) {
		t.Fatalf("contact after verification: %+v err=%v", got2, err)
	}
	if err := o.UpdateContactVerification(ctx, "ct_missing", types.VerifValid, 1, at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateContactVerification missing err=%v", err)
	}

	if err := o.SetPrimaryContact(ctx, d.ID, c1.ID); err != nil {
		t.Fatalf("SetPrimaryContact 1: %v", err)
	}
	if err := o.SetPrimaryContact(ctx, d.ID, c2.ID); err != nil {
		t.Fatalf("SetPrimaryContact 2: %v", err)
	}
	got1, _ := o.GetContact(ctx, c1.ID)
	got2, _ = o.GetContact(ctx, c2.ID)
	if got1.IsPrimary || !got2.IsPrimary {
		t.Fatalf("primary flags wrong: c1=%v c2=%v", got1.IsPrimary, got2.IsPrimary)
	}
	if err := o.SetPrimaryContact(ctx, d.ID, "ct_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPrimaryContact missing err=%v", err)
	}
	if _, err := o.GetContact(ctx, "ct_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetContact missing err=%v", err)
	}
	if _, err := o.CreateContact(ctx, types.DebtorContact{
		ID: c1.ID, DebtorID: d.ID, Kind: types.ContactEmail, Value: "other@acme.test",
	}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate contact id err=%v", err)
	}
}

func TestPlaybookVersioning(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	if _, err := o.GetPlaybook(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetPlaybook empty err=%v", err)
	}
	p1, err := o.SavePlaybook(ctx, types.Playbook{Name: "standard", Body: []byte(`{"ladder":1}`), CreatedBy: "u1"})
	if err != nil {
		t.Fatalf("SavePlaybook 1: %v", err)
	}
	if p1.Version != 1 || !p1.IsDefault || string(p1.Body) != `{"ladder":1}` || p1.CreatedAt.IsZero() {
		t.Fatalf("p1: %+v", p1)
	}
	def, err := o.GetPlaybook(ctx)
	if err != nil || def.ID != p1.ID {
		t.Fatalf("GetPlaybook after first: %+v err=%v", def, err)
	}

	// Empty ID again creates another version 1 default and demotes the old one.
	clk.Advance(time.Minute)
	p2, err := o.SavePlaybook(ctx, types.Playbook{Name: "other", Body: []byte(`{}`), CreatedBy: "u2"})
	if err != nil {
		t.Fatalf("SavePlaybook 2: %v", err)
	}
	if p2.Version != 1 || !p2.IsDefault || p2.ID == p1.ID {
		t.Fatalf("p2: %+v", p2)
	}
	var oldDefault int
	if err := o.db.QueryRowContext(ctx, `SELECT is_default FROM playbook WHERE id = ?`, string(p1.ID)).Scan(&oldDefault); err != nil || oldDefault != 0 {
		t.Fatalf("p1 should be demoted: is_default=%d err=%v", oldDefault, err)
	}
	def, _ = o.GetPlaybook(ctx)
	if def.ID != p2.ID {
		t.Fatalf("default should be p2, got %s", def.ID)
	}

	// Saving with an ID inserts version max+1 for that name.
	clk.Advance(time.Minute)
	p3, err := o.SavePlaybook(ctx, types.Playbook{ID: p1.ID, Name: "other", IsDefault: true, Body: []byte(`{"ladder":2}`), CreatedBy: "u1"})
	if err != nil {
		t.Fatalf("SavePlaybook 3: %v", err)
	}
	if p3.Version != 2 || !p3.IsDefault || p3.ID == p2.ID || string(p3.Body) != `{"ladder":2}` {
		t.Fatalf("p3: %+v", p3)
	}
	def, _ = o.GetPlaybook(ctx)
	if def.ID != p3.ID || def.Version != 2 {
		t.Fatalf("default should be p3 v2: %+v", def)
	}
	var p2Default int
	o.db.QueryRowContext(ctx, `SELECT is_default FROM playbook WHERE id = ?`, string(p2.ID)).Scan(&p2Default)
	if p2Default != 0 {
		t.Fatalf("p2 should have been demoted")
	}

	// Non-default version does not take over the default.
	p4, err := o.SavePlaybook(ctx, types.Playbook{ID: p3.ID, Name: "other", IsDefault: false, Body: []byte(`{"ladder":3}`)})
	if err != nil {
		t.Fatalf("SavePlaybook 4: %v", err)
	}
	if p4.Version != 3 || p4.IsDefault {
		t.Fatalf("p4: %+v", p4)
	}
	def, _ = o.GetPlaybook(ctx)
	if def.ID != p3.ID {
		t.Fatalf("default should still be p3, got %+v", def)
	}
}

func TestSettings(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	if _, err := o.GetSetting(ctx, "org_name"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSetting missing err=%v", err)
	}
	if err := o.SetSetting(ctx, "org_name", "Acme Collections"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	clk.Advance(time.Minute)
	if err := o.SetSetting(ctx, "reply_domain", "reply.acme.test"); err != nil {
		t.Fatalf("SetSetting 2: %v", err)
	}
	if err := o.SetSetting(ctx, "org_name", "Acme LLC"); err != nil {
		t.Fatalf("SetSetting update: %v", err)
	}
	v, err := o.GetSetting(ctx, "org_name")
	if err != nil || v != "Acme LLC" {
		t.Fatalf("GetSetting: %q err=%v", v, err)
	}
	all, err := o.ListSettings(ctx)
	if err != nil || len(all) != 2 || all["org_name"] != "Acme LLC" || all["reply_domain"] != "reply.acme.test" {
		t.Fatalf("ListSettings: %+v err=%v", all, err)
	}
}

func TestMessagesAndInboundClass(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Msg Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-1", 5000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)

	t1 := baseTime()
	m1, err := o.CreateMessage(ctx, types.Message{
		CaseID: c.ID, Direction: "outbound", MessageIDHeader: "<ABC@mail.test>",
		Subject: "Hello", BodyText: "body", At: t1,
		EvidenceIDs: []types.ID{"ev_1"},
	})
	if err != nil {
		t.Fatalf("CreateMessage 1: %v", err)
	}
	if m1.ID == "" || m1.Channel != "email" || m1.Status != "draft" || len(m1.EvidenceIDs) != 1 || !m1.At.Equal(t1) {
		t.Fatalf("m1: %+v", m1)
	}
	got, err := o.GetMessage(ctx, m1.ID)
	if err != nil || got.Subject != "Hello" || got.MessageIDHeader != "<ABC@mail.test>" || len(got.EvidenceIDs) != 1 {
		t.Fatalf("GetMessage: %+v err=%v", got, err)
	}
	if err := o.UpdateMessageStatus(ctx, m1.ID, "sent"); err != nil {
		t.Fatalf("UpdateMessageStatus: %v", err)
	}
	got, _ = o.GetMessage(ctx, m1.ID)
	if got.Status != "sent" {
		t.Fatalf("status=%q", got.Status)
	}
	if err := o.UpdateMessageStatus(ctx, "msg_missing", "sent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateMessageStatus missing err=%v", err)
	}
	if _, err := o.GetMessage(ctx, "msg_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetMessage missing err=%v", err)
	}

	clk.Advance(time.Minute)
	mv := 2
	m2, err := o.CreateMessage(ctx, types.Message{
		CaseID: c.ID, Direction: "inbound", MessageIDHeader: "<reply@mail.test>",
		InReplyTo: "<ABC@mail.test>", Status: "received", MandateVersion: &mv,
		At: t1.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateMessage 2: %v", err)
	}
	list, err := o.ListMessages(ctx, c.ID, 0)
	if err != nil || len(list) != 2 || list[0].ID != m1.ID || list[1].ID != m2.ID {
		t.Fatalf("ListMessages: %+v err=%v", list, err)
	}
	limited, err := o.ListMessages(ctx, c.ID, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != m1.ID {
		t.Fatalf("ListMessages limit: %+v err=%v", limited, err)
	}
	if list[1].MandateVersion == nil || *list[1].MandateVersion != 2 {
		t.Fatalf("mandate version roundtrip: %+v", list[1])
	}

	byHeader, err := o.FindMessageByHeader(ctx, "<abc@MAIL.test>")
	if err != nil || byHeader.ID != m1.ID {
		t.Fatalf("FindMessageByHeader: %+v err=%v", byHeader, err)
	}
	if _, err := o.FindMessageByHeader(ctx, "<unknown@mail.test>"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindMessageByHeader missing err=%v", err)
	}
	if _, err := o.FindMessageByHeader(ctx, "  "); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindMessageByHeader empty err=%v", err)
	}
	if _, err := o.CreateMessage(ctx, types.Message{
		CaseID: c.ID, Direction: "outbound", Status: "draft",
	}); err != nil {
		t.Fatalf("CreateMessage no at: %v", err)
	}

	ic, err := o.CreateInboundClass(ctx, types.InboundClass{
		MessageID: m2.ID, Intent: "ptp", Fields: []byte(`{"date":"2026-02-01"}`),
		Confidence: 0.8, ModelID: "model-x",
	})
	if err != nil {
		t.Fatalf("CreateInboundClass: %v", err)
	}
	if ic.ID == "" || ic.CreatedAt.IsZero() || string(ic.Fields) != `{"date":"2026-02-01"}` {
		t.Fatalf("ic: %+v", ic)
	}
	classes, err := o.ListInboundClasses(ctx, m2.ID)
	if err != nil || len(classes) != 1 || classes[0].ID != ic.ID || classes[0].Intent != "ptp" {
		t.Fatalf("ListInboundClasses: %+v err=%v", classes, err)
	}
}

func TestOutboxIdempotencyQueueAndMark(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Outbox Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-OB", 1000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)
	m, err := o.CreateMessage(ctx, types.Message{CaseID: c.ID, Direction: "outbound"})
	if err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}

	o1, err := o.EnqueueOutbox(ctx, types.OutboxItem{MessageID: m.ID, IdempotencyKey: "k1"})
	if err != nil {
		t.Fatalf("EnqueueOutbox 1: %v", err)
	}
	if o1.ID == "" || o1.State != "pending" || !o1.CreatedAt.Equal(baseTime()) {
		t.Fatalf("o1: %+v", o1)
	}
	// Same key returns the existing row, no error, even with different fields.
	clk.Advance(time.Minute)
	dup, err := o.EnqueueOutbox(ctx, types.OutboxItem{MessageID: m.ID, IdempotencyKey: "k1", State: "sent"})
	if err != nil {
		t.Fatalf("EnqueueOutbox dup: %v", err)
	}
	if dup.ID != o1.ID || dup.State != "pending" || !dup.CreatedAt.Equal(o1.CreatedAt) {
		t.Fatalf("dup should return existing row: %+v", dup)
	}
	o2, err := o.EnqueueOutbox(ctx, types.OutboxItem{MessageID: m.ID, IdempotencyKey: "k2"})
	if err != nil {
		t.Fatalf("EnqueueOutbox 2: %v", err)
	}
	pending, err := o.ListPendingOutbox(ctx, 10)
	if err != nil || len(pending) != 2 || pending[0].ID != o1.ID || pending[1].ID != o2.ID {
		t.Fatalf("ListPendingOutbox: %+v err=%v", pending, err)
	}
	at := baseTime().Add(5 * time.Minute)
	if err := o.MarkOutbox(ctx, o1.ID, "sent", at); err != nil {
		t.Fatalf("MarkOutbox: %v", err)
	}
	pending, _ = o.ListPendingOutbox(ctx, 10)
	if len(pending) != 1 || pending[0].ID != o2.ID {
		t.Fatalf("pending after mark: %+v", pending)
	}
	// Sent items are not returned by ListPendingOutbox; read back state via DB.
	var state string
	var sentAt string
	if err := o.db.QueryRowContext(ctx, `SELECT state, sent_at FROM outbox WHERE id = ?`, string(o1.ID)).Scan(&state, &sentAt); err != nil {
		t.Fatalf("read outbox: %v", err)
	}
	if state != "sent" || sentAt != fmtTime(at) {
		t.Fatalf("outbox state=%q sent_at=%q", state, sentAt)
	}
	if err := o.MarkOutbox(ctx, "ob_missing", "sent", at); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MarkOutbox missing err=%v", err)
	}
}

func TestPaymentsTotalsAndAllocations(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Pay Debtor")
	inv1 := mustInvoice(t, o, d.ID, "INV-P1", 10000, "2026-01-01", "2026-01-10")
	inv2 := mustInvoice(t, o, d.ID, "INV-P2", 4000, "2026-01-01", "2026-01-10")

	p1, err := o.CreatePayment(ctx, types.Payment{
		InvoiceID: inv1.ID, AmountCents: 6000, PaidAt: baseTime(), Method: "ach", Reference: "r1",
	})
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if p1.ID == "" || p1.Source != "manual" || p1.MatchedBy != "manual" || !p1.CreatedAt.Equal(baseTime()) {
		t.Fatalf("p1: %+v", p1)
	}
	clk.Advance(time.Minute)
	p2, err := o.CreatePayment(ctx, types.Payment{
		InvoiceID: inv1.ID, AmountCents: 4000, PaidAt: baseTime().Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("CreatePayment 2: %v", err)
	}
	list, err := o.ListPayments(ctx, inv1.ID)
	if err != nil || len(list) != 2 || list[0].ID != p1.ID || list[1].ID != p2.ID {
		t.Fatalf("ListPayments: %+v err=%v", list, err)
	}
	if err := o.UpdateInvoiceTotals(ctx, inv1.ID, 10000, 0, "paid"); err != nil {
		t.Fatalf("UpdateInvoiceTotals: %v", err)
	}
	gotInv, err := o.GetInvoice(ctx, inv1.ID)
	if err != nil || gotInv.PaidCents != 10000 || gotInv.WrittenOffCents != 0 || gotInv.Status != "paid" {
		t.Fatalf("invoice after totals: %+v err=%v", gotInv, err)
	}
	if err := o.UpdateInvoiceTotals(ctx, "inv_missing", 1, 0, "paid"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateInvoiceTotals missing err=%v", err)
	}

	if err := o.AllocatePayment(ctx, types.PaymentAllocation{PaymentID: p1.ID, InvoiceID: inv1.ID, AmountCents: 5000}); err != nil {
		t.Fatalf("AllocatePayment: %v", err)
	}
	if err := o.AllocatePayment(ctx, types.PaymentAllocation{PaymentID: p1.ID, InvoiceID: inv1.ID, AmountCents: 1000}); err != nil {
		t.Fatalf("AllocatePayment sum: %v", err)
	}
	if err := o.AllocatePayment(ctx, types.PaymentAllocation{PaymentID: p1.ID, InvoiceID: inv2.ID, AmountCents: 4000}); err != nil {
		t.Fatalf("AllocatePayment inv2: %v", err)
	}
	allocs, err := o.ListAllocations(ctx, p1.ID)
	if err != nil || len(allocs) != 2 {
		t.Fatalf("ListAllocations: %+v err=%v", allocs, err)
	}
	allocMap := map[types.ID]int64{}
	for _, a := range allocs {
		allocMap[a.InvoiceID] = a.AmountCents
	}
	if allocMap[inv1.ID] != 6000 || allocMap[inv2.ID] != 4000 {
		t.Fatalf("allocations: %+v", allocs)
	}
}

func TestApprovalsFlowAndGuard(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Appr Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-AP", 9000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)
	mv := 1

	a1, err := o.CreateApproval(ctx, types.Approval{
		CaseID: c.ID, Kind: "settlement", RequestedByRun: "run_1",
		Payload: []byte(`{"amount":8000}`), Recommendation: "accept",
		EvidenceIDs: []types.ID{"ev_a"}, MandateVersion: &mv, IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}
	if a1.ID == "" || a1.State != "pending" || a1.CreatedAt.IsZero() {
		t.Fatalf("a1: %+v", a1)
	}
	clk.Advance(time.Minute)
	a2, err := o.CreateApproval(ctx, types.Approval{CaseID: c.ID, Kind: "writeoff"})
	if err != nil {
		t.Fatalf("CreateApproval 2: %v", err)
	}
	got, err := o.GetApproval(ctx, a1.ID)
	if err != nil || got.Kind != "settlement" || string(got.Payload) != `{"amount":8000}` || len(got.EvidenceIDs) != 1 || got.MandateVersion == nil || *got.MandateVersion != 1 {
		t.Fatalf("GetApproval: %+v err=%v", got, err)
	}
	if _, err := o.GetApproval(ctx, "appr_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetApproval missing err=%v", err)
	}
	pending, err := o.PendingApprovalForCase(ctx, c.ID)
	if err != nil || pending.ID != a2.ID {
		t.Fatalf("PendingApprovalForCase: %+v err=%v", pending, err)
	}
	filtered, err := o.ListApprovals(ctx, types.ApprovalFilter{CaseID: c.ID, State: "pending", Limit: 10})
	if err != nil || len(filtered) != 2 || filtered[0].ID != a1.ID || filtered[1].ID != a2.ID {
		t.Fatalf("ListApprovals pending: %+v err=%v", filtered, err)
	}

	decidedAt := baseTime().Add(3 * time.Hour)
	dec, err := o.DecideApproval(ctx, a1.ID, "approved", "human:u1", "looks good", decidedAt)
	if err != nil {
		t.Fatalf("DecideApproval: %v", err)
	}
	if dec.State != "approved" || dec.DecidedBy != "human:u1" || dec.DecisionNote != "looks good" || dec.DecidedAt == nil || !dec.DecidedAt.Equal(decidedAt) {
		t.Fatalf("decided: %+v", dec)
	}
	// Guard: cannot decide a non-pending approval again.
	if _, err := o.DecideApproval(ctx, a1.ID, "refused", "human:u2", "nope", decidedAt); err == nil {
		t.Fatalf("DecideApproval non-pending should error")
	}
	if _, err := o.DecideApproval(ctx, a2.ID, "bogus", "human:u1", "", decidedAt); err == nil {
		t.Fatalf("DecideApproval invalid state should error")
	}
	if _, err := o.DecideApproval(ctx, "appr_missing", "approved", "u1", "", decidedAt); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DecideApproval missing err=%v", err)
	}
	// Refuse the second one and verify no pending remains.
	if _, err := o.DecideApproval(ctx, a2.ID, "refused", "human:u2", "no", decidedAt); err != nil {
		t.Fatalf("DecideApproval a2: %v", err)
	}
	if _, err := o.PendingApprovalForCase(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PendingApprovalForCase after decisions err=%v", err)
	}
	refused, err := o.ListApprovals(ctx, types.ApprovalFilter{CaseID: c.ID, State: "refused"})
	if err != nil || len(refused) != 1 || refused[0].ID != a2.ID {
		t.Fatalf("ListApprovals refused: %+v err=%v", refused, err)
	}
}

func TestMandatesVersioningAndExpiry(t *testing.T) {
	o, _ := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Mandate Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-M", 50000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)

	m1, err := o.CreateMandate(ctx, types.Mandate{
		CaseID: c.ID, FloorCents: 40000, MaxTermDays: 30, CreatedBy: "u1",
	})
	if err != nil {
		t.Fatalf("CreateMandate 1: %v", err)
	}
	if m1.Version != 1 || m1.Currency != "USD" || m1.MaxInstallments != 1 {
		t.Fatalf("m1: %+v", m1)
	}
	exp2 := baseTime().Add(time.Hour)
	m2, err := o.CreateMandate(ctx, types.Mandate{
		CaseID: c.ID, FloorCents: 42000, ExpiresAt: &exp2, CreatedBy: "u1", AllowLateFeeWaiver: true,
	})
	if err != nil {
		t.Fatalf("CreateMandate 2: %v", err)
	}
	if m2.Version != 2 || m2.ExpiresAt == nil || !m2.ExpiresAt.Equal(exp2) || !m2.AllowLateFeeWaiver {
		t.Fatalf("m2: %+v", m2)
	}
	// m2 is the highest valid before it expires.
	cur, err := o.CurrentMandate(ctx, c.ID, baseTime().Add(30*time.Minute))
	if err != nil || cur.ID != m2.ID || cur.Version != 2 {
		t.Fatalf("CurrentMandate before expiry: %+v err=%v", cur, err)
	}
	// After expiry it falls back to m1 (no expiry).
	cur, err = o.CurrentMandate(ctx, c.ID, baseTime().Add(2*time.Hour))
	if err != nil || cur.ID != m1.ID || cur.Version != 1 {
		t.Fatalf("CurrentMandate fallback: %+v err=%v", cur, err)
	}
	exp3 := baseTime().Add(3 * time.Hour)
	m3, err := o.CreateMandate(ctx, types.Mandate{CaseID: c.ID, FloorCents: 43000, ExpiresAt: &exp3, CreatedBy: "u2"})
	if err != nil {
		t.Fatalf("CreateMandate 3: %v", err)
	}
	if m3.Version != 3 {
		t.Fatalf("m3 version=%d", m3.Version)
	}
	exp4 := baseTime().Add(10 * time.Minute)
	m4, err := o.CreateMandate(ctx, types.Mandate{CaseID: c.ID, FloorCents: 44000, ExpiresAt: &exp4, CreatedBy: "u2"})
	if err != nil {
		t.Fatalf("CreateMandate 4: %v", err)
	}
	if m4.Version != 4 {
		t.Fatalf("m4 version=%d", m4.Version)
	}
	cur, err = o.CurrentMandate(ctx, c.ID, baseTime().Add(2*time.Hour))
	if err != nil || cur.ID != m3.ID || cur.Version != 3 {
		t.Fatalf("CurrentMandate should skip expired v4: %+v err=%v", cur, err)
	}
	list, err := o.ListMandates(ctx, c.ID)
	if err != nil || len(list) != 4 {
		t.Fatalf("ListMandates: %+v err=%v", list, err)
	}
	for i, want := range []int{4, 3, 2, 1} {
		if list[i].Version != want {
			t.Fatalf("ListMandates order: got %d at %d", list[i].Version, i)
		}
	}
	if _, err := o.CreateMandate(ctx, types.Mandate{CaseID: c.ID, Version: 1, FloorCents: 1, CreatedBy: "u1"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate mandate version err=%v", err)
	}
	// A case with no valid mandate returns ErrNotFound.
	d2 := mustDebtor(t, o, "No Mandate")
	inv2 := mustInvoice(t, o, d2.ID, "INV-M2", 1000, "2026-01-01", "2026-01-10")
	c2 := mustCaseFor(t, o, inv2, types.StateOpen)
	if _, err := o.CurrentMandate(ctx, c2.ID, baseTime()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CurrentMandate none err=%v", err)
	}
}

func TestPTPs(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "PTP Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-PTP", 20000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)

	p1, err := o.CreatePTP(ctx, types.PTP{CaseID: c.ID, AmountCents: 10000, DueDate: "2026-02-01"})
	if err != nil {
		t.Fatalf("CreatePTP 1: %v", err)
	}
	if p1.ID == "" || p1.State != "open" || p1.CreatedAt.IsZero() {
		t.Fatalf("p1: %+v", p1)
	}
	clk.Advance(time.Minute)
	p2, err := o.CreatePTP(ctx, types.PTP{CaseID: c.ID, AmountCents: 5000, DueDate: "2026-02-15", SourceMessageID: "msg_x"})
	if err != nil {
		t.Fatalf("CreatePTP 2: %v", err)
	}
	if p2.SourceMessageID != "msg_x" {
		t.Fatalf("p2 source: %+v", p2)
	}
	open, err := o.OpenPTP(ctx, c.ID)
	if err != nil || open.ID != p2.ID {
		t.Fatalf("OpenPTP newest: %+v err=%v", open, err)
	}
	list, err := o.ListPTPs(ctx, c.ID)
	if err != nil || len(list) != 2 || list[0].ID != p2.ID || list[1].ID != p1.ID {
		t.Fatalf("ListPTPs DESC: %+v err=%v", list, err)
	}
	if err := o.UpdatePTPState(ctx, p2.ID, "kept"); err != nil {
		t.Fatalf("UpdatePTPState: %v", err)
	}
	open, err = o.OpenPTP(ctx, c.ID)
	if err != nil || open.ID != p1.ID {
		t.Fatalf("OpenPTP remaining: %+v err=%v", open, err)
	}
	if err := o.UpdatePTPState(ctx, p1.ID, "broken"); err != nil {
		t.Fatalf("UpdatePTPState broken: %v", err)
	}
	if _, err := o.OpenPTP(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("OpenPTP none err=%v", err)
	}
	if err := o.UpdatePTPState(ctx, "ptp_missing", "kept"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdatePTPState missing err=%v", err)
	}
}

func TestSettlementsAndInstallments(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Settle Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-S", 60000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateNegotiating)

	s1, err := o.CreateSettlement(ctx, types.Settlement{
		CaseID: c.ID, Kind: "installments", TotalCents: 55000, WrittenOffCents: 5000,
		Terms: []byte(`{"months":2}`),
	})
	if err != nil {
		t.Fatalf("CreateSettlement 1: %v", err)
	}
	if s1.Version != 1 || s1.State != "proposed" || string(s1.Terms) != `{"months":2}` || s1.CreatedAt.IsZero() {
		t.Fatalf("s1: %+v", s1)
	}
	clk.Advance(time.Minute)
	s2, err := o.CreateSettlement(ctx, types.Settlement{CaseID: c.ID, Kind: "lump", TotalCents: 50000})
	if err != nil {
		t.Fatalf("CreateSettlement 2: %v", err)
	}
	if s2.Version != 2 || string(s2.Terms) != `{}` {
		t.Fatalf("s2: %+v", s2)
	}
	got, err := o.GetSettlement(ctx, s1.ID)
	if err != nil || got.TotalCents != 55000 || got.WrittenOffCents != 5000 {
		t.Fatalf("GetSettlement: %+v err=%v", got, err)
	}
	if _, err := o.GetSettlement(ctx, "set_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSettlement missing err=%v", err)
	}
	list, _ := o.ListSettlements(ctx, c.ID)
	if len(list) != 2 || list[0].ID != s1.ID || list[1].ID != s2.ID {
		t.Fatalf("ListSettlements: %+v", list)
	}

	agreedAt := baseTime().Add(2 * time.Hour)
	mv := 3
	s1.State = "agreed"
	s1.AgreedAt = &agreedAt
	s1.AgreementDocID = "doc_1"
	s1.MandateVersion = &mv
	s1.Terms = []byte(`{"months":3}`)
	upd, err := o.UpdateSettlement(ctx, s1)
	if err != nil {
		t.Fatalf("UpdateSettlement: %v", err)
	}
	if upd.State != "agreed" || upd.AgreedAt == nil || !upd.AgreedAt.Equal(agreedAt) || upd.AgreementDocID != "doc_1" ||
		upd.MandateVersion == nil || *upd.MandateVersion != 3 || string(upd.Terms) != `{"months":3}` {
		t.Fatalf("updated settlement: %+v", upd)
	}
	if _, err := o.UpdateSettlement(ctx, types.Settlement{ID: "set_missing", State: "agreed"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateSettlement missing err=%v", err)
	}

	i1, err := o.CreateInstallment(ctx, types.Installment{SettlementID: s1.ID, Seq: 1, AmountCents: 30000, DueDate: "2026-02-01"})
	if err != nil {
		t.Fatalf("CreateInstallment 1: %v", err)
	}
	if i1.ID == "" || i1.State != "due" {
		t.Fatalf("i1: %+v", i1)
	}
	if _, err := o.CreateInstallment(ctx, types.Installment{SettlementID: s1.ID, Seq: 2, AmountCents: 25000, DueDate: "2026-03-01"}); err != nil {
		t.Fatalf("CreateInstallment 2: %v", err)
	}
	if _, err := o.CreateInstallment(ctx, types.Installment{SettlementID: s1.ID, Seq: 1, AmountCents: 1, DueDate: "2026-02-01"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate installment seq err=%v", err)
	}
	insts, err := o.ListInstallments(ctx, s1.ID)
	if err != nil || len(insts) != 2 || insts[0].Seq != 1 || insts[1].Seq != 2 {
		t.Fatalf("ListInstallments: %+v err=%v", insts, err)
	}
	if err := o.UpdateInstallmentState(ctx, i1.ID, "paid", "pay_1"); err != nil {
		t.Fatalf("UpdateInstallmentState: %v", err)
	}
	insts, _ = o.ListInstallments(ctx, s1.ID)
	if insts[0].State != "paid" || insts[0].PaymentID != "pay_1" {
		t.Fatalf("installment after update: %+v", insts[0])
	}
	if err := o.UpdateInstallmentState(ctx, "ins_missing", "paid", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateInstallmentState missing err=%v", err)
	}
}

func TestDisputesEscalationsLegalDocsBundlesEvidenceAndLinks(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Legal Debtor")
	d2 := mustDebtor(t, o, "Related Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-L", 80000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateDisputed)

	disp, err := o.CreateDispute(ctx, types.Dispute{CaseID: c.ID, Reason: "not mine", ClaimedCents: 30000})
	if err != nil {
		t.Fatalf("CreateDispute: %v", err)
	}
	if disp.ID == "" || disp.State != "open" || disp.OpenedAt.IsZero() {
		t.Fatalf("disp: %+v", disp)
	}
	if got, err := o.GetDispute(ctx, disp.ID); err != nil || got.Reason != "not mine" || got.ClaimedCents != 30000 {
		t.Fatalf("GetDispute: %+v err=%v", got, err)
	}
	if _, err := o.GetDispute(ctx, "dsp_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetDispute missing err=%v", err)
	}
	closed := baseTime().Add(4 * time.Hour)
	disp.State = "resolved_creditor"
	disp.ClosedAt = &closed
	upd, err := o.UpdateDispute(ctx, disp)
	if err != nil || upd.State != "resolved_creditor" || upd.ClosedAt == nil || !upd.ClosedAt.Equal(closed) {
		t.Fatalf("UpdateDispute: %+v err=%v", upd, err)
	}
	if _, err := o.UpdateDispute(ctx, types.Dispute{ID: "dsp_missing", State: "conceded"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateDispute missing err=%v", err)
	}
	disps, err := o.ListDisputes(ctx, c.ID)
	if err != nil || len(disps) != 1 || disps[0].ID != disp.ID {
		t.Fatalf("ListDisputes: %+v err=%v", disps, err)
	}

	clk.Advance(time.Minute)
	esc, err := o.CreateEscalation(ctx, types.Escalation{CaseID: c.ID, Level: 2, PackID: "pack_a", DocID: "doc_a"})
	if err != nil {
		t.Fatalf("CreateEscalation: %v", err)
	}
	if esc.ID == "" || esc.State != "pending" || esc.At.IsZero() {
		t.Fatalf("esc: %+v", esc)
	}
	if _, err := o.CreateEscalation(ctx, types.Escalation{CaseID: c.ID, Level: 3, PackID: "pack_b"}); err != nil {
		t.Fatalf("CreateEscalation 2: %v", err)
	}
	escs, err := o.ListEscalations(ctx, c.ID)
	if err != nil || len(escs) != 2 || escs[0].ID != esc.ID || escs[0].DocID != "doc_a" || escs[0].Level != 2 {
		t.Fatalf("ListEscalations: %+v err=%v", escs, err)
	}

	doc, err := o.CreateLegalDoc(ctx, types.LegalDoc{
		CaseID: c.ID, PackID: "pack_a", Kind: "demand", TemplateID: "tpl_1",
		RenderedPath: "/tmp/demand.pdf", SHA256: "sha-doc", ApprovalID: "appr_1",
	})
	if err != nil {
		t.Fatalf("CreateLegalDoc: %v", err)
	}
	if doc.ID == "" || doc.CreatedAt.IsZero() {
		t.Fatalf("doc: %+v", doc)
	}
	gotDoc, err := o.GetLegalDoc(ctx, doc.ID)
	if err != nil || gotDoc.RenderedPath != "/tmp/demand.pdf" || gotDoc.ApprovalID != "appr_1" || gotDoc.SHA256 != "sha-doc" {
		t.Fatalf("GetLegalDoc: %+v err=%v", gotDoc, err)
	}
	if _, err := o.GetLegalDoc(ctx, "doc_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetLegalDoc missing err=%v", err)
	}
	docs, err := o.ListLegalDocs(ctx, c.ID)
	if err != nil || len(docs) != 1 || docs[0].ID != doc.ID {
		t.Fatalf("ListLegalDocs: %+v err=%v", docs, err)
	}

	bun, err := o.CreateBundle(ctx, types.EvidenceBundle{CaseID: c.ID, Path: "/tmp/bundle.zip", SHA256: "sha-bun"})
	if err != nil {
		t.Fatalf("CreateBundle: %v", err)
	}
	if bun.ID == "" || bun.CreatedAt.IsZero() {
		t.Fatalf("bun: %+v", bun)
	}
	buns, err := o.ListBundles(ctx, c.ID)
	if err != nil || len(buns) != 1 || buns[0].ID != bun.ID || buns[0].SHA256 != "sha-bun" {
		t.Fatalf("ListBundles: %+v err=%v", buns, err)
	}

	ev, err := o.CreateInvoiceEvidence(ctx, types.InvoiceEvidence{
		InvoiceID: inv.ID, Kind: "invoice_pdf", FilePath: "/tmp/inv.pdf", SHA256: "sha-ev", Note: "original",
	})
	if err != nil {
		t.Fatalf("CreateInvoiceEvidence: %v", err)
	}
	if ev.ID == "" || ev.AddedAt.IsZero() {
		t.Fatalf("ev: %+v", ev)
	}
	evs, err := o.ListInvoiceEvidence(ctx, inv.ID)
	if err != nil || len(evs) != 1 || evs[0].ID != ev.ID || evs[0].Note != "original" {
		t.Fatalf("ListInvoiceEvidence: %+v err=%v", evs, err)
	}

	link, err := o.CreateDebtorLink(ctx, types.DebtorLink{
		DebtorID: d.ID, RelatedDebtorID: d2.ID, Relation: "parent", Source: "registry",
	})
	if err != nil {
		t.Fatalf("CreateDebtorLink: %v", err)
	}
	if link.ID == "" || link.CreatedAt.IsZero() {
		t.Fatalf("link: %+v", link)
	}
	links, err := o.ListDebtorLinks(ctx, d.ID)
	if err != nil || len(links) != 1 || links[0].ID != link.ID || links[0].RelatedDebtorID != d2.ID || links[0].Relation != "parent" {
		t.Fatalf("ListDebtorLinks: %+v err=%v", links, err)
	}
}

func TestAgentTelemetryLookupCacheAndBudgets(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Agent Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-AG", 5000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)

	r1, err := o.CreateAgentRun(ctx, types.AgentRun{CaseID: c.ID, Trigger: "inbound"})
	if err != nil {
		t.Fatalf("CreateAgentRun: %v", err)
	}
	if r1.ID == "" || r1.StartedAt.IsZero() || r1.FinishedAt != nil {
		t.Fatalf("r1: %+v", r1)
	}
	clk.Advance(time.Minute)
	r2, err := o.CreateAgentRun(ctx, types.AgentRun{CaseID: c.ID, Trigger: "timer"})
	if err != nil {
		t.Fatalf("CreateAgentRun 2: %v", err)
	}
	fin := baseTime().Add(90 * time.Second)
	if err := o.FinishAgentRun(ctx, r1.ID, "replied", 3, 1234, "", fin); err != nil {
		t.Fatalf("FinishAgentRun: %v", err)
	}
	if err := o.FinishAgentRun(ctx, r2.ID, "failed", 1, 100, "boom", fin); err != nil {
		t.Fatalf("FinishAgentRun 2: %v", err)
	}
	if err := o.FinishAgentRun(ctx, "run_missing", "ok", 0, 0, "", fin); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FinishAgentRun missing err=%v", err)
	}
	runs, err := o.ListAgentRuns(ctx, c.ID, 0)
	if err != nil || len(runs) != 2 || runs[0].ID != r2.ID || runs[1].ID != r1.ID {
		t.Fatalf("ListAgentRuns DESC: %+v err=%v", runs, err)
	}
	if runs[1].Outcome != "replied" || runs[1].ModelCalls != 3 || runs[1].CostMicro != 1234 || runs[1].FinishedAt == nil || !runs[1].FinishedAt.Equal(fin) {
		t.Fatalf("finished run: %+v", runs[1])
	}
	if runs[0].Error != "boom" || runs[0].Outcome != "failed" {
		t.Fatalf("failed run: %+v", runs[0])
	}
	if limited, _ := o.ListAgentRuns(ctx, c.ID, 1); len(limited) != 1 || limited[0].ID != r2.ID {
		t.Fatalf("ListAgentRuns limit: %+v", limited)
	}

	llm1, err := o.RecordLLMCall(ctx, types.LLMCall{
		RunID: r1.ID, CaseID: c.ID, Task: "classify", Provider: "p", Model: "m",
		InputTokens: 100, OutputTokens: 20, CostMicro: 30, LatencyMS: 250,
	})
	if err != nil {
		t.Fatalf("RecordLLMCall: %v", err)
	}
	if llm1.ID == "" || llm1.At.IsZero() {
		t.Fatalf("llm1: %+v", llm1)
	}
	clk.Advance(time.Second)
	if _, err := o.RecordLLMCall(ctx, types.LLMCall{
		RunID: r1.ID, CaseID: c.ID, Task: "draft", Provider: "p", Model: "m", CostMicro: 20,
	}); err != nil {
		t.Fatalf("RecordLLMCall 2: %v", err)
	}
	llms, err := o.ListLLMCalls(ctx, c.ID, 10)
	if err != nil || len(llms) != 2 || llms[0].ID != llm1.ID || llms[1].Task != "draft" {
		t.Fatalf("ListLLMCalls: %+v err=%v", llms, err)
	}
	if lim, _ := o.ListLLMCalls(ctx, c.ID, 1); len(lim) != 1 || lim[0].ID != llm1.ID {
		t.Fatalf("ListLLMCalls limit: %+v", lim)
	}

	lk1, err := o.RecordLookupCall(ctx, types.LookupCall{
		CaseID: c.ID, ToolID: "registry", InputHash: "h1", Params: `{"q":1}`, CostMicro: 5,
		CallID: "call_1", Outcome: "ok", Verdict: "found",
	})
	if err != nil {
		t.Fatalf("RecordLookupCall: %v", err)
	}
	if lk1.ID == "" || lk1.At.IsZero() {
		t.Fatalf("lk1: %+v", lk1)
	}
	if _, err := o.RecordLookupCall(ctx, types.LookupCall{CaseID: c.ID, ToolID: "registry", InputHash: "h2", CostMicro: 7}); err != nil {
		t.Fatalf("RecordLookupCall 2: %v", err)
	}
	lks, err := o.ListLookupCalls(ctx, c.ID)
	if err != nil || len(lks) != 2 || lks[0].ID != lk1.ID || lks[0].Verdict != "found" || lks[0].Params != `{"q":1}` {
		t.Fatalf("ListLookupCalls: %+v err=%v", lks, err)
	}

	if _, err := o.GetLookupCache(ctx, "hash-missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetLookupCache missing err=%v", err)
	}
	if err := o.PutLookupCache(ctx, types.LookupCacheEntry{InputHash: "hash-1", Result: "r1", Verdict: "v1"}); err != nil {
		t.Fatalf("PutLookupCache: %v", err)
	}
	cache, err := o.GetLookupCache(ctx, "hash-1")
	if err != nil || cache.Result != "r1" || cache.Verdict != "v1" || cache.At.IsZero() {
		t.Fatalf("GetLookupCache: %+v err=%v", cache, err)
	}
	if err := o.PutLookupCache(ctx, types.LookupCacheEntry{InputHash: "hash-1", Result: "r2", Verdict: "v2"}); err != nil {
		t.Fatalf("PutLookupCache update: %v", err)
	}
	cache, _ = o.GetLookupCache(ctx, "hash-1")
	if cache.Result != "r2" || cache.Verdict != "v2" {
		t.Fatalf("cache not updated: %+v", cache)
	}

	if _, err := o.GetBudget(ctx, "org", "main"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetBudget missing err=%v", err)
	}
	// Spend with no row creates one with limit 0.
	if err := o.AddBudgetSpend(ctx, "case", string(c.ID), 250); err != nil {
		t.Fatalf("AddBudgetSpend new: %v", err)
	}
	b, err := o.GetBudget(ctx, "case", string(c.ID))
	if err != nil || b.LimitMicro != 0 || b.SpentMicro != 250 {
		t.Fatalf("budget created: %+v err=%v", b, err)
	}
	reset := baseTime().Add(24 * time.Hour)
	if err := o.SetBudget(ctx, types.Budget{Scope: "case", Ref: string(c.ID), LimitMicro: 1000, SpentMicro: 250, ResetsAt: &reset}); err != nil {
		t.Fatalf("SetBudget update: %v", err)
	}
	if err := o.AddBudgetSpend(ctx, "case", string(c.ID), 300); err != nil {
		t.Fatalf("AddBudgetSpend existing: %v", err)
	}
	b, _ = o.GetBudget(ctx, "case", string(c.ID))
	if b.LimitMicro != 1000 || b.SpentMicro != 550 || b.ResetsAt == nil || !b.ResetsAt.Equal(reset) {
		t.Fatalf("budget after spend: %+v", b)
	}
	if err := o.SetBudget(ctx, types.Budget{Scope: "org", Ref: "main", LimitMicro: 5000, SpentMicro: 0}); err != nil {
		t.Fatalf("SetBudget org: %v", err)
	}
	b, _ = o.GetBudget(ctx, "org", "main")
	if b.LimitMicro != 5000 || b.SpentMicro != 0 || b.ResetsAt != nil {
		t.Fatalf("org budget: %+v", b)
	}
}

func TestSafetyDNCAndFirewall(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "DNC Debtor")
	inv := mustInvoice(t, o, d.ID, "INV-DNC", 1000, "2026-01-01", "2026-01-10")
	c := mustCaseFor(t, o, inv, types.StateOpen)

	e1, err := o.AddDNC(ctx, types.DNCEntry{Scope: "email", ValueNorm: "user@example.com", Reason: "opt_out", CaseID: c.ID})
	if err != nil {
		t.Fatalf("AddDNC: %v", err)
	}
	if e1.ID == "" || !e1.CreatedAt.Equal(baseTime()) || e1.CaseID != c.ID {
		t.Fatalf("e1: %+v", e1)
	}
	// Upsert on (scope, value_norm): same row, updated reason, no duplicate.
	clk.Advance(time.Hour)
	e2, err := o.AddDNC(ctx, types.DNCEntry{Scope: "email", ValueNorm: "user@example.com", Reason: "complaint", CaseID: c.ID})
	if err != nil {
		t.Fatalf("AddDNC upsert: %v", err)
	}
	if e2.ID != e1.ID || !e2.CreatedAt.Equal(e1.CreatedAt) || e2.Reason != "complaint" {
		t.Fatalf("dnc upsert: old=%+v new=%+v", e1, e2)
	}
	all, err := o.ListDNC(ctx, 10, 0)
	if err != nil || len(all) != 1 {
		t.Fatalf("ListDNC after upsert: %+v err=%v", all, err)
	}
	if yes, err := o.IsDNC(ctx, "email", "USER@EXAMPLE.COM"); err != nil || !yes {
		t.Fatalf("IsDNC case-insensitive: yes=%v err=%v", yes, err)
	}
	if yes, err := o.IsDNC(ctx, "phone", "user@example.com"); err != nil || yes {
		t.Fatalf("IsDNC wrong scope: yes=%v err=%v", yes, err)
	}
	if yes, err := o.IsDNC(ctx, "email", "other@example.com"); err != nil || yes {
		t.Fatalf("IsDNC unknown: yes=%v err=%v", yes, err)
	}

	// Add two more entries with distinct timestamps and verify DESC order + paging.
	clk.Advance(time.Minute)
	e3, err := o.AddDNC(ctx, types.DNCEntry{Scope: "phone", ValueNorm: "+15550001", Reason: "human"})
	if err != nil {
		t.Fatalf("AddDNC phone: %v", err)
	}
	clk.Advance(time.Minute)
	e4, err := o.AddDNC(ctx, types.DNCEntry{Scope: "domain", ValueNorm: "example.org", Reason: "treg_451"})
	if err != nil {
		t.Fatalf("AddDNC domain: %v", err)
	}
	listed, err := o.ListDNC(ctx, 10, 0)
	if err != nil || len(listed) != 3 || listed[0].ID != e4.ID || listed[1].ID != e3.ID || listed[2].ID != e1.ID {
		t.Fatalf("ListDNC DESC: %+v err=%v", listed, err)
	}
	page, err := o.ListDNC(ctx, 1, 0)
	if err != nil || len(page) != 1 || page[0].ID != e4.ID {
		t.Fatalf("ListDNC page1: %+v err=%v", page, err)
	}
	page, err = o.ListDNC(ctx, 1, 1)
	if err != nil || len(page) != 1 || page[0].ID != e3.ID {
		t.Fatalf("ListDNC page2: %+v err=%v", page, err)
	}

	// Firewall blocks newest first.
	for i, at := range []time.Time{baseTime(), baseTime().Add(time.Minute), baseTime().Add(2 * time.Minute)} {
		if err := o.RecordFirewallBlock(ctx, types.FirewallBlock{
			Rule: "forbidden_phrase", Detail: "d", At: at,
		}); err != nil {
			t.Fatalf("RecordFirewallBlock %d: %v", i, err)
		}
	}
	blocks, err := o.ListFirewallBlocks(ctx, 10)
	if err != nil || len(blocks) != 3 {
		t.Fatalf("ListFirewallBlocks: %+v err=%v", blocks, err)
	}
	if !blocks[0].At.Equal(baseTime().Add(2*time.Minute)) || !blocks[2].At.Equal(baseTime()) || blocks[0].ID == "" {
		t.Fatalf("firewall order: %+v", blocks)
	}
	limited, err := o.ListFirewallBlocks(ctx, 2)
	if err != nil || len(limited) != 2 || !limited[0].At.Equal(baseTime().Add(2*time.Minute)) {
		t.Fatalf("ListFirewallBlocks limit: %+v err=%v", limited, err)
	}
}

func TestWebhooks(t *testing.T) {
	o, clk := newExtOrg(t)
	ctx := testCtx(t)
	w1, err := o.EnqueueWebhook(ctx, types.WebhookOut{Event: "message.sent", Payload: `{"id":"m1"}`, URL: "https://hook.test/1"})
	if err != nil {
		t.Fatalf("EnqueueWebhook: %v", err)
	}
	if w1.ID == "" || w1.State != "pending" || w1.Attempts != 0 || !w1.CreatedAt.Equal(baseTime()) {
		t.Fatalf("w1: %+v", w1)
	}
	clk.Advance(time.Minute)
	w2, err := o.EnqueueWebhook(ctx, types.WebhookOut{Event: "case.closed", Payload: `{}`, URL: "https://hook.test/2"})
	if err != nil {
		t.Fatalf("EnqueueWebhook 2: %v", err)
	}
	pending, err := o.ListPendingWebhooks(ctx, 0)
	if err != nil || len(pending) != 2 || pending[0].ID != w1.ID || pending[1].ID != w2.ID {
		t.Fatalf("ListPendingWebhooks: %+v err=%v", pending, err)
	}
	if err := o.MarkWebhook(ctx, w1.ID, "delivered", 2); err != nil {
		t.Fatalf("MarkWebhook: %v", err)
	}
	pending, _ = o.ListPendingWebhooks(ctx, 10)
	if len(pending) != 1 || pending[0].ID != w2.ID {
		t.Fatalf("pending after mark: %+v", pending)
	}
	var state string
	var attempts int
	if err := o.db.QueryRowContext(ctx, `SELECT state, attempts FROM webhook_out WHERE id = ?`, string(w1.ID)).Scan(&state, &attempts); err != nil {
		t.Fatalf("read webhook: %v", err)
	}
	if state != "delivered" || attempts != 2 {
		t.Fatalf("webhook state=%q attempts=%d", state, attempts)
	}
	if err := o.MarkWebhook(ctx, "wh_missing", "delivered", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MarkWebhook missing err=%v", err)
	}
}

func TestUpdateCaseAndListCasesDue(t *testing.T) {
	o, _ := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Due Debtor")
	duePast := baseTime().Add(-time.Hour)
	dueEarliest := baseTime().Add(-3 * time.Hour)
	dueFuture := baseTime().Add(time.Hour)
	dueTerminal := baseTime().Add(-2 * time.Hour)

	mk := func(num string, state types.CaseState, next *time.Time) types.Case {
		inv := mustInvoice(t, o, d.ID, num, 1000, "2026-01-01", "2026-01-10")
		c, err := o.CreateCase(ctx, types.Case{
			InvoiceID: inv.ID, DebtorID: d.ID, State: state, NextActionAt: next, NextActionKind: "chase",
		})
		if err != nil {
			t.Fatalf("CreateCase %s: %v", num, err)
		}
		return c
	}
	c1 := mk("D1", types.StateInContact, &duePast)
	c2 := mk("D2", types.StateNegotiating, &dueEarliest)
	c3 := mk("D3", types.StateInContact, &dueFuture)
	_ = mk("D4", types.StatePaidOnTime, &dueTerminal)
	c5 := mk("D5", types.StateOpen, nil)

	due, err := o.ListCasesDue(ctx, baseTime(), 10)
	if err != nil || len(due) != 2 || due[0].ID != c2.ID || due[1].ID != c1.ID {
		t.Fatalf("ListCasesDue: %+v err=%v", due, err)
	}
	due1, err := o.ListCasesDue(ctx, baseTime(), 1)
	if err != nil || len(due1) != 1 || due1[0].ID != c2.ID {
		t.Fatalf("ListCasesDue limit: %+v err=%v", due1, err)
	}
	// After the future action time has passed, c3 joins the queue.
	dueLater, err := o.ListCasesDue(ctx, baseTime().Add(2*time.Hour), 10)
	if err != nil || len(dueLater) != 3 || dueLater[2].ID != c3.ID {
		t.Fatalf("ListCasesDue later: %+v err=%v", dueLater, err)
	}

	closed := baseTime().Add(5 * time.Hour)
	updated := types.Case{
		ID:              c5.ID,
		State:           types.StateNegotiating,
		Rung:            2,
		Autonomy:        types.AutonomyAutonomousWithinMandate,
		NextActionAt:    &dueFuture,
		NextActionKind:  "send_settlement",
		HoldReason:      "awaiting_reply",
		PrevState:       types.StateOpen,
		EscalationLevel: 1,
		ClosedAt:        &closed,
		CloseReason:     "manual",
	}
	got, err := o.UpdateCase(ctx, updated)
	if err != nil {
		t.Fatalf("UpdateCase: %v", err)
	}
	if got.State != types.StateNegotiating || got.Rung != 2 || got.Autonomy != types.AutonomyAutonomousWithinMandate ||
		got.NextActionAt == nil || !got.NextActionAt.Equal(dueFuture) || got.NextActionKind != "send_settlement" ||
		got.HoldReason != "awaiting_reply" || got.PrevState != types.StateOpen || got.EscalationLevel != 1 ||
		got.ClosedAt == nil || !got.ClosedAt.Equal(closed) || got.CloseReason != "manual" {
		t.Fatalf("UpdateCase result: %+v", got)
	}
	if _, err := o.UpdateCase(ctx, types.Case{ID: "case_missing", State: types.StateOpen, Autonomy: types.AutonomyDraftOnly}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateCase missing err=%v", err)
	}
}

func TestComputeMetrics(t *testing.T) {
	o, _ := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Metrics Debtor")

	// Invoice/case A: paid on time, 7 days to pay.
	A := mustInvoice(t, o, d.ID, "A", 10000, "2026-01-01", "2026-01-10")
	if err := o.UpdateInvoiceTotals(ctx, A.ID, 10000, 0, "paid"); err != nil {
		t.Fatal(err)
	}
	cA := mustCaseFor(t, o, A, types.StatePaidOnTime)
	if _, err := o.CreatePayment(ctx, types.Payment{InvoiceID: A.ID, AmountCents: 10000, PaidAt: time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	// Invoice/case B: paid late, 13 days to pay.
	B := mustInvoice(t, o, d.ID, "B", 20000, "2026-01-02", "2026-01-12")
	o.UpdateInvoiceTotals(ctx, B.ID, 20000, 0, "paid")
	mustCaseFor(t, o, B, types.StatePaidLate)
	if _, err := o.CreatePayment(ctx, types.Payment{InvoiceID: B.ID, AmountCents: 20000, PaidAt: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	// Invoice/case C: open, not yet due (due Jan 20, today Jan 15), outstanding 30000.
	C := mustInvoice(t, o, d.ID, "C", 30000, "2026-01-03", "2026-01-20")
	cC := mustCaseFor(t, o, C, types.StateInContact)
	// Invoice/case D: open, past due, paid 5000 of 40000 -> 35000 overdue.
	D := mustInvoice(t, o, d.ID, "D", 40000, "2025-12-01", "2025-12-31")
	o.UpdateInvoiceTotals(ctx, D.ID, 5000, 0, "open")
	mustCaseFor(t, o, D, types.StatePastDue)
	// Invoice/case E: written off entirely (terminal state).
	E := mustInvoice(t, o, d.ID, "E", 7000, "2025-12-05", "2025-12-20")
	o.UpdateInvoiceTotals(ctx, E.ID, 0, 7000, "open")
	mustCaseFor(t, o, E, types.StateWrittenOff)
	// Invoice/case F: settled, 6 days to pay.
	F := mustInvoice(t, o, d.ID, "F", 12000, "2026-01-04", "2026-01-14")
	o.UpdateInvoiceTotals(ctx, F.ID, 12000, 0, "paid")
	mustCaseFor(t, o, F, types.StateSettled)
	if _, err := o.CreatePayment(ctx, types.Payment{InvoiceID: F.ID, AmountCents: 12000, PaidAt: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}

	// Messages: 2 outbound, 1 inbound.
	o.CreateMessage(ctx, types.Message{CaseID: cA.ID, Direction: "outbound"})
	o.CreateMessage(ctx, types.Message{CaseID: cA.ID, Direction: "outbound"})
	o.CreateMessage(ctx, types.Message{CaseID: cA.ID, Direction: "inbound"})
	// PTPs: 1 open, 1 kept, 1 broken.
	for _, st := range []string{"open", "kept", "broken"} {
		if _, err := o.CreatePTP(ctx, types.PTP{CaseID: cA.ID, AmountCents: 100, DueDate: "2026-02-01", State: st}); err != nil {
			t.Fatal(err)
		}
	}
	// Approvals: 1 pending, 1 approved.
	if _, err := o.CreateApproval(ctx, types.Approval{CaseID: cA.ID, Kind: "settlement"}); err != nil {
		t.Fatal(err)
	}
	appr, err := o.CreateApproval(ctx, types.Approval{CaseID: cA.ID, Kind: "writeoff"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.DecideApproval(ctx, appr.ID, "approved", "u1", "ok", baseTime()); err != nil {
		t.Fatal(err)
	}
	if err := o.RecordFirewallBlock(ctx, types.FirewallBlock{Rule: "r", At: baseTime()}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.RecordLLMCall(ctx, types.LLMCall{CaseID: cA.ID, Task: "t1", Provider: "p", Model: "m", CostMicro: 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.RecordLLMCall(ctx, types.LLMCall{CaseID: cA.ID, Task: "t2", Provider: "p", Model: "m", CostMicro: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.RecordLookupCall(ctx, types.LookupCall{CaseID: cC.ID, ToolID: "t", InputHash: "h1", CostMicro: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.RecordLookupCall(ctx, types.LookupCall{CaseID: cC.ID, ToolID: "t", InputHash: "h2", CostMicro: 7}); err != nil {
		t.Fatal(err)
	}

	m, err := o.ComputeMetrics(ctx)
	if err != nil {
		t.Fatalf("ComputeMetrics: %v", err)
	}
	if m.InvoicesTotal != 6 || m.InvoicesOpen != 3 {
		t.Errorf("invoice counts total=%d open=%d", m.InvoicesTotal, m.InvoicesOpen)
	}
	if m.InvoicesPaidOnTime != 1 || m.InvoicesPaidLate != 1 || m.InvoicesSettled != 1 || m.InvoicesWrittenOff != 1 {
		t.Errorf("state counts: %+v", m)
	}
	if m.OutstandingCents != 65000 {
		t.Errorf("OutstandingCents = %d, want 65000", m.OutstandingCents)
	}
	if m.OverdueCents != 35000 {
		t.Errorf("OverdueCents = %d, want 35000", m.OverdueCents)
	}
	if m.RecoveredCents != 42000 {
		t.Errorf("RecoveredCents = %d, want 42000", m.RecoveredCents)
	}
	if m.WrittenOffCents != 7000 {
		t.Errorf("WrittenOffCents = %d, want 7000", m.WrittenOffCents)
	}
	if math.Abs(m.PaidOnTimePct-50) > 1e-9 {
		t.Errorf("PaidOnTimePct = %v, want 50", m.PaidOnTimePct)
	}
	if want := 26.0 / 3.0; math.Abs(m.AvgDaysToPay-want) > 1e-9 {
		t.Errorf("AvgDaysToPay = %v, want %v", m.AvgDaysToPay, want)
	}
	if m.MessagesSent != 2 || m.RepliesReceived != 1 {
		t.Errorf("messages sent=%d received=%d", m.MessagesSent, m.RepliesReceived)
	}
	if m.PTPsOpen != 1 || m.PTPsKept != 1 || m.PTPsBroken != 1 {
		t.Errorf("ptps: %+v", m)
	}
	if m.ApprovalsPending != 1 || m.FirewallBlocks != 1 {
		t.Errorf("approvals=%d blocks=%d", m.ApprovalsPending, m.FirewallBlocks)
	}
	if m.LLMCostMicro != 50 || m.LookupCostMicro != 12 || m.DiscoveryLookups != 2 {
		t.Errorf("costs llm=%d lookup=%d count=%d", m.LLMCostMicro, m.LookupCostMicro, m.DiscoveryLookups)
	}

	// Empty org returns zeroed metrics without division errors.
	o2, _ := newExtOrg(t)
	empty, err := o2.ComputeMetrics(ctx)
	if err != nil {
		t.Fatalf("ComputeMetrics empty: %v", err)
	}
	if empty != (types.Metrics{}) {
		t.Fatalf("empty metrics = %+v, want zero", empty)
	}
}

func TestAgingBucketsBoundaries(t *testing.T) {
	o, _ := newExtOrg(t)
	ctx := testCtx(t)
	d := mustDebtor(t, o, "Aging Debtor")
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	mk := func(num string, amount int64, due string, paid int64, status string) {
		inv := mustInvoice(t, o, d.ID, num, amount, "2025-01-01", due)
		if paid != 0 || status != "" {
			if status == "" {
				status = "open"
			}
			if err := o.UpdateInvoiceTotals(ctx, inv.ID, paid, 0, status); err != nil {
				t.Fatalf("UpdateInvoiceTotals %s: %v", num, err)
			}
		}
	}
	// current: due in future and due today.
	mk("cur1", 1000, "2026-01-20", 0, "")
	mk("cur2", 2000, "2026-01-15", 0, "")
	// 1-30: 1 day, 5 days (partial), 30 days.
	mk("b1", 3000, "2026-01-14", 0, "")
	mk("b2", 1200, "2026-01-10", 200, "")
	mk("b3", 4000, "2025-12-16", 0, "")
	// 31-60: 31 and 60 days.
	mk("b4", 5000, "2025-12-15", 0, "")
	mk("b5", 6000, "2025-11-16", 0, "")
	// 61-90: 61 and 90 days.
	mk("b6", 7000, "2025-11-15", 0, "")
	mk("b7", 8000, "2025-10-17", 0, "")
	// 90+: 91 and much older.
	mk("b8", 9000, "2025-10-16", 0, "")
	mk("b9", 10000, "2025-09-01", 0, "")
	// Paid invoices are excluded regardless of due date.
	mk("paid", 50000, "2025-01-01", 50000, "paid")

	buckets, err := o.AgingBuckets(ctx, now)
	if err != nil {
		t.Fatalf("AgingBuckets: %v", err)
	}
	if len(buckets) != 5 {
		t.Fatalf("len(buckets) = %d", len(buckets))
	}
	want := []types.AgingBucket{
		{Label: "current", MinDays: 0, MaxDays: 0, Count: 2, TotalCents: 3000},
		{Label: "1-30", MinDays: 1, MaxDays: 30, Count: 3, TotalCents: 3000 + 1000 + 4000},
		{Label: "31-60", MinDays: 31, MaxDays: 60, Count: 2, TotalCents: 11000},
		{Label: "61-90", MinDays: 61, MaxDays: 90, Count: 2, TotalCents: 15000},
		{Label: "90+", MinDays: 91, MaxDays: 0, Count: 2, TotalCents: 19000},
	}
	for i := range want {
		if buckets[i] != want[i] {
			t.Errorf("bucket %d = %+v, want %+v", i, buckets[i], want[i])
		}
	}
}
