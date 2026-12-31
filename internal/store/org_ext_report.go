package store

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Case maintenance ---

var terminalCaseStatesSQL = `('paid_on_time','paid_late','settled','written_off','void')`

func (o *Org) UpdateCase(ctx context.Context, c types.Case) (types.Case, error) {
	if err := o.ready(); err != nil {
		return types.Case{}, err
	}
	c.NextActionAt = utcTimePtr(c.NextActionAt)
	c.ClosedAt = utcTimePtr(c.ClosedAt)
	res, err := o.db.ExecContext(ctx, `
		UPDATE case_file SET
			state = ?, rung = ?, autonomy = ?, next_action_at = ?, next_action_kind = ?,
			hold_reason = ?, prev_state = ?, escalation_level = ?, closed_at = ?, close_reason = ?
		WHERE id = ?`,
		string(c.State), c.Rung, string(c.Autonomy), fmtTimePtr(c.NextActionAt), c.NextActionKind,
		c.HoldReason, string(c.PrevState), c.EscalationLevel, fmtTimePtr(c.ClosedAt),
		c.CloseReason, string(c.ID))
	if err != nil {
		return types.Case{}, fmt.Errorf("store: update case: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return types.Case{}, err
	}
	if n == 0 {
		return types.Case{}, notFound("case " + c.ID.String())
	}
	return getCaseQuery(ctx, o.db, c.ID)
}

func (o *Org) ListCasesDue(ctx context.Context, now time.Time, limit int) ([]types.Case, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	// Timestamps are RFC3339Nano with variable fractional digits, so string
	// comparison against fmtTime(now) can misorder same-second values. Use a
	// whole-second upper bound to let SQLite range-scan case_file_next, then
	// apply the exact due check and limit in Go.
	upper := fmtTime(now.UTC().Truncate(time.Second).Add(time.Second))
	rows, err := o.db.QueryContext(ctx, `
		SELECT `+caseCols+`, rowid FROM case_file
		WHERE next_action_at IS NOT NULL AND next_action_at < ? AND state NOT IN `+terminalCaseStatesSQL,
		upper)
	if err != nil {
		return nil, fmt.Errorf("store: list cases due: %w", err)
	}
	defer rows.Close()
	type item struct {
		c     types.Case
		rowid int64
	}
	var items []item
	for rows.Next() {
		var rowid int64
		c, err := scanCase(rows, &rowid)
		if err != nil {
			return nil, fmt.Errorf("store: scan case: %w", err)
		}
		if c.NextActionAt == nil || c.NextActionAt.After(now) {
			continue
		}
		items = append(items, item{c: c, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if !a.c.NextActionAt.Equal(*b.c.NextActionAt) {
			return a.c.NextActionAt.Before(*b.c.NextActionAt)
		}
		return a.rowid < b.rowid
	})
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]types.Case, len(items))
	for i := range items {
		out[i] = items[i].c
	}
	return out, nil
}

// --- Reporting ---

