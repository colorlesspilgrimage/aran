package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/format"
	"github.com/colorlesspilgrimage/aran/internal/negotiate"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func (rc *runCtx) applyProposal(p ActionProposal) (string, string, error) {
	switch p.Action {
	case ActionSendMessage:
		return rc.execSendMessage(p)
	case ActionRequestApproval:
		return rc.execRequestApproval(p)
	case ActionDiscoverContact:
		return rc.execDiscoverContact(p)
	case ActionRecordPTP:
		return rc.execRecordPTP(p)
	case ActionProposeSettlement, ActionAcceptSettlement:
		return rc.execSettlement(p)
	case ActionEscalate:
		return rc.execEscalate(p)
	case ActionWait:
		return rc.execWait(p)
	case ActionHold:
		return rc.execHold(p)
	case ActionClose:
		return rc.execClose(p)
	default:
		return "error", fmt.Sprintf("unknown action %q", string(p.Action)), nil
	}
}

func (rc *runCtx) raiseApproval(kind string, payload any, recommendation string, evidence []types.ID) (types.Approval, error) {
	var raw json.RawMessage
	switch v := payload.(type) {
	case json.RawMessage:
		raw = v
	case []byte:
		raw = v
	default:
		b, err := json.Marshal(payload)
		if err != nil {
			return types.Approval{}, fmt.Errorf("marshal approval payload: %w", err)
		}
		raw = b
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if evidence == nil {
		evidence = []types.ID{}
	}
	apr := types.Approval{
		ID:             types.NewID("apr"),
		CaseID:         rc.c.ID,
		Kind:           kind,
		RequestedByRun: string(rc.runID),
		Payload:        raw,
		Recommendation: recommendation,
		EvidenceIDs:    evidence,
		State:          "pending",
		IdempotencyKey: "agent:" + string(rc.runID),
		CreatedAt:      rc.r.now(),
	}
	if rc.hasMandate {
		v := rc.mandate.Version
		apr.MandateVersion = &v
	}
	return rc.r.cfg.Repo.CreateApproval(rc.ctx, apr)
}

func (rc *runCtx) contactsInWindow() int {
	days := 7
	if rc.pb.FrequencyCap.Days > 0 {
		days = rc.pb.FrequencyCap.Days
	}
	cutoff := rc.now.Add(-time.Duration(days) * 24 * time.Hour)
	n := 0
	for _, m := range rc.messages {
		if m.Direction == "outbound" && !m.At.Before(cutoff) {
			n++
		}
	}
	return n
}

func (rc *runCtx) firewallInput(subject, body string, slots map[string]string, contact types.DebtorContact, settlementCents int64) (FirewallInput, error) {
	dnc := false
	addr := strings.ToLower(strings.TrimSpace(contact.Value))
	if addr != "" {
		v, err := rc.r.cfg.Repo.IsDNC(rc.ctx, "email", addr)
		if err != nil {
			return FirewallInput{}, fmt.Errorf("dnc check: %w", err)
		}
		dnc = v
	}
	var mandate *types.Mandate
	if rc.hasMandate {
		m := rc.mandate
		mandate = &m
	}
	creditor := rc.creditorName()
	return FirewallInput{
		Subject:          subject,
		Body:             body,
		Slots:            slots,
		OutstandingCents: rc.inv.OutstandingCents(),
		SettlementCents:  settlementCents,
		Mandate:          mandate,
		ContactVerified:  contact.Verification == types.VerifValid,
		ContactApproved:  false,
		ContactIsDebtor:  contact.DebtorID == rc.c.DebtorID,
		ContactAddress:   contact.Value,
		DNC:              dnc,
		OrgAddress:       rc.r.cfg.FromAddress,
		Now:              rc.now,
		DebtorTZ:         nil,
		ContactsInWindow: rc.contactsInWindow(),
		Pack:             rc.r.cfg.Pack,
		CreditorName:     creditor,
		DisclosurePhrase: disclosurePhrase(creditor),
		OptOutLine:       optOutLine,
		AllowedLinkHosts: nil,
		DenyNames:        nil,
	}, nil
}

func (rc *runCtx) recordFirewallBlocks(violations []Violation, messageID types.ID) error {
	for _, v := range violations {
		if err := rc.r.cfg.Repo.RecordFirewallBlock(rc.ctx, types.FirewallBlock{
			ID:        types.NewID("blk"),
			MessageID: messageID,
			Rule:      string(v.Rule),
			Detail:    v.Detail,
			At:        rc.r.now(),
		}); err != nil {
			return fmt.Errorf("record firewall block: %w", err)
		}
	}
	return nil
}

func violationDetail(violations []Violation) string {
	parts := make([]string, 0, len(violations))
	for _, v := range violations {
		parts = append(parts, fmt.Sprintf("%s: %s", v.Rule, v.Detail))
	}
	return strings.Join(parts, "; ")
}

func (rc *runCtx) isFirstContact() bool {
	for _, m := range rc.messages {
		if m.Direction == "outbound" {
			return false
		}
	}
	return true
}

func (rc *runCtx) execSendMessage(p ActionProposal) (string, string, error) {
	contact, foundAll, foundEmail, err := rc.resolveSendContact(p.ContactID)
	if err != nil {
		return "", "", err
	}
	if p.ContactID != "" && (!foundAll || !foundEmail) {
		payload := map[string]any{
			"contact_id": string(p.ContactID),
			"reason":     "contact is not a verified debtor email contact",
			"proposal":   p,
		}
		if _, err := rc.raiseApproval("non_debtor_contact", payload, reasonOr(p.Reason, "Contact is not the debtor"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "non-debtor contact requires approval", nil
	}
	if !foundEmail {
		return "wait", "no email contact on file", nil
	}

	var subject, body, templateID string
	usedDraft := false
	if strings.TrimSpace(p.TemplateID) != "" {
		if tmpl, ok := knownTemplateID(p.TemplateID); ok {
			templateID = strings.TrimSpace(p.TemplateID)
			rendered, rerr := renderTemplate(tmpl, rc.templateSlots())
			if rerr != nil {
				return "error", fmt.Sprintf("render template %s: %v", templateID, rerr), nil
			}
			subject = format.ReminderSubject(templateID, rc.inv)
			body = rendered
		} else if p.Draft != nil {
			templateID = strings.TrimSpace(p.TemplateID)
			subject = p.Draft.Subject
			body = p.Draft.Body
			usedDraft = true
		} else {
			return "error", fmt.Sprintf("unknown template_id %q", p.TemplateID), nil
		}
	} else if p.Draft != nil {
		subject = p.Draft.Subject
		body = p.Draft.Body
		usedDraft = true
	} else {
		return "error", "send_message requires template_id or draft", nil
	}

	slots := rc.templateSlots()
	fw, err := rc.firewallInput(subject, body, slots, contact, 0)
	if err != nil {
		return "", "", err
	}
	if violations := Check(fw); len(violations) > 0 {
		if err := rc.recordFirewallBlocks(violations, ""); err != nil {
			return "", "", err
		}
		vlist := make([]map[string]string, 0, len(violations))
		for _, v := range violations {
			vlist = append(vlist, map[string]string{"rule": string(v.Rule), "detail": v.Detail})
		}
		payload := map[string]any{
			"action":     string(ActionSendMessage),
			"violations": vlist,
			"reason":     p.Reason,
		}
		if _, err := rc.raiseApproval("firewall_block", payload, "Draft blocked by the content firewall", evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", violationDetail(violations), nil
	}

	if rc.autonomy == types.AutonomyDraftOnly {
		payload := map[string]any{
			"action":      string(ActionSendMessage),
			"template_id": templateID,
			"draft":       map[string]string{"subject": subject, "body": body},
			"contact_id":  string(contact.ID),
			"reason":      p.Reason,
		}
		if _, err := rc.raiseApproval("send_message", payload, reasonOr(p.Reason, "Draft message requires approval"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "draft_only: message draft requires approval", nil
	}
	if rc.isFirstContact() && rc.inboundClass != nil && rc.inboundClass.Confidence < 0.5 {
		payload := map[string]any{
			"contact_id": string(contact.ID),
			"draft":      map[string]string{"subject": subject, "body": body},
			"proposal":   p,
		}
		if _, err := rc.raiseApproval("low_confidence_first_contact", payload, reasonOr(p.Reason, "Low-confidence classification on first contact"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "low-confidence first contact requires approval", nil
	}
	if thr := rc.pb.Thresholds.EscalateOverCents; thr > 0 && rc.inv.OutstandingCents() >= thr {
		payload := map[string]any{
			"outstanding_cents": rc.inv.OutstandingCents(),
			"threshold_cents":   thr,
			"reason":            p.Reason,
		}
		if _, err := rc.raiseApproval(GateAmountOverThreshold, payload, reasonOr(p.Reason, "Outstanding amount exceeds the org threshold"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "amount over threshold requires approval", nil
	}

	msgID := types.NewID("msg")
	promptVer, modelID := "", ""
	if usedDraft {
		promptVer = rc.planPromptVer
		modelID = rc.planModel
	}
	var mv *int
	if rc.hasMandate {
		v := rc.mandate.Version
		mv = &v
	}
	msg := types.Message{
		ID:              msgID,
		CaseID:          rc.c.ID,
		Direction:       "outbound",
		Channel:         "email",
		ContactID:       contact.ID,
		ThreadID:        string(rc.c.ID),
		MessageIDHeader: "<" + string(msgID) + "@aran.local>",
		InReplyTo:       rc.latestOutboundHeader(),
		Subject:         subject,
		BodyText:        body,
		Status:          "queued",
		PromptVersion:   promptVer,
		ModelID:         modelID,
		TemplateID:      templateID,
		EvidenceIDs:     evidenceIDs(p.EvidenceIDs),
		MandateVersion:  mv,
		At:              rc.now,
	}
	created, err := rc.r.cfg.Repo.CreateMessage(rc.ctx, msg)
	if err != nil {
		return "", "", fmt.Errorf("create message: %w", err)
	}
	if created.ID == "" {
		created.ID = msgID
	}
	if _, err := rc.r.cfg.Repo.EnqueueOutbox(rc.ctx, types.OutboxItem{
		ID:             types.NewID("obx"),
		MessageID:      created.ID,
		IdempotencyKey: "agent:" + string(rc.runID),
		State:          "pending",
		CreatedAt:      rc.now,
	}); err != nil {
		return "", "", fmt.Errorf("enqueue outbox: %w", err)
	}
	return "sent", string(created.ID), nil
}

func (rc *runCtx) resolveSendContact(contactID types.ID) (types.DebtorContact, bool, bool, error) {
	if contactID != "" {
		for _, c := range rc.contacts {
			if c.ID == contactID {
				okEmail := c.Kind == types.ContactEmail && strings.TrimSpace(c.Value) != ""
				return c, true, okEmail, nil
			}
		}
		return types.DebtorContact{}, false, false, nil
	}
	ct, ok := primaryEmailContact(rc.contacts)
	return ct, ok, ok, nil
}

func (rc *runCtx) execRequestApproval(p ActionProposal) (string, string, error) {
	kind := strings.TrimSpace(p.Kind)
	if kind == "" {
		kind = "agent_request"
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", "", fmt.Errorf("marshal proposal: %w", err)
	}
	apr, err := rc.raiseApproval(kind, json.RawMessage(raw), p.Reason, evidenceIDs(p.EvidenceIDs))
	if err != nil {
		return "", "", err
	}
	return "approval_requested", string(apr.ID), nil
}

func (rc *runCtx) execDiscoverContact(p ActionProposal) (string, string, error) {
	if rc.autonomy == types.AutonomyDraftOnly {
		payload := map[string]any{"proposal": p, "reason": p.Reason}
		if _, err := rc.raiseApproval("discover_contact", payload, reasonOr(p.Reason, "Contact discovery requires approval"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "draft_only: contact discovery requires approval", nil
	}
	if !rc.pb.DiscoveryEnabled {
		payload := map[string]any{"case_id": string(rc.c.ID), "reason": "Discovery is disabled in the playbook"}
		if _, err := rc.raiseApproval("discover_contact", payload, "Enable discovery or approve a manual lookup", evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "playbook discovery disabled; approval requested", nil
	}
	if rc.r.cfg.Discovery == nil {
		payload := map[string]any{"case_id": string(rc.c.ID), "reason": p.Reason, "proposal": p}
		apr, err := rc.raiseApproval("discover_contact", payload, reasonOr(p.Reason, "Contact discovery requested"), evidenceIDs(p.EvidenceIDs))
		if err != nil {
			return "", "", err
		}
		return "wait", "approval " + string(apr.ID), nil
	}
	if err := rc.r.cfg.Discovery.Discover(rc.ctx, rc.c.ID); err != nil {
		return "", "", fmt.Errorf("discover contact: %w", err)
	}
	return "discovered", "contact discovery completed", nil
}

func (rc *runCtx) execRecordPTP(p ActionProposal) (string, string, error) {
	if p.Terms == nil {
		return "error", "record_ptp requires terms", nil
	}
	amount := p.Terms.AmountCents
	if amount <= 0 {
		return "error", "record_ptp requires a positive amount_cents", nil
	}
	var due types.Date
	if len(p.Terms.Installments) > 0 {
		due = p.Terms.Installments[0].DueDate
	}
	if !due.Valid() && p.NextActionAt != nil {
		due = types.DateOf(*p.NextActionAt)
	}
	if !due.Valid() {
		due = types.DateOf(rc.now.AddDate(0, 0, 7))
	}
	ptp := types.PTP{
		ID:              types.NewID("ptp"),
		CaseID:          rc.c.ID,
		AmountCents:     amount,
		DueDate:         due,
		SourceMessageID: newestInboundID(rc.messages),
		State:           "open",
		CreatedAt:       rc.now,
	}
	created, err := rc.r.cfg.Repo.CreatePTP(rc.ctx, ptp)
	if err != nil {
		return "", "", fmt.Errorf("create ptp: %w", err)
	}
	if created.ID == "" {
		created.ID = ptp.ID
	}
	facts := domain.Facts{
		PTPDate:          &due,
		Now:              rc.now,
		ReplyHuman:       true,
		OutstandingCents: rc.inv.OutstandingCents(),
		DueDate:          rc.inv.DueDate,
	}
	if dec, aerr := domain.Apply(rc.c, types.EvPTPRecorded, facts); aerr == nil && dec.Gate == "" {
		tr := types.CaseTransition{
			ID:          types.NewID("tr"),
			CaseID:      rc.c.ID,
			From:        rc.c.State,
			To:          dec.To,
			Event:       types.EvPTPRecorded,
			Actor:       "agent",
			Reason:      reasonOr(p.Reason, "promise to pay recorded"),
			EvidenceIDs: evidenceIDs(p.EvidenceIDs),
			At:          rc.now,
		}
		if updated, rerr := rc.r.cfg.Repo.RecordTransition(rc.ctx, tr); rerr != nil {
			return "", "", fmt.Errorf("record transition: %w", rerr)
		} else {
			rc.c = updated
		}
	}
	return "ptp_recorded", string(created.ID), nil
}

func termsProposal(t *Terms) negotiate.Proposal {
	np := negotiate.Proposal{Kind: "lump", TotalCents: t.AmountCents}
	if len(t.Installments) > 0 {
		np.Kind = "installments"
		var sum int64
		for _, in := range t.Installments {
			np.Installments = append(np.Installments, negotiate.Installment{
				AmountCents: in.AmountCents,
				DueDate:     in.DueDate,
			})
			sum += in.AmountCents
		}
		if np.TotalCents == 0 {
			np.TotalCents = sum
		}
	}
	return np
}

// hasApprovedSettlement reports whether a human already approved settlement
// terms matching np for this case.
func (rc *runCtx) hasApprovedSettlement(np negotiate.Proposal) bool {
	approvals, err := rc.r.cfg.Repo.ListApprovals(rc.ctx, types.ApprovalFilter{
		CaseID: rc.c.ID,
		State:  "approved",
		Limit:  50,
	})
	if err != nil {
		return false
	}
	for _, a := range approvals {
		if a.Kind != GateSettlementOutsideMandate {
			continue
		}
		var payload struct {
			Proposal negotiate.Proposal `json:"proposal"`
		}
		if err := json.Unmarshal(a.Payload, &payload); err != nil {
			continue
		}
		pr := payload.Proposal
		if pr.TotalCents != np.TotalCents {
			continue
		}
		pk := pr.Kind
		if pk == "" {
			pk = "lump"
		}
		nk := np.Kind
		if nk == "" {
			nk = "lump"
		}
		if pk != nk {
			continue
		}
		if len(pr.Installments) != len(np.Installments) {
			continue
		}
		match := true
		for i := range pr.Installments {
			if pr.Installments[i] != np.Installments[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func (rc *runCtx) execSettlement(p ActionProposal) (string, string, error) {
	if p.Terms == nil {
		return "error", fmt.Sprintf("%s requires terms", p.Action), nil
	}
	np := termsProposal(p.Terms)
	outstanding := rc.inv.OutstandingCents()
	check := negotiate.CheckProposal(rc.mandate, outstanding, np, rc.now)
	if !rc.hasMandate {
		check.Allowed = false
		check.NeedsApproval = true
		check.Reasons = append(check.Reasons, "no current mandate")
	}

	// A human may have explicitly approved terms outside the mandate. When an
	// approved settlement approval matches these exact terms, honour it.
	if !check.Allowed && rc.hasApprovedSettlement(np) {
		check.Allowed = true
		check.NeedsApproval = false
		check.Reasons = nil
		check.WrittenOffCents = outstanding - np.TotalCents
		if check.WrittenOffCents < 0 {
			check.WrittenOffCents = 0
		}
	}

	if rc.autonomy == types.AutonomyDraftOnly {
		payload := map[string]any{
			"check":    check,
			"reasons":  check.Reasons,
			"proposal": np,
			"reason":   reasonOr(p.Reason, "draft_only requires approval for settlements"),
		}
		if _, err := rc.raiseApproval("settlement_outside_mandate", payload, reasonOr(p.Reason, "Settlement requires approval"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "draft_only: settlement requires approval", nil
	}
	if !check.Allowed {
		payload := map[string]any{
			"check":       check,
			"reasons":     check.Reasons,
			"proposal":    np,
			"floor_cents": check.FloorCents,
			"written_off": check.WrittenOffCents,
		}
		if _, err := rc.raiseApproval("settlement_outside_mandate", payload, reasonOr(p.Reason, "Settlement outside mandate"), evidenceIDs(p.EvidenceIDs)); err != nil {
			return "", "", err
		}
		return "approval_requested", "settlement outside mandate: " + strings.Join(check.Reasons, "; "), nil
	}

	state := "proposed"
	var agreedAt *time.Time
	if p.Action == ActionAcceptSettlement {
		state = "agreed"
		t := rc.now
		agreedAt = &t
	}
	termsJSON, err := json.Marshal(np)
	if err != nil {
		return "", "", fmt.Errorf("marshal settlement terms: %w", err)
	}
	var mv *int
	if rc.hasMandate {
		v := rc.mandate.Version
		mv = &v
	}
	settlement := types.Settlement{
		ID:              types.NewID("stl"),
		CaseID:          rc.c.ID,
		Version:         1,
		Kind:            np.Kind,
		TotalCents:      np.TotalCents,
		WrittenOffCents: check.WrittenOffCents,
		Terms:           termsJSON,
		State:           state,
		AgreedAt:        agreedAt,
		MandateVersion:  mv,
		CreatedAt:       rc.now,
	}
	created, err := rc.r.cfg.Repo.CreateSettlement(rc.ctx, settlement)
	if err != nil {
		return "", "", fmt.Errorf("create settlement: %w", err)
	}
	if created.ID == "" {
		created.ID = settlement.ID
	}

	if p.Action == ActionAcceptSettlement {
		facts := domain.Facts{
			WithinMandate:    true,
			OutstandingCents: outstanding,
			DueDate:          rc.inv.DueDate,
			Now:              rc.now,
		}
		if dec, aerr := domain.Apply(rc.c, types.EvSettlementAgreed, facts); aerr == nil && dec.Gate == "" {
			tr := types.CaseTransition{
				ID:          types.NewID("tr"),
				CaseID:      rc.c.ID,
				From:        rc.c.State,
				To:          dec.To,
				Event:       types.EvSettlementAgreed,
				Actor:       "agent",
				Reason:      reasonOr(p.Reason, "settlement accepted"),
				EvidenceIDs: evidenceIDs(p.EvidenceIDs),
				At:          rc.now,
			}
			if updated, rerr := rc.r.cfg.Repo.RecordTransition(rc.ctx, tr); rerr != nil {
				return "", "", fmt.Errorf("record transition: %w", rerr)
			} else {
				rc.c = updated
			}
		}
		return "settlement_accepted", string(created.ID), nil
	}
	return "settlement_proposed", string(created.ID), nil
}

func (rc *runCtx) execEscalate(p ActionProposal) (string, string, error) {
	level := rc.c.EscalationLevel + 1
	kind, tmpl := rc.recommendedDocKind(level)
	payload := map[string]any{
		"case_id":              string(rc.c.ID),
		"level":                level,
		"recommended_doc_kind": kind,
		"template":             tmpl,
		"reason":               p.Reason,
	}
	apr, err := rc.raiseApproval("legal_doc_send", payload, reasonOr(p.Reason, "Review legal escalation before sending any legal document"), evidenceIDs(p.EvidenceIDs))
	if err != nil {
		return "", "", err
	}
	return "approval_requested", string(apr.ID), nil
}

func (rc *runCtx) recommendedDocKind(level int) (string, string) {
	ladder := rc.pb.Escalation
	if rc.r.cfg.Pack != nil && len(rc.r.cfg.Pack.EscalationLadder) > 0 {
		ladder = rc.r.cfg.Pack.EscalationLadder
	}
	for _, step := range ladder {
		if step.Level == level {
			return step.Kind, step.Template
		}
	}
	return "", ""
}

func (rc *runCtx) execWait(p ActionProposal) (string, string, error) {
	rc.c.NextActionAt = p.NextActionAt
	rc.c.NextActionKind = "wait"
	updated, err := rc.r.cfg.Repo.UpdateCase(rc.ctx, rc.c)
	if err != nil {
		return "", "", fmt.Errorf("update case next action: %w", err)
	}
	if updated.ID != "" {
		rc.c = updated
	}
	return "wait", reasonOr(p.Reason, "waiting"), nil
}

func (rc *runCtx) execHold(p ActionProposal) (string, string, error) {
	reason := reasonOr(p.Reason, "held by agent")
	rc.c.HoldReason = reason
	rc.c.NextActionAt = nil
	rc.c.NextActionKind = ""
	updated, err := rc.r.cfg.Repo.UpdateCase(rc.ctx, rc.c)
	if err != nil {
		return "", "", fmt.Errorf("update case hold: %w", err)
	}
	if updated.ID != "" {
		rc.c = updated
	}
	if dec, aerr := domain.Apply(rc.c, EventManualHold, domain.Facts{Now: rc.now}); aerr == nil && dec.Gate == "" {
		tr := types.CaseTransition{
			ID:          types.NewID("tr"),
			CaseID:      rc.c.ID,
			From:        rc.c.State,
			To:          dec.To,
			Event:       EventManualHold,
			Actor:       "agent",
			Reason:      reason,
			EvidenceIDs: evidenceIDs(p.EvidenceIDs),
			At:          rc.now,
		}
		if upd, rerr := rc.r.cfg.Repo.RecordTransition(rc.ctx, tr); rerr != nil {
			return "", "", fmt.Errorf("record transition: %w", rerr)
		} else {
			rc.c = upd
		}
	}
	return "held", reason, nil
}

func (rc *runCtx) execClose(p ActionProposal) (string, string, error) {
	reason := reasonOr(p.Reason, "close requested")
	payload := map[string]any{
		"case_id": string(rc.c.ID),
		"reason":  reason,
	}
	apr, err := rc.raiseApproval("close_case", payload, reason, evidenceIDs(p.EvidenceIDs))
	if err != nil {
		return "", "", err
	}
	return "approval_requested", string(apr.ID), nil
}
