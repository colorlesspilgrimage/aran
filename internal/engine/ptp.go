package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/format"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// processPTPs moves open promises to pay past their due date into the broken
// state: the FSM returns the case to past_due, increments the rung and a note
// is appended to the debtor's history.
func (e *Engine) processPTPs(ctx context.Context, now time.Time, rep *Report) {
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StatePTPActive}, Limit: 1000})
	if err != nil {
		rep.addErr(fmt.Sprintf("list ptp cases: %v", err))
		return
	}
	for _, c := range cases {
		ptp, perr := e.cfg.Repo.OpenPTP(ctx, c.ID)
		if perr != nil {
			continue
		}
		if !ptp.DueDate.Valid() || types.DateOf(now) < ptp.DueDate {
			continue
		}
		inv, ierr := e.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
		if ierr != nil {
			rep.addErr(fmt.Sprintf("case %s: load invoice: %v", c.ID, ierr))
			continue
		}
		if inv.OutstandingCents() <= 0 {
			continue
		}
		dec, tr, updated, terr := e.applyTransition(ctx, c, types.EvPTPBroken, domain.Facts{
			PTPDate:          &ptp.DueDate,
			OutstandingCents: inv.OutstandingCents(),
			DueDate:          inv.DueDate,
			Now:              now,
		}, "system", "promise to pay broken", now)
		if terr != nil {
			if isNoTransition(terr) {
				continue
			}
			rep.addErr(fmt.Sprintf("case %s: ptp broken: %v", c.ID, terr))
			continue
		}
		if dec.Gate != "" || tr == nil {
			continue
		}
		if uerr := e.cfg.Repo.UpdatePTPState(ctx, ptp.ID, "broken"); uerr != nil {
			rep.addErr(fmt.Sprintf("case %s: mark ptp broken: %v", c.ID, uerr))
		}
		note := fmt.Sprintf("PTP %s for %s due %s was broken on %s", ptp.ID, format.Cents(ptp.AmountCents), ptp.DueDate, string(types.DateOf(now)))
		e.appendDebtorNote(ctx, c, ptp, note, now, rep)
		// The broken PTP returns the case to past_due with no pre-scheduled
		// next action; the next tick resumes outreach from the incremented rung.
		if updated.NextActionAt != nil || updated.NextActionKind != "" {
			updated.NextActionAt = nil
			updated.NextActionKind = ""
			if _, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr != nil {
				rep.addErr(fmt.Sprintf("case %s: clear next action: %v", c.ID, uerr))
			}
		}
	}
}

type debtorNoteAppender interface {
	AppendDebtorNote(ctx context.Context, debtorID types.ID, note string) error
}

func (e *Engine) appendDebtorNote(ctx context.Context, c types.Case, ptp types.PTP, note string, now time.Time, rep *Report) {
	if a, ok := e.cfg.Repo.(debtorNoteAppender); ok {
		if err := a.AppendDebtorNote(ctx, c.DebtorID, note); err != nil {
			rep.addErr(fmt.Sprintf("case %s: append debtor note: %v", c.ID, err))
		}
	}
	payload, _ := json.Marshal(map[string]any{
		"debtor_id": string(c.DebtorID),
		"ptp_id":    string(ptp.ID),
		"note":      note,
	})
	if _, err := e.cfg.Repo.AppendAudit(ctx, audit.Event{
		At:      now,
		Actor:   "system",
		Kind:    "debtor.ptp_broken",
		CaseID:  c.ID,
		Payload: payload,
	}); err != nil {
		rep.addErr(fmt.Sprintf("case %s: audit debtor note: %v", c.ID, err))
	}
}

// processDisputes resumes a disputed case once a human has resolved the
// dispute in the creditor's favour.
func (e *Engine) processDisputes(ctx context.Context, now time.Time, rep *Report) {
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateDisputed}, Limit: 1000})
	if err != nil {
		rep.addErr(fmt.Sprintf("list disputed cases: %v", err))
		return
	}
	for _, c := range cases {
		disputes, derr := e.cfg.Repo.ListDisputes(ctx, c.ID)
		if derr != nil {
			rep.addErr(fmt.Sprintf("case %s: list disputes: %v", c.ID, derr))
			continue
		}
		resolved := false
		for i := len(disputes) - 1; i >= 0; i-- {
			if disputes[i].State == "resolved_creditor" {
				resolved = true
				break
			}
		}
		if !resolved {
			continue
		}
		dec, tr, updated, terr := e.applyTransition(ctx, c, types.EvResolvedForCreditor, domain.Facts{
			ResolvedForCreditor: true,
			Now:                 now,
		}, "system", "dispute resolved for creditor", now)
		if terr != nil {
			if isNoTransition(terr) {
				continue
			}
			rep.addErr(fmt.Sprintf("case %s: resolve dispute: %v", c.ID, terr))
			continue
		}
		if dec.Gate != "" || tr == nil {
			continue
		}
		if updated.NextActionAt != nil {
			updated.NextActionAt = nil
			updated.NextActionKind = ""
			if _, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr != nil {
				rep.addErr(fmt.Sprintf("case %s: clear next action: %v", c.ID, uerr))
			}
		}
	}
}
