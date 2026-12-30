package negotiate

import (
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestFloorCents(t *testing.T) {
	cases := []struct {
		name        string
		m           types.Mandate
		outstanding int64
		want        int64
	}{
		{
			name:        "absolute floor",
			m:           types.Mandate{FloorCents: 5000},
			outstanding: 10000,
			want:        5000,
		},
		{
			name:        "discount floor above absolute floor",
			m:           types.Mandate{FloorCents: 5000, MaxDiscountBps: 2000},
			outstanding: 100000,
			want:        80000,
		},
		{
			name:        "absolute floor above discount floor",
			m:           types.Mandate{FloorCents: 90000, MaxDiscountBps: 2000},
			outstanding: 100000,
			want:        90000,
		},
		{
			name:        "capped at outstanding",
			m:           types.Mandate{FloorCents: 20000},
			outstanding: 10000,
			want:        10000,
		},
		{
			name:        "discount floor capped at outstanding",
			m:           types.Mandate{FloorCents: 0, MaxDiscountBps: 5000},
			outstanding: 1000,
			want:        500,
		},
		{
			name:        "zero outstanding",
			m:           types.Mandate{FloorCents: 5000, MaxDiscountBps: 2000},
			outstanding: 0,
			want:        0,
		},
		{
			name:        "negative outstanding",
			m:           types.Mandate{FloorCents: 5000},
			outstanding: -100,
			want:        0,
		},
		{
			name:        "no floor no discount",
			m:           types.Mandate{},
			outstanding: 10000,
			want:        0,
		},
		{
			name:        "negative absolute floor clamped to zero",
			m:           types.Mandate{FloorCents: -500},
			outstanding: 10000,
			want:        0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FloorCents(tc.m, tc.outstanding); got != tc.want {
				t.Fatalf("FloorCents(%+v, %d) = %d, want %d", tc.m, tc.outstanding, got, tc.want)
			}
		})
	}
}

