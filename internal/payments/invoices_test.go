package payments

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestListOpenInvoices(t *testing.T) {
	due := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Unix()
	created := time.Date(2026, 1, 15, 12, 30, 0, 0, time.UTC).Unix()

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
			{"id":"in_2","number":"S-002","customer_name":null,"customer_email":null,"amount_due":500,"currency":"eur","due_date":0,"status":"open","created":0}
		]}`, due, created)
	}))
	defer srv.Close()

	c, err := New("sk_test_key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	invoices, err := c.ListOpenInvoices(context.Background())
	if err != nil {
		t.Fatalf("ListOpenInvoices: %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != "/v1/invoices" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotStatus != "open" || gotLimit != "100" {
		t.Errorf("query = status=%q limit=%q, want open/100", gotStatus, gotLimit)
	}
	if gotAuth != "Bearer sk_test_key" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if len(invoices) != 2 {
		t.Fatalf("invoices len = %d: %+v", len(invoices), invoices)
	}
	first := invoices[0]
	want := Invoice{
		ID:            "in_1",
		Number:        "S-001",
		CustomerName:  "Acme Co",
		CustomerEmail: "ap@acme.test",
		AmountCents:   12345,
		Currency:      "usd",
		DueDate:       "2026-02-01",
		Status:        "open",
		CreatedAt:     time.Unix(created, 0).UTC(),
	}
	if first != want {
		t.Errorf("first invoice = %+v, want %+v", first, want)
	}
	second := invoices[1]
	if second.ID != "in_2" || second.Number != "S-002" || second.AmountCents != 500 || second.Currency != "eur" {
		t.Errorf("second invoice = %+v", second)
	}
	if second.CustomerName != "" || second.CustomerEmail != "" {
		t.Errorf("null customer fields = %+v", second)
	}
	if second.DueDate != "" {
		t.Errorf("zero due_date = %q, want empty", second.DueDate)
	}
	if !second.CreatedAt.IsZero() {
		t.Errorf("zero created = %v, want zero time", second.CreatedAt)
	}
}

func TestListOpenInvoicesAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"Invalid API Key provided","type":"invalid_request_error"}}`)
	}))
	defer srv.Close()

	c, _ := New("sk_test_bad", WithBaseURL(srv.URL))
	_, err := c.ListOpenInvoices(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "Invalid API Key provided") {
		t.Fatalf("error = %q, want status and stripe message", err.Error())
	}
}

func TestListOpenInvoicesPlainAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `oops`)
	}))
	defer srv.Close()

	c, _ := New("sk_test_bad", WithBaseURL(srv.URL))
	_, err := c.ListOpenInvoices(context.Background())
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("error = %v, want status", err)
	}
}
