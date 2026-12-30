package server

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/notify"
	"github.com/colorlesspilgrimage/aran/internal/payments"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// OrgOwnerEmail is a test-only control extension used for notification
// recipient fallback.
func (f *fakeControl) OrgOwnerEmail(ctx context.Context, orgID types.ID) (string, error) {
	for id, u := range f.users {
		if f.memberships[memKey(orgID, id)] == types.RoleOwner {
			return u.Email, nil
		}
	}
	return "", errFakeNotFound
}

type p5Env struct {
	*testEnv
	mail *mail.FakeMail
}

func newP5Env(t *testing.T) *p5Env {
	return newP5EnvWith(t, nil)
}

func newP5EnvWith(t *testing.T, mutate func(*Config)) *p5Env {
	t.Helper()
	fc := newFakeControl()
	var logBuf bytes.Buffer
	eng := newFakeEngine()
	fm := mail.NewFakeMail()
	cfg := Config{
		DevMode:        true,
		UIDir:          t.TempDir(),
		LogWriter:      &logBuf,
		Now:            fc.now,
		Engine:         eng,
		ApprovalSecret: []byte("0123456789abcdef0123456789abcdef"),
		BaseURL:        "http://127.0.0.1:8080",
		Mail:           fm,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	h, err := NewWithDeps(cfg, fc, fc)
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return &p5Env{
		testEnv: &testEnv{t: t, fc: fc, h: h, log: &logBuf, eng: eng},
		mail:    fm,
	}
}

type p5Fixture struct {
	env     *p5Env
	owner   types.User
	org     types.Org
	cookie  *http.Cookie
	base    string
	debtor  string
	invoice string
	c       string
	repo    *fakeOrg
}

func newP5Fixture(t *testing.T) *p5Fixture {
	return newP5FixtureWithEnv(t, newP5Env(t))
}

func newP5FixtureWithEnv(t *testing.T, e *p5Env) *p5Fixture {
	t.Helper()
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)

	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "Debtor Co"}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create debtor = %d body %s", rec.Code, rec.Body.String())
	}
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 10000, "due_date": "2026-01-01",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invoice = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	invID := body["invoice"].(map[string]any)["id"].(string)
	caseID := body["case"].(map[string]any)["id"].(string)
	repo := e.fc.repos[org.ID]
	return &p5Fixture{
		env: e, owner: owner, org: org, cookie: cookie, base: base,
		debtor: debtorID, invoice: invID, c: caseID, repo: repo,
	}
}