func TestCheckProposal(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	expired := now.Add(-time.Hour)
	active := now.Add(24 * time.Hour)

	// outstanding 100000, max discount 20% => floor 80000.
	base := types.Mandate{
		FloorCents:         50000,
		MaxInstallments:    3,
		MaxTermDays:        90,
		MaxDiscountBps:     2000,
		AllowLateFeeWaiver: false,
		ExpiresAt:          &active,
	}
	const outstanding int64 = 100000

	tests := []struct {
		name           string
		m              types.Mandate
		outstanding    int64
		p              Proposal
		wantAllowed    bool
		wantNeedsAppr  bool
		wantReasonPart string
		wantFloor      int64
		wantWrittenOff int64
	}{
		{
			name:           "below floor needs approval",
			m:              base,
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 70000},
			wantAllowed:    false,
			wantNeedsAppr:  true,
			wantReasonPart: "below the mandate floor",
			wantFloor:      80000,
		},
		{
			name:           "expired mandate",
			m:              func() types.Mandate { m := base; m.ExpiresAt = &expired; return m }(),
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 100000},
			wantAllowed:    false,
			wantReasonPart: "expired",
			wantFloor:      80000,
		},
		{
			name:           "mandate expiring exactly now is expired",
			m:              func() types.Mandate { m := base; e := now; m.ExpiresAt = &e; return m }(),
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 100000},
			wantAllowed:    false,
			wantReasonPart: "expired",
			wantFloor:      80000,
		},
		{
			name:           "over outstanding",
			m:              base,
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 100001},
			wantAllowed:    false,
			wantReasonPart: "exceeds the amount outstanding",
			wantFloor:      80000,
		},
		{
			name:        "too many instalments",
			m:           base,
			outstanding: outstanding,
			p: Proposal{
				Kind:       "installments",
				TotalCents: 100000,
				Installments: []Installment{
					{AmountCents: 25000, DueDate: "2026-04-01"},
					{AmountCents: 25000, DueDate: "2026-05-01"},
					{AmountCents: 25000, DueDate: "2026-06-01"},
					{AmountCents: 25000, DueDate: "2026-07-01"},
				},
			},
			wantAllowed:    false,
			wantNeedsAppr:  true,
			wantReasonPart: "exceeds the mandate maximum",
			wantFloor:      80000,
		},
		{
			name:        "instalments not summing to total",
			m:           base,
			outstanding: outstanding,
			p: Proposal{
				Kind:       "installments",
				TotalCents: 100000,
				Installments: []Installment{
					{AmountCents: 30000, DueDate: "2026-04-01"},
					{AmountCents: 30000, DueDate: "2026-05-01"},
				},
			},
			wantAllowed:    false,
			wantReasonPart: "instalments sum",
			wantFloor:      80000,
		},
		{
			name:        "past due instalment",
			m:           base,
			outstanding: outstanding,
			p: Proposal{
				Kind:       "installments",
				TotalCents: 85000,
				Installments: []Installment{
					{AmountCents: 40000, DueDate: "2026-03-09"},
					{AmountCents: 45000, DueDate: "2026-04-01"},
				},
			},
			wantAllowed:    false,
			wantReasonPart: "due in the past",
			wantFloor:      80000,
		},
		{
			name:        "instalment dates out of order",
			m:           base,
			outstanding: outstanding,
			p: Proposal{
				Kind:       "installments",
				TotalCents: 85000,
				Installments: []Installment{
					{AmountCents: 42500, DueDate: "2026-04-15"},
					{AmountCents: 42500, DueDate: "2026-04-01"},
				},
			},
			wantAllowed:    false,
			wantReasonPart: "out of order",
			wantFloor:      80000,
		},
		{
			name:        "term over mandate maximum",
			m:           base,
			outstanding: outstanding,
			p: Proposal{
				Kind:       "installments",
				TotalCents: 85000,
				Installments: []Installment{
					{AmountCents: 42500, DueDate: "2026-04-01"},
					{AmountCents: 42500, DueDate: "2026-07-01"},
				},
			},
			wantAllowed:    false,
			wantNeedsAppr:  true,
			wantReasonPart: "exceeds the mandate maximum of 90",
			wantFloor:      80000,
		},
		{
			name:           "late fee waiver not allowed",
			m:              base,
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 100000, LateFeeWaived: true},
			wantAllowed:    false,
			wantNeedsAppr:  true,
			wantReasonPart: "late fees",
			wantFloor:      80000,
		},
		{
			name:           "valid lump",
			m:              base,
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 85000},
			wantAllowed:    true,
			wantFloor:      80000,
			wantWrittenOff: 15000,
		},
		{
			name:           "valid lump at floor",
			m:              base,
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 80000},
			wantAllowed:    true,
			wantFloor:      80000,
			wantWrittenOff: 20000,
		},
		{
			name:           "empty kind treated as lump",
			m:              base,
			outstanding:    outstanding,
			p:              Proposal{TotalCents: 90000},
			wantAllowed:    true,
			wantFloor:      80000,
			wantWrittenOff: 10000,
		},
		{
			name:        "valid instalments",
			m:           base,
			outstanding: outstanding,
			p: Proposal{
				Kind:       "installments",
				TotalCents: 85000,
				Installments: []Installment{
					{AmountCents: 42500, DueDate: "2026-03-10"},
					{AmountCents: 42500, DueDate: "2026-04-10"},
				},
			},
			wantAllowed:    true,
			wantFloor:      80000,
			wantWrittenOff: 15000,
		},
		{
			name: "valid lump with permitted late fee waiver",
			m: func() types.Mandate {
				m := base
				m.AllowLateFeeWaiver = true
				return m
			}(),
			outstanding:    outstanding,
			p:              Proposal{Kind: "lump", TotalCents: 85000, LateFeeWaived: true},
			wantAllowed:    true,
			wantFloor:      80000,
			wantWrittenOff: 15000,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckProposal(tc.m, tc.outstanding, tc.p, now)
			if got.Allowed != tc.wantAllowed {
				t.Fatalf("Allowed = %v, want %v (check=%+v)", got.Allowed, tc.wantAllowed, got)
			}
			if got.NeedsApproval != tc.wantNeedsAppr {
				t.Fatalf("NeedsApproval = %v, want %v (check=%+v)", got.NeedsApproval, tc.wantNeedsAppr, got)
			}
			if got.FloorCents != tc.wantFloor {
				t.Fatalf("FloorCents = %d, want %d", got.FloorCents, tc.wantFloor)
			}
			if tc.wantAllowed {
				if len(got.Reasons) != 0 {
					t.Fatalf("allowed proposal has reasons: %v", got.Reasons)
				}
				if got.WrittenOffCents != tc.wantWrittenOff {
					t.Fatalf("WrittenOffCents = %d, want %d", got.WrittenOffCents, tc.wantWrittenOff)
				}
			} else {
				if len(got.Reasons) == 0 {
					t.Fatal("denied proposal has no reasons")
				}
				if tc.wantReasonPart != "" && !strings.Contains(strings.Join(got.Reasons, "; "), tc.wantReasonPart) {
					t.Fatalf("reasons = %v, want substring %q", got.Reasons, tc.wantReasonPart)
				}
				if got.WrittenOffCents != 0 {
					t.Fatalf("denied proposal WrittenOffCents = %d, want 0", got.WrittenOffCents)
				}
			}
		})
	}
}

