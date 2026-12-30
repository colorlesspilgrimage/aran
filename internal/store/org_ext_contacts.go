package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Contacts ---

const contactCols = `id, debtor_id, kind, value, role, source, verification, confidence, verified_at, is_primary, created_at`

func scanContact(sc rowScanner, extra ...any) (types.DebtorContact, error) {
	var c types.DebtorContact
	var id, debtorID, kind, value, role, source, verification, created string
	var confidence float64
	var verifiedAt sql.NullString
	var isPrimary int
	dest := []any{&id, &debtorID, &kind, &value, &role, &source, &verification, &confidence, &verifiedAt, &isPrimary, &created}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return types.DebtorContact{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.DebtorContact{}, err
	}
	verified, err := parseTimePtr(verifiedAt)
	if err != nil {
		return types.DebtorContact{}, err
	}
	c = types.DebtorContact{
		ID:           types.ID(id),
		DebtorID:     types.ID(debtorID),
		Kind:         types.ContactKind(kind),
		Value:        value,
		Role:         role,
		Source:       source,
		Verification: types.Verification(verification),
		Confidence:   confidence,
		VerifiedAt:   verified,
		IsPrimary:    isPrimary != 0,
		CreatedAt:    createdAt,
	}
	return c, nil
}

func (o *Org) CreateContact(ctx context.Context, c types.DebtorContact) (types.DebtorContact, error) {
	if err := o.ready(); err != nil {
		return types.DebtorContact{}, err
	}
	if c.ID == "" {
		c.ID = types.NewID("ct")
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = o.Now()
	}
	c.CreatedAt = c.CreatedAt.UTC()
	if c.Source == "" {
		c.Source = "manual"
	}
	if c.Verification == "" {
		c.Verification = types.VerifUnchecked
	}
	c.VerifiedAt = utcTimePtr(c.VerifiedAt)

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.DebtorContact{}, fmt.Errorf("store: create contact: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO debtor_contact (id, debtor_id, kind, value, role, source, verification, confidence, verified_at, is_primary, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(debtor_id, kind, value) DO UPDATE SET
			role = excluded.role,
			source = excluded.source,
			confidence = excluded.confidence,
			verification = CASE WHEN excluded.verification <> 'unchecked' THEN excluded.verification ELSE debtor_contact.verification END,
			verified_at = COALESCE(excluded.verified_at, debtor_contact.verified_at)`,
		string(c.ID), string(c.DebtorID), string(c.Kind), c.Value, c.Role, c.Source,
		string(c.Verification), c.Confidence, fmtTimePtr(c.VerifiedAt), boolToInt(c.IsPrimary), fmtTime(c.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.DebtorContact{}, duplicate(fmt.Sprintf("contact %s %s %q", c.DebtorID, c.Kind, c.Value), err)
		}
		return types.DebtorContact{}, fmt.Errorf("store: create contact: %w", err)
	}
	stored, err := scanContact(tx.QueryRowContext(ctx,
		`SELECT `+contactCols+` FROM debtor_contact WHERE debtor_id = ? AND kind = ? AND value = ?`,
		string(c.DebtorID), string(c.Kind), c.Value))
	if err != nil {
		return types.DebtorContact{}, fmt.Errorf("store: read contact after upsert: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.DebtorContact{}, fmt.Errorf("store: create contact commit: %w", err)
	}
	return stored, nil
}

func (o *Org) GetContact(ctx context.Context, id types.ID) (types.DebtorContact, error) {
	if err := o.ready(); err != nil {
		return types.DebtorContact{}, err
	}
	c, err := scanContact(o.db.QueryRowContext(ctx,
		`SELECT `+contactCols+` FROM debtor_contact WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.DebtorContact{}, notFound("contact " + id.String())
	}
	if err != nil {
		return types.DebtorContact{}, fmt.Errorf("store: get contact: %w", err)
	}
	return c, nil
}

