package engine

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// importPaymentsCSV records payments from a bank or statement CSV. Rows are
// matched to cases by invoice number; unmatched or malformed rows are skipped
// and reported, never fatal.
func (e *Engine) importPaymentsCSV(ctx context.Context, r io.Reader, actor string) (PaymentImportReport, error) {
	var rep PaymentImportReport
	if actor == "" {
		actor = "system"
	}
	now := e.now()

	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return rep, errors.New("engine: empty CSV")
		}
		return rep, fmt.Errorf("engine: read CSV header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		col[h] = i
	}
	for _, req := range []string{"amount", "invoice_number"} {
		if _, ok := col[req]; !ok {
			return rep, fmt.Errorf("engine: CSV missing required column %q", req)
		}
	}
	cell := func(row []string, name string) string {
		i, ok := col[name]
		if !ok || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}

	// Build invoice number -> case index. Small-business volumes make a single
	// pass over the case list the simplest correct lookup.
	byNumber := map[string]types.Case{}
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{Limit: 5000})
	if err != nil {
		return rep, fmt.Errorf("engine: list cases: %w", err)
	}
	for _, c := range cases {
		inv, ierr := e.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
		if ierr != nil {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(inv.Number))
		if key == "" {
			continue
		}
		if _, exists := byNumber[key]; !exists {
			byNumber[key] = c
		}
	}

	rowNum := 1
	for {
		row, rerr := cr.Read()
		if errors.Is(rerr, io.EOF) {
			break
		}
		rowNum++
		if rerr != nil {
			rep.Rows++
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: %v", rowNum, rerr))
			continue
		}
		rep.Rows++
		number := cell(row, "invoice_number")
		if number == "" {
			rep.Skipped++
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invoice_number is required", rowNum))
			continue
		}
		c, ok := byNumber[strings.ToLower(number)]
		if !ok {
			rep.Skipped++
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invoice %s not found", rowNum, number))
			continue
		}
		amount, aerr := parseCSVAmount(cell(row, "amount"))
		if aerr != nil {
			rep.Skipped++
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invalid amount %q: %v", rowNum, cell(row, "amount"), aerr))
			continue
		}
		paidAt := now
		if d := cell(row, "date"); d != "" {
			if t, derr := parseStatementDate(d); derr == nil {
				paidAt = t
			} else {
				rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invalid date %q, using today", rowNum, d))
			}
		}
		method := cell(row, "method")
		if method == "" {
			method = "bank_transfer"
		}
		_, perr := e.RecordPayment(ctx, PaymentInput{
			CaseID:      c.ID,
			AmountCents: amount,
			PaidAt:      paidAt,
			Method:      method,
			Reference:   cell(row, "reference"),
			Source:      "statement",
			MatchedBy:   "invoice_number",
			Actor:       actor,
		})
		if perr != nil {
			rep.Skipped++
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: record payment for %s: %v", rowNum, number, perr))
			continue
		}
		rep.Recorded++
	}
	return rep, nil
}

// parseStatementDate accepts YYYY-MM-DD, RFC3339 and a few common statement
// date spellings.
func parseStatementDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", time.RFC3339, "01/02/2006", "1/2/2006", "02/01/2006", "2006/01/02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognised date")
}
