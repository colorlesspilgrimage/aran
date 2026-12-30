package server

import (
	"net/http"
	"testing"
)

// The case list must carry the invoice number, debtor name and outstanding
// balance so the UI never renders raw ids.
func TestListCasesIncludesInvoiceAndDebtorDetails(t *testing.T) {
	f := newP1Fixture(t)
	rec := f.env.do(http.MethodGet, f.base+"/cases", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list cases = %d body %s", rec.Code, rec.Body.String())
	}
	cases, _ := decodeBody(t, rec)["cases"].([]any)
	if len(cases) != 1 {
		t.Fatalf("cases len = %d, want 1", len(cases))
	}
	row := cases[0].(map[string]any)
	if got := row["invoice_number"]; got != "INV-1" {
		t.Errorf("invoice_number = %v, want INV-1", got)
	}
	if got := row["debtor_name"]; got != "Debtor Co" {
		t.Errorf("debtor_name = %v, want Debtor Co", got)
	}
	if got := row["outstanding_cents"]; got != float64(10000) {
		t.Errorf("outstanding_cents = %v, want 10000", got)
	}
	if got := row["due_date"]; got != "2026-01-01" {
		t.Errorf("due_date = %v, want 2026-01-01", got)
	}
	if row["id"] == "" || row["state"] == "" {
		t.Errorf("case core fields missing: %v", row)
	}
}
