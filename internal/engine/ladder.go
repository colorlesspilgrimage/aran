package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func (e *Engine) sweepOverdue(ctx context.Context, pb playbook.Playbook, now time.Time, rep *Report) {
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateOpen}, Limit: 1000})
	if err != nil {
		rep.addErr(fmt.Sprintf("list cases: %v", err))
		return
	}
	for _, c := range cases {
		if c.State != types.StateOpen {
			continue
		}
		if err := e.sweepOverdueCase(ctx, pb, c, now, "system", rep); err != nil {
			rep.addErr(fmt.Sprintf("case %s: %v", c.ID, err))
		}
	}
}

func (e *Engine) sweepOverdueCase(ctx context.Context, pb playbook.Playbook, c types.Case, now time.Time, actor string, rep *Report) error {
	if c.State != types.StateOpen {
		return nil
	}
	inv, err := e.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		return fmt.Errorf("get invoice: %w", err)
	}
	if inv.Status != "open" || inv.OutstandingCents() <= 0 {
		return nil
	}
	if !inv.DueDate.Valid() {
		return nil
	}
	if !(types.DateOf(now) > inv.DueDate) {
		return nil
	}
	dec, _, updated, err := e.applyTransition(ctx, c, types.EvDueDatePassed, domain.Facts{
		OutstandingCents: inv.OutstandingCents(),
		DueDate:          inv.DueDate,
		Now:              now,
	}, actor, "invoice due date passed", now)
	if err != nil {
		if isNoTransition(err) {
			return nil
		}
		return err
	}
	if dec.Gate != "" {
		return nil
	}
	rep.Overdue++
	days := daysPastDue(inv.DueDate, now)
	if rung, ok := pb.NextRung(days, updated.Rung); ok {
		t := pb.ReminderDay(inv.DueDate, rung)
		if updated.Rung > 0 || !t.After(now) {
			// First rung when the case has never been chased goes out in this
			// pass; later steps keep the one-step-per-day catch-up rule.
			t = nextStepTime(t, now)
			if updated.Rung == 0 {
				t = now
			}
		}
		updated.NextActionAt = &t
		updated.NextActionKind = "reminder_" + rung.Template
		if _, err := e.cfg.Repo.UpdateCase(ctx, updated); err != nil {
			return fmt.Errorf("update case next action: %w", err)
		}
	}
	return nil
}

func (e *Engine) runLadder(ctx context.Context, pb playbook.Playbook, now time.Time, actor string, rep *Report) {
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StatePastDue, types.StateInContact}, Limit: 1000})
	if err != nil {
		rep.addErr(fmt.Sprintf("list cases: %v", err))
		return
	}
	for _, c := range cases {
		if c.State != types.StatePastDue && c.State != types.StateInContact {
			continue
		}
		if err := e.processLadderCase(ctx, pb, c, now, actor, rep); err != nil {
			rep.addErr(fmt.Sprintf("case %s: %v", c.ID, err))
		}
	}
}

func (e *Engine) processLadderCase(ctx context.Context, pb playbook.Playbook, c types.Case, now time.Time, actor string, rep *Report) error {
	inv, err := e.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		return fmt.Errorf("get invoice: %w", err)
	}
	days := daysPastDue(inv.DueDate, now)
	outstanding := inv.OutstandingCents()
	rung, hasRung := pb.RungAt(c.Rung + 1)

	dueForStep := false
	if c.NextActionAt != nil {
		// A scheduled step exists: it fires when due, never earlier.
		dueForStep = !c.NextActionAt.After(now)
	} else if hasRung {
		dueForStep = days >= rung.AfterDays
	} else if last, ok := pb.RungAt(c.Rung); ok && last.Level > 0 {
		dueForStep = days >= last.AfterDays
	}
	if !dueForStep {
		return nil
	}

	if pb.ShouldEscalate(outstanding, days) {
		return e.escalateCase(ctx, c, inv, actor, now, rep)
	}

	if !hasRung {
		dec, _, updated, err := e.applyTransition(ctx, c, types.EvLadderExhausted, domain.Facts{
			LadderExhausted:  true,
			ReplyHuman:       false,
			OutstandingCents: outstanding,
			DueDate:          inv.DueDate,
			Now:              now,
		}, actor, "dunning ladder exhausted", now)
		if err != nil {
			if isNoTransition(err) {
				return nil
			}
			return err
		}
		if dec.Gate == "" {
			updated.NextActionAt = nil
			updated.NextActionKind = ""
			if _, err := e.cfg.Repo.UpdateCase(ctx, updated); err != nil {
				return err
			}
		}
		return nil
	}

	return e.sendRung(ctx, pb, c, inv, rung, now, actor, rep)
}

func nextStepTime(rungDay, now time.Time) time.Time {
	if rungDay.After(now) {
		return rungDay
	}
	return now.Add(24 * time.Hour)
}

func (e *Engine) escalateCase(ctx context.Context, c types.Case, inv types.Invoice, actor string, now time.Time, rep *Report) error {
	dec, _, updated, err := e.applyTransition(ctx, c, types.EvEscalate, domain.Facts{
		EscalateThreshold: true,
		OutstandingCents:  inv.OutstandingCents(),
		DueDate:           inv.DueDate,
		Now:               now,
	}, actor, "playbook escalation threshold reached", now)
	if err != nil {
		if isNoTransition(err) {
			return nil
		}
		return err
	}
	if dec.Gate != "" {
		if err := e.createEscalationApproval(ctx, c, types.EvEscalate, dec.Gate, "escalation threshold reached", now); err != nil {
			return err
		}
		rep.Escalated++
		return nil
	}
	rep.Escalated++
	updated.NextActionAt = nil
	updated.NextActionKind = ""
	if _, err := e.cfg.Repo.UpdateCase(ctx, updated); err != nil {
		return err
	}
	return nil
}

