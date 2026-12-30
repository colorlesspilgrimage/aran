package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Payments ---

const paymentCols = `id, invoice_id, amount_cents, paid_at, method, reference, source, matched_by, created_at`

func scanPayment(sc rowScanner) (types.Payment, error) {
	var p types.Payment
	var id, invoiceID, paidAt, created string
	if err := sc.Scan(&id, &invoiceID, &p.AmountCents, &paidAt, &p.Method, &p.Reference, &p.Source, &p.MatchedBy, &created); err != nil {
		return types.Payment{}, err
	}
	pt, err := parseTime(paidAt)
	if err != nil {
		return types.Payment{}, err
	}
	ct, err := parseTime(created)
	if err != nil {
		return types.Payment{}, err
	}
	p.ID = types.ID(id)
	p.InvoiceID = types.ID(invoiceID)
	p.PaidAt = pt
	p.CreatedAt = ct
	return p, nil
}

func (o *Org) CreatePayment(ctx context.Context, p types.Payment) (types.Payment, error) {
	if err := o.ready(); err != nil {
		return types.Payment{}, err
	}
	if p.ID == "" {
		p.ID = types.NewID("pay")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = o.Now()
	}
	p.CreatedAt = p.CreatedAt.UTC()
	if p.PaidAt.IsZero() {
		p.PaidAt = p.CreatedAt
	}
	p.PaidAt = p.PaidAt.UTC()
	if p.Source == "" {
		p.Source = "manual"
	}
	if p.MatchedBy == "" {
		p.MatchedBy = "manual"
	}
	_, err := o.db.ExecContext(ctx,
		`INSERT INTO payment (`+paymentCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(p.ID), string(p.InvoiceID), p.AmountCents, fmtTime(p.PaidAt), p.Method,
		p.Reference, p.Source, p.MatchedBy, fmtTime(p.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.Payment{}, duplicate("payment "+p.ID.String(), err)
		}
		return types.Payment{}, fmt.Errorf("store: create payment: %w", err)
	}
	return p, nil
}

