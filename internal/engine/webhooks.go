package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

const (
	webhookURLSetting     = "webhook_url"
	webhookEventCaseMoved = "case.transition"
	webhookEventPayment   = "payment.recorded"
)

// enqueueWebhook queues an outbound webhook when the org has configured a
// webhook_url. Errors never fail the calling transition or payment; they are
// collected and surfaced in the next Report.
func (e *Engine) enqueueWebhook(ctx context.Context, event string, caseID types.ID, payload map[string]any) {
	if e == nil || e.cfg.Repo == nil || caseID == "" {
		return
	}
	url, err := e.cfg.Repo.GetSetting(ctx, webhookURLSetting)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, sql.ErrNoRows) {
			e.recordWebhookError(fmt.Sprintf("webhook setting %s: %v", webhookURLSetting, err))
		}
		return
	}
	url = strings.TrimSpace(url)
	if url == "" {
		return
	}

	body := make(map[string]any, len(payload)+4)
	for k, v := range payload {
		body[k] = v
	}
	body["event"] = event
	body["case_id"] = string(caseID)

	c, cerr := e.cfg.Repo.GetCase(ctx, caseID)
	if cerr == nil {
		if _, ok := body["state"]; !ok || body["state"] == "" {
			body["state"] = string(c.State)
		}
		if _, ok := body["invoice_number"]; !ok || body["invoice_number"] == "" {
			if inv, ierr := e.cfg.Repo.GetInvoice(ctx, c.InvoiceID); ierr == nil && inv.Number != "" {
				body["invoice_number"] = inv.Number
			}
		}
	}

	raw, merr := json.Marshal(body)
	if merr != nil {
		e.recordWebhookError(fmt.Sprintf("webhook marshal %s: %v", event, merr))
		return
	}
	wh := types.WebhookOut{
		ID:        types.NewID("wh"),
		Event:     event,
		Payload:   string(raw),
		URL:       url,
		State:     "pending",
		CreatedAt: e.now(),
	}
	if _, err := e.cfg.Repo.EnqueueWebhook(ctx, wh); err != nil {
		e.recordWebhookError(fmt.Sprintf("webhook enqueue %s: %v", event, err))
	}
}

func (e *Engine) recordWebhookError(msg string) {
	e.mu.Lock()
	e.whErrs = append(e.whErrs, msg)
	e.mu.Unlock()
}

func (e *Engine) drainWebhookErrors(rep *Report) {
	e.mu.Lock()
	errs := e.whErrs
	e.whErrs = nil
	e.mu.Unlock()
	for _, msg := range errs {
		rep.addErr(msg)
	}
}
