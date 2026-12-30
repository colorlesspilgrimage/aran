package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestImportPaymentsEndpoint(t *testing.T) {
	f := newP1Fixture(t)
	f.env.eng.paymentImportReport = engine.PaymentImportReport{
		Rows: 2, Recorded: 1, Skipped: 1, Errors: []string{"row 2: unmatched"},
	}
	const csv = "date,amount,reference,invoice_number\n2026-01-05,50.00,TX-1,INV-1\n2026-01-06,10.00,TX-2,\n"

	req := httptest.NewRequest(http.MethodPost, f.base+"/import/payments", strings.NewReader(csv))
	req.Header.Set("Content-Type", "text/csv; charset=utf-8")
	req.AddCookie(f.cookie)
	rec := httptest.NewRecorder()
	f.env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import payments = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	report := body["report"].(map[string]any)
	if report["rows"].(float64) != 2 || report["recorded"].(float64) != 1 || report["skipped"].(float64) != 1 {
		t.Fatalf("report = %v", report)
	}
	errs, ok := report["errors"].([]any)
	if !ok || len(errs) != 1 || errs[0] != "row 2: unmatched" {
		t.Fatalf("report errors = %v", report["errors"])
	}
	if len(f.env.eng.paymentImportCalls) != 1 {
		t.Fatalf("paymentImportCalls = %d", len(f.env.eng.paymentImportCalls))
	}
	call := f.env.eng.paymentImportCalls[0]
	if call.Body != csv {
		t.Fatalf("import body = %q, want %q", call.Body, csv)
	}
	if call.Actor != "human:"+string(f.owner.ID) {
		t.Fatalf("import actor = %q", call.Actor)
	}

	// text/plain is accepted too.
	req = httptest.NewRequest(http.MethodPost, f.base+"/import/payments", strings.NewReader(csv))
	req.Header.Set("Content-Type", "text/plain")
	req.AddCookie(f.cookie)
	rec = httptest.NewRecorder()
	f.env.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("text/plain import = %d body %s", rec.Code, rec.Body.String())
	}

	// Viewer forbidden.
	viewer := f.env.seedUser("viewer@example.com")
	if err := f.env.fc.AddMembership(context.Background(), f.org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	viewerCookie := f.env.login("viewer@example.com")
	req = httptest.NewRequest(http.MethodPost, f.base+"/import/payments", strings.NewReader(csv))
	req.Header.Set("Content-Type", "text/csv")
	req.AddCookie(viewerCookie)
	rec = httptest.NewRecorder()
	f.env.h.ServeHTTP(rec, req)
	if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
		t.Fatalf("viewer code = %q", code)
	}

	// Nil engine => 503 engine_unavailable.
	e := newTestEnvNoEngine(t)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	req = httptest.NewRequest(http.MethodPost, "/api/orgs/"+string(org.ID)+"/import/payments", strings.NewReader(csv))
	req.Header.Set("Content-Type", "text/csv")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if code := wantError(t, rec, http.StatusServiceUnavailable); code != "engine_unavailable" {
		t.Fatalf("nil engine code = %q", code)
	}
}