func (o *Org) ListPayments(ctx context.Context, invoiceID types.ID) ([]types.Payment, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+paymentCols+` FROM payment WHERE invoice_id = ? ORDER BY paid_at ASC, created_at ASC, rowid ASC`,
		string(invoiceID))
	if err != nil {
		return nil, fmt.Errorf("store: list payments: %w", err)
	}
	defer rows.Close()
	out := []types.Payment{}
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan payment: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) UpdateInvoiceTotals(ctx context.Context, invoiceID types.ID, paidCents, writtenOffCents int64, status string) error {
	if err := o.ready(); err != nil {
		return err
	}
	res, err := o.db.ExecContext(ctx,
		`UPDATE invoice SET paid_cents = ?, written_off_cents = ?, status = ? WHERE id = ?`,
		paidCents, writtenOffCents, status, string(invoiceID))
	if err != nil {
		return fmt.Errorf("store: update invoice totals: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("invoice " + invoiceID.String())
	}
	return nil
}

func (o *Org) AllocatePayment(ctx context.Context, a types.PaymentAllocation) error {
	if err := o.ready(); err != nil {
		return err
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO payment_allocation (payment_id, invoice_id, amount_cents)
		VALUES (?, ?, ?)
		ON CONFLICT(payment_id, invoice_id) DO UPDATE SET
			amount_cents = payment_allocation.amount_cents + excluded.amount_cents`,
		string(a.PaymentID), string(a.InvoiceID), a.AmountCents)
	if err != nil {
		return fmt.Errorf("store: allocate payment: %w", err)
	}
	return nil
}

func (o *Org) ListAllocations(ctx context.Context, paymentID types.ID) ([]types.PaymentAllocation, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT payment_id, invoice_id, amount_cents FROM payment_allocation
		 WHERE payment_id = ? ORDER BY invoice_id ASC`, string(paymentID))
	if err != nil {
		return nil, fmt.Errorf("store: list allocations: %w", err)
	}
	defer rows.Close()
	out := []types.PaymentAllocation{}
	for rows.Next() {
		var a types.PaymentAllocation
		var pid, iid string
		if err := rows.Scan(&pid, &iid, &a.AmountCents); err != nil {
			return nil, fmt.Errorf("store: scan allocation: %w", err)
		}
		a.PaymentID = types.ID(pid)
		a.InvoiceID = types.ID(iid)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Approvals ---

const approvalCols = `id, case_id, kind, requested_by_run, payload, recommendation, evidence_ids, mandate_version, state, decided_by, decided_at, decision_note, idempotency_key, created_at`

func scanApproval(sc rowScanner) (types.Approval, error) {
	var a types.Approval
	var id, caseID, kind, requestedBy, payload, recommendation, evidence, state, decisionNote, idem, created string
	var mandateVersion sql.NullInt64
	var decidedBy, decidedAt sql.NullString
	if err := sc.Scan(&id, &caseID, &kind, &requestedBy, &payload, &recommendation, &evidence,
		&mandateVersion, &state, &decidedBy, &decidedAt, &decisionNote, &idem, &created); err != nil {
		return types.Approval{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.Approval{}, err
	}
	decidedAtPtr, err := parseTimePtr(decidedAt)
	if err != nil {
		return types.Approval{}, err
	}
	evIDs, err := decodeIDList(evidence)
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: decode approval evidence ids: %w", err)
	}
	a = types.Approval{
		ID:             types.ID(id),
		CaseID:         types.ID(caseID),
		Kind:           kind,
		RequestedByRun: requestedBy,
		Payload:        jsonField(payload),
		Recommendation: recommendation,
		EvidenceIDs:    evIDs,
		MandateVersion: intPtr(mandateVersion),
		State:          state,
		DecisionNote:   decisionNote,
		IdempotencyKey: idem,
		CreatedAt:      createdAt,
		DecidedAt:      decidedAtPtr,
	}
	if decidedBy.Valid {
		a.DecidedBy = decidedBy.String
	}
	return a, nil
}

func (o *Org) CreateApproval(ctx context.Context, a types.Approval) (types.Approval, error) {
	if err := o.ready(); err != nil {
		return types.Approval{}, err
	}
	if a.ID == "" {
		a.ID = types.NewID("appr")
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = o.Now()
	}
	a.CreatedAt = a.CreatedAt.UTC()
	if a.State == "" {
		a.State = "pending"
	}
	if a.EvidenceIDs == nil {
		a.EvidenceIDs = []types.ID{}
	}
	payload := defaultJSONObject(a.Payload)
	a.Payload = json.RawMessage(payload)
	evJSON, err := encodeIDList(a.EvidenceIDs)
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: encode approval evidence ids: %w", err)
	}
	a.DecidedAt = utcTimePtr(a.DecidedAt)
	_, err = o.db.ExecContext(ctx, `
		INSERT INTO approval (`+approvalCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(a.ID), string(a.CaseID), a.Kind, a.RequestedByRun, string(payload),
		a.Recommendation, evJSON, anyIntPtr(a.MandateVersion), a.State,
		nullableString(a.DecidedBy), fmtTimePtr(a.DecidedAt), a.DecisionNote,
		a.IdempotencyKey, fmtTime(a.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.Approval{}, duplicate("approval "+a.ID.String(), err)
		}
		return types.Approval{}, fmt.Errorf("store: create approval: %w", err)
	}
	return a, nil
}

func (o *Org) GetApproval(ctx context.Context, id types.ID) (types.Approval, error) {
	if err := o.ready(); err != nil {
		return types.Approval{}, err
	}
	a, err := scanApproval(o.db.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Approval{}, notFound("approval " + id.String())
	}
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: get approval: %w", err)
	}
	return a, nil
}

func (o *Org) ListApprovals(ctx context.Context, f types.ApprovalFilter) ([]types.Approval, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	q := `SELECT ` + approvalCols + ` FROM approval`
	var conds []string
	var args []any
	if f.CaseID != "" {
		conds = append(conds, "case_id = ?")
		args = append(args, string(f.CaseID))
	}
	if f.State != "" {
		conds = append(conds, "state = ?")
		args = append(args, f.State)
	}
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	limit := defaultLimit(f.Limit)
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	q += " ORDER BY created_at ASC, rowid ASC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := o.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list approvals: %w", err)
	}
	defer rows.Close()
	out := []types.Approval{}
	for rows.Next() {
		a, err := scanApproval(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan approval: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func validDecisionState(state string) bool {
	switch state {
	case "approved", "edited", "refused", "expired":
		return true
	}
	return false
}

func (o *Org) DecideApproval(ctx context.Context, id types.ID, state, decidedBy, note string, at time.Time) (types.Approval, error) {
	if err := o.ready(); err != nil {
		return types.Approval{}, err
	}
	if !validDecisionState(state) {
		return types.Approval{}, fmt.Errorf("store: invalid approval decision state %q", state)
	}
	if at.IsZero() {
		at = o.Now()
	}
	at = at.UTC()

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: decide approval: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var cur string
	err = tx.QueryRowContext(ctx, `SELECT state FROM approval WHERE id = ?`, string(id)).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return types.Approval{}, notFound("approval " + id.String())
	}
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: read approval state: %w", err)
	}
	if cur != "pending" {
		return types.Approval{}, fmt.Errorf("store: approval %s is %s, not pending", id, cur)
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE approval SET state = ?, decided_by = ?, decided_at = ?, decision_note = ?
		WHERE id = ? AND state = 'pending'`,
		state, nullableString(decidedBy), fmtTime(at), note, string(id))
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: decide approval: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return types.Approval{}, err
	}
	if n != 1 {
		return types.Approval{}, fmt.Errorf("store: approval %s was not pending", id)
	}
	updated, err := scanApproval(tx.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval WHERE id = ?`, string(id)))
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: read decided approval: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.Approval{}, fmt.Errorf("store: decide approval commit: %w", err)
	}
	return updated, nil
}

