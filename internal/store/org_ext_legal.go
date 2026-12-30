package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Disputes ---

const disputeCols = `id, case_id, reason, claimed_cents, state, opened_at, closed_at`

func scanDispute(sc rowScanner) (types.Dispute, error) {
	var d types.Dispute
	var id, caseID, reason, state, opened string
	var closed sql.NullString
	if err := sc.Scan(&id, &caseID, &reason, &d.ClaimedCents, &state, &opened, &closed); err != nil {
		return types.Dispute{}, err
	}
	openedAt, err := parseTime(opened)
	if err != nil {
		return types.Dispute{}, err
	}
	closedAt, err := parseTimePtr(closed)
	if err != nil {
		return types.Dispute{}, err
	}
	d.ID = types.ID(id)
	d.CaseID = types.ID(caseID)
	d.Reason = reason
	d.State = state
	d.OpenedAt = openedAt
	d.ClosedAt = closedAt
	return d, nil
}

func (o *Org) CreateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error) {
	if err := o.ready(); err != nil {
		return types.Dispute{}, err
	}
	if d.ID == "" {
		d.ID = types.NewID("dsp")
	}
	if d.OpenedAt.IsZero() {
		d.OpenedAt = o.Now()
	}
	d.OpenedAt = d.OpenedAt.UTC()
	if d.State == "" {
		d.State = "open"
	}
	d.ClosedAt = utcTimePtr(d.ClosedAt)
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO dispute (`+disputeCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(d.ID), string(d.CaseID), d.Reason, d.ClaimedCents, d.State,
		fmtTime(d.OpenedAt), fmtTimePtr(d.ClosedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.Dispute{}, duplicate("dispute "+d.ID.String(), err)
		}
		return types.Dispute{}, fmt.Errorf("store: create dispute: %w", err)
	}
	return d, nil
}

func (o *Org) GetDispute(ctx context.Context, id types.ID) (types.Dispute, error) {
	if err := o.ready(); err != nil {
		return types.Dispute{}, err
	}
	d, err := scanDispute(o.db.QueryRowContext(ctx,
		`SELECT `+disputeCols+` FROM dispute WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Dispute{}, notFound("dispute " + id.String())
	}
	if err != nil {
		return types.Dispute{}, fmt.Errorf("store: get dispute: %w", err)
	}
	return d, nil
}

func (o *Org) UpdateDispute(ctx context.Context, d types.Dispute) (types.Dispute, error) {
	if err := o.ready(); err != nil {
		return types.Dispute{}, err
	}
	d.ClosedAt = utcTimePtr(d.ClosedAt)
	res, err := o.db.ExecContext(ctx,
		`UPDATE dispute SET state = ?, closed_at = ? WHERE id = ?`,
		d.State, fmtTimePtr(d.ClosedAt), string(d.ID))
	if err != nil {
		return types.Dispute{}, fmt.Errorf("store: update dispute: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return types.Dispute{}, err
	}
	if n == 0 {
		return types.Dispute{}, notFound("dispute " + d.ID.String())
	}
	return o.GetDispute(ctx, d.ID)
}

func (o *Org) ListDisputes(ctx context.Context, caseID types.ID) ([]types.Dispute, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+disputeCols+` FROM dispute WHERE case_id = ? ORDER BY opened_at ASC, rowid ASC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list disputes: %w", err)
	}
	defer rows.Close()
	out := []types.Dispute{}
	for rows.Next() {
		d, err := scanDispute(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan dispute: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Escalations ---

const escalationCols = `id, case_id, level, pack_id, doc_id, state, at`

func scanEscalation(sc rowScanner) (types.Escalation, error) {
	var e types.Escalation
	var id, caseID, packID, state, at string
	var docID sql.NullString
	if err := sc.Scan(&id, &caseID, &e.Level, &packID, &docID, &state, &at); err != nil {
		return types.Escalation{}, err
	}
	atTime, err := parseTime(at)
	if err != nil {
		return types.Escalation{}, err
	}
	e.ID = types.ID(id)
	e.CaseID = types.ID(caseID)
	e.PackID = packID
	if docID.Valid {
		e.DocID = types.ID(docID.String)
	}
	e.State = state
	e.At = atTime
	return e, nil
}

func (o *Org) CreateEscalation(ctx context.Context, e types.Escalation) (types.Escalation, error) {
	if err := o.ready(); err != nil {
		return types.Escalation{}, err
	}
	if e.ID == "" {
		e.ID = types.NewID("esc")
	}
	if e.At.IsZero() {
		e.At = o.Now()
	}
	e.At = e.At.UTC()
	if e.State == "" {
		e.State = "pending"
	}
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO escalation (`+escalationCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(e.ID), string(e.CaseID), e.Level, e.PackID, nullableID(e.DocID),
		e.State, fmtTime(e.At)); err != nil {
		if isUniqueConstraint(err) {
			return types.Escalation{}, duplicate("escalation "+e.ID.String(), err)
		}
		return types.Escalation{}, fmt.Errorf("store: create escalation: %w", err)
	}
	return e, nil
}