func (o *Org) ListContacts(ctx context.Context, debtorID types.ID) ([]types.DebtorContact, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+contactCols+` FROM debtor_contact WHERE debtor_id = ? ORDER BY created_at ASC, rowid ASC`,
		string(debtorID))
	if err != nil {
		return nil, fmt.Errorf("store: list contacts: %w", err)
	}
	defer rows.Close()
	out := []types.DebtorContact{}
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan contact: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) UpdateContactVerification(ctx context.Context, id types.ID, v types.Verification, confidence float64, at time.Time) error {
	if err := o.ready(); err != nil {
		return err
	}
	var verified any
	if !at.IsZero() {
		verified = fmtTime(at.UTC())
	}
	res, err := o.db.ExecContext(ctx,
		`UPDATE debtor_contact SET verification = ?, confidence = ?, verified_at = ? WHERE id = ?`,
		string(v), confidence, verified, string(id))
	if err != nil {
		return fmt.Errorf("store: update contact verification: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("contact " + id.String())
	}
	return nil
}

func (o *Org) SetPrimaryContact(ctx context.Context, debtorID, contactID types.ID) error {
	if err := o.ready(); err != nil {
		return err
	}
	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: set primary contact: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`UPDATE debtor_contact SET is_primary = 0 WHERE debtor_id = ?`, string(debtorID)); err != nil {
		return fmt.Errorf("store: clear primary contacts: %w", err)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE debtor_contact SET is_primary = 1 WHERE id = ? AND debtor_id = ?`,
		string(contactID), string(debtorID))
	if err != nil {
		return fmt.Errorf("store: set primary contact: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("contact " + contactID.String())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: set primary contact commit: %w", err)
	}
	return nil
}

// --- Playbook ---

const playbookCols = `id, name, version, is_default, body, created_by, created_at`

func scanPlaybook(sc rowScanner) (types.Playbook, error) {
	var p types.Playbook
	var id, name, body, createdBy, created string
	var version, isDefault int
	if err := sc.Scan(&id, &name, &version, &isDefault, &body, &createdBy, &created); err != nil {
		return types.Playbook{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.Playbook{}, err
	}
	p = types.Playbook{
		ID:        types.ID(id),
		Name:      name,
		Version:   version,
		IsDefault: isDefault != 0,
		Body:      []byte(body),
		CreatedBy: createdBy,
		CreatedAt: createdAt,
	}
	return p, nil
}

func (o *Org) GetPlaybook(ctx context.Context) (types.Playbook, error) {
	if err := o.ready(); err != nil {
		return types.Playbook{}, err
	}
	p, err := scanPlaybook(o.db.QueryRowContext(ctx,
		`SELECT `+playbookCols+` FROM playbook WHERE is_default = 1 ORDER BY version DESC, created_at DESC, rowid DESC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Playbook{}, notFound("default playbook")
	}
	if err != nil {
		return types.Playbook{}, fmt.Errorf("store: get playbook: %w", err)
	}
	return p, nil
}

