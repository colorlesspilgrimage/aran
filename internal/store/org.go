package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Debtors ---

const debtorCols = `id, kind, name, legal_name, risk_score, notes, created_at`

func scanDebtor(sc rowScanner, extra ...any) (types.Debtor, error) {
	var d types.Debtor
	var id, kind, created string
	dest := []any{&id, &kind, &d.Name, &d.LegalName, &d.RiskScore, &d.Notes, &created}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return types.Debtor{}, err
	}
	t, err := parseTime(created)
	if err != nil {
		return types.Debtor{}, err
	}
	d.ID = types.ID(id)
	d.Kind = types.DebtorKind(kind)
	d.CreatedAt = t
	return d, nil
}

func (o *Org) CreateDebtor(ctx context.Context, d types.Debtor) (types.Debtor, error) {
	if err := o.ready(); err != nil {
		return types.Debtor{}, err
	}
	if d.ID == "" {
		d.ID = types.NewID("dbr")
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = o.Now()
	}
	d.CreatedAt = d.CreatedAt.UTC()
	_, err := o.db.ExecContext(ctx,
		`INSERT INTO debtor (id, kind, name, legal_name, risk_score, notes, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(d.ID), string(d.Kind), d.Name, d.LegalName, d.RiskScore, d.Notes, fmtTime(d.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.Debtor{}, duplicate("debtor "+d.ID.String(), err)
		}
		return types.Debtor{}, fmt.Errorf("store: create debtor: %w", err)
	}
	return d, nil
}

func (o *Org) GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error) {
	if err := o.ready(); err != nil {
		return types.Debtor{}, err
	}
	d, err := scanDebtor(o.db.QueryRowContext(ctx,
		`SELECT `+debtorCols+` FROM debtor WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Debtor{}, notFound("debtor " + id.String())
	}
	if err != nil {
		return types.Debtor{}, fmt.Errorf("store: get debtor: %w", err)
	}
	return d, nil
}

// AppendDebtorNote appends a line to the debtor's notes/history.
func (o *Org) AppendDebtorNote(ctx context.Context, debtorID types.ID, note string) error {
	if err := o.ready(); err != nil {
		return err
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return nil
	}
	d, err := o.GetDebtor(ctx, debtorID)
	if err != nil {
		return err
	}
	notes := strings.TrimSpace(d.Notes)
	if notes != "" {
		notes += "\n"
	}
	notes += note
	res, err := o.db.ExecContext(ctx, `UPDATE debtor SET notes = ? WHERE id = ?`, notes, string(debtorID))
	if err != nil {
		return fmt.Errorf("store: append debtor note: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("debtor " + debtorID.String())
	}
	return nil
}

func (o *Org) ListDebtors(ctx context.Context, limit, offset int) ([]types.Debtor, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+debtorCols+`, rowid FROM debtor`)
	if err != nil {
		return nil, fmt.Errorf("store: list debtors: %w", err)
	}
	defer rows.Close()
	type item struct {
		d     types.Debtor
		rowid int64
	}
	var items []item
	for rows.Next() {
		var rowid int64
		d, err := scanDebtor(rows, &rowid)
		if err != nil {
			return nil, fmt.Errorf("store: scan debtor: %w", err)
		}
		items = append(items, item{d: d, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.d.CreatedAt.Equal(b.d.CreatedAt) {
			return a.d.CreatedAt.After(b.d.CreatedAt)
		}
		return a.rowid > b.rowid
	})
	out := make([]types.Debtor, len(items))
	for i := range items {
		out[i] = items[i].d
	}
	return slicePage(out, offset, limit), nil
}

// --- Invoices ---

const invoiceCols = `id, number, debtor_id, amount_cents, currency, issue_date, due_date, terms_days, description, status, paid_cents, written_off_cents, source, external_ref, created_at`

func scanInvoice(sc rowScanner, extra ...any) (types.Invoice, error) {
	var inv types.Invoice
	var id, debtorID, issueDate, dueDate, created string
	dest := []any{
		&id, &inv.Number, &debtorID, &inv.AmountCents, &inv.Currency,
		&issueDate, &dueDate, &inv.TermsDays, &inv.Description, &inv.Status,
		&inv.PaidCents, &inv.WrittenOffCents, &inv.Source, &inv.ExternalRef, &created,
	}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return types.Invoice{}, err
	}
	t, err := parseTime(created)
	if err != nil {
		return types.Invoice{}, err
	}
	inv.ID = types.ID(id)
	inv.DebtorID = types.ID(debtorID)
	inv.IssueDate = types.Date(issueDate)
	inv.DueDate = types.Date(dueDate)
	inv.CreatedAt = t
	return inv, nil
}