func (o *Org) PendingApprovalForCase(ctx context.Context, caseID types.ID) (types.Approval, error) {
	if err := o.ready(); err != nil {
		return types.Approval{}, err
	}
	a, err := scanApproval(o.db.QueryRowContext(ctx,
		`SELECT `+approvalCols+` FROM approval
		 WHERE case_id = ? AND state = 'pending'
		 ORDER BY created_at DESC, rowid DESC LIMIT 1`, string(caseID)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Approval{}, notFound("pending approval for case " + caseID.String())
	}
	if err != nil {
		return types.Approval{}, fmt.Errorf("store: pending approval for case: %w", err)
	}
	return a, nil
}

// --- Mandates ---

const mandateCols = `id, case_id, version, floor_cents, currency, max_installments, max_term_days, max_discount_bps, allow_late_fee_waiver, expires_at, created_by, created_at`

func scanMandate(sc rowScanner) (types.Mandate, error) {
	var m types.Mandate
	var id, caseID, currency, createdBy, created string
	var allow int
	var expiresAt sql.NullString
	if err := sc.Scan(&id, &caseID, &m.Version, &m.FloorCents, &currency,
		&m.MaxInstallments, &m.MaxTermDays, &m.MaxDiscountBps, &allow,
		&expiresAt, &createdBy, &created); err != nil {
		return types.Mandate{}, err
	}
	exp, err := parseTimePtr(expiresAt)
	if err != nil {
		return types.Mandate{}, err
	}
	ct, err := parseTime(created)
	if err != nil {
		return types.Mandate{}, err
	}
	m.ID = types.ID(id)
	m.CaseID = types.ID(caseID)
	m.Currency = currency
	m.AllowLateFeeWaiver = allow != 0
	m.ExpiresAt = exp
	m.CreatedBy = createdBy
	m.CreatedAt = ct
	return m, nil
}

func (o *Org) CreateMandate(ctx context.Context, m types.Mandate) (types.Mandate, error) {
	if err := o.ready(); err != nil {
		return types.Mandate{}, err
	}
	if m.ID == "" {
		m.ID = types.NewID("mnd")
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = o.Now()
	}
	m.CreatedAt = m.CreatedAt.UTC()
	if m.Currency == "" {
		m.Currency = "USD"
	}
	if m.MaxInstallments == 0 {
		m.MaxInstallments = 1
	}
	m.ExpiresAt = utcTimePtr(m.ExpiresAt)

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.Mandate{}, fmt.Errorf("store: create mandate: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if m.Version == 0 {
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(version), 0) + 1 FROM mandate WHERE case_id = ?`,
			string(m.CaseID)).Scan(&m.Version); err != nil {
			return types.Mandate{}, fmt.Errorf("store: mandate next version: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO mandate (`+mandateCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(m.ID), string(m.CaseID), m.Version, m.FloorCents, m.Currency,
		m.MaxInstallments, m.MaxTermDays, m.MaxDiscountBps, boolToInt(m.AllowLateFeeWaiver),
		fmtTimePtr(m.ExpiresAt), m.CreatedBy, fmtTime(m.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.Mandate{}, duplicate(fmt.Sprintf("mandate case=%s version=%d", m.CaseID, m.Version), err)
		}
		return types.Mandate{}, fmt.Errorf("store: create mandate: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.Mandate{}, fmt.Errorf("store: create mandate commit: %w", err)
	}
	return m, nil
}

func (o *Org) CurrentMandate(ctx context.Context, caseID types.ID, now time.Time) (types.Mandate, error) {
	if err := o.ready(); err != nil {
		return types.Mandate{}, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+mandateCols+` FROM mandate WHERE case_id = ? ORDER BY version DESC, rowid DESC`,
		string(caseID))
	if err != nil {
		return types.Mandate{}, fmt.Errorf("store: current mandate: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanMandate(rows)
		if err != nil {
			return types.Mandate{}, fmt.Errorf("store: scan mandate: %w", err)
		}
		if m.ExpiresAt == nil || m.ExpiresAt.After(now) {
			return m, nil
		}
	}
	if err := rows.Err(); err != nil {
		return types.Mandate{}, err
	}
	return types.Mandate{}, notFound("current mandate for case " + caseID.String())
}

func (o *Org) ListMandates(ctx context.Context, caseID types.ID) ([]types.Mandate, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+mandateCols+` FROM mandate WHERE case_id = ? ORDER BY version DESC, rowid DESC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list mandates: %w", err)
	}
	defer rows.Close()
	out := []types.Mandate{}
	for rows.Next() {
		m, err := scanMandate(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan mandate: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Promises to pay ---

const ptpCols = `id, case_id, amount_cents, due_date, source_message_id, state, created_at`

func scanPTP(sc rowScanner) (types.PTP, error) {
	var p types.PTP
	var id, caseID, dueDate, state, created string
	var sourceMsgID sql.NullString
	if err := sc.Scan(&id, &caseID, &p.AmountCents, &dueDate, &sourceMsgID, &state, &created); err != nil {
		return types.PTP{}, err
	}
	ct, err := parseTime(created)
	if err != nil {
		return types.PTP{}, err
	}
	p.ID = types.ID(id)
	p.CaseID = types.ID(caseID)
	p.DueDate = types.Date(dueDate)
	if sourceMsgID.Valid {
		p.SourceMessageID = types.ID(sourceMsgID.String)
	}
	p.State = state
	p.CreatedAt = ct
	return p, nil
}

func (o *Org) CreatePTP(ctx context.Context, p types.PTP) (types.PTP, error) {
	if err := o.ready(); err != nil {
		return types.PTP{}, err
	}
	if p.ID == "" {
		p.ID = types.NewID("ptp")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = o.Now()
	}
	p.CreatedAt = p.CreatedAt.UTC()
	if p.State == "" {
		p.State = "open"
	}
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO ptp (`+ptpCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(p.ID), string(p.CaseID), p.AmountCents, string(p.DueDate),
		nullableID(p.SourceMessageID), p.State, fmtTime(p.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.PTP{}, duplicate("ptp "+p.ID.String(), err)
		}
		return types.PTP{}, fmt.Errorf("store: create ptp: %w", err)
	}
	return p, nil
}

func (o *Org) UpdatePTPState(ctx context.Context, id types.ID, state string) error {
	if err := o.ready(); err != nil {
		return err
	}
	res, err := o.db.ExecContext(ctx, `UPDATE ptp SET state = ? WHERE id = ?`, state, string(id))
	if err != nil {
		return fmt.Errorf("store: update ptp state: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("ptp " + id.String())
	}
	return nil
}

func (o *Org) ListPTPs(ctx context.Context, caseID types.ID) ([]types.PTP, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+ptpCols+` FROM ptp WHERE case_id = ? ORDER BY created_at DESC, rowid DESC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list ptps: %w", err)
	}
	defer rows.Close()
	out := []types.PTP{}
	for rows.Next() {
		p, err := scanPTP(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan ptp: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) OpenPTP(ctx context.Context, caseID types.ID) (types.PTP, error) {
	if err := o.ready(); err != nil {
		return types.PTP{}, err
	}
	p, err := scanPTP(o.db.QueryRowContext(ctx,
		`SELECT `+ptpCols+` FROM ptp WHERE case_id = ? AND state = 'open'
		 ORDER BY created_at DESC, rowid DESC LIMIT 1`, string(caseID)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.PTP{}, notFound("open ptp for case " + caseID.String())
	}
	if err != nil {
		return types.PTP{}, fmt.Errorf("store: open ptp: %w", err)
	}
	return p, nil
}

// --- Settlements ---

const settlementCols = `id, case_id, version, kind, total_cents, written_off_cents, terms, state, agreement_doc_id, agreed_at, mandate_version, created_at`

func scanSettlement(sc rowScanner) (types.Settlement, error) {
	var s types.Settlement
	var id, caseID, kind, state, created string
	var termsStr string
	var agreementDocID, agreedAt sql.NullString
	var mandateVersion sql.NullInt64
	if err := sc.Scan(&id, &caseID, &s.Version, &kind, &s.TotalCents, &s.WrittenOffCents,
		&termsStr, &state, &agreementDocID, &agreedAt, &mandateVersion, &created); err != nil {
		return types.Settlement{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.Settlement{}, err
	}
	agreedPtr, err := parseTimePtr(agreedAt)
	if err != nil {
		return types.Settlement{}, err
	}
	s.ID = types.ID(id)
	s.CaseID = types.ID(caseID)
	s.Kind = kind
	s.Terms = jsonField(termsStr)
	s.State = state
	if agreementDocID.Valid {
		s.AgreementDocID = types.ID(agreementDocID.String)
	}
	s.AgreedAt = agreedPtr
	s.MandateVersion = intPtr(mandateVersion)
	s.CreatedAt = createdAt
	return s, nil
}

func (o *Org) CreateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error) {
	if err := o.ready(); err != nil {
		return types.Settlement{}, err
	}
	if s.ID == "" {
		s.ID = types.NewID("set")
	}
	if s.CreatedAt.IsZero() {
		s.CreatedAt = o.Now()
	}
	s.CreatedAt = s.CreatedAt.UTC()
	if s.State == "" {
		s.State = "proposed"
	}
	terms := defaultJSONObject(s.Terms)
	s.Terms = json.RawMessage(terms)
	s.AgreedAt = utcTimePtr(s.AgreedAt)

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.Settlement{}, fmt.Errorf("store: create settlement: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if s.Version == 0 {
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(version), 0) + 1 FROM settlement WHERE case_id = ?`,
			string(s.CaseID)).Scan(&s.Version); err != nil {
			return types.Settlement{}, fmt.Errorf("store: settlement next version: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO settlement (`+settlementCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(s.ID), string(s.CaseID), s.Version, s.Kind, s.TotalCents, s.WrittenOffCents,
		string(terms), s.State, nullableID(s.AgreementDocID), fmtTimePtr(s.AgreedAt),
		anyIntPtr(s.MandateVersion), fmtTime(s.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.Settlement{}, duplicate("settlement "+s.ID.String(), err)
		}
		return types.Settlement{}, fmt.Errorf("store: create settlement: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.Settlement{}, fmt.Errorf("store: create settlement commit: %w", err)
	}
	return s, nil
}

func (o *Org) GetSettlement(ctx context.Context, id types.ID) (types.Settlement, error) {
	if err := o.ready(); err != nil {
		return types.Settlement{}, err
	}
	s, err := scanSettlement(o.db.QueryRowContext(ctx,
		`SELECT `+settlementCols+` FROM settlement WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Settlement{}, notFound("settlement " + id.String())
	}
	if err != nil {
		return types.Settlement{}, fmt.Errorf("store: get settlement: %w", err)
	}
	return s, nil
}

func (o *Org) UpdateSettlement(ctx context.Context, s types.Settlement) (types.Settlement, error) {
	if err := o.ready(); err != nil {
		return types.Settlement{}, err
	}
	terms := defaultJSONObject(s.Terms)
	s.AgreedAt = utcTimePtr(s.AgreedAt)
	res, err := o.db.ExecContext(ctx, `
		UPDATE settlement SET state = ?, agreed_at = ?, agreement_doc_id = ?, mandate_version = ?, terms = ?
		WHERE id = ?`,
		s.State, fmtTimePtr(s.AgreedAt), nullableID(s.AgreementDocID), anyIntPtr(s.MandateVersion),
		string(terms), string(s.ID))
	if err != nil {
		return types.Settlement{}, fmt.Errorf("store: update settlement: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return types.Settlement{}, err
	}
	if n == 0 {
		return types.Settlement{}, notFound("settlement " + s.ID.String())
	}
	return o.GetSettlement(ctx, s.ID)
}

func (o *Org) ListSettlements(ctx context.Context, caseID types.ID) ([]types.Settlement, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+settlementCols+` FROM settlement WHERE case_id = ?
		 ORDER BY created_at ASC, version ASC, rowid ASC`, string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list settlements: %w", err)
	}
	defer rows.Close()
	out := []types.Settlement{}
	for rows.Next() {
		s, err := scanSettlement(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan settlement: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Installments ---

const installmentCols = `id, settlement_id, seq, amount_cents, due_date, state, payment_id`

func scanInstallment(sc rowScanner) (types.Installment, error) {
	var i types.Installment
	var id, settlementID, dueDate, state string
	var paymentID sql.NullString
	if err := sc.Scan(&id, &settlementID, &i.Seq, &i.AmountCents, &dueDate, &state, &paymentID); err != nil {
		return types.Installment{}, err
	}
	i.ID = types.ID(id)
	i.SettlementID = types.ID(settlementID)
	i.DueDate = types.Date(dueDate)
	i.State = state
	if paymentID.Valid {
		i.PaymentID = types.ID(paymentID.String)
	}
	return i, nil
}

func (o *Org) CreateInstallment(ctx context.Context, i types.Installment) (types.Installment, error) {
	if err := o.ready(); err != nil {
		return types.Installment{}, err
	}
	if i.ID == "" {
		i.ID = types.NewID("ins")
	}
	if i.State == "" {
		i.State = "due"
	}
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO installment (`+installmentCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(i.ID), string(i.SettlementID), i.Seq, i.AmountCents, string(i.DueDate),
		i.State, nullableID(i.PaymentID)); err != nil {
		if isUniqueConstraint(err) {
			return types.Installment{}, duplicate(fmt.Sprintf("installment settlement=%s seq=%d", i.SettlementID, i.Seq), err)
		}
		return types.Installment{}, fmt.Errorf("store: create installment: %w", err)
	}
	return i, nil
}

func (o *Org) ListInstallments(ctx context.Context, settlementID types.ID) ([]types.Installment, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+installmentCols+` FROM installment WHERE settlement_id = ? ORDER BY seq ASC, id ASC`,
		string(settlementID))
	if err != nil {
		return nil, fmt.Errorf("store: list installments: %w", err)
	}
	defer rows.Close()
	out := []types.Installment{}
	for rows.Next() {
		i, err := scanInstallment(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan installment: %w", err)
		}
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) UpdateInstallmentState(ctx context.Context, id types.ID, state string, paymentID types.ID) error {
	if err := o.ready(); err != nil {
		return err
	}
	res, err := o.db.ExecContext(ctx,
		`UPDATE installment SET state = ?, payment_id = ? WHERE id = ?`,
		state, nullableID(paymentID), string(id))
	if err != nil {
		return fmt.Errorf("store: update installment state: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("installment " + id.String())
	}
	return nil
}
