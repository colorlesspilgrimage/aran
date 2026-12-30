package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func (e *Engine) pollInbound(ctx context.Context, now time.Time, rep *Report) {
	e.mu.Lock()
	since := e.lastInbound
	e.mu.Unlock()

	msgs, err := e.cfg.Inbound.Fetch(ctx, since)
	if err != nil {
		rep.addErr(fmt.Sprintf("poll inbound: %v", err))
		return
	}
	e.mu.Lock()
	e.lastInbound = now
	e.mu.Unlock()

	for _, in := range msgs {
		res, rerr := e.recordInbound(ctx, in)
		if rerr != nil {
			rep.addErr(fmt.Sprintf("inbound: %v", rerr))
			continue
		}
		if res.Matched {
			rep.Inbound++
		} else if res.Unmatched {
			rep.Unmatched++
		}
	}
}

func (e *Engine) recordInbound(ctx context.Context, in mail.Inbound) (InboundResult, error) {
	now := e.now()
	receivedAt := in.ReceivedAt
	if receivedAt.IsZero() {
		receivedAt = now
	} else {
		receivedAt = receivedAt.UTC()
	}
	c, matched, err := e.matchInbound(ctx, in)
	if err != nil {
		return InboundResult{}, err
	}
	if !matched {
		res := InboundResult{Matched: false, Unmatched: true}
		saved, uerr := e.cfg.Repo.CreateUnmatchedInbound(ctx, types.UnmatchedInbound{
			ID:         types.NewID("unm"),
			FromAddr:   in.From,
			ToAddr:     in.To,
			Subject:    in.Subject,
			BodyText:   in.Body,
			MessageID:  in.MessageID,
			InReplyTo:  in.InReplyTo,
			ReceivedAt: receivedAt,
			Reason:     "no matching case",
			CreatedAt:  now,
		})
		if uerr != nil {
			return res, fmt.Errorf("store unmatched inbound: %w", uerr)
		}
		res.UnmatchedMessage = saved
		return res, nil
	}
	res := InboundResult{Matched: true, CaseID: c.ID}

	msg := types.Message{
		ID:              types.NewID("msg"),
		CaseID:          c.ID,
		Direction:       "inbound",
		Channel:         "email",
		ThreadID:        string(c.ID),
		MessageIDHeader: in.MessageID,
		InReplyTo:       in.InReplyTo,
		Subject:         in.Subject,
		BodyText:        in.Body,
		Status:          "received",
		EvidenceIDs:     []types.ID{},
		At:              receivedAt,
	}
	msg, err = e.cfg.Repo.CreateMessage(ctx, msg)
	if err != nil {
		return res, fmt.Errorf("store inbound message: %w", err)
	}
	res.Message = msg

	intent, fields, confidence := ClassifyIntent(in.Subject, in.Body)
	res.Intent = intent
	fieldsJSON, err := json.Marshal(fields)
	if err != nil {
		fieldsJSON = []byte("{}")
	}
	class := types.InboundClass{
		ID:         types.NewID("ic"),
		MessageID:  msg.ID,
		Intent:     intent,
		Fields:     fieldsJSON,
		Confidence: confidence,
		ModelID:    "heuristic-v1",
		CreatedAt:  now,
	}
	if _, err := e.cfg.Repo.CreateInboundClass(ctx, class); err != nil {
		return res, fmt.Errorf("store inbound class: %w", err)
	}

	actor := "system"
	switch intent {
	case "opt_out", "wrong_person":
		sender := normalizeAddress(in.From)
		if sender != "" {
			dnc := types.DNCEntry{
				ID:        types.NewID("dnc"),
				Scope:     "email",
				ValueNorm: sender,
				Reason:    "opt_out",
				CaseID:    c.ID,
				CreatedAt: now,
			}
			if _, err := e.cfg.Repo.AddDNC(ctx, dnc); err != nil {
				return res, fmt.Errorf("record opt-out: %w", err)
			}
			res.DNCCreated = true
		}
		dec, tr, updated, terr := e.applyTransition(ctx, c, types.EvHold, domain.Facts{OptOut: true, Now: now}, actor, "inbound opt-out", now)
		if terr != nil {
			if !isNoTransition(terr) {
				return res, terr
			}
			break
		}
		if dec.Gate == "" && tr != nil {
			res.Transition = tr
			updated.NextActionAt = nil
			updated.NextActionKind = "hold"
			if _, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr != nil {
				return res, uerr
			}
		}

	case "legal_mention", "hostile":
		facts := domain.Facts{
			ReplyHostile: true,
			Refused:      intent == "legal_mention",
			Now:          now,
		}
		dec, tr, updated, terr := e.applyTransition(ctx, c, types.EvEscalate, facts, actor, "inbound "+intent, now)
		if terr != nil {
			if !isNoTransition(terr) {
				return res, terr
			}
			break
		}
		if dec.Gate != "" {
			if aerr := e.createEscalationApproval(ctx, c, types.EvEscalate, dec.Gate, "inbound "+intent, now); aerr != nil {
				return res, aerr
			}
			break
		}
		if tr != nil {
			res.Transition = tr
			updated.NextActionAt = nil
			updated.NextActionKind = ""
			if _, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr != nil {
				return res, uerr
			}
		}

	case "bounce", "auto_reply":
		// No state change; classified and stored only.

	case "dispute":
		disp := types.Dispute{
			ID:       types.NewID("dsp"),
			CaseID:   c.ID,
			Reason:   disputeReason(in.Subject + " " + in.Body),
			State:    "open",
			OpenedAt: now,
		}
		if _, derr := e.cfg.Repo.CreateDispute(ctx, disp); derr != nil {
			return res, fmt.Errorf("record dispute: %w", derr)
		}
		dec, tr, _, terr := e.applyTransition(ctx, c, types.EvDisputeOpened, domain.Facts{
			Dispute:    true,
			ReplyHuman: true,
			Now:        now,
		}, actor, "inbound dispute", now)
		if terr != nil {
			if !isNoTransition(terr) {
				return res, terr
			}
			break
		}
		if dec.Gate == "" && tr != nil {
			res.Transition = tr
		}

	case "promise_to_pay":
		var outstanding int64
		if inv, ierr := e.cfg.Repo.GetInvoice(ctx, c.InvoiceID); ierr == nil {
			outstanding = inv.OutstandingCents()
		}
		amount := outstanding
		if v, ok := fields["amount_cents"]; ok {
			switch n := v.(type) {
			case int64:
				if n > 0 {
					amount = n
				}
			case int:
				if n > 0 {
					amount = int64(n)
				}
			case float64:
				if n > 0 {
					amount = int64(n)
				}
			}
		}
		due := types.DateOf(now.AddDate(0, 0, 7))
		if v, ok := fields["due_date"]; ok {
			if s, ok := v.(string); ok {
				if d, derr := types.ParseDate(s); derr == nil {
					due = d
				}
			}
		}
		ptp := types.PTP{
			ID:              types.NewID("ptp"),
			CaseID:          c.ID,
			AmountCents:     amount,
			DueDate:         due,
			SourceMessageID: msg.ID,
			State:           "open",
			CreatedAt:       now,
		}
		ptp, err = e.cfg.Repo.CreatePTP(ctx, ptp)
		if err != nil {
			return res, fmt.Errorf("create ptp: %w", err)
		}
		dec, tr, _, terr := e.applyTransition(ctx, c, types.EvPTPRecorded, domain.Facts{
			ReplyHuman: true,
			PTPDate:    &ptp.DueDate,
			Now:        now,
		}, actor, "inbound promise to pay", now)
		if terr != nil {
			if !isNoTransition(terr) {
				return res, terr
			}
			break
		}
		if dec.Gate == "" && tr != nil {
			res.Transition = tr
		}

	default:
		if intent == "other" {
			// An unrecognised message changes nothing: no transition, no send.
			break
		}
		dec, tr, _, terr := e.applyTransition(ctx, c, types.EvHumanReply, domain.Facts{
			ReplyHuman:   true,
			ReplyHostile: false,
			OptOut:       false,
			Refused:      false,
			Now:          now,
		}, actor, "inbound human reply", now)
		if terr != nil {
			if !isNoTransition(terr) {
				return res, terr
			}
			break
		}
		if dec.Gate == "" && tr != nil {
			res.Transition = tr
		}
	}
	return res, nil
}