func (o *Org) CreateInvoice(ctx context.Context, inv types.Invoice) (types.Invoice, error) {
	if err := o.ready(); err != nil {
		return types.Invoice{}, err
	}
	if inv.ID == "" {
		inv.ID = types.NewID("inv")
	}
	if inv.CreatedAt.IsZero() {
		inv.CreatedAt = o.Now()
	}
	inv.CreatedAt = inv.CreatedAt.UTC()
	if inv.Currency == "" {
		inv.Currency = "USD"
	}
	if inv.Status == "" {
		inv.Status = "open"
	}
	if inv.Source == "" {
		inv.Source = "manual"
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO invoice (id, number, debtor_id, amount_cents, currency, issue_date, due_date,
			terms_days, description, status, paid_cents, written_off_cents, source, external_ref, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(inv.ID), inv.Number, string(inv.DebtorID), inv.AmountCents, inv.Currency,
		string(inv.IssueDate), string(inv.DueDate), inv.TermsDays, inv.Description, inv.Status,
		inv.PaidCents, inv.WrittenOffCents, inv.Source, inv.ExternalRef, fmtTime(inv.CreatedAt))
	if err != nil {
		if inv.ExternalRef != "" && isUniqueConstraint(err) {
			return types.Invoice{}, duplicate(fmt.Sprintf("invoice external_ref %q", inv.ExternalRef), err)
		}
		return types.Invoice{}, fmt.Errorf("store: create invoice: %w", err)
	}
	return inv, nil
}

func (o *Org) GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error) {
	if err := o.ready(); err != nil {
		return types.Invoice{}, err
	}
	inv, err := scanInvoice(o.db.QueryRowContext(ctx,
		`SELECT `+invoiceCols+` FROM invoice WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Invoice{}, notFound("invoice " + id.String())
	}
	if err != nil {
		return types.Invoice{}, fmt.Errorf("store: get invoice: %w", err)
	}
	return inv, nil
}

func (o *Org) ListInvoices(ctx context.Context, limit, offset int) ([]types.Invoice, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+invoiceCols+`, rowid FROM invoice`)
	if err != nil {
		return nil, fmt.Errorf("store: list invoices: %w", err)
	}
	defer rows.Close()
	type item struct {
		inv   types.Invoice
		rowid int64
	}
	var items []item
	for rows.Next() {
		var rowid int64
		inv, err := scanInvoice(rows, &rowid)
		if err != nil {
			return nil, fmt.Errorf("store: scan invoice: %w", err)
		}
		items = append(items, item{inv: inv, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.inv.CreatedAt.Equal(b.inv.CreatedAt) {
			return a.inv.CreatedAt.After(b.inv.CreatedAt)
		}
		return a.rowid > b.rowid
	})
	out := make([]types.Invoice, len(items))
	for i := range items {
		out[i] = items[i].inv
	}
	return slicePage(out, offset, limit), nil
}

// --- Cases ---

const caseCols = `id, invoice_id, debtor_id, state, rung, autonomy, next_action_at, next_action_kind, hold_reason, prev_state, escalation_level, opened_at, closed_at, close_reason`

func scanCase(sc rowScanner, extra ...any) (types.Case, error) {
	var c types.Case
	var id, invoiceID, debtorID, state, autonomy, nextKind, holdReason, prevState, openedAt, closeReason string
	var nextAt, closedAt sql.NullString
	dest := []any{
		&id, &invoiceID, &debtorID, &state, &c.Rung, &autonomy,
		&nextAt, &nextKind, &holdReason, &prevState, &c.EscalationLevel,
		&openedAt, &closedAt, &closeReason,
	}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return types.Case{}, err
	}
	opened, err := parseTime(openedAt)
	if err != nil {
		return types.Case{}, err
	}
	nextAction, err := parseTimePtr(nextAt)
	if err != nil {
		return types.Case{}, err
	}
	closed, err := parseTimePtr(closedAt)
	if err != nil {
		return types.Case{}, err
	}
	c.ID = types.ID(id)
	c.InvoiceID = types.ID(invoiceID)
	c.DebtorID = types.ID(debtorID)
	c.State = types.CaseState(state)
	c.Autonomy = types.Autonomy(autonomy)
	c.NextActionAt = nextAction
	c.NextActionKind = nextKind
	c.HoldReason = holdReason
	c.PrevState = types.CaseState(prevState)
	c.OpenedAt = opened
	c.ClosedAt = closed
	c.CloseReason = closeReason
	return c, nil
}

func getCaseQuery(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id types.ID) (types.Case, error) {
	c, err := scanCase(q.QueryRowContext(ctx,
		`SELECT `+caseCols+` FROM case_file WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Case{}, notFound("case " + id.String())
	}
	if err != nil {
		return types.Case{}, fmt.Errorf("store: get case: %w", err)
	}
	return c, nil
}

func (o *Org) CreateCase(ctx context.Context, c types.Case) (types.Case, error) {
	if err := o.ready(); err != nil {
		return types.Case{}, err
	}
	if c.ID == "" {
		c.ID = types.NewID("case")
	}
	if c.State == "" {
		c.State = types.StateOpen
	}
	if c.Autonomy == "" {
		c.Autonomy = types.AutonomyApproveSensitive
	}
	if c.OpenedAt.IsZero() {
		c.OpenedAt = o.Now()
	}
	c.OpenedAt = c.OpenedAt.UTC()
	if c.NextActionAt != nil {
		t := c.NextActionAt.UTC()
		c.NextActionAt = &t
	}
	if c.ClosedAt != nil {
		t := c.ClosedAt.UTC()
		c.ClosedAt = &t
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO case_file (id, invoice_id, debtor_id, state, rung, autonomy, next_action_at,
			next_action_kind, hold_reason, prev_state, escalation_level, opened_at, closed_at, close_reason)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(c.ID), string(c.InvoiceID), string(c.DebtorID), string(c.State), c.Rung, string(c.Autonomy),
		fmtTimePtr(c.NextActionAt), c.NextActionKind, c.HoldReason, string(c.PrevState), c.EscalationLevel,
		fmtTime(c.OpenedAt), fmtTimePtr(c.ClosedAt), c.CloseReason)
	if err != nil {
		if isUniqueConstraint(err) {
			return types.Case{}, duplicate("case for invoice "+c.InvoiceID.String(), err)
		}
		return types.Case{}, fmt.Errorf("store: create case: %w", err)
	}
	return c, nil
}

func (o *Org) GetCase(ctx context.Context, id types.ID) (types.Case, error) {
	if err := o.ready(); err != nil {
		return types.Case{}, err
	}
	return getCaseQuery(ctx, o.db, id)
}

func (o *Org) ListCases(ctx context.Context, f types.CaseFilter) ([]types.Case, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	q := `SELECT ` + caseCols + `, rowid FROM case_file`
	var args []any
	if len(f.States) > 0 {
		ph := make([]string, len(f.States))
		for i, s := range f.States {
			ph[i] = "?"
			args = append(args, string(s))
		}
		q += ` WHERE state IN (` + strings.Join(ph, ",") + `)`
	}
	rows, err := o.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list cases: %w", err)
	}
	defer rows.Close()
	type item struct {
		c     types.Case
		rowid int64
	}
	var items []item
	for rows.Next() {
		var rowid int64
		c, err := scanCase(rows, &rowid)
		if err != nil {
			return nil, fmt.Errorf("store: scan case: %w", err)
		}
		items = append(items, item{c: c, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.c.OpenedAt.Equal(b.c.OpenedAt) {
			return a.c.OpenedAt.After(b.c.OpenedAt)
		}
		return a.rowid > b.rowid
	})
	out := make([]types.Case, len(items))
	for i := range items {
		out[i] = items[i].c
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	return slicePage(out, f.Offset, limit), nil
}

// --- Transitions + audit ---

func (o *Org) RecordTransition(ctx context.Context, tr types.CaseTransition) (types.Case, error) {
	if err := o.ready(); err != nil {
		return types.Case{}, err
	}
	if tr.CaseID == "" {
		return types.Case{}, errors.New("store: transition requires a case id")
	}

	o.auditMu.Lock()
	defer o.auditMu.Unlock()

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.Case{}, fmt.Errorf("store: record transition: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := getCaseQuery(ctx, tx, tr.CaseID); err != nil {
		return types.Case{}, err
	}
	if tr.ID == "" {
		tr.ID = types.NewID("tr")
	}
	if tr.At.IsZero() {
		tr.At = o.Now()
	}
	tr.At = tr.At.UTC()
	if tr.EvidenceIDs == nil {
		tr.EvidenceIDs = []types.ID{}
	}
	evidenceJSON, err := json.Marshal(tr.EvidenceIDs)
	if err != nil {
		return types.Case{}, fmt.Errorf("store: marshal evidence ids: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO case_transition (id, case_id, from_state, to_state, event, actor, reason, evidence_ids, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(tr.ID), string(tr.CaseID), string(tr.From), string(tr.To), string(tr.Event),
		tr.Actor, tr.Reason, string(evidenceJSON), fmtTime(tr.At)); err != nil {
		return types.Case{}, fmt.Errorf("store: insert transition: %w", err)
	}
	if tr.To.Terminal() {
		if _, err := tx.ExecContext(ctx,
			`UPDATE case_file SET state = ?, closed_at = ?, close_reason = ? WHERE id = ?`,
			string(tr.To), fmtTime(tr.At), tr.Reason, string(tr.CaseID)); err != nil {
			return types.Case{}, fmt.Errorf("store: close case: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE case_file SET state = ? WHERE id = ?`,
			string(tr.To), string(tr.CaseID)); err != nil {
			return types.Case{}, fmt.Errorf("store: update case state: %w", err)
		}
	}
	payload, err := json.Marshal(tr)
	if err != nil {
		return types.Case{}, fmt.Errorf("store: marshal transition payload: %w", err)
	}
	if _, err := o.appendAuditTx(ctx, tx, audit.Event{
		Kind:    "case.transition",
		Actor:   tr.Actor,
		CaseID:  tr.CaseID,
		Payload: payload,
	}); err != nil {
		return types.Case{}, err
	}
	updated, err := getCaseQuery(ctx, tx, tr.CaseID)
	if err != nil {
		return types.Case{}, err
	}
	if err := tx.Commit(); err != nil {
		return types.Case{}, fmt.Errorf("store: record transition commit: %w", err)
	}
	return updated, nil
}

func (o *Org) ListTransitions(ctx context.Context, caseID types.ID) ([]types.CaseTransition, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx, `
		SELECT id, case_id, from_state, to_state, event, actor, reason, evidence_ids, at, rowid
		FROM case_transition WHERE case_id = ?`, string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list transitions: %w", err)
	}
	defer rows.Close()
	type item struct {
		tr    types.CaseTransition
		rowid int64
	}
	var items []item
	for rows.Next() {
		var tr types.CaseTransition
		var id, caseID, from, to, event, actor, reason, evidence, at string
		var rowid int64
		if err := rows.Scan(&id, &caseID, &from, &to, &event, &actor, &reason, &evidence, &at, &rowid); err != nil {
			return nil, fmt.Errorf("store: scan transition: %w", err)
		}
		atTime, err := parseTime(at)
		if err != nil {
			return nil, err
		}
		var evIDs []types.ID
		if strings.TrimSpace(evidence) != "" && evidence != "null" {
			if err := json.Unmarshal([]byte(evidence), &evIDs); err != nil {
				return nil, fmt.Errorf("store: decode evidence ids: %w", err)
			}
		}
		tr = types.CaseTransition{
			ID:          types.ID(id),
			CaseID:      types.ID(caseID),
			From:        types.CaseState(from),
			To:          types.CaseState(to),
			Event:       types.Event(event),
			Actor:       actor,
			Reason:      reason,
			EvidenceIDs: evIDs,
			At:          atTime,
		}
		items = append(items, item{tr: tr, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.tr.At.Equal(b.tr.At) {
			return a.tr.At.Before(b.tr.At)
		}
		return a.rowid < b.rowid
	})
	out := make([]types.CaseTransition, len(items))
	for i := range items {
		out[i] = items[i].tr
	}
	return out, nil
}

// --- Audit ---

func (o *Org) AppendAudit(ctx context.Context, ev audit.Event) (audit.Event, error) {
	if err := o.ready(); err != nil {
		return audit.Event{}, err
	}
	o.auditMu.Lock()
	defer o.auditMu.Unlock()

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return audit.Event{}, fmt.Errorf("store: append audit: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	out, err := o.appendAuditTx(ctx, tx, ev)
	if err != nil {
		return audit.Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return audit.Event{}, fmt.Errorf("store: append audit commit: %w", err)
	}
	return out, nil
}

// appendAuditTx appends inside tx. Callers must hold o.auditMu.
func (o *Org) appendAuditTx(ctx context.Context, tx *sql.Tx, ev audit.Event) (audit.Event, error) {
	var lastSeq int64
	var lastHash string
	err := tx.QueryRowContext(ctx,
		`SELECT seq, hash FROM audit_event ORDER BY seq DESC LIMIT 1`).Scan(&lastSeq, &lastHash)
	if errors.Is(err, sql.ErrNoRows) {
		lastSeq = 0
		lastHash = audit.GenesisHash
	} else if err != nil {
		return audit.Event{}, fmt.Errorf("store: read audit head: %w", err)
	}
	ev.Seq = lastSeq + 1
	ev.PrevHash = lastHash
	if ev.ID == "" {
		ev.ID = types.NewID("ev")
	}
	if ev.At.IsZero() {
		ev.At = o.Now()
	}
	ev.At = ev.At.UTC()
	if len(ev.Payload) == 0 {
		ev.Payload = json.RawMessage(`{}`)
	}
	payload := make([]byte, len(ev.Payload))
	copy(payload, ev.Payload)
	ev.Payload = payload
	h, err := audit.ComputeHash(lastHash, ev)
	if err != nil {
		return audit.Event{}, fmt.Errorf("store: hash audit event: %w", err)
	}
	ev.Hash = h
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO audit_event (seq, id, at, actor, kind, case_id, payload, prev_hash, hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.Seq, string(ev.ID), fmtTime(ev.At), ev.Actor, ev.Kind, string(ev.CaseID),
		string(ev.Payload), ev.PrevHash, ev.Hash); err != nil {
		return audit.Event{}, fmt.Errorf("store: insert audit event: %w", err)
	}
	return ev, nil
}

func scanAudit(sc rowScanner) (audit.Event, error) {
	var ev audit.Event
	var id, at, actor, kind, caseID, payload, prevHash, hash string
	if err := sc.Scan(&ev.Seq, &id, &at, &actor, &kind, &caseID, &payload, &prevHash, &hash); err != nil {
		return audit.Event{}, err
	}
	t, err := parseTime(at)
	if err != nil {
		return audit.Event{}, err
	}
	ev.ID = types.ID(id)
	ev.At = t
	ev.Actor = actor
	ev.Kind = kind
	ev.CaseID = types.ID(caseID)
	if payload == "" {
		payload = "{}"
	}
	ev.Payload = json.RawMessage(payload)
	ev.PrevHash = prevHash
	ev.Hash = hash
	return ev, nil
}

func (o *Org) ListAudit(ctx context.Context, afterSeq int64, limit int) ([]audit.Event, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = -1
	}
	rows, err := o.db.QueryContext(ctx, `
		SELECT seq, id, at, actor, kind, case_id, payload, prev_hash, hash
		FROM audit_event WHERE seq > ? ORDER BY seq ASC LIMIT ?`, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list audit: %w", err)
	}
	defer rows.Close()
	out := []audit.Event{}
	for rows.Next() {
		ev, err := scanAudit(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan audit: %w", err)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) VerifyAudit(ctx context.Context) error {
	if err := o.ready(); err != nil {
		return err
	}
	rows, err := o.db.QueryContext(ctx, `
		SELECT seq, id, at, actor, kind, case_id, payload, prev_hash, hash
		FROM audit_event ORDER BY seq ASC`)
	if err != nil {
		return fmt.Errorf("store: verify audit: %w", err)
	}
	defer rows.Close()
	var events []audit.Event
	for rows.Next() {
		ev, err := scanAudit(rows)
		if err != nil {
			return fmt.Errorf("store: scan audit: %w", err)
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	if events[0].Seq != 1 {
		return &audit.ErrChainBroken{Seq: events[0].Seq, Reason: "chain does not start at seq 1"}
	}
	if events[0].PrevHash != audit.GenesisHash {
		return &audit.ErrChainBroken{Seq: events[0].Seq, Reason: "genesis prev_hash mismatch"}
	}
	return audit.Verify(events)
}

// --- Jobs ---

func (o *Org) EnqueueJob(ctx context.Context, j types.Job) error {
	if err := o.ready(); err != nil {
		return err
	}
	if j.ID == "" {
		j.ID = types.NewID("job")
	}
	if j.RunAt.IsZero() {
		j.RunAt = o.Now()
	}
	j.RunAt = j.RunAt.UTC()
	state := j.State
	if state == "" {
		state = "queued"
	}
	payload := j.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	const insertCols = `(id, kind, case_id, run_at, state, attempts, idempotency_key, payload, last_error)`
	const insertArgs = `VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	args := []any{
		string(j.ID), j.Kind, string(j.CaseID), fmtTime(j.RunAt), state, j.Attempts,
		j.IdempotencyKey, string(payload), j.LastError,
	}
	var err error
	if j.IdempotencyKey != "" {
		_, err = o.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO job `+insertCols+` `+insertArgs, args...)
	} else {
		_, err = o.db.ExecContext(ctx,
			`INSERT INTO job `+insertCols+` `+insertArgs, args...)
	}
	if err != nil {
		return fmt.Errorf("store: enqueue job: %w", err)
	}
	return nil
}

func (o *Org) ClaimDueJobs(ctx context.Context, now time.Time, limit int) ([]types.Job, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return []types.Job{}, nil
	}
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("store: claim jobs: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, kind, case_id, run_at, state, attempts, idempotency_key, payload, last_error, rowid
		FROM job WHERE state = 'queued' ORDER BY run_at ASC, rowid ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: select due jobs: %w", err)
	}
	type dueJob struct {
		job   types.Job
		rowid int64
	}
	var candidates []dueJob
	for rows.Next() {
		var j types.Job
		var id, caseID, runAt, state, idem, payload, lastErr string
		var rowid int64
		if err := rows.Scan(&id, &j.Kind, &caseID, &runAt, &state, &j.Attempts, &idem, &payload, &lastErr, &rowid); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: scan job: %w", err)
		}
		t, err := parseTime(runAt)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if t.After(now) {
			continue
		}
		j.ID = types.ID(id)
		j.CaseID = types.ID(caseID)
		j.RunAt = t
		j.State = state
		j.IdempotencyKey = idem
		j.Payload = []byte(payload)
		j.LastError = lastErr
		candidates = append(candidates, dueJob{job: j, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if !a.job.RunAt.Equal(b.job.RunAt) {
			return a.job.RunAt.Before(b.job.RunAt)
		}
		return a.rowid < b.rowid
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]types.Job, 0, len(candidates))
	for _, cand := range candidates {
		res, err := tx.ExecContext(ctx,
			`UPDATE job SET state = 'running', attempts = attempts + 1 WHERE id = ? AND state = 'queued'`,
			string(cand.job.ID))
		if err != nil {
			return nil, fmt.Errorf("store: mark job running: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n != 1 {
			return nil, fmt.Errorf("store: job %s was claimed concurrently", cand.job.ID)
		}
		cand.job.State = "running"
		cand.job.Attempts++
		out = append(out, cand.job)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: claim jobs commit: %w", err)
	}
	return out, nil
}

func (o *Org) CompleteJob(ctx context.Context, id types.ID, jobErr error) error {
	if err := o.ready(); err != nil {
		return err
	}
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: complete job: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var attempts int
	err = tx.QueryRowContext(ctx, `SELECT attempts FROM job WHERE id = ?`, string(id)).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("job " + id.String())
	}
	if err != nil {
		return fmt.Errorf("store: read job: %w", err)
	}
	state := "done"
	lastErr := ""
	if jobErr != nil {
		lastErr = jobErr.Error()
		if attempts >= 5 {
			state = "dead"
		} else {
			state = "failed"
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE job SET state = ?, last_error = ? WHERE id = ?`,
		state, lastErr, string(id)); err != nil {
		return fmt.Errorf("store: update job: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: complete job commit: %w", err)
	}
	return nil
}
