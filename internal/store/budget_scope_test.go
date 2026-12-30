package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestBudgetScopesForRuntimeAndDiscoveryAndDebtorNote(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	ctrl, err := OpenControl(ctx, filepath.Join(dir, "control.sqlite"))
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	defer ctrl.Close()
	u, err := ctrl.CreateUser(ctx, "owner@example.com", "Owner")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := ctrl.CreateOrg(ctx, "Acme", u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	o, err := ctrl.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrg: %v", err)
	}
	defer o.Close()

	// Scopes used by the agent runtime and discovery pipeline must be accepted.
	for _, scope := range []string{"case", "org", "period", "run", "lookup_count"} {
		if err := o.AddBudgetSpend(ctx, scope, "ref", 1); err != nil {
			t.Fatalf("AddBudgetSpend(%s): %v", scope, err)
		}
	}
	b, err := o.GetBudget(ctx, "run", "ref")
	if err != nil || b.SpentMicro != 1 {
		t.Fatalf("run budget = %+v err=%v", b, err)
	}
	b, err = o.GetBudget(ctx, "lookup_count", "ref")
	if err != nil || b.SpentMicro != 1 {
		t.Fatalf("lookup_count budget = %+v err=%v", b, err)
	}

	d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Acme Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	if err := o.AppendDebtorNote(ctx, d.ID, "first note"); err != nil {
		t.Fatalf("AppendDebtorNote: %v", err)
	}
	if err := o.AppendDebtorNote(ctx, d.ID, "second note"); err != nil {
		t.Fatalf("AppendDebtorNote second: %v", err)
	}
	got, err := o.GetDebtor(ctx, d.ID)
	if err != nil {
		t.Fatalf("GetDebtor: %v", err)
	}
	if !strings.Contains(got.Notes, "first note") || !strings.Contains(got.Notes, "second note") {
		t.Fatalf("notes = %q", got.Notes)
	}
}
