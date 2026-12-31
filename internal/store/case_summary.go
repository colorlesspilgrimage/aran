package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// CaseSummary is a case row joined with the invoice and debtor details the
// case list endpoint displays, fetched in one query instead of N+1 lookups.
type CaseSummary struct {
	types.Case
	InvoiceNumber    string
	DebtorName       string
	AmountCents      int64
	OutstandingCents int64
	Currency         string
	DueDate          string
}

// CaseSummaryLister is implemented by repositories that can serve the case
// list in one batched query. Callers may type-assert to it and fall back to
// per-case lookups for small fakes.
type CaseSummaryLister interface {
	ListCaseSummaries(ctx context.Context, f types.CaseFilter) ([]CaseSummary, error)
}

var _ CaseSummaryLister = (*Org)(nil)

const caseSummaryCols = `c.id, c.invoice_id, c.debtor_id, c.state, c.rung, c.autonomy,
	c.next_action_at, c.next_action_kind, c.hold_reason, c.prev_state, c.escalation_level,
	c.opened_at, c.closed_at, c.close_reason,
	i.number, i.amount_cents, i.paid_cents, i.written_off_cents, i.currency, i.due_date,
	d.name`

// ListCaseSummaries returns one page of cases with their invoice and debtor
// details in a single query. Ordering and pagination match ListCases.
func (o *Org) ListCaseSummaries(ctx context.Context, f types.CaseFilter) ([]CaseSummary, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	q := `SELECT ` + caseSummaryCols + `
		FROM case_file c
		LEFT JOIN invoice i ON i.id = c.invoice_id
		LEFT JOIN debtor d ON d.id = c.debtor_id`
	var args []any
	if len(f.States) > 0 {
		ph := make([]string, len(f.States))
		for i, s := range f.States {
			ph[i] = "?"
			args = append(args, string(s))
		}
		q += ` WHERE c.state IN (` + strings.Join(ph, ",") + `)`
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	q += ` ORDER BY c.opened_at DESC, c.rowid DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := o.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list case summaries: %w", err)
	}
	defer rows.Close()

	out := []CaseSummary{}
	for rows.Next() {
		var number, currency, dueDate, debtorName sql.NullString
		var amount, paid, written sql.NullInt64
		c, err := scanCase(rows, &number, &amount, &paid, &written, &currency, &dueDate, &debtorName)
		if err != nil {
			return nil, fmt.Errorf("store: scan case summary: %w", err)
		}
		s := CaseSummary{Case: c}
		if number.Valid {
			s.InvoiceNumber = number.String
		}
		if debtorName.Valid {
			s.DebtorName = debtorName.String
		}
		if amount.Valid {
			s.AmountCents = amount.Int64
			paidCents, writtenCents := int64(0), int64(0)
			if paid.Valid {
				paidCents = paid.Int64
			}
			if written.Valid {
				writtenCents = written.Int64
			}
			outstanding := s.AmountCents - paidCents - writtenCents
			if outstanding > 0 {
				s.OutstandingCents = outstanding
			}
		}
		if currency.Valid {
			s.Currency = currency.String
		}
		if dueDate.Valid {
			s.DueDate = dueDate.String
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