func (o *Org) SavePlaybook(ctx context.Context, p types.Playbook) (types.Playbook, error) {
	if err := o.ready(); err != nil {
		return types.Playbook{}, err
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = o.Now()
	}
	p.CreatedAt = p.CreatedAt.UTC()
	body := defaultJSONObject(p.Body)

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.Playbook{}, fmt.Errorf("store: save playbook: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	id := types.NewID("pb")
	version := 1
	isDefault := true
	if p.ID != "" {
		var maxVersion int
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(version), 0) FROM playbook WHERE name = ?`, p.Name).Scan(&maxVersion); err != nil {
			return types.Playbook{}, fmt.Errorf("store: playbook max version: %w", err)
		}
		version = maxVersion + 1
		isDefault = p.IsDefault
		if isDefault {
			if _, err := tx.ExecContext(ctx, `UPDATE playbook SET is_default = 0`); err != nil {
				return types.Playbook{}, fmt.Errorf("store: demote playbooks: %w", err)
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE playbook SET is_default = 0`); err != nil {
			return types.Playbook{}, fmt.Errorf("store: demote playbooks: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO playbook (id, name, version, is_default, body, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(id), p.Name, version, boolToInt(isDefault), string(body), p.CreatedBy, fmtTime(p.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.Playbook{}, duplicate("playbook "+string(id), err)
		}
		return types.Playbook{}, fmt.Errorf("store: insert playbook: %w", err)
	}
	stored, err := scanPlaybook(tx.QueryRowContext(ctx,
		`SELECT `+playbookCols+` FROM playbook WHERE id = ?`, string(id)))
	if err != nil {
		return types.Playbook{}, fmt.Errorf("store: read playbook: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.Playbook{}, fmt.Errorf("store: save playbook commit: %w", err)
	}
	return stored, nil
}

// --- Org settings ---

func (o *Org) GetSetting(ctx context.Context, key string) (string, error) {
	if err := o.ready(); err != nil {
		return "", err
	}
	var value string
	err := o.db.QueryRowContext(ctx, `SELECT value FROM org_setting WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", notFound("setting " + key)
	}
	if err != nil {
		return "", fmt.Errorf("store: get setting: %w", err)
	}
	return value, nil
}

func (o *Org) SetSetting(ctx context.Context, key, value string) error {
	if err := o.ready(); err != nil {
		return err
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO org_setting (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, fmtTime(o.Now().UTC()))
	if err != nil {
		return fmt.Errorf("store: set setting: %w", err)
	}
	return nil
}

func (o *Org) ListSettings(ctx context.Context) (map[string]string, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx, `SELECT key, value FROM org_setting ORDER BY key ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: list settings: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, fmt.Errorf("store: scan setting: %w", err)
		}
		out[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Debtor links ---

const debtorLinkCols = `id, debtor_id, related_debtor_id, relation, source, created_at`

func scanDebtorLink(sc rowScanner) (types.DebtorLink, error) {
	var l types.DebtorLink
	var id, debtorID, relatedID, relation, source, created string
	if err := sc.Scan(&id, &debtorID, &relatedID, &relation, &source, &created); err != nil {
		return types.DebtorLink{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.DebtorLink{}, err
	}
	l = types.DebtorLink{
		ID:              types.ID(id),
		DebtorID:        types.ID(debtorID),
		RelatedDebtorID: types.ID(relatedID),
		Relation:        relation,
		Source:          source,
		CreatedAt:       createdAt,
	}
	return l, nil
}

func (o *Org) CreateDebtorLink(ctx context.Context, l types.DebtorLink) (types.DebtorLink, error) {
	if err := o.ready(); err != nil {
		return types.DebtorLink{}, err
	}
	if l.ID == "" {
		l.ID = types.NewID("link")
	}
	if l.CreatedAt.IsZero() {
		l.CreatedAt = o.Now()
	}
	l.CreatedAt = l.CreatedAt.UTC()
	_, err := o.db.ExecContext(ctx,
		`INSERT INTO debtor_link (`+debtorLinkCols+`) VALUES (?, ?, ?, ?, ?, ?)`,
		string(l.ID), string(l.DebtorID), string(l.RelatedDebtorID), l.Relation, l.Source, fmtTime(l.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.DebtorLink{}, duplicate("debtor link "+l.ID.String(), err)
		}
		return types.DebtorLink{}, fmt.Errorf("store: create debtor link: %w", err)
	}
	return l, nil
}

func (o *Org) ListDebtorLinks(ctx context.Context, debtorID types.ID) ([]types.DebtorLink, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+debtorLinkCols+` FROM debtor_link WHERE debtor_id = ? ORDER BY created_at ASC, rowid ASC`,
		string(debtorID))
	if err != nil {
		return nil, fmt.Errorf("store: list debtor links: %w", err)
	}
	defer rows.Close()
	out := []types.DebtorLink{}
	for rows.Next() {
		l, err := scanDebtorLink(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan debtor link: %w", err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Invoice evidence ---

const invoiceEvidenceCols = `id, invoice_id, kind, file_path, sha256, note, added_at`

func scanInvoiceEvidence(sc rowScanner) (types.InvoiceEvidence, error) {
	var e types.InvoiceEvidence
	var id, invoiceID, kind, filePath, sha, note, added string
	if err := sc.Scan(&id, &invoiceID, &kind, &filePath, &sha, &note, &added); err != nil {
		return types.InvoiceEvidence{}, err
	}
	addedAt, err := parseTime(added)
	if err != nil {
		return types.InvoiceEvidence{}, err
	}
	e = types.InvoiceEvidence{
		ID:        types.ID(id),
		InvoiceID: types.ID(invoiceID),
		Kind:      kind,
		FilePath:  filePath,
		SHA256:    sha,
		Note:      note,
		AddedAt:   addedAt,
	}
	return e, nil
}

func (o *Org) CreateInvoiceEvidence(ctx context.Context, e types.InvoiceEvidence) (types.InvoiceEvidence, error) {
	if err := o.ready(); err != nil {
		return types.InvoiceEvidence{}, err
	}
	if e.ID == "" {
		e.ID = types.NewID("evd")
	}
	if e.AddedAt.IsZero() {
		e.AddedAt = o.Now()
	}
	e.AddedAt = e.AddedAt.UTC()
	_, err := o.db.ExecContext(ctx,
		`INSERT INTO invoice_evidence (`+invoiceEvidenceCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(e.ID), string(e.InvoiceID), e.Kind, e.FilePath, e.SHA256, e.Note, fmtTime(e.AddedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.InvoiceEvidence{}, duplicate("invoice evidence "+e.ID.String(), err)
		}
		return types.InvoiceEvidence{}, fmt.Errorf("store: create invoice evidence: %w", err)
	}
	return e, nil
}

func (o *Org) ListInvoiceEvidence(ctx context.Context, invoiceID types.ID) ([]types.InvoiceEvidence, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+invoiceEvidenceCols+` FROM invoice_evidence WHERE invoice_id = ? ORDER BY added_at ASC, rowid ASC`,
		string(invoiceID))
	if err != nil {
		return nil, fmt.Errorf("store: list invoice evidence: %w", err)
	}
	defer rows.Close()
	out := []types.InvoiceEvidence{}
	for rows.Next() {
		e, err := scanInvoiceEvidence(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan invoice evidence: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