func TestCheckProposalNothingOutstanding(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	res := CheckProposal(types.Mandate{FloorCents: 100}, 0, Proposal{Kind: "lump", TotalCents: 0}, now)
	if res.Allowed {
		t.Fatal("want denied")
	}
	if len(res.Reasons) == 0 || !strings.Contains(strings.Join(res.Reasons, "; "), "nothing outstanding") {
		t.Fatalf("reasons = %v", res.Reasons)
	}
}

func TestEqualMonthlyRemainderOnLast(t *testing.T) {
	got := EqualMonthly(10000, 3, "2026-03-10")
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	wantAmounts := []int64{3333, 3333, 3334}
	wantDates := []types.Date{"2026-03-10", "2026-04-10", "2026-05-10"}
	var sum int64
	for i, in := range got {
		if in.AmountCents != wantAmounts[i] {
			t.Fatalf("instalment %d amount = %d, want %d", i+1, in.AmountCents, wantAmounts[i])
		}
		if in.DueDate != wantDates[i] {
			t.Fatalf("instalment %d date = %q, want %q", i+1, in.DueDate, wantDates[i])
		}
		sum += in.AmountCents
	}
	if sum != 10000 {
		t.Fatalf("sum = %d, want 10000", sum)
	}

	// Single-cent remainder lands entirely on the last instalment.
	got = EqualMonthly(100, 3, "2026-03-10")
	wantAmounts = []int64{33, 33, 34}
	for i, in := range got {
		if in.AmountCents != wantAmounts[i] {
			t.Fatalf("remainder instalment %d = %d, want %d", i+1, in.AmountCents, wantAmounts[i])
		}
	}

	// Exact division leaves every instalment equal.
	got = EqualMonthly(900, 3, "2026-03-10")
	for i, in := range got {
		if in.AmountCents != 300 {
			t.Fatalf("exact instalment %d = %d, want 300", i+1, in.AmountCents)
		}
	}

	// A single instalment carries the whole amount.
	got = EqualMonthly(12345, 1, "2026-03-10")
	if len(got) != 1 || got[0].AmountCents != 12345 || got[0].DueDate != "2026-03-10" {
		t.Fatalf("single instalment = %+v", got)
	}
}

func TestEqualMonthlyMonthRollover(t *testing.T) {
	got := EqualMonthly(120000, 3, "2026-12-15")
	wantDates := []types.Date{"2026-12-15", "2027-01-15", "2027-02-15"}
	if len(got) != len(wantDates) {
		t.Fatalf("len = %d, want %d", len(got), len(wantDates))
	}
	for i, in := range got {
		if in.DueDate != wantDates[i] {
			t.Fatalf("instalment %d date = %q, want %q", i+1, in.DueDate, wantDates[i])
		}
		if in.AmountCents != 40000 {
			t.Fatalf("instalment %d amount = %d, want 40000", i+1, in.AmountCents)
		}
	}

	// Multi-year rollover through a leap-year February.
	got = EqualMonthly(400, 4, "2027-11-15")
	wantDates = []types.Date{"2027-11-15", "2027-12-15", "2028-01-15", "2028-02-15"}
	for i, in := range got {
		if in.DueDate != wantDates[i] {
			t.Fatalf("rollover instalment %d date = %q, want %q", i+1, in.DueDate, wantDates[i])
		}
	}
}

func TestEqualMonthlyInvalidInput(t *testing.T) {
	if got := EqualMonthly(1000, 0, "2026-03-10"); got != nil {
		t.Fatalf("n=0: got %+v, want nil", got)
	}
	if got := EqualMonthly(1000, -1, "2026-03-10"); got != nil {
		t.Fatalf("n<0: got %+v, want nil", got)
	}
	if got := EqualMonthly(0, 3, "2026-03-10"); got != nil {
		t.Fatalf("total=0: got %+v, want nil", got)
	}
	if got := EqualMonthly(-100, 3, "2026-03-10"); got != nil {
		t.Fatalf("total<0: got %+v, want nil", got)
	}
	if got := EqualMonthly(1000, 3, "not-a-date"); got != nil {
		t.Fatalf("invalid date: got %+v, want nil", got)
	}
	if got := EqualMonthly(1000, 3, ""); got != nil {
		t.Fatalf("empty date: got %+v, want nil", got)
	}
}