func (o *Org) ListEscalations(ctx context.Context, caseID types.ID) ([]types.Escalation, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+escalationCols+` FROM escalation WHERE case_id = ? ORDER BY at ASC, rowid ASC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list escalations: %w", err)
	}
	defer rows.Close()
	out := []types.Escalation{}
	for rows.Next() {
		e, err := scanEscalation(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan escalation: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Legal documents ---

const legalDocCols = `id, case_id, pack_id, kind, template_id, rendered_path, sha256, approval_id, created_at`

func scanLegalDoc(sc rowScanner) (types.LegalDoc, error) {
	var d types.LegalDoc
	var id, caseID, packID, kind, templateID, renderedPath, sha, created string
	var approvalID sql.NullString
	if err := sc.Scan(&id, &caseID, &packID, &kind, &templateID, &renderedPath, &sha, &approvalID, &created); err != nil {
		return types.LegalDoc{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.LegalDoc{}, err
	}
	d.ID = types.ID(id)
	d.CaseID = types.ID(caseID)
	d.PackID = packID
	d.Kind = kind
	d.TemplateID = templateID
	d.RenderedPath = renderedPath
	d.SHA256 = sha
	if approvalID.Valid {
		d.ApprovalID = types.ID(approvalID.String)
	}
	d.CreatedAt = createdAt
	return d, nil
}

func (o *Org) CreateLegalDoc(ctx context.Context, d types.LegalDoc) (types.LegalDoc, error) {
	if err := o.ready(); err != nil {
		return types.LegalDoc{}, err
	}
	if d.ID == "" {
		d.ID = types.NewID("doc")
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = o.Now()
	}
	d.CreatedAt = d.CreatedAt.UTC()
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO legal_doc (`+legalDocCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(d.ID), string(d.CaseID), d.PackID, d.Kind, d.TemplateID, d.RenderedPath,
		d.SHA256, nullableID(d.ApprovalID), fmtTime(d.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.LegalDoc{}, duplicate("legal doc "+d.ID.String(), err)
		}
		return types.LegalDoc{}, fmt.Errorf("store: create legal doc: %w", err)
	}
	return d, nil
}

func (o *Org) GetLegalDoc(ctx context.Context, id types.ID) (types.LegalDoc, error) {
	if err := o.ready(); err != nil {
		return types.LegalDoc{}, err
	}
	d, err := scanLegalDoc(o.db.QueryRowContext(ctx,
		`SELECT `+legalDocCols+` FROM legal_doc WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.LegalDoc{}, notFound("legal doc " + id.String())
	}
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("store: get legal doc: %w", err)
	}
	return d, nil
}

func (o *Org) ListLegalDocs(ctx context.Context, caseID types.ID) ([]types.LegalDoc, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+legalDocCols+` FROM legal_doc WHERE case_id = ? ORDER BY created_at ASC, rowid ASC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list legal docs: %w", err)
	}
	defer rows.Close()
	out := []types.LegalDoc{}
	for rows.Next() {
		d, err := scanLegalDoc(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan legal doc: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Evidence bundles ---

const bundleCols = `id, case_id, path, sha256, created_at`

func scanBundle(sc rowScanner) (types.EvidenceBundle, error) {
	var b types.EvidenceBundle
	var id, caseID, created string
	if err := sc.Scan(&id, &caseID, &b.Path, &b.SHA256, &created); err != nil {
		return types.EvidenceBundle{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.EvidenceBundle{}, err
	}
	b.ID = types.ID(id)
	b.CaseID = types.ID(caseID)
	b.CreatedAt = createdAt
	return b, nil
}

func (o *Org) CreateBundle(ctx context.Context, b types.EvidenceBundle) (types.EvidenceBundle, error) {
	if err := o.ready(); err != nil {
		return types.EvidenceBundle{}, err
	}
	if b.ID == "" {
		b.ID = types.NewID("bun")
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = o.Now()
	}
	b.CreatedAt = b.CreatedAt.UTC()
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO evidence_bundle (`+bundleCols+`) VALUES (?, ?, ?, ?, ?)`,
		string(b.ID), string(b.CaseID), b.Path, b.SHA256, fmtTime(b.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.EvidenceBundle{}, duplicate("evidence bundle "+b.ID.String(), err)
		}
		return types.EvidenceBundle{}, fmt.Errorf("store: create bundle: %w", err)
	}
	return b, nil
}

func (o *Org) ListBundles(ctx context.Context, caseID types.ID) ([]types.EvidenceBundle, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+bundleCols+` FROM evidence_bundle WHERE case_id = ? ORDER BY created_at ASC, rowid ASC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list bundles: %w", err)
	}
	defer rows.Close()
	out := []types.EvidenceBundle{}
	for rows.Next() {
		b, err := scanBundle(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan bundle: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
