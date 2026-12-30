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

// --- Messages ---

const messageCols = `id, case_id, direction, channel, contact_id, thread_id, message_id_header, in_reply_to, subject, body_text, body_html, status, prompt_version, model_id, template_id, evidence_ids, mandate_version, approval_id, cost_micro, at`

func scanMessage(sc rowScanner, extra ...any) (types.Message, error) {
	var m types.Message
	var id, caseID, direction, channel, threadID, header, inReply, subject, bodyText, bodyHTML, status string
	var promptVersion, modelID, templateID, evidenceIDs, at string
	var contactID, approvalID sql.NullString
	var mandateVersion sql.NullInt64
	dest := []any{
		&id, &caseID, &direction, &channel, &contactID, &threadID, &header, &inReply,
		&subject, &bodyText, &bodyHTML, &status, &promptVersion, &modelID, &templateID,
		&evidenceIDs, &mandateVersion, &approvalID, &m.CostMicro, &at,
	}
	dest = append(dest, extra...)
	if err := sc.Scan(dest...); err != nil {
		return types.Message{}, err
	}
	atTime, err := parseTime(at)
	if err != nil {
		return types.Message{}, err
	}
	evIDs, err := decodeIDList(evidenceIDs)
	if err != nil {
		return types.Message{}, fmt.Errorf("store: decode message evidence ids: %w", err)
	}
	m.ID = types.ID(id)
	m.CaseID = types.ID(caseID)
	m.Direction = direction
	m.Channel = channel
	if contactID.Valid {
		m.ContactID = types.ID(contactID.String)
	}
	m.ThreadID = threadID
	m.MessageIDHeader = header
	m.InReplyTo = inReply
	m.Subject = subject
	m.BodyText = bodyText
	m.BodyHTML = bodyHTML
	m.Status = status
	m.PromptVersion = promptVersion
	m.ModelID = modelID
	m.TemplateID = templateID
	m.EvidenceIDs = evIDs
	m.MandateVersion = intPtr(mandateVersion)
	if approvalID.Valid {
		m.ApprovalID = types.ID(approvalID.String)
	}
	m.At = atTime
	return m, nil
}

func (o *Org) CreateMessage(ctx context.Context, m types.Message) (types.Message, error) {
	if err := o.ready(); err != nil {
		return types.Message{}, err
	}
	if m.ID == "" {
		m.ID = types.NewID("msg")
	}
	if m.At.IsZero() {
		m.At = o.Now()
	}
	m.At = m.At.UTC()
	if m.Channel == "" {
		m.Channel = "email"
	}
	if m.Status == "" {
		m.Status = "draft"
	}
	if m.EvidenceIDs == nil {
		m.EvidenceIDs = []types.ID{}
	}
	evJSON, err := encodeIDList(m.EvidenceIDs)
	if err != nil {
		return types.Message{}, fmt.Errorf("store: encode message evidence ids: %w", err)
	}
	_, err = o.db.ExecContext(ctx, `
		INSERT INTO message (`+messageCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(m.ID), string(m.CaseID), m.Direction, m.Channel, nullableID(m.ContactID),
		m.ThreadID, m.MessageIDHeader, m.InReplyTo, m.Subject, m.BodyText, m.BodyHTML,
		m.Status, m.PromptVersion, m.ModelID, m.TemplateID, evJSON, anyIntPtr(m.MandateVersion),
		nullableID(m.ApprovalID), m.CostMicro, fmtTime(m.At))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.Message{}, duplicate("message "+m.ID.String(), err)
		}
		return types.Message{}, fmt.Errorf("store: create message: %w", err)
	}
	return m, nil
}

