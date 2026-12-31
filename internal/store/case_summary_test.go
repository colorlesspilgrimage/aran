package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func seedSummaryRows(t *testing.T, o *Org, ctx context.Context, clk *fakeClock, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		clk.Advance(time.Second)
		d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: fmt.Sprintf("Debtor %d", i)})
		if err != nil {
			t.Fatalf("CreateDebtor %d: %v", i, err)
		}
		inv, err := o.CreateInvoice(ctx, types.Invoice{
			Number:      fmt.Sprintf("INV-%03d", i),
			DebtorID:    d.ID,
			AmountCents: int64(10000 + i),
			Currency:    "USD",
			IssueDate:   types.Date("2026-01-01"),
			DueDate:     types.Date("2026-02-01"),
		})
		if err != nil {
			t.Fatalf("CreateInvoice %d: %v", i, err)
		}
		if i%3 == 1 {
			if err := o.UpdateInvoiceTotals(ctx, inv.ID, int64(2500), 0, "open"); err != nil {
				t.Fatalf("UpdateInvoiceTotals %d: %v", i, err)
			}
		}
		if i%5 == 2 {
			if err := o.UpdateInvoiceTotals(ctx, inv.ID, inv.AmountCents, 0, "paid"); err != nil {
				t.Fatalf("UpdateInvoiceTotals paid %d: %v", i, err)
			}
		}
		state := types.StateOpen
		if i%4 == 3 {
			state = types.StatePastDue
		}
		if _, err := o.CreateCase(ctx, types.Case{InvoiceID: inv.ID, DebtorID: d.ID, State: state}); err != nil {
			t.Fatalf("CreateCase %d: %v", i, err)
		}
	}
}

func oldCaseSummaryPath(t *testing.T, o *Org, ctx context.Context, f types.CaseFilter) []CaseSummary {
	t.Helper()
	cases, err := o.ListCases(ctx, f)
	if err != nil {
		t.Fatalf("ListCases: %v", err)
	}
	out := make([]CaseSummary, 0, len(cases))
	for _, c := range cases {
		s := CaseSummary{Case: c}
		if inv, ierr := o.GetInvoice(ctx, c.InvoiceID); ierr == nil {
			s.InvoiceNumber = inv.Number
			s.AmountCents = inv.AmountCents
			s.OutstandingCents = inv.OutstandingCents()
			s.Currency = inv.Currency
			s.DueDate = string(inv.DueDate)
		}
		if d, derr := o.GetDebtor(ctx, c.DebtorID); derr == nil {
			s.DebtorName = d.Name
		}
		out = append(out, s)
	}
	return out
}

func TestListCaseSummariesMatchesPerRowLookup(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, _, _ := newTestOrg(t, c, clk)
	seedSummaryRows(t, o, ctx, clk, 12)

	filters := []types.CaseFilter{
		{},
		{Limit: 5},
		{Limit: 5, Offset: 4},
		{States: []types.CaseState{types.StatePastDue}},
		{States: []types.CaseState{types.StateOpen, types.StatePastDue}, Limit: 7, Offset: 2},
		{States: []types.CaseState{types.StateEscalated}},
	}
	for i, f := range filters {
		want := oldCaseSummaryPath(t, o, ctx, f)
		got, err := o.ListCaseSummaries(ctx, f)
		if err != nil {
			t.Fatalf("filter %d ListCaseSummaries: %v", i, err)
		}
		if len(got) != len(want) {
			t.Fatalf("filter %d len = %d, want %d (got %+v want %+v)", i, len(got), len(want), got, want)
		}
		for j := range want {
			if got[j] != want[j] {
				t.Fatalf("filter %d row %d\n got  %+v\n want %+v", i, j, got[j], want[j])
			}
		}
	}
}

func TestPerfIndexesPresent(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, _, _ := newTestOrg(t, c, clk)

	want := []string{
		"payment_invoice",
		"approval_state",
		"outbox_state_created",
		"webhook_out_state_created",
		"llm_call_case",
		"lookup_call_case",
		"agent_run_case",
		"case_file_state_opened",
	}
	for _, name := range want {
		var n int
		if err := o.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&n); err != nil {
			t.Fatalf("lookup index %s: %v", name, err)
		}
		if n != 1 {
			t.Errorf("index %s missing (count %d)", name, n)
		}
	}
}

func benchOrg(b *testing.B, n int) (*Org, context.Context) {
	b.Helper()
	ctx := context.Background()
	dir := b.TempDir()
	ctrl, err := OpenControl(ctx, filepath.Join(dir, "control.sqlite"))
	if err != nil {
		b.Fatalf("OpenControl: %v", err)
	}
	b.Cleanup(func() { _ = ctrl.Close() })
	clk := &fakeClock{now: baseTime()}
	ctrl.SetClock(clk.Now)
	u, err := ctrl.CreateUser(ctx, "bench@example.com", "Bench")
	if err != nil {
		b.Fatalf("CreateUser: %v", err)
	}
	org, err := ctrl.CreateOrg(ctx, "Bench Org", u.ID)
	if err != nil {
		b.Fatalf("CreateOrg: %v", err)
	}
	o, err := ctrl.OpenOrg(ctx, org.ID)
	if err != nil {
		b.Fatalf("OpenOrg: %v", err)
	}
	b.Cleanup(func() { _ = o.Close() })
	for i := 0; i < n; i++ {
		clk.Advance(time.Second)
		d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: fmt.Sprintf("Debtor %d", i)})
		if err != nil {
			b.Fatalf("CreateDebtor %d: %v", i, err)
		}
		inv, err := o.CreateInvoice(ctx, types.Invoice{
			Number: fmt.Sprintf("INV-%03d", i), DebtorID: d.ID, AmountCents: 12345,
			Currency: "USD", IssueDate: types.Date("2026-01-01"), DueDate: types.Date("2026-02-01"),
		})
		if err != nil {
			b.Fatalf("CreateInvoice %d: %v", i, err)
		}
		if _, err := o.CreateCase(ctx, types.Case{InvoiceID: inv.ID, DebtorID: d.ID, State: types.StateOpen}); err != nil {
			b.Fatalf("CreateCase %d: %v", i, err)
		}
	}
	return o, ctx
}

func BenchmarkListCaseSummaries200(b *testing.B) {
	o, ctx := benchOrg(b, 200)
	f := types.CaseFilter{Limit: 200}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got, err := o.ListCaseSummaries(ctx, f)
		if err != nil {
			b.Fatalf("ListCaseSummaries: %v", err)
		}
		if len(got) != 200 {
			b.Fatalf("len = %d, want 200", len(got))
		}
	}
}

func BenchmarkListCasesPerRow200(b *testing.B) {
	o, ctx := benchOrg(b, 200)
	f := types.CaseFilter{Limit: 200}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cases, err := o.ListCases(ctx, f)
		if err != nil {
			b.Fatalf("ListCases: %v", err)
		}
		for _, c := range cases {
			if _, err := o.GetInvoice(ctx, c.InvoiceID); err != nil {
				b.Fatalf("GetInvoice: %v", err)
			}
			if _, err := o.GetDebtor(ctx, c.DebtorID); err != nil {
				b.Fatalf("GetDebtor: %v", err)
			}
		}
	}
}
