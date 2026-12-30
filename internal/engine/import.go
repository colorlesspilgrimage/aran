package engine

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func (e *Engine) importInvoicesCSV(ctx context.Context, r io.Reader, actor string) (ImportReport, error) {
	var rep ImportReport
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
	for _, req := range []string{"number", "debtor_name", "amount", "due_date"} {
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

	// Playbook default autonomy (best-effort; fall back to playbook default).
	pb := playbook.Default(e.cfg.Pack)
	if p, perr := e.resolvePlaybook(ctx); perr == nil {
		pb = p
	}

	debtors, err := e.cfg.Repo.ListDebtors(ctx, 5000, 0)
	if err != nil {
		return rep, fmt.Errorf("engine: list debtors: %w", err)
	}
	byName := map[string]types.Debtor{}
	for _, d := range debtors {
		byName[strings.ToLower(strings.TrimSpace(d.Name))] = d
	}
	seenNumbers := map[string]bool{}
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
		number := cell(row, "number")
		debtorName := cell(row, "debtor_name")
		if number == "" || debtorName == "" {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: number and debtor_name are required", rowNum))
			continue
		}
		if seenNumbers[number] {
			rep.Skipped++
			continue
		}
		amount, aerr := parseCSVAmount(cell(row, "amount"))
		if aerr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invalid amount %q: %v", rowNum, cell(row, "amount"), aerr))
			continue
		}
		due, derr := types.ParseDate(cell(row, "due_date"))
		if derr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invalid due_date %q: %v", rowNum, cell(row, "due_date"), derr))
			continue
		}
		issue := types.DateOf(now)
		if s := cell(row, "issue_date"); s != "" {
			id, ierr := types.ParseDate(s)
			if ierr != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: invalid issue_date %q: %v", rowNum, s, ierr))
				continue
			}
			issue = id
		}
		kind := types.DebtorBusiness
		if strings.EqualFold(cell(row, "debtor_kind"), "consumer") {
			kind = types.DebtorConsumer
		}

		key := strings.ToLower(debtorName)
		debtor, ok := byName[key]
		if !ok {
			debtor = types.Debtor{
				ID:        types.NewID("deb"),
				Kind:      kind,
				Name:      debtorName,
				LegalName: debtorName,
				CreatedAt: now,
			}
			debtor, err = e.cfg.Repo.CreateDebtor(ctx, debtor)
			if err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: create debtor: %v", rowNum, err))
				continue
			}
			if debtor.Name == "" {
				debtor.Name = debtorName
			}
			byName[key] = debtor
		}

		// Seed the debtor's email and postal contacts from the CSV so the
		// ladder has somewhere to send and the legal pack can resolve the
		// debtor's state for limitation deadlines. Existing contacts of the
		// same kind are left alone.
		email := strings.TrimSpace(cell(row, "debtor_email"))
		addr := strings.TrimSpace(cell(row, "debtor_address"))
		state := strings.ToUpper(strings.TrimSpace(cell(row, "debtor_state")))
		if email != "" || addr != "" || state != "" {
			existing, cerr := e.cfg.Repo.ListContacts(ctx, debtor.ID)
			hasEmail, hasAddr := false, false
			if cerr == nil {
				for _, c := range existing {
					if c.Kind == types.ContactEmail {
						hasEmail = true
					}
					if c.Kind == types.ContactAddress || c.Kind == types.ContactPostal {
						hasAddr = true
					}
				}
			}
			if email != "" && !hasEmail {
				if _, cerr := e.cfg.Repo.CreateContact(ctx, types.DebtorContact{
					ID:           types.NewID("ct"),
					DebtorID:     debtor.ID,
					Kind:         types.ContactEmail,
					Value:        email,
					Role:         "billing",
					Source:       "csv",
					Verification: types.VerifUnchecked,
					IsPrimary:    true,
					CreatedAt:    now,
				}); cerr != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: create contact: %v", rowNum, cerr))
				}
			}
			if !hasAddr && (addr != "" || state != "") {
				val := addr
				up := strings.ToUpper(strings.TrimSpace(val))
				hasState := false
				for _, tok := range strings.FieldsFunc(up, func(r rune) bool { return r == ',' || r == ' ' }) {
					if tok == state {
						hasState = true
						break
					}
				}
				if state != "" && !hasState {
					if val == "" {
						val = state
					} else {
						val = val + ", " + state
					}
				}
				if _, cerr := e.cfg.Repo.CreateContact(ctx, types.DebtorContact{
					ID:           types.NewID("ct"),
					DebtorID:     debtor.ID,
					Kind:         types.ContactAddress,
					Value:        val,
					Role:         "billing",
					Source:       "csv",
					Verification: types.VerifUnchecked,
					IsPrimary:    true,
					CreatedAt:    now,
				}); cerr != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: create contact: %v", rowNum, cerr))
				}
			}
		}

		inv := types.Invoice{
			ID:          types.NewID("inv"),
			Number:      number,
			DebtorID:    debtor.ID,
			AmountCents: amount,
			Currency:    "USD",
			IssueDate:   issue,
			DueDate:     due,
			Description: cell(row, "description"),
			Status:      "open",
			Source:      "csv",
			ExternalRef: cell(row, "external_ref"),
			CreatedAt:   now,
		}
		inv, err = e.cfg.Repo.CreateInvoice(ctx, inv)
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: create invoice: %v", rowNum, err))
			continue
		}

		c := types.Case{
			ID:             types.NewID("case"),
			InvoiceID:      inv.ID,
			DebtorID:       debtor.ID,
			State:          types.StateOpen,
			Rung:           0,
			Autonomy:       pb.DefaultAutonomy,
			OpenedAt:       now,
			PrevState:      "",
			NextActionKind: "",
		}
		c, err = e.cfg.Repo.CreateCase(ctx, c)
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: create case: %v", rowNum, err))
			continue
		}

		payload := []byte("{}")
		if b, merr := json.Marshal(map[string]string{"actor": actor, "invoice_number": number}); merr == nil {
			payload = b
		}
		job := types.Job{
			ID:             types.NewID("job"),
			Kind:           "case.opened",
			CaseID:         c.ID,
			RunAt:          now,
			State:          "queued",
			IdempotencyKey: "case-opened:" + string(c.ID),
			Payload:        payload,
		}
		if jerr := e.cfg.Repo.EnqueueJob(ctx, job); jerr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("row %d: enqueue job: %v", rowNum, jerr))
			continue
		}
		seenNumbers[number] = true
		rep.Created++
	}
	return rep, nil
}

// parseCSVAmount parses "1234.56" as 123456 cents, or "c:1234" as 1234 cents.
func parseCSVAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty amount")
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "c:") {
		raw := strings.TrimSpace(s[2:])
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid cents %q", s)
		}
		if n < 0 {
			return 0, fmt.Errorf("negative amount %q", s)
		}
		return n, nil
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("negative amount %q", s)
	}
	cleaned := strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(s, "$")), ",", "")
	if strings.Count(cleaned, ".") > 1 {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	parts := strings.SplitN(cleaned, ".", 2)
	if parts[0] == "" {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole < 0 {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	var frac int64
	if len(parts) == 2 {
		f := parts[1]
		if len(f) == 0 || len(f) > 2 {
			return 0, fmt.Errorf("invalid amount %q", s)
		}
		for len(f) < 2 {
			f += "0"
		}
		frac, err = strconv.ParseInt(f, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid amount %q", s)
		}
	}
	return whole*100 + frac, nil
}