func (o *Org) ComputeMetrics(ctx context.Context) (types.Metrics, error) {
	if err := o.ready(); err != nil {
		return types.Metrics{}, err
	}
	scalar := func(q string, args ...any) (int64, error) {
		var v int64
		if err := o.db.QueryRowContext(ctx, q, args...).Scan(&v); err != nil {
			return 0, err
		}
		return v, nil
	}
	var m types.Metrics
	var err error

	if m.InvoicesTotal, err = scalarInt(scalar, `SELECT COUNT(*) FROM invoice`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics invoices total: %w", err)
	}
	if m.InvoicesOpen, err = scalarInt(scalar, `SELECT COUNT(*) FROM invoice WHERE status = 'open'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics invoices open: %w", err)
	}
	if m.InvoicesPaidOnTime, err = scalarInt(scalar, `SELECT COUNT(*) FROM case_file WHERE state = 'paid_on_time'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics paid on time: %w", err)
	}
	if m.InvoicesPaidLate, err = scalarInt(scalar, `SELECT COUNT(*) FROM case_file WHERE state = 'paid_late'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics paid late: %w", err)
	}
	if m.InvoicesSettled, err = scalarInt(scalar, `SELECT COUNT(*) FROM case_file WHERE state = 'settled'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics settled: %w", err)
	}
	if m.InvoicesWrittenOff, err = scalarInt(scalar, `SELECT COUNT(*) FROM case_file WHERE state = 'written_off'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics written off: %w", err)
	}
	if m.WrittenOffCents, err = scalar(`SELECT COALESCE(SUM(written_off_cents), 0) FROM invoice`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics written off cents: %w", err)
	}
	if m.RecoveredCents, err = scalar(`SELECT COALESCE(SUM(amount_cents), 0) FROM payment`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics recovered cents: %w", err)
	}

	// Outstanding over open invoices.
	rows, err := o.db.QueryContext(ctx,
		`SELECT amount_cents, paid_cents, written_off_cents FROM invoice WHERE status = 'open'`)
	if err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics outstanding: %w", err)
	}
	for rows.Next() {
		var amount, paid, written int64
		if err := rows.Scan(&amount, &paid, &written); err != nil {
			rows.Close()
			return types.Metrics{}, fmt.Errorf("store: metrics scan outstanding: %w", err)
		}
		if out := amount - paid - written; out > 0 {
			m.OutstandingCents += out
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return types.Metrics{}, err
	}
	rows.Close()

	// Overdue: outstanding of non-terminal cases whose invoice due_date is before today.
	today := types.DateOf(o.Now().UTC())
	overdueRows, err := o.db.QueryContext(ctx, `
		SELECT i.amount_cents, i.paid_cents, i.written_off_cents
		FROM case_file cf JOIN invoice i ON i.id = cf.invoice_id
		WHERE cf.state NOT IN `+terminalCaseStatesSQL+` AND i.due_date < ?`, string(today))
	if err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics overdue: %w", err)
	}
	for overdueRows.Next() {
		var amount, paid, written int64
		if err := overdueRows.Scan(&amount, &paid, &written); err != nil {
			overdueRows.Close()
			return types.Metrics{}, fmt.Errorf("store: metrics scan overdue: %w", err)
		}
		if out := amount - paid - written; out > 0 {
			m.OverdueCents += out
		}
	}
	if err := overdueRows.Err(); err != nil {
		overdueRows.Close()
		return types.Metrics{}, err
	}
	overdueRows.Close()

	if m.InvoicesPaidOnTime+m.InvoicesPaidLate > 0 {
		m.PaidOnTimePct = float64(m.InvoicesPaidOnTime) / float64(m.InvoicesPaidOnTime+m.InvoicesPaidLate) * 100
	}

	if m.AvgDaysToPay, err = o.avgDaysToPay(ctx); err != nil {
		return types.Metrics{}, err
	}
	if m.MessagesSent, err = scalarInt(scalar, `SELECT COUNT(*) FROM message WHERE direction = 'outbound'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics messages sent: %w", err)
	}
	if m.RepliesReceived, err = scalarInt(scalar, `SELECT COUNT(*) FROM message WHERE direction = 'inbound'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics replies received: %w", err)
	}
	if m.PTPsOpen, err = scalarInt(scalar, `SELECT COUNT(*) FROM ptp WHERE state = 'open'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics ptps open: %w", err)
	}
	if m.PTPsKept, err = scalarInt(scalar, `SELECT COUNT(*) FROM ptp WHERE state = 'kept'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics ptps kept: %w", err)
	}
	if m.PTPsBroken, err = scalarInt(scalar, `SELECT COUNT(*) FROM ptp WHERE state = 'broken'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics ptps broken: %w", err)
	}
	if m.ApprovalsPending, err = scalarInt(scalar, `SELECT COUNT(*) FROM approval WHERE state = 'pending'`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics approvals pending: %w", err)
	}
	if m.FirewallBlocks, err = scalarInt(scalar, `SELECT COUNT(*) FROM firewall_block`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics firewall blocks: %w", err)
	}
	if m.LLMCostMicro, err = scalar(`SELECT COALESCE(SUM(cost_micro), 0) FROM llm_call`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics llm cost: %w", err)
	}
	if m.LookupCostMicro, err = scalar(`SELECT COALESCE(SUM(cost_micro), 0) FROM lookup_call`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics lookup cost: %w", err)
	}
	if m.DiscoveryLookups, err = scalarInt(scalar, `SELECT COUNT(*) FROM lookup_call`); err != nil {
		return types.Metrics{}, fmt.Errorf("store: metrics discovery lookups: %w", err)
	}
	return m, nil
}

func scalarInt(fn func(string, ...any) (int64, error), q string, args ...any) (int, error) {
	v, err := fn(q, args...)
	if err != nil {
		return 0, err
	}
	return int(v), nil
}

func (o *Org) avgDaysToPay(ctx context.Context) (float64, error) {
	rows, err := o.db.QueryContext(ctx, `
		SELECT i.issue_date, MAX(p.paid_at)
		FROM invoice i JOIN payment p ON p.invoice_id = i.id
		WHERE i.status = 'paid'
		GROUP BY i.id, i.issue_date`)
	if err != nil {
		return 0, fmt.Errorf("store: metrics avg days: %w", err)
	}
	defer rows.Close()
	var total float64
	var count int
	for rows.Next() {
		var issueDate, paidAt string
		if err := rows.Scan(&issueDate, &paidAt); err != nil {
			return 0, fmt.Errorf("store: metrics scan avg days: %w", err)
		}
		issueTime, err := types.ParseDate(issueDate)
		if err != nil {
			return 0, fmt.Errorf("store: metrics parse issue date %q: %w", issueDate, err)
		}
		paidTime, err := parseTime(paidAt)
		if err != nil {
			return 0, err
		}
		total += paidTime.Sub(issueTime.Time()).Hours() / 24
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, nil
	}
	return total / float64(count), nil
}

func (o *Org) AgingBuckets(ctx context.Context, now time.Time) ([]types.AgingBucket, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	specs := []types.AgingBucket{
		{Label: "current", MinDays: 0, MaxDays: 0},
		{Label: "1-30", MinDays: 1, MaxDays: 30},
		{Label: "31-60", MinDays: 31, MaxDays: 60},
		{Label: "61-90", MinDays: 61, MaxDays: 90},
		{Label: "90+", MinDays: 91, MaxDays: 0},
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT amount_cents, paid_cents, written_off_cents, due_date FROM invoice WHERE status = 'open'`)
	if err != nil {
		return nil, fmt.Errorf("store: aging buckets: %w", err)
	}
	defer rows.Close()
	today := types.DateOf(now.UTC())
	todayTime := today.Time()
	for rows.Next() {
		var amount, paid, written int64
		var dueDate string
		if err := rows.Scan(&amount, &paid, &written, &dueDate); err != nil {
			return nil, fmt.Errorf("store: aging scan: %w", err)
		}
		out := amount - paid - written
		if out < 0 {
			out = 0
		}
		due := types.Date(dueDate).Time()
		days := 0
		if !due.IsZero() {
			days = int(todayTime.Sub(due).Hours() / 24)
		}
		idx := 0
		switch {
		case days <= 0:
			idx = 0
		case days <= 30:
			idx = 1
		case days <= 60:
			idx = 2
		case days <= 90:
			idx = 3
		default:
			idx = 4
		}
		specs[idx].Count++
		specs[idx].TotalCents += out
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return specs, nil
}
