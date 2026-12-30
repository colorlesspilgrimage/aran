// Package negotiate holds the arithmetic and rules of settlement: what a
// creditor's mandate permits, what a proposal is worth, and how instalments
// are scheduled. It is pure: no database, no clock beyond what is passed in.
package negotiate

import (
	"fmt"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Installment is one scheduled payment in a proposal or settlement.
type Installment struct {
	AmountCents int64      `json:"amount_cents"`
	DueDate     types.Date `json:"due_date"`
}

// Proposal is an offer made by either side.
type Proposal struct {
	Kind          string        `json:"kind"` // lump | installments
	TotalCents    int64         `json:"total_cents"`
	Installments  []Installment `json:"installments,omitempty"`
	LateFeeWaived bool          `json:"late_fee_waived,omitempty"`
}

// Check is the verdict on a proposal against a mandate.
type Check struct {
	Allowed         bool     `json:"allowed"`
	Reasons         []string `json:"reasons,omitempty"`
	FloorCents      int64    `json:"floor_cents"`
	WrittenOffCents int64    `json:"written_off_cents"`
	NeedsApproval   bool     `json:"needs_approval"`
}

// FloorCents is the least the creditor may accept: the higher of the mandate's
// absolute floor and the outstanding amount less the maximum discount.
func FloorCents(m types.Mandate, outstandingCents int64) int64 {
	if outstandingCents <= 0 {
		return 0
	}
	floor := m.FloorCents
	if m.MaxDiscountBps > 0 {
		discounted := outstandingCents - (outstandingCents*int64(m.MaxDiscountBps))/10000
		if discounted > floor {
			floor = discounted
		}
	}
	if floor > outstandingCents {
		floor = outstandingCents
	}
	if floor < 0 {
		floor = 0
	}
	return floor
}

// CheckProposal decides whether a proposal fits the mandate as of now.
func CheckProposal(m types.Mandate, outstandingCents int64, p Proposal, now time.Time) Check {
	res := Check{FloorCents: FloorCents(m, outstandingCents)}
	if outstandingCents <= 0 {
		res.Reasons = append(res.Reasons, "nothing outstanding")
		return res
	}
	if m.ExpiresAt != nil && !m.ExpiresAt.After(now) {
		res.Reasons = append(res.Reasons, "mandate has expired")
		return res
	}
	if p.TotalCents <= 0 {
		res.Reasons = append(res.Reasons, "proposal has no amount")
		return res
	}
	if p.TotalCents > outstandingCents {
		res.Reasons = append(res.Reasons, fmt.Sprintf("proposal %s exceeds the amount outstanding %s",
			money(p.TotalCents), money(outstandingCents)))
		return res
	}
	if p.TotalCents < res.FloorCents {
		res.Reasons = append(res.Reasons, fmt.Sprintf("proposal %s is below the mandate floor %s",
			money(p.TotalCents), money(res.FloorCents)))
		res.NeedsApproval = true
		return res
	}

	switch p.Kind {
	case "", "lump":
		if len(p.Installments) > 0 && p.Kind == "" {
			res.Reasons = append(res.Reasons, "proposal has instalments but kind is lump")
			return res
		}
	case "installments":
		if m.MaxInstallments > 0 && len(p.Installments) > m.MaxInstallments {
			res.Reasons = append(res.Reasons, fmt.Sprintf("%d instalments exceeds the mandate maximum of %d",
				len(p.Installments), m.MaxInstallments))
			res.NeedsApproval = true
			return res
		}
		if len(p.Installments) == 0 {
			res.Reasons = append(res.Reasons, "installment proposal has no schedule")
			return res
		}
		var sum int64
		for i, in := range p.Installments {
			if in.AmountCents <= 0 {
				res.Reasons = append(res.Reasons, fmt.Sprintf("instalment %d has no amount", i+1))
				return res
			}
			if !in.DueDate.Valid() {
				res.Reasons = append(res.Reasons, fmt.Sprintf("instalment %d has no due date", i+1))
				return res
			}
			if in.DueDate.Time().Before(types.DateOf(now).Time()) {
				res.Reasons = append(res.Reasons, fmt.Sprintf("instalment %d is due in the past", i+1))
				return res
			}
			if i > 0 && in.DueDate.Time().Before(p.Installments[i-1].DueDate.Time()) {
				res.Reasons = append(res.Reasons, "instalment dates are out of order")
				return res
			}
			sum += in.AmountCents
		}
		if sum != p.TotalCents {
			res.Reasons = append(res.Reasons, fmt.Sprintf("instalments sum to %s but the total is %s",
				money(sum), money(p.TotalCents)))
			return res
		}
		last := p.Installments[len(p.Installments)-1].DueDate.Time()
		termDays := int(last.Sub(types.DateOf(now).Time()).Hours() / 24)
		if m.MaxTermDays > 0 && termDays > m.MaxTermDays {
			res.Reasons = append(res.Reasons, fmt.Sprintf("term of %d days exceeds the mandate maximum of %d",
				termDays, m.MaxTermDays))
			res.NeedsApproval = true
			return res
		}
	default:
		res.Reasons = append(res.Reasons, fmt.Sprintf("unknown proposal kind %q", p.Kind))
		return res
	}

	if p.LateFeeWaived && !m.AllowLateFeeWaiver {
		res.Reasons = append(res.Reasons, "mandate does not allow waiving late fees")
		res.NeedsApproval = true
		return res
	}

	res.Allowed = true
	res.WrittenOffCents = outstandingCents - p.TotalCents
	return res
}

// Schedule validates and normalises a proposal's instalments (sequence numbers
// assigned from 1).
func Schedule(p Proposal) []types.Installment {
	out := make([]types.Installment, 0, len(p.Installments))
	for i, in := range p.Installments {
		out = append(out, types.Installment{
			Seq:         i + 1,
			AmountCents: in.AmountCents,
			DueDate:     in.DueDate,
			State:       "due",
		})
	}
	return out
}

// EqualMonthly builds an instalment schedule for total over n months starting
// on firstDue. Remainder cents go on the last instalment.
func EqualMonthly(total int64, n int, firstDue types.Date) []Installment {
	if n <= 0 || total <= 0 || !firstDue.Valid() {
		return nil
	}
	base := total / int64(n)
	rem := total - base*int64(n)
	out := make([]Installment, 0, n)
	for i := 0; i < n; i++ {
		amt := base
		if i == n-1 {
			amt += rem
		}
		out = append(out, Installment{AmountCents: amt, DueDate: types.Date(firstDue.Time().AddDate(0, i, 0).Format("2006-01-02"))})
	}
	return out
}

func money(c int64) string {
	return fmt.Sprintf("$%d.%02d", c/100, c%100)
}