func TestImportStripeEndpoint(t *testing.T) {
	due := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Unix()
	created := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC).Unix()

	var gotMethod, gotPath, gotStatus, gotLimit, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotStatus = r.URL.Query().Get("status")
		gotLimit = r.URL.Query().Get("limit")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":[
			{"id":"in_1","number":"S-001","customer_name":"Acme Co","customer_email":"ap@acme.test","amount_due":12345,"currency":"usd","due_date":%d,"status":"open","created":%d},
			{"id":"in_2","number":"","customer_name":"No Number","amount_due":500,"currency":"usd","due_date":%d,"status":"open","created":%d},
			{"id":"in_3","number":"S-003","customer_name":"Zero Co","amount_due":0,"currency":"usd","due_date":%d,"status":"open","created":%d},
			{"id":"in_4","number":"S-004","customer_name":"Beta, LLC","customer_email":"b@beta.test","amount_due":5000,"currency":"usd","due_date":%d,"status":"open","created":%d}
		]}`, due, created, due, created, due, created, due, created)
	}))
	defer srv.Close()
	paymentsBaseURLOverride = srv.URL
	t.Cleanup(func() { paymentsBaseURLOverride = "" })

	f := newP1Fixture(t)
	ctx := context.Background()
	if err := f.repo.SetSetting(ctx, "stripe_secret_key", "sk_test_key"); err != nil {
		t.Fatal(err)
	}
	f.env.eng.importReport = engine.ImportReport{Rows: 2, Created: 2}

	rec := f.env.do(http.MethodPost, f.base+"/import/stripe", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("import stripe = %d body %s", rec.Code, rec.Body.String())
	}
	if gotMethod != http.MethodGet || gotPath != "/v1/invoices" || gotStatus != "open" || gotLimit != "100" {
		t.Fatalf("stripe request = %s %s status=%q limit=%q", gotMethod, gotPath, gotStatus, gotLimit)
	}
	if gotAuth != "Bearer sk_test_key" {
		t.Fatalf("stripe Authorization = %q", gotAuth)
	}

	body := decodeBody(t, rec)
	if body["invoices"].(float64) != 4 {
		t.Fatalf("invoices = %v, want 4", body["invoices"])
	}
	report := body["report"].(map[string]any)
	if report["rows"].(float64) != 2 || report["created"].(float64) != 2 {
		t.Fatalf("report = %v", report)
	}
	errs, ok := report["errors"].([]any)
	if !ok || len(errs) != 2 {
		t.Fatalf("report errors = %v, want 2 skipped messages", report["errors"])
	}
	if !strings.Contains(fmt.Sprint(errs[0]), "missing number") {
		t.Fatalf("skip error[0] = %v", errs[0])
	}
	if !strings.Contains(fmt.Sprint(errs[1]), "amount_due <= 0") {
		t.Fatalf("skip error[1] = %v", errs[1])
	}

	if len(f.env.eng.importCalls) != 1 {
		t.Fatalf("importCalls = %d", len(f.env.eng.importCalls))
	}
	call := f.env.eng.importCalls[0]
	if call.Actor != "human:"+string(f.owner.ID) {
		t.Fatalf("import actor = %q", call.Actor)
	}
	rows := readCSV(t, call.Body)
	if len(rows) != 3 {
		t.Fatalf("generated CSV rows = %d (%v), want header + 2", len(rows), rows)
	}
	assertRow(t, rows[0], []string{"number", "debtor_name", "debtor_email", "amount", "due_date", "issue_date", "description"})
	assertRow(t, rows[1], []string{"S-001", "Acme Co", "ap@acme.test", "c:12345", "2026-02-01", "2026-01-15", "Stripe invoice S-001"})
	assertRow(t, rows[2], []string{"S-004", "Beta, LLC", "b@beta.test", "c:5000", "2026-02-01", "2026-01-15", "Stripe invoice S-004"})

	// Viewer forbidden.
	viewer := f.env.seedUser("viewer@example.com")
	if err := f.env.fc.AddMembership(ctx, f.org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	viewerCookie := f.env.login("viewer@example.com")
	rec = f.env.do(http.MethodPost, f.base+"/import/stripe", nil, viewerCookie, "")
	if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
		t.Fatalf("viewer code = %q", code)
	}

	// Not configured => 400 stripe_not_configured.
	f2 := newP1Fixture(t)
	rec = f2.env.do(http.MethodPost, f2.base+"/import/stripe", nil, f2.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "stripe_not_configured" {
		t.Fatalf("unconfigured code = %q", code)
	}

	// Nil engine => 503 engine_unavailable.
	e := newTestEnvNoEngine(t)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	rec = e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/import/stripe", nil, cookie, "")
	if code := wantError(t, rec, http.StatusServiceUnavailable); code != "engine_unavailable" {
		t.Fatalf("nil engine code = %q", code)
	}
}