func TestHealthEndpoint(t *testing.T) {
	e := newTestEnv(t, true)
	rec := e.do(http.MethodGet, "/api/health", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["status"] != "ok" {
		t.Fatalf("health status field = %v", body["status"])
	}
	ts, ok := body["time"].(string)
	if !ok {
		t.Fatalf("health time missing: %s", rec.Body.String())
	}
	if _, err := time.Parse(time.RFC3339, ts); err != nil {
		t.Fatalf("health time %q not RFC3339: %v", ts, err)
	}
}

func TestReportSummaryShapeAndValidation(t *testing.T) {
	f := newP1Fixture(t)
	f.env.eng.metrics = types.Metrics{InvoicesTotal: 3, OutstandingCents: 9000}
	f.env.eng.aging = []types.AgingBucket{{Label: "current", Count: 2, TotalCents: 9000}}

	rec := f.env.do(http.MethodGet, f.base+"/reports/summary", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("report summary = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	m := body["metrics"].(map[string]any)
	if m["invoices_total"].(float64) != 3 || m["outstanding_cents"].(float64) != 9000 {
		t.Fatalf("metrics = %v", m)
	}
	aging, ok := body["aging"].([]any)
	if !ok || len(aging) != 1 {
		t.Fatalf("aging = %v", body["aging"])
	}
	rng := body["range"].(map[string]any)
	if rng["to"] != "2026-12-30" {
		t.Fatalf("default range to = %v", rng["to"])
	}
	if rng["from"] != "2026-10-01" {
		t.Fatalf("default range from = %v, want 2026-10-01", rng["from"])
	}

	rec = f.env.do(http.MethodGet, f.base+"/reports/summary?from=2026-01-01&to=2026-01-31", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("report summary range = %d body %s", rec.Code, rec.Body.String())
	}
	rng = decodeBody(t, rec)["range"].(map[string]any)
	if rng["from"] != "2026-01-01" || rng["to"] != "2026-01-31" {
		t.Fatalf("range echo = %v", rng)
	}

	for _, q := range []string{
		"?from=not-a-date",
		"?to=2026-13-40",
		"?from=2026-02-02&to=2026-01-01",
	} {
		rec = f.env.do(http.MethodGet, f.base+"/reports/summary"+q, nil, f.cookie, "")
		wantError(t, rec, http.StatusBadRequest)
	}

	// With no engine the summary falls back to repo.ComputeMetrics/AgingBuckets.
	e := newTestEnvNoEngine(t)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	rec = e.do(http.MethodGet, "/api/orgs/"+string(org.ID)+"/reports/summary", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("no-engine report summary = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestCSVExports(t *testing.T) {
	f := newP5Fixture(t)
	now := f.env.fc.now()
	if _, err := f.repo.CreatePayment(context.Background(), types.Payment{
		InvoiceID: types.ID(f.invoice), AmountCents: 2500, PaidAt: now, Method: "bank", Reference: "TX-1",
	}); err != nil {
		t.Fatal(err)
	}

	// cases.csv
	rec := f.env.do(http.MethodGet, f.base+"/export/cases.csv", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cases.csv = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv" {
		t.Fatalf("cases Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "cases.csv") || !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("cases Content-Disposition = %q", cd)
	}
	rows := readCSV(t, rec.Body.String())
	if len(rows) != 2 {
		t.Fatalf("cases rows = %v", rows)
	}
	wantHeader := []string{"id", "invoice_number", "debtor_name", "state", "rung", "amount_cents", "paid_cents", "outstanding_cents", "due_date", "closed_at", "close_reason"}
	assertRow(t, rows[0], wantHeader)
	assertRow(t, rows[1], []string{f.c, "INV-1", "Debtor Co", "open", "0", "10000", "0", "10000", "2026-01-01", "", ""})

	// invoices.csv
	rec = f.env.do(http.MethodGet, f.base+"/export/invoices.csv", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("invoices.csv = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv" {
		t.Fatalf("invoices Content-Type = %q", ct)
	}
	rows = readCSV(t, rec.Body.String())
	if len(rows) != 2 {
		t.Fatalf("invoices rows = %v", rows)
	}
	assertRow(t, rows[0], []string{"id", "number", "debtor_name", "status", "amount_cents", "paid_cents", "written_off_cents", "currency", "issue_date", "due_date"})
	assertRow(t, rows[1], []string{f.invoice, "INV-1", "Debtor Co", "open", "10000", "0", "0", "USD", "2026-12-30", "2026-01-01"})

	// payments.csv
	rec = f.env.do(http.MethodGet, f.base+"/export/payments.csv", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("payments.csv = %d body %s", rec.Code, rec.Body.String())
	}
	rows = readCSV(t, rec.Body.String())
	if len(rows) != 2 {
		t.Fatalf("payments rows = %v", rows)
	}
	assertRow(t, rows[0], []string{"id", "invoice_id", "amount_cents", "paid_at", "method", "reference"})
	if rows[1][1] != f.invoice || rows[1][2] != "2500" || rows[1][4] != "bank" || rows[1][5] != "TX-1" {
		t.Fatalf("payment row = %v", rows[1])
	}

	// Viewers may export CSV.
	viewer := f.env.seedUser("viewer@example.com")
	if err := f.env.fc.AddMembership(context.Background(), f.org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	viewerCookie := f.env.login("viewer@example.com")
	rec = f.env.do(http.MethodGet, f.base+"/export/cases.csv", nil, viewerCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer cases.csv = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestExportZip(t *testing.T) {
	f := newP5Fixture(t)
	ctx := context.Background()
	now := f.env.fc.now()
	if _, err := f.repo.CreatePayment(ctx, types.Payment{
		InvoiceID: types.ID(f.invoice), AmountCents: 1000, PaidAt: now, Method: "card", Reference: "TX-9",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateMessage(ctx, types.Message{
		CaseID: types.ID(f.c), Direction: "outbound", Channel: "email", Subject: "Hello", BodyText: "Body", Status: "sent", At: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateApproval(ctx, types.Approval{
		CaseID: types.ID(f.c), Kind: "legal_doc_send", State: "pending", Recommendation: "review", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	rec := f.env.do(http.MethodGet, f.base+"/export.zip", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export.zip = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("zip Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "org-export.zip") {
		t.Fatalf("zip Content-Disposition = %q", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("zip reader: %v", err)
	}
	files := map[string][]byte{}
	for _, fh := range zr.File {
		rc, err := fh.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[fh.Name] = b
	}
	for _, name := range []string{"cases.csv", "invoices.csv", "payments.csv", "messages.csv", "approvals.csv", "audit.jsonl"} {
		if _, ok := files[name]; !ok {
			t.Fatalf("zip missing %s; has %v", name, keysOf(files))
		}
	}
	msgRows := readCSV(t, string(files["messages.csv"]))
	if len(msgRows) != 2 {
		t.Fatalf("messages.csv rows = %v", msgRows)
	}
	assertRow(t, msgRows[0], []string{"id", "case_id", "direction", "subject", "at", "status"})
	if msgRows[1][1] != f.c || msgRows[1][2] != "outbound" || msgRows[1][3] != "Hello" || msgRows[1][5] != "sent" {
		t.Fatalf("message row = %v", msgRows[1])
	}
	apprRows := readCSV(t, string(files["approvals.csv"]))
	if len(apprRows) != 2 {
		t.Fatalf("approvals.csv rows = %v", apprRows)
	}
	if apprRows[0][0] != "id" || apprRows[1][1] != f.c || apprRows[1][3] != "pending" {
		t.Fatalf("approval row = %v", apprRows[1])
	}

	viewer := f.env.seedUser("viewer@example.com")
	if err := f.env.fc.AddMembership(ctx, f.org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	viewerCookie := f.env.login("viewer@example.com")
	rec = f.env.do(http.MethodGet, f.base+"/export.zip", nil, viewerCookie, "")
	wantError(t, rec, http.StatusForbidden)
}

func keysOf[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func readCSV(t *testing.T, body string) [][]string {
	t.Helper()
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse csv: %v body=%q", err, body)
	}
	return rows
}

func assertRow(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("row len = %d (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row[%d] = %q, want %q (row=%v)", i, got[i], want[i], got)
		}
	}
}

func TestApprovalNotifyUnavailableStates(t *testing.T) {
	// Empty ApprovalSecret -> 503 approval_links_unavailable.
	e := newP5EnvWith(t, func(c *Config) { c.ApprovalSecret = nil })
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)
	rec := e.do(http.MethodPost, base+"/approvals/appr_x/notify", map[string]any{"to": "a@example.com"}, cookie, "")
	if code := wantError(t, rec, http.StatusServiceUnavailable); code != "approval_links_unavailable" {
		t.Fatalf("missing secret code = %q", code)
	}

	// Secret present but Mail nil -> 503 mail_unavailable.
	e2 := newP5EnvWith(t, func(c *Config) { c.Mail = nil })
	owner2 := e2.seedUser("owner@example.com")
	org2 := e2.seedOrg("Acme", owner2)
	cookie2 := e2.login("owner@example.com")
	base2 := "/api/orgs/" + string(org2.ID)
	rec = e2.do(http.MethodPost, base2+"/approvals/appr_x/notify", map[string]any{"to": "a@example.com"}, cookie2, "")
	if code := wantError(t, rec, http.StatusServiceUnavailable); code != "mail_unavailable" {
		t.Fatalf("missing mail code = %q", code)
	}
}

func TestApprovalNotifyAndSignedActFlow(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	if _, err := notify.NewSigner(secret); errors.Is(err, notify.ErrNotImplemented) {
		t.Skip("notify package is still a stub (ErrNotImplemented); test activates once implemented")
	} else if err != nil {
		t.Fatalf("notify.NewSigner: %v", err)
	}

	f := newP5Fixture(t)
	signer, err := notify.NewSigner(secret)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	ctx := context.Background()
	now := f.env.fc.now()

	approval, err := f.repo.CreateApproval(ctx, types.Approval{
		CaseID: types.ID(f.c), Kind: "settlement_outside_mandate", State: "pending",
		Recommendation: "Please approve", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := f.env.do(http.MethodPost, f.base+"/approvals/"+string(approval.ID)+"/notify", map[string]any{"to": "approver@example.com"}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("notify = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["sent"] != true || body["to"] != "approver@example.com" {
		t.Fatalf("notify body = %v", body)
	}
	sent := f.env.mail.Sent()
	if len(sent) != 1 {
		t.Fatalf("mail sent = %d", len(sent))
	}
	if sent[0].To != "approver@example.com" || sent[0].Subject == "" || sent[0].Body == "" {
		t.Fatalf("mail = %+v", sent[0])
	}
	if len(f.repo.audit) == 0 || f.repo.audit[len(f.repo.audit)-1].Kind != "approval.notified" {
		t.Fatalf("audit = %+v", f.repo.audit)
	}

	// Fallback recipient resolves the org owner when "to" is omitted.
	approval2, err := f.repo.CreateApproval(ctx, types.Approval{
		CaseID: types.ID(f.c), Kind: "legal_doc_send", State: "pending", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = f.env.do(http.MethodPost, f.base+"/approvals/"+string(approval2.ID)+"/notify", map[string]any{}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("notify fallback = %d body %s", rec.Code, rec.Body.String())
	}
	if to := decodeBody(t, rec)["to"]; to != "owner@example.com" {
		t.Fatalf("fallback to = %v", to)
	}

	// Valid token approves.
	combined := types.ID(string(f.org.ID) + ":" + string(approval.ID))
	token := signer.Sign(combined, notify.DecisionApprove, now.Add(time.Hour))
	rec = f.env.do(http.MethodGet, "/api/approvals/act?token="+url.QueryEscape(token)+"&decision=approve", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("act approve = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("act content-type = %q", ct)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "approved") {
		t.Fatalf("act body = %s", rec.Body.String())
	}
	got, err := f.repo.GetApproval(ctx, approval.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "approved" || got.DecidedBy != "link:"+string(approval.ID) {
		t.Fatalf("decided approval = %+v", got)
	}
	decidedAt := got.DecidedAt

	// Reusing the link reports already decided without changing state.
	rec = f.env.do(http.MethodGet, "/api/approvals/act?token="+url.QueryEscape(token)+"&decision=approve", nil, nil, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("already decided = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("already decided content-type = %q", ct)
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "already") {
		t.Fatalf("already decided body = %s", rec.Body.String())
	}
	again, err := f.repo.GetApproval(ctx, approval.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.State != "approved" || again.DecidedBy != "link:"+string(approval.ID) || (again.DecidedAt != nil && decidedAt != nil && !again.DecidedAt.Equal(*decidedAt)) {
		t.Fatalf("state changed after already-decided: %+v", again)
	}

	// Garbage and expired tokens return 400 HTML.
	for _, tok := range []string{
		"not-a-token",
		signer.Sign(combined, notify.DecisionRefuse, now.Add(-time.Minute)),
	} {
		rec = f.env.do(http.MethodGet, "/api/approvals/act?token="+url.QueryEscape(tok)+"&decision=approve", nil, nil, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad token = %d body %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("bad token content-type = %q", ct)
		}
	}

	// Token decision wins over the query string.
	approval3, err := f.repo.CreateApproval(ctx, types.Approval{
		CaseID: types.ID(f.c), Kind: "legal_doc_send", State: "pending", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	combined3 := types.ID(string(f.org.ID) + ":" + string(approval3.ID))
	refuseToken := signer.Sign(combined3, notify.DecisionRefuse, now.Add(time.Hour))
	rec = f.env.do(http.MethodGet, "/api/approvals/act?token="+url.QueryEscape(refuseToken)+"&decision=approve", nil, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("act refuse = %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(strings.ToLower(rec.Body.String()), "refused") {
		t.Fatalf("refuse body = %s", rec.Body.String())
	}
	got3, err := f.repo.GetApproval(ctx, approval3.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got3.State != "refused" {
		t.Fatalf("token decision not preferred: %+v", got3)
	}
}

func TestAuthRateLimit(t *testing.T) {
	e := newTestEnv(t, true)
	send := func(xff string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/request-code", strings.NewReader(`{"email":"a@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 5; i++ {
		rec := send("203.0.113.5, 10.0.0.1")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("request %d = %d body %s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := send("203.0.113.5, 10.0.0.99")
	if code := wantError(t, rec, http.StatusTooManyRequests); code != "rate_limited" {
		t.Fatalf("limit code = %q", code)
	}
	rec = send("203.0.113.6, 10.0.0.1")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("different first hop = %d body %s", rec.Code, rec.Body.String())
	}

	// Token refill over time.
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newRateLimiter(5, time.Minute, func() time.Time { return now })
	for i := 0; i < 5; i++ {
		if !l.allow("ip") {
			t.Fatalf("allow %d = false", i+1)
		}
	}
	if l.allow("ip") {
		t.Fatal("6th allow = true")
	}
	now = now.Add(12 * time.Second)
	if !l.allow("ip") {
		t.Fatal("after refill allow = false")
	}
	if l.allow("ip") {
		t.Fatal("after refill second allow = true")
	}
}

func stripeSignature(payload []byte, secret string, ts int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", ts)
	mac.Write(payload)
	return fmt.Sprintf("t=%d,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))
}

func TestStripeWebhookBadSignature(t *testing.T) {
	if _, err := payments.New("sk_test_x"); errors.Is(err, payments.ErrNotImplemented) {
		t.Skip("payments package is still a stub (ErrNotImplemented); test activates once implemented")
	} else if err != nil {
		t.Fatalf("payments.New: %v", err)
	}
	f := newP5Fixture(t)
	ctx := context.Background()
	if err := f.repo.SetSetting(ctx, "stripe_webhook_secret", "whsec_test"); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/stripe/"+string(f.org.ID), strings.NewReader(`{"id":"evt_x"}`))
	req.Header.Set("Stripe-Signature", "t=1,v1=deadbeef")
	rr := httptest.NewRecorder()
	f.env.h.ServeHTTP(rr, req)
	if code := wantError(t, rr, http.StatusBadRequest); code != "bad_signature" {
		t.Fatalf("bad signature code = %q", code)
	}
}

func TestStripeWebhookPaidEventAndIdempotency(t *testing.T) {
	if _, err := payments.New("sk_test_x"); errors.Is(err, payments.ErrNotImplemented) {
		t.Skip("payments package is still a stub (ErrNotImplemented); test activates once implemented")
	} else if err != nil {
		t.Fatalf("payments.New: %v", err)
	}
	f := newP5Fixture(t)
	ctx := context.Background()
	secret := "whsec_test"
	if err := f.repo.SetSetting(ctx, "stripe_webhook_secret", secret); err != nil {
		t.Fatal(err)
	}
	now := f.env.fc.now()
	ts := now.Unix()
	payload := []byte(fmt.Sprintf(`{"id":"evt_123","type":"checkout.session.completed","data":{"object":{"id":"cs_123","amount_total":5000,"currency":"usd","payment_status":"paid","created":%d,"client_reference_id":"INV-1","metadata":{"case_id":%q,"reference":"INV-1"}}}}`, ts, f.c))
	post := func(sig string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/webhooks/stripe/"+string(f.org.ID), bytes.NewReader(payload))
		req.Header.Set("Stripe-Signature", sig)
		rec := httptest.NewRecorder()
		f.env.h.ServeHTTP(rec, req)
		return rec
	}
	rec := post(stripeSignature(payload, secret, ts))
	if rec.Code != http.StatusOK {
		t.Fatalf("paid webhook = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["received"] != true {
		t.Fatalf("webhook body = %v", body)
	}
	if _, ok := body["case"]; !ok {
		t.Fatalf("webhook body missing case: %v", body)
	}
	if len(f.env.eng.paymentCalls) != 1 {
		t.Fatalf("paymentCalls = %d", len(f.env.eng.paymentCalls))
	}
	in := f.env.eng.paymentCalls[0]
	if in.CaseID != types.ID(f.c) || in.AmountCents != 5000 || in.Method != "stripe" || in.Actor != "stripe:webhook" {
		t.Fatalf("payment input = %+v", in)
	}
	if in.Reference == "" {
		t.Fatalf("payment reference empty: %+v", in)
	}
	if !in.PaidAt.Equal(time.Unix(ts, 0).UTC()) {
		t.Fatalf("paid_at = %v, want %v", in.PaidAt, time.Unix(ts, 0).UTC())
	}
	if v, err := f.repo.GetSetting(ctx, "stripe_event_evt_123"); err != nil || v != "1" {
		t.Fatalf("idempotency setting = %q err=%v", v, err)
	}

	// Replay is ignored and does not record a second payment.
	rec = post(stripeSignature(payload, secret, ts))
	if rec.Code != http.StatusOK {
		t.Fatalf("duplicate webhook = %d body %s", rec.Code, rec.Body.String())
	}
	if len(f.env.eng.paymentCalls) != 1 {
		t.Fatalf("duplicate paymentCalls = %d", len(f.env.eng.paymentCalls))
	}
}

func TestStripeWebhookIgnoredEvent(t *testing.T) {
	if _, err := payments.New("sk_test_x"); errors.Is(err, payments.ErrNotImplemented) {
		t.Skip("payments package is still a stub (ErrNotImplemented); test activates once implemented")
	} else if err != nil {
		t.Fatalf("payments.New: %v", err)
	}
	f := newP5Fixture(t)
	ctx := context.Background()
	secret := "whsec_test"
	if err := f.repo.SetSetting(ctx, "stripe_webhook_secret", secret); err != nil {
		t.Fatal(err)
	}
	ts := f.env.fc.now().Unix()
	payload := []byte(fmt.Sprintf(`{"id":"evt_other","type":"customer.created","data":{"object":{"id":"cus_1","created":%d}}}`, ts))
	req := httptest.NewRequest(http.MethodPost, "/api/webhooks/stripe/"+string(f.org.ID), bytes.NewReader(payload))
	req.Header.Set("Stripe-Signature", stripeSignature(payload, secret, ts))
	rec := httptest.NewRecorder()
	f.env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ignored webhook = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["ignored"] != true {
		t.Fatalf("ignored body = %v", body)
	}
	if len(f.env.eng.paymentCalls) != 0 {
		t.Fatalf("paymentCalls = %d", len(f.env.eng.paymentCalls))
	}
}

func TestPaymentLinkStripeNotConfigured(t *testing.T) {
	f := newP5Fixture(t)
	rec := f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/payment-link", map[string]any{"amount_cents": 5000}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "stripe_not_configured" {
		t.Fatalf("payment-link code = %q", code)
	}
}
