package store

import (
	"context"
	"fmt"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Unmatched inbound ---

const unmatchedInboundCols = `id, from_addr, to_addr, subject, body_text, message_id, in_reply_to, received_at, reason, created_at`

func scanUnmatchedInbound(sc rowScanner, extra ...any) (types.UnmatchedInbound, error) {
	var u types.UnmatchedInbound
	var id, received, created string
	dest := []any{
		&id, &u.FromAddr, &u.ToAddr, &u.Subject, &u.BodyText, &u.MessageID,
		&u.InReplyTo, &received, &u.Reason, &created,
	}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return types.UnmatchedInbound{}, err
	}
	receivedAt, err := parseTime(received)
	if err != nil {
		return types.UnmatchedInbound{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.UnmatchedInbound{}, err
	}
	u.ID = types.ID(id)
	u.ReceivedAt = receivedAt
	u.CreatedAt = createdAt
	return u, nil
}

func (o *Org) CreateUnmatchedInbound(ctx context.Context, u types.UnmatchedInbound) (types.UnmatchedInbound, error) {
	if err := o.ready(); err != nil {
		return types.UnmatchedInbound{}, err
	}
	if u.ID == "" {
		u.ID = types.NewID("unm")
	}
	if u.ReceivedAt.IsZero() {
		u.ReceivedAt = o.Now()
	}
	u.ReceivedAt = u.ReceivedAt.UTC()
	if u.CreatedAt.IsZero() {
		u.CreatedAt = o.Now()
	}
	u.CreatedAt = u.CreatedAt.UTC()
	_, err := o.db.ExecContext(ctx,
		`INSERT INTO unmatched_inbound (`+unmatchedInboundCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(u.ID), u.FromAddr, u.ToAddr, u.Subject, u.BodyText, u.MessageID,
		u.InReplyTo, fmtTime(u.ReceivedAt), u.Reason, fmtTime(u.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.UnmatchedInbound{}, duplicate("unmatched_inbound "+u.ID.String(), err)
		}
		return types.UnmatchedInbound{}, fmt.Errorf("store: create unmatched inbound: %w", err)
	}
	return u, nil
}

func (o *Org) ListUnmatchedInbound(ctx context.Context, limit int) ([]types.UnmatchedInbound, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+unmatchedInboundCols+` FROM unmatched_inbound ORDER BY created_at DESC, rowid DESC LIMIT ?`,
		limit)
	if err != nil {
		return nil, fmt.Errorf("store: list unmatched inbound: %w", err)
	}
	defer rows.Close()
	out := []types.UnmatchedInbound{}
	for rows.Next() {
		u, err := scanUnmatchedInbound(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan unmatched inbound: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) DeleteUnmatchedInbound(ctx context.Context, id string) error {
	if err := o.ready(); err != nil {
		return err
	}
	res, err := o.db.ExecContext(ctx, `DELETE FROM unmatched_inbound WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete unmatched inbound: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("unmatched inbound " + id)
	}
	return nil
}
