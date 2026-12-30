package server

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

const exportPageSize = 500

var (
	caseCSVHeader     = []string{"id", "invoice_number", "debtor_name", "state", "rung", "amount_cents", "paid_cents", "outstanding_cents", "due_date", "closed_at", "close_reason"}
	invoiceCSVHeader  = []string{"id", "number", "debtor_name", "status", "amount_cents", "paid_cents", "written_off_cents", "currency", "issue_date", "due_date"}
	paymentCSVHeader  = []string{"id", "invoice_id", "amount_cents", "paid_at", "method", "reference"}
	messageCSVHeader  = []string{"id", "case_id", "direction", "subject", "at", "status"}
	approvalCSVHeader = []string{"id", "case_id", "kind", "state", "recommendation", "decided_by", "decided_at", "decision_note", "created_at"}
)

func fetchAllCases(ctx context.Context, repo store.OrgRepo) ([]types.Case, error) {
	var all []types.Case
	for offset := 0; ; {
		page, err := repo.ListCases(ctx, types.CaseFilter{Limit: exportPageSize, Offset: offset})
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < exportPageSize {
			break
		}
		offset += len(page)
	}
	return all, nil
}

func fetchAllInvoices(ctx context.Context, repo store.OrgRepo) ([]types.Invoice, error) {
	var all []types.Invoice
	for offset := 0; ; {
		page, err := repo.ListInvoices(ctx, exportPageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < exportPageSize {
			break
		}
		offset += len(page)
	}
	return all, nil
}

func fetchAllDebtors(ctx context.Context, repo store.OrgRepo) ([]types.Debtor, error) {
	var all []types.Debtor
	for offset := 0; ; {
		page, err := repo.ListDebtors(ctx, exportPageSize, offset)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < exportPageSize {
			break
		}
		offset += len(page)
	}
	return all, nil
}

func fetchAllPayments(ctx context.Context, ext store.OrgExt, invoices []types.Invoice) ([]types.Payment, error) {
	var all []types.Payment
	for _, inv := range invoices {
		ps, err := ext.ListPayments(ctx, inv.ID)
		if err != nil {
			return nil, err
		}
		all = append(all, ps...)
	}
	return all, nil
}

func fetchAllMessages(ctx context.Context, ext store.OrgExt, cases []types.Case) ([]types.Message, error) {
	var all []types.Message
	for _, c := range cases {
		ms, err := ext.ListMessages(ctx, c.ID, 1000000)
		if err != nil {
			return nil, err
		}
		all = append(all, ms...)
	}
	return all, nil
}

func fetchAllApprovals(ctx context.Context, ext store.OrgExt) ([]types.Approval, error) {
	var all []types.Approval
	for offset := 0; ; {
		page, err := ext.ListApprovals(ctx, types.ApprovalFilter{Limit: exportPageSize, Offset: offset})
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < exportPageSize {
			break
		}
		offset += len(page)
	}
	return all, nil
}

// fetchAllAudit pages through ListAudit. ok is false when the repo reports the
// audit surface is not implemented, in which case audit.jsonl is omitted.
func fetchAllAudit(ctx context.Context, repo store.OrgRepo) (events []audit.Event, ok bool, err error) {
	var after int64
	for {
		page, err := repo.ListAudit(ctx, after, exportPageSize)
		if err != nil {
			if errors.Is(err, store.ErrNotImplemented) || errors.Is(err, ErrNotImplemented) {
				return nil, false, nil
			}
			return nil, false, err
		}
		events = append(events, page...)
		if len(page) < exportPageSize {
			return events, true, nil
		}
		next := page[len(page)-1].Seq
		if next <= after {
			return events, true, nil
		}
		after = next
	}
}

func formatTimeVal(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func formatTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func buildCaseRows(cases []types.Case, invoices []types.Invoice, debtors []types.Debtor) [][]string {
	invoiceByID := make(map[types.ID]types.Invoice, len(invoices))
	for _, inv := range invoices {
		invoiceByID[inv.ID] = inv
	}
	debtorByID := make(map[types.ID]types.Debtor, len(debtors))
	for _, d := range debtors {
		debtorByID[d.ID] = d
	}
	rows := make([][]string, 0, len(cases))
	for _, c := range cases {
		inv := invoiceByID[c.InvoiceID]
		debtor := debtorByID[c.DebtorID]
		rows = append(rows, []string{
			string(c.ID),
			inv.Number,
			debtor.Name,
			string(c.State),
			strconv.Itoa(c.Rung),
			strconv.FormatInt(inv.AmountCents, 10),
			strconv.FormatInt(inv.PaidCents, 10),
			strconv.FormatInt(inv.OutstandingCents(), 10),
			string(inv.DueDate),
			formatTimePtr(c.ClosedAt),
			c.CloseReason,
		})
	}
	return rows
}

func buildInvoiceRows(invoices []types.Invoice, debtors []types.Debtor) [][]string {
	debtorByID := make(map[types.ID]types.Debtor, len(debtors))
	for _, d := range debtors {
		debtorByID[d.ID] = d
	}
	rows := make([][]string, 0, len(invoices))
	for _, inv := range invoices {
		debtor := debtorByID[inv.DebtorID]
		rows = append(rows, []string{
			string(inv.ID),
			inv.Number,
			debtor.Name,
			inv.Status,
			strconv.FormatInt(inv.AmountCents, 10),
			strconv.FormatInt(inv.PaidCents, 10),
			strconv.FormatInt(inv.WrittenOffCents, 10),
			inv.Currency,
			string(inv.IssueDate),
			string(inv.DueDate),
		})
	}
	return rows
}

func buildPaymentRows(payments []types.Payment) [][]string {
	rows := make([][]string, 0, len(payments))
	for _, p := range payments {
		rows = append(rows, []string{
			string(p.ID),
			string(p.InvoiceID),
			strconv.FormatInt(p.AmountCents, 10),
			formatTimeVal(p.PaidAt),
			p.Method,
			p.Reference,
		})
	}
	return rows
}

func buildMessageRows(messages []types.Message) [][]string {
	rows := make([][]string, 0, len(messages))
	for _, m := range messages {
		rows = append(rows, []string{
			string(m.ID),
			string(m.CaseID),
			m.Direction,
			m.Subject,
			formatTimeVal(m.At),
			m.Status,
		})
	}
	return rows
}

func buildApprovalRows(approvals []types.Approval) [][]string {
	rows := make([][]string, 0, len(approvals))
	for _, a := range approvals {
		rows = append(rows, []string{
			string(a.ID),
			string(a.CaseID),
			a.Kind,
			a.State,
			a.Recommendation,
			a.DecidedBy,
			formatTimePtr(a.DecidedAt),
			a.DecisionNote,
			formatTimeVal(a.CreatedAt),
		})
	}
	return rows
}

func writeCSVResponse(w http.ResponseWriter, filename string, header []string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return
		}
	}
	cw.Flush()
}