func (e *Engine) matchInbound(ctx context.Context, in mail.Inbound) (types.Case, bool, error) {
	// 1. Reply token in To.
	for _, addr := range strings.Split(in.To, ",") {
		if tok := mail.ParseReplyToken(strings.TrimSpace(addr)); tok != "" {
			if c, ok, err := e.findCaseByToken(ctx, tok); err != nil {
				return types.Case{}, false, err
			} else if ok {
				return c, true, nil
			}
		}
	}
	// 2. Subject token [aran:<token>].
	if m := reAranSubject.FindStringSubmatch(in.Subject); len(m) >= 2 {
		if c, ok, err := e.findCaseByToken(ctx, m[1]); err != nil {
			return types.Case{}, false, err
		} else if ok {
			return c, true, nil
		}
	}
	// 3. In-Reply-To / References header matched against stored message headers.
	for _, hdr := range append([]string{in.InReplyTo}, in.References...) {
		hdr = strings.TrimSpace(hdr)
		if hdr == "" {
			continue
		}
		candidates := []string{hdr}
		if i := strings.Index(hdr, "<"); i >= 0 {
			if j := strings.Index(hdr[i:], ">"); j > 1 {
				candidates = append(candidates, hdr[i:i+j+1])
			}
		}
		for _, cand := range candidates {
			msg, err := e.cfg.Repo.FindMessageByHeader(ctx, cand)
			if err == nil && msg.CaseID != "" {
				c, gerr := e.cfg.Repo.GetCase(ctx, msg.CaseID)
				if gerr != nil {
					return types.Case{}, false, gerr
				}
				return c, true, nil
			}
		}
	}
	// 4. Sender address against contacts of non-terminal cases.
	sender := normalizeAddress(in.From)
	if sender != "" {
		cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{States: nonTerminalStates(), Limit: 1000})
		if err != nil {
			return types.Case{}, false, err
		}
		for _, c := range cases {
			if c.State.Terminal() {
				continue
			}
			contacts, cerr := e.cfg.Repo.ListContacts(ctx, c.DebtorID)
			if cerr != nil {
				continue
			}
			for _, ct := range contacts {
				if ct.Kind != types.ContactEmail {
					continue
				}
				if normalizeAddress(ct.Value) == sender {
					return c, true, nil
				}
			}
		}
	}
	return types.Case{}, false, nil
}

func disputeReason(text string) string {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "deliver"):
		return "not_delivered"
	case strings.Contains(low, "already paid"):
		return "already_paid"
	case strings.Contains(low, "quality"), strings.Contains(low, "broken"), strings.Contains(low, "defect"):
		return "quality"
	case strings.Contains(low, "wrong amount"), strings.Contains(low, "overcharg"), strings.Contains(low, "incorrect"):
		return "wrong_amount"
	case strings.Contains(low, "never ordered"), strings.Contains(low, "didn't order"), strings.Contains(low, "did not order"):
		return "never_ordered"
	default:
		return "other"
	}
}

func (e *Engine) findCaseByToken(ctx context.Context, token string) (types.Case, bool, error) {
	token = strings.ToLower(strings.TrimSpace(token))
	if token == "" {
		return types.Case{}, false, nil
	}
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{Limit: 5000})
	if err != nil {
		return types.Case{}, false, err
	}
	for _, c := range cases {
		id := strings.ToLower(string(c.ID))
		if id == token || strings.TrimPrefix(id, "case_") == token {
			return c, true, nil
		}
	}
	return types.Case{}, false, nil
}
