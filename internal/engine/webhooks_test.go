package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
	"github.com/colorlesspilgrimage/aran/internal/webhook"
)

func (f *fakeRepo) GetSetting(ctx context.Context, key string) (string, error) {
	v, ok := f.settings[key]
	if !ok {
		return "", store.ErrNotFound
	}
	return v, nil
}

func (f *fakeRepo) SetSetting(ctx context.Context, key, value string) error {
	f.settings[key] = value
	return nil
}

func (f *fakeRepo) EnqueueWebhook(ctx context.Context, w types.WebhookOut) (types.WebhookOut, error) {
	if w.ID == "" {
		w.ID = types.NewID("wh")
	}
	if w.State == "" {
		w.State = "pending"
	}
	if w.CreatedAt.IsZero() {
		w.CreatedAt = f.now
	}
	f.webhooks[w.ID] = w
	f.whOrder = append(f.whOrder, w.ID)
	return w, nil
}

func (f *fakeRepo) ListPendingWebhooks(ctx context.Context, limit int) ([]types.WebhookOut, error) {
	var out []types.WebhookOut
	for _, id := range f.whOrder {
		w := f.webhooks[id]
		if w.State != "pending" {
			continue
		}
		out = append(out, w)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeRepo) MarkWebhook(ctx context.Context, id types.ID, state string, attempts int) error {
	w, ok := f.webhooks[id]
	if !ok {
		return errors.New("webhook not found")
	}
	w.State = state
	w.Attempts = attempts
	f.webhooks[id] = w
	return nil
}

func (f *fakeRepo) webhookEvents() []string {
	var out []string
	for _, id := range f.whOrder {
		out = append(out, f.webhooks[id].Event)
	}
	return out
}

func TestTickTransitionEnqueuesWebhook(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	due := types.Date("2026-02-07") // 3 days past due
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	f.settings[webhookURLSetting] = "https://hooks.example.test/aran"
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, due, "debtor@example.com")

	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.Overdue != 1 {
		t.Fatalf("Overdue = %d, want 1 (errors: %v)", rep.Overdue, rep.Errors)
	}
	if got := f.cases[c.ID].State; got != types.StatePastDue {
		t.Fatalf("state = %q, want past_due", got)
	}
	events := f.webhookEvents()
	if len(events) != 1 || events[0] != "case.transition" {
		t.Fatalf("webhook events = %v, want [case.transition]", events)
	}
	w := f.webhooks[f.whOrder[0]]
	if !strings.HasPrefix(string(w.ID), "wh") {
		t.Fatalf("webhook id = %q, want wh prefix", w.ID)
	}
	if w.URL != "https://hooks.example.test/aran" || w.State != "pending" {
		t.Fatalf("webhook = %+v", w)
	}
	if !w.CreatedAt.Equal(now) {
		t.Fatalf("created_at = %v, want %v", w.CreatedAt, now)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(w.Payload), &body); err != nil {
		t.Fatalf("payload %q: %v", w.Payload, err)
	}
	if body["event"] != "case.transition" || body["case_id"] != "case_1" {
		t.Fatalf("payload = %v", body)
	}
	if body["state"] != "past_due" {
		t.Fatalf("payload state = %v, want past_due", body["state"])
	}
	if body["invoice_number"] != "INV-1" {
		t.Fatalf("payload invoice_number = %v, want INV-1", body["invoice_number"])
	}
}

func TestRecordPaymentEnqueuesWebhook(t *testing.T) {
	now := time.Date(2026, 1, 8, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	f.settings[webhookURLSetting] = "https://hooks.example.test/aran"
	seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, "2026-01-10", "d@example.com")

	if _, err := e.RecordPayment(context.Background(), PaymentInput{
		CaseID: "case_1", InvoiceID: "inv_1", AmountCents: 4000, PaidAt: now, Method: "ach",
	}); err != nil {
		t.Fatalf("RecordPayment: %v", err)
	}
	found := false
	for _, id := range f.whOrder {
		w := f.webhooks[id]
		if w.Event != "payment.recorded" {
			continue
		}
		found = true
		var body map[string]any
		if err := json.Unmarshal([]byte(w.Payload), &body); err != nil {
			t.Fatalf("payload %q: %v", w.Payload, err)
		}
		if body["event"] != "payment.recorded" || body["case_id"] != "case_1" {
			t.Fatalf("payload = %v", body)
		}
		if body["invoice_number"] != "INV-1" {
			t.Fatalf("payload invoice_number = %v", body["invoice_number"])
		}
		if body["amount_cents"] != float64(4000) {
			t.Fatalf("payload amount_cents = %v", body["amount_cents"])
		}
	}
	if !found {
		t.Fatalf("webhook events = %v, want payment.recorded", f.webhookEvents())
	}
}

func TestNoWebhookURLEnqueuesNothing(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, types.Date("2026-02-07"), "debtor@example.com")

	if _, err := e.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(f.webhooks) != 0 {
		t.Fatalf("webhooks = %d, want 0", len(f.webhooks))
	}

	seedCase(f, "case_2", "inv_2", "deb_2", "ct_2", types.StateOpen, 0, 5000, "2026-02-20", "d2@example.com")
	if _, err := e.RecordPayment(context.Background(), PaymentInput{
		CaseID: "case_2", InvoiceID: "inv_2", AmountCents: 1000, PaidAt: now,
	}); err != nil {
		t.Fatalf("RecordPayment: %v", err)
	}
	if len(f.webhooks) != 0 {
		t.Fatalf("webhooks = %d, want 0 after payment", len(f.webhooks))
	}
}

func TestTickDispatchesConfiguredWebhooks(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	var deliveries int
	var gotEvent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deliveries++
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		if ev, ok := body["event"].(string); ok {
			gotEvent = ev
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	e, f, _ := newTestEngine(t, now, playbook.Default(nil))
	f.settings[webhookURLSetting] = srv.URL
	f.settings[webhook.SecretSetting] = "whsec_engine"
	e.cfg.Webhooks = webhook.New(f, srv.Client(), func() time.Time { return now })

	seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StateOpen, 0, 10000, types.Date("2026-02-07"), "debtor@example.com")
	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if rep.WebhooksDelivered != 1 || rep.WebhooksFailed != 0 {
		t.Fatalf("report delivered=%d failed=%d, want 1/0 (errors: %v)", rep.WebhooksDelivered, rep.WebhooksFailed, rep.Errors)
	}
	if deliveries != 1 {
		t.Fatalf("server deliveries = %d, want 1", deliveries)
	}
	if gotEvent != "case.transition" {
		t.Fatalf("delivered event = %q, want case.transition", gotEvent)
	}
	if len(f.webhooks) != 1 || f.webhooks[f.whOrder[0]].State != "delivered" {
		t.Fatalf("webhooks = %+v", f.webhooks)
	}
}