func (e *Engine) primaryEmailContact(ctx context.Context, debtorID types.ID) (types.DebtorContact, bool, error) {
	contacts, err := e.cfg.Repo.ListContacts(ctx, debtorID)
	if err != nil {
		return types.DebtorContact{}, false, err
	}
	var first *types.DebtorContact
	for i := range contacts {
		c := contacts[i]
		if c.Kind != types.ContactEmail || strings.TrimSpace(c.Value) == "" {
			continue
		}
		if c.IsPrimary {
			return c, true, nil
		}
		if first == nil {
			cc := c
			first = &cc
		}
	}
	if first != nil {
		return *first, true, nil
	}
	return types.DebtorContact{}, false, nil
}

func reminderSubject(templateID string, inv types.Invoice) string {
	num := inv.Number
	if num == "" {
		num = string(inv.ID)
	}
	switch templateID {
	case "reminder_2":
		return "Second reminder: invoice " + num
	case "reminder_3":
		return "Final reminder: invoice " + num
	default:
		return "Payment reminder: invoice " + num
	}
}

func (e *Engine) sendRung(ctx context.Context, pb playbook.Playbook, c types.Case, inv types.Invoice, rung playbook.Rung, now time.Time, actor string, rep *Report) error {
	debtor, err := e.cfg.Repo.GetDebtor(ctx, c.DebtorID)
	if err != nil {
		return fmt.Errorf("get debtor: %w", err)
	}
	contact, ok, err := e.primaryEmailContact(ctx, c.DebtorID)
	if err != nil {
		return fmt.Errorf("list contacts: %w", err)
	}
	if !ok {
		return errors.New("no primary email contact for debtor")
	}

	tmpl, resolvedID := templateText(rung.Template)
	creditorName := strings.TrimSpace(e.cfg.OrgName)
	if creditorName == "" {
		creditorName = "Accounts Receivable"
	}
	creditorAddr := strings.TrimSpace(e.cfg.CreditorAddress)
	debtorName := strings.TrimSpace(debtor.Name)
	if debtorName == "" {
		debtorName = strings.TrimSpace(debtor.LegalName)
	}
	if debtorName == "" {
		debtorName = "Customer"
	}
	invNumber := inv.Number
	if invNumber == "" {
		invNumber = string(inv.ID)
	}
	slots := map[string]string{
		"creditor.name":      creditorName,
		"creditor.address":   creditorAddr,
		"debtor.name":        debtorName,
		"invoice.number":     invNumber,
		"amount_outstanding": formatCents(inv.OutstandingCents()),
		"due_date":           string(inv.DueDate),
		"today":              string(types.DateOf(now)),
		"disclaimer":         "This message is not legal advice.",
	}
	if creditorAddr == "" {
		// An org with no address on file must not get a blank placeholder
		// line, and the renderer refuses empty slots — drop the line instead.
		tmpl = strings.ReplaceAll(tmpl, "\n{{creditor.address}}", "")
	}
	body, err := legal.RenderString(tmpl, slots)
	if err != nil {
		return fmt.Errorf("render template %s: %w", resolvedID, err)
	}
	for strings.Contains(body, "\n\n\n") {
		body = strings.ReplaceAll(body, "\n\n\n", "\n\n")
	}
	body = strings.TrimRight(body, "\n") + "\n"

	inReplyTo := ""
	if msgs, lerr := e.cfg.Repo.ListMessages(ctx, c.ID, 100); lerr == nil {
		var latestAt time.Time
		for _, m := range msgs {
			if m.Direction != "outbound" || strings.TrimSpace(m.MessageIDHeader) == "" {
				continue
			}
			if inReplyTo == "" || m.At.After(latestAt) {
				inReplyTo = m.MessageIDHeader
				latestAt = m.At
			}
		}
	}

	channel := rung.Channel
	if channel == "" {
		channel = "email"
	}
	msgID := types.NewID("msg")
	header := "<" + string(msgID) + "@aran.local>"
	msg := types.Message{
		ID:              msgID,
		CaseID:          c.ID,
		Direction:       "outbound",
		Channel:         channel,
		ContactID:       contact.ID,
		ThreadID:        string(c.ID),
		MessageIDHeader: header,
		InReplyTo:       inReplyTo,
		Subject:         reminderSubject(resolvedID, inv),
		BodyText:        body,
		Status:          "queued",
		TemplateID:      resolvedID,
		EvidenceIDs:     []types.ID{},
		MandateVersion:  nil,
		At:              now,
	}
	created, err := e.cfg.Repo.CreateMessage(ctx, msg)
	if err != nil {
		return fmt.Errorf("create message: %w", err)
	}
	if created.ID == "" {
		created.ID = msgID
	}

	item := types.OutboxItem{
		ID:             types.NewID("obx"),
		MessageID:      created.ID,
		IdempotencyKey: fmt.Sprintf("%s:%d:%s", c.ID, rung.Level, resolvedID),
		State:          "pending",
		CreatedAt:      now,
	}
	if _, err := e.cfg.Repo.EnqueueOutbox(ctx, item); err != nil {
		return fmt.Errorf("enqueue outbox: %w", err)
	}

	c.Rung = rung.Level
	if next, ok := pb.RungAt(rung.Level + 1); ok {
		t := nextStepTime(pb.ReminderDay(inv.DueDate, next), now)
		c.NextActionAt = &t
		c.NextActionKind = "reminder_" + next.Template
	} else {
		c.NextActionAt = nil
		c.NextActionKind = ""
	}
	if _, err := e.cfg.Repo.UpdateCase(ctx, c); err != nil {
		return fmt.Errorf("update case rung: %w", err)
	}
	rep.Reminders++
	return nil
}