func (o *Org) GetMessage(ctx context.Context, id types.ID) (types.Message, error) {
	if err := o.ready(); err != nil {
		return types.Message{}, err
	}
	m, err := scanMessage(o.db.QueryRowContext(ctx,
		`SELECT `+messageCols+` FROM message WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Message{}, notFound("message " + id.String())
	}
	if err != nil {
		return types.Message{}, fmt.Errorf("store: get message: %w", err)
	}
	return m, nil
}

func (o *Org) UpdateMessageStatus(ctx context.Context, id types.ID, status string) error {
	if err := o.ready(); err != nil {
		return err
	}
	res, err := o.db.ExecContext(ctx,
		`UPDATE message SET status = ? WHERE id = ?`, status, string(id))
	if err != nil {
		return fmt.Errorf("store: update message status: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("message " + id.String())
	}
	return nil
}

func (o *Org) ListMessages(ctx context.Context, caseID types.ID, limit int) ([]types.Message, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+messageCols+` FROM message WHERE case_id = ? ORDER BY at ASC, rowid ASC LIMIT ?`,
		string(caseID), limit)
	if err != nil {
		return nil, fmt.Errorf("store: list messages: %w", err)
	}
	defer rows.Close()
	out := []types.Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan message: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) FindMessageByHeader(ctx context.Context, headerID string) (types.Message, error) {
	if err := o.ready(); err != nil {
		return types.Message{}, err
	}
	if strings.TrimSpace(headerID) == "" {
		return types.Message{}, notFound("message header")
	}
	m, err := scanMessage(o.db.QueryRowContext(ctx,
		`SELECT `+messageCols+` FROM message
		 WHERE message_id_header <> '' AND lower(message_id_header) = lower(?)
		 ORDER BY at ASC, rowid ASC LIMIT 1`, headerID))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Message{}, notFound("message header " + headerID)
	}
	if err != nil {
		return types.Message{}, fmt.Errorf("store: find message by header: %w", err)
	}
	return m, nil
}

// --- Inbound classification ---

const inboundClassCols = `id, message_id, intent, fields, confidence, model_id, created_at`

func scanInboundClass(sc rowScanner) (types.InboundClass, error) {
	var c types.InboundClass
	var id, messageID, intent, fields, modelID, created string
	if err := sc.Scan(&id, &messageID, &intent, &fields, &c.Confidence, &modelID, &created); err != nil {
		return types.InboundClass{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.InboundClass{}, err
	}
	c = types.InboundClass{
		ID:         types.ID(id),
		MessageID:  types.ID(messageID),
		Intent:     intent,
		Fields:     jsonField(fields),
		Confidence: c.Confidence,
		ModelID:    modelID,
		CreatedAt:  createdAt,
	}
	return c, nil
}

func (o *Org) CreateInboundClass(ctx context.Context, c types.InboundClass) (types.InboundClass, error) {
	if err := o.ready(); err != nil {
		return types.InboundClass{}, err
	}
	if c.ID == "" {
		c.ID = types.NewID("cls")
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = o.Now()
	}
	c.CreatedAt = c.CreatedAt.UTC()
	fields := defaultJSONObject(c.Fields)
	c.Fields = json.RawMessage(fields)
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO inbound_class (`+inboundClassCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(c.ID), string(c.MessageID), c.Intent, string(fields), c.Confidence,
		c.ModelID, fmtTime(c.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.InboundClass{}, duplicate("inbound class "+c.ID.String(), err)
		}
		return types.InboundClass{}, fmt.Errorf("store: create inbound class: %w", err)
	}
	return c, nil
}

func (o *Org) ListInboundClasses(ctx context.Context, messageID types.ID) ([]types.InboundClass, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+inboundClassCols+` FROM inbound_class WHERE message_id = ? ORDER BY created_at ASC, rowid ASC`,
		string(messageID))
	if err != nil {
		return nil, fmt.Errorf("store: list inbound classes: %w", err)
	}
	defer rows.Close()
	out := []types.InboundClass{}
	for rows.Next() {
		c, err := scanInboundClass(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan inbound class: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Outbox ---

const outboxCols = `id, message_id, idempotency_key, state, created_at, sent_at`

func scanOutbox(sc rowScanner) (types.OutboxItem, error) {
	var it types.OutboxItem
	var id, messageID, idem, state, created string
	var sentAt sql.NullString
	if err := sc.Scan(&id, &messageID, &idem, &state, &created, &sentAt); err != nil {
		return types.OutboxItem{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.OutboxItem{}, err
	}
	sent, err := parseTimePtr(sentAt)
	if err != nil {
		return types.OutboxItem{}, err
	}
	it = types.OutboxItem{
		ID:             types.ID(id),
		MessageID:      types.ID(messageID),
		IdempotencyKey: idem,
		State:          state,
		CreatedAt:      createdAt,
		SentAt:         sent,
	}
	return it, nil
}

func (o *Org) EnqueueOutbox(ctx context.Context, it types.OutboxItem) (types.OutboxItem, error) {
	if err := o.ready(); err != nil {
		return types.OutboxItem{}, err
	}
	if it.ID == "" {
		it.ID = types.NewID("ob")
	}
	if it.CreatedAt.IsZero() {
		it.CreatedAt = o.Now()
	}
	it.CreatedAt = it.CreatedAt.UTC()
	it.SentAt = utcTimePtr(it.SentAt)
	if it.State == "" {
		it.State = "pending"
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO outbox (id, message_id, idempotency_key, state, created_at, sent_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(idempotency_key) DO NOTHING`,
		string(it.ID), string(it.MessageID), it.IdempotencyKey, it.State,
		fmtTime(it.CreatedAt), fmtTimePtr(it.SentAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.OutboxItem{}, duplicate("outbox "+it.IdempotencyKey, err)
		}
		return types.OutboxItem{}, fmt.Errorf("store: enqueue outbox: %w", err)
	}
	stored, err := scanOutbox(o.db.QueryRowContext(ctx,
		`SELECT `+outboxCols+` FROM outbox WHERE idempotency_key = ?`, it.IdempotencyKey))
	if err != nil {
		return types.OutboxItem{}, fmt.Errorf("store: read outbox: %w", err)
	}
	return stored, nil
}

func (o *Org) ListPendingOutbox(ctx context.Context, limit int) ([]types.OutboxItem, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+outboxCols+` FROM outbox WHERE state = 'pending' ORDER BY created_at ASC, rowid ASC LIMIT ?`,
		limit)
	if err != nil {
		return nil, fmt.Errorf("store: list pending outbox: %w", err)
	}
	defer rows.Close()
	out := []types.OutboxItem{}
	for rows.Next() {
		it, err := scanOutbox(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan outbox: %w", err)
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) MarkOutbox(ctx context.Context, id types.ID, state string, at time.Time) error {
	if err := o.ready(); err != nil {
		return err
	}
	var sentAt any
	if state == "sent" {
		if at.IsZero() {
			at = o.Now()
		}
		sentAt = fmtTime(at.UTC())
	}
	res, err := o.db.ExecContext(ctx,
		`UPDATE outbox SET state = ?, sent_at = COALESCE(?, sent_at) WHERE id = ?`,
		state, sentAt, string(id))
	if err != nil {
		return fmt.Errorf("store: mark outbox: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("outbox " + id.String())
	}
	return nil
}

// --- Webhooks ---

const webhookCols = `id, event, payload, url, state, attempts, created_at`

func scanWebhook(sc rowScanner) (types.WebhookOut, error) {
	var w types.WebhookOut
	var id, event, payload, url, state, created string
	if err := sc.Scan(&id, &event, &payload, &url, &state, &w.Attempts, &created); err != nil {
		return types.WebhookOut{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.WebhookOut{}, err
	}
	w.ID = types.ID(id)
	w.Event = event
	w.Payload = payload
	w.URL = url
	w.State = state
	w.CreatedAt = createdAt
	return w, nil
}

func (o *Org) EnqueueWebhook(ctx context.Context, w types.WebhookOut) (types.WebhookOut, error) {
	if err := o.ready(); err != nil {
		return types.WebhookOut{}, err
	}
	if w.ID == "" {
		w.ID = types.NewID("wh")
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = o.Now()
	}
	w.CreatedAt = w.CreatedAt.UTC()
	if w.State == "" {
		w.State = "pending"
	}
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO webhook_out (`+webhookCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		string(w.ID), w.Event, w.Payload, w.URL, w.State, w.Attempts, fmtTime(w.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.WebhookOut{}, duplicate("webhook "+w.ID.String(), err)
		}
		return types.WebhookOut{}, fmt.Errorf("store: enqueue webhook: %w", err)
	}
	return w, nil
}

func (o *Org) ListPendingWebhooks(ctx context.Context, limit int) ([]types.WebhookOut, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+webhookCols+` FROM webhook_out WHERE state = 'pending' ORDER BY created_at ASC, rowid ASC LIMIT ?`,
		limit)
	if err != nil {
		return nil, fmt.Errorf("store: list pending webhooks: %w", err)
	}
	defer rows.Close()
	out := []types.WebhookOut{}
	for rows.Next() {
		w, err := scanWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan webhook: %w", err)
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) MarkWebhook(ctx context.Context, id types.ID, state string, attempts int) error {
	if err := o.ready(); err != nil {
		return err
	}
	res, err := o.db.ExecContext(ctx,
		`UPDATE webhook_out SET state = ?, attempts = ? WHERE id = ?`,
		state, attempts, string(id))
	if err != nil {
		return fmt.Errorf("store: mark webhook: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("webhook " + id.String())
	}
	return nil
}