func (s *Server) handleExportCasesCSV(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cases, err := fetchAllCases(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	invoices, err := fetchAllInvoices(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	debtors, err := fetchAllDebtors(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeCSVResponse(w, "cases.csv", caseCSVHeader, buildCaseRows(cases, invoices, debtors))
}

func (s *Server) handleExportInvoicesCSV(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	invoices, err := fetchAllInvoices(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	debtors, err := fetchAllDebtors(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeCSVResponse(w, "invoices.csv", invoiceCSVHeader, buildInvoiceRows(invoices, debtors))
}

func (s *Server) handleExportPaymentsCSV(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	invoices, err := fetchAllInvoices(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	payments, err := fetchAllPayments(ctx, ext, invoices)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeCSVResponse(w, "payments.csv", paymentCSVHeader, buildPaymentRows(payments))
}

func addCSVZipFile(zw *zip.Writer, name string, header []string, rows [][]string) error {
	f, err := zw.Create(name)
	if err != nil {
		return err
	}
	cw := csv.NewWriter(f)
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func (s *Server) handleExportZip(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	cases, err := fetchAllCases(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	invoices, err := fetchAllInvoices(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	debtors, err := fetchAllDebtors(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}
	payments, err := fetchAllPayments(ctx, ext, invoices)
	if err != nil {
		s.fail(w, err)
		return
	}
	messages, err := fetchAllMessages(ctx, ext, cases)
	if err != nil {
		s.fail(w, err)
		return
	}
	approvals, err := fetchAllApprovals(ctx, ext)
	if err != nil {
		s.fail(w, err)
		return
	}
	auditEvents, auditOK, err := fetchAllAudit(ctx, repo)
	if err != nil {
		s.fail(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="org-export.zip"`)
	w.WriteHeader(http.StatusOK)
	zw := zip.NewWriter(w)
	defer zw.Close()

	if err := addCSVZipFile(zw, "cases.csv", caseCSVHeader, buildCaseRows(cases, invoices, debtors)); err != nil {
		return
	}
	if err := addCSVZipFile(zw, "invoices.csv", invoiceCSVHeader, buildInvoiceRows(invoices, debtors)); err != nil {
		return
	}
	if err := addCSVZipFile(zw, "payments.csv", paymentCSVHeader, buildPaymentRows(payments)); err != nil {
		return
	}
	if err := addCSVZipFile(zw, "messages.csv", messageCSVHeader, buildMessageRows(messages)); err != nil {
		return
	}
	if err := addCSVZipFile(zw, "approvals.csv", approvalCSVHeader, buildApprovalRows(approvals)); err != nil {
		return
	}
	if auditOK {
		f, err := zw.Create("audit.jsonl")
		if err != nil {
			return
		}
		enc := json.NewEncoder(f)
		for _, ev := range auditEvents {
			if err := enc.Encode(ev); err != nil {
				return
			}
		}
	}
}
