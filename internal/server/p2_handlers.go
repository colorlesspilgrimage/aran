package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/agent"
	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/docgen"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/negotiate"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- mandates ---

func (s *Server) handleGetMandate(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	var mandate any
	cur, err := ext.CurrentMandate(ctx, c.ID, s.nowTime())
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
	} else {
		mandate = cur
	}
	history, err := ext.ListMandates(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if history == nil {
		history = []types.Mandate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"mandate": mandate, "history": history})
}

type putMandateRequest struct {
	FloorCents         int64  `json:"floor_cents"`
	Currency           string `json:"currency"`
	MaxInstallments    int    `json:"max_installments"`
	MaxTermDays        int    `json:"max_term_days"`
	MaxDiscountBps     int    `json:"max_discount_bps"`
	AllowLateFeeWaiver bool   `json:"allow_late_fee_waiver"`
	ExpiresAt          string `json:"expires_at"`
}

func (s *Server) handlePutMandate(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req putMandateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.FloorCents < 0 || req.MaxInstallments < 0 || req.MaxTermDays < 0 || req.MaxDiscountBps < 0 {
		writeError(w, http.StatusBadRequest, "invalid_mandate", "mandate numbers must be non-negative")
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	inv, err := repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	outstanding := inv.OutstandingCents()
	if req.FloorCents > outstanding {
		writeError(w, http.StatusBadRequest, "invalid_mandate", "floor_cents exceeds the outstanding amount")
		return
	}
	now := s.nowTime()
	var expires *time.Time
	if raw := strings.TrimSpace(req.ExpiresAt); raw != "" {
		t, err := parseTimeOrDate(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_expires_at", "expires_at must be RFC3339 or YYYY-MM-DD")
			return
		}
		if !t.After(now) {
			writeError(w, http.StatusBadRequest, "invalid_expires_at", "expires_at must be in the future")
			return
		}
		expires = &t
	}
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "USD"
	}
	mandate := types.Mandate{
		ID:                 types.NewID("mnd"),
		CaseID:             c.ID,
		FloorCents:         req.FloorCents,
		Currency:           currency,
		MaxInstallments:    req.MaxInstallments,
		MaxTermDays:        req.MaxTermDays,
		MaxDiscountBps:     req.MaxDiscountBps,
		AllowLateFeeWaiver: req.AllowLateFeeWaiver,
		ExpiresAt:          expires,
		CreatedBy:          humanActor(p),
		CreatedAt:          now,
	}
	created, err := ext.CreateMandate(ctx, mandate)
	if err != nil {
		s.fail(w, err)
		return
	}
	if created.ID == "" {
		created.ID = mandate.ID
	}
	writeJSON(w, http.StatusCreated, map[string]any{"mandate": created})
}

// --- settlements ---

func (s *Server) handleListSettlements(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	list, err := ext.ListSettlements(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []types.Settlement{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settlements": list})
}

type settlementInstallmentRequest struct {
	AmountCents int64  `json:"amount_cents"`
	DueDate     string `json:"due_date"`
}

type createSettlementRequest struct {
	Kind          string                         `json:"kind"`
	TotalCents    int64                          `json:"total_cents"`
	Installments  []settlementInstallmentRequest `json:"installments"`
	LateFeeWaived bool                           `json:"late_fee_waived"`
	Note          string                         `json:"note"`
}

type settlementTerms struct {
	negotiate.Proposal
	Note string `json:"note,omitempty"`
}

func (s *Server) handleCreateSettlement(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req createSettlementRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	inv, err := repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	mandate, err := ext.CurrentMandate(ctx, c.ID, now)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusConflict, "no_mandate", "case has no active mandate")
			return
		}
		s.fail(w, err)
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		if len(req.Installments) > 0 {
			kind = "installments"
		} else {
			kind = "lump"
		}
	}
	insts := make([]negotiate.Installment, 0, len(req.Installments))
	for _, in := range req.Installments {
		var due types.Date
		if raw := strings.TrimSpace(in.DueDate); raw != "" {
			d, err := types.ParseDate(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid_due_date", "due_date must be YYYY-MM-DD")
				return
			}
			due = d
		}
		insts = append(insts, negotiate.Installment{AmountCents: in.AmountCents, DueDate: due})
	}
	proposal := negotiate.Proposal{
		Kind:          kind,
		TotalCents:    req.TotalCents,
		Installments:  insts,
		LateFeeWaived: req.LateFeeWaived,
	}
	outstanding := inv.OutstandingCents()
	check := negotiate.CheckProposal(mandate, outstanding, proposal, now)
	terms, err := json.Marshal(settlementTerms{Proposal: proposal, Note: strings.TrimSpace(req.Note)})
	if err != nil {
		s.fail(w, err)
		return
	}
	mv := mandate.Version
	settlement := types.Settlement{
		ID:              types.NewID("set"),
		CaseID:          c.ID,
		Kind:            kind,
		TotalCents:      proposal.TotalCents,
		WrittenOffCents: outstanding - proposal.TotalCents,
		Terms:           terms,
		State:           "proposed",
		MandateVersion:  &mv,
		CreatedAt:       now,
	}
	created, err := ext.CreateSettlement(ctx, settlement)
	if err != nil {
		s.fail(w, err)
		return
	}
	if created.ID == "" {
		created.ID = settlement.ID
	}
	resp := map[string]any{"settlement": created, "check": check}
	if !check.Allowed {
		payload, _ := json.Marshal(map[string]any{
			"proposal": proposal,
			"reasons":  check.Reasons,
			"check":    check,
		})
		appr := types.Approval{
			CaseID:         c.ID,
			Kind:           "settlement_outside_mandate",
			Payload:        payload,
			Recommendation: strings.Join(check.Reasons, "; "),
			MandateVersion: &mv,
			State:          "pending",
			IdempotencyKey: "settlement:" + string(created.ID),
			CreatedAt:      now,
		}
		createdAppr, err := ext.CreateApproval(ctx, appr)
		if err != nil {
			s.fail(w, err)
			return
		}
		if createdAppr.ID == "" {
			createdAppr.ID = appr.ID
		}
		resp["approval_id"] = createdAppr.ID
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleAcceptSettlement(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	settlement, err := ext.GetSettlement(ctx, types.ID(r.PathValue("sid")))
	if err != nil {
		s.fail(w, err)
		return
	}
	if settlement.State != "proposed" {
		writeError(w, http.StatusConflict, "invalid_state", "settlement is not proposed")
		return
	}
	var terms settlementTerms
	if err := json.Unmarshal(settlement.Terms, &terms); err != nil {
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	settlement.State = "agreed"
	settlement.AgreedAt = &now
	updated, err := ext.UpdateSettlement(ctx, settlement)
	if err != nil {
		s.fail(w, err)
		return
	}
	if updated.ID == "" {
		updated = settlement
	}
	schedule := negotiate.Schedule(terms.Proposal)
	createdInsts := make([]types.Installment, 0, len(schedule))
	for _, in := range schedule {
		in.ID = types.NewID("ins")
		in.SettlementID = updated.ID
		stored, err := ext.CreateInstallment(ctx, in)
		if err != nil {
			s.fail(w, err)
			return
		}
		if stored.ID == "" {
			stored = in
		}
		createdInsts = append(createdInsts, stored)
	}
	writeJSON(w, http.StatusOK, map[string]any{"settlement": updated, "installments": createdInsts})
}

func (s *Server) handleVoidSettlement(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	settlement, err := ext.GetSettlement(ctx, types.ID(r.PathValue("sid")))
	if err != nil {
		s.fail(w, err)
		return
	}
	settlement.State = "voided"
	updated, err := ext.UpdateSettlement(ctx, settlement)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settlement": updated})
}

// --- disputes ---

func (s *Server) handleListDisputes(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	list, err := ext.ListDisputes(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []types.Dispute{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"disputes": list})
}

type createDisputeRequest struct {
	Reason       string `json:"reason"`
	ClaimedCents int64  `json:"claimed_cents"`
}

func (s *Server) handleCreateDispute(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req createDisputeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeError(w, http.StatusBadRequest, "invalid_reason", "reason is required")
		return
	}
	if req.ClaimedCents < 0 {
		writeError(w, http.StatusBadRequest, "invalid_amount", "claimed_cents must be non-negative")
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	created, err := ext.CreateDispute(ctx, types.Dispute{
		ID:           types.NewID("dsp"),
		CaseID:       c.ID,
		Reason:       reason,
		ClaimedCents: req.ClaimedCents,
		State:        "open",
		OpenedAt:     now,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"dispute": created})
}

type resolveDisputeRequest struct {
	Outcome string `json:"outcome"`
	Note    string `json:"note"`
}

func (s *Server) handleResolveDispute(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req resolveDisputeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var state string
	switch strings.ToLower(strings.TrimSpace(req.Outcome)) {
	case "creditor":
		state = "resolved_creditor"
	case "conceded":
		state = "conceded"
	case "escalated":
		state = "escalated"
	default:
		writeError(w, http.StatusBadRequest, "invalid_outcome", "outcome must be creditor, conceded or escalated")
		return
	}
	ctx := r.Context()
	dispute, err := ext.GetDispute(ctx, types.ID(r.PathValue("did")))
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	dispute.State = state
	dispute.ClosedAt = &now
	updated, err := ext.UpdateDispute(ctx, dispute)
	if err != nil {
		s.fail(w, err)
		return
	}
	if updated.ID == "" {
		updated = dispute
	}
	// Persist the human note on the audit trail when available.
	if note := strings.TrimSpace(req.Note); note != "" {
		payload, _ := json.Marshal(map[string]any{"dispute_id": string(updated.ID), "outcome": state, "note": note})
		_, _ = repo.AppendAudit(ctx, audit.Event{
			At:      now,
			Actor:   humanActor(p),
			Kind:    "dispute.resolved",
			CaseID:  dispute.CaseID,
			Payload: payload,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"dispute": updated})
}

// --- legal documents, bundles, limitation ---

func (s *Server) handleListLegalDocs(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	list, err := ext.ListLegalDocs(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []types.LegalDoc{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"legal_docs": list})
}

type generateLegalDocRequest struct {
	Kind string `json:"kind"`
}

func (s *Server) handleGenerateLegalDoc(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	dg, ok := s.docgenOr503(w)
	if !ok {
		return
	}
	var req generateLegalDocRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind is required")
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	orgID := types.ID(r.PathValue("org"))
	doc, err := dg.Generate(withOrgID(ctx, orgID), c.ID, kind, "", humanActor(p))
	if err != nil {
		if errors.Is(err, docgen.ErrNotImplemented) {
			writeError(w, http.StatusNotImplemented, "not_implemented", "docgen not implemented")
			return
		}
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	payload, _ := json.Marshal(map[string]any{
		"doc_id":  string(doc.ID),
		"kind":    kind,
		"case_id": string(c.ID),
	})
	appr, err := ext.CreateApproval(ctx, types.Approval{
		CaseID:         c.ID,
		Kind:           "legal_doc_send",
		Payload:        payload,
		Recommendation: "Review generated " + kind,
		State:          "pending",
		IdempotencyKey: "legal_doc:" + string(doc.ID),
		CreatedAt:      now,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	if appr.ID == "" {
		appr.ID = types.NewID("appr")
	}
	writeJSON(w, http.StatusCreated, map[string]any{"legal_doc": doc, "approval_id": appr.ID})
}

func safePathUnder(root, p string) (string, bool) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(p) == "" {
		return "", false
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(rootAbs, p)
	}
	pAbs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(rootAbs, pAbs)
	if err != nil {
		return "", false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return pAbs, true
}

func (s *Server) handleDownloadLegalDoc(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	docID := types.ID(r.PathValue("did"))
	doc, err := ext.GetLegalDoc(ctx, docID)
	if err != nil {
		s.fail(w, err)
		return
	}
	path, ok := safePathUnder(s.outDir, doc.RenderedPath)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden_path", "document path is outside the configured output directory")
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "not_found", "document file not found")
			return
		}
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleCreateBundle(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	dg, ok := s.docgenOr503(w)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	bundle, err := dg.Bundle(withOrgID(ctx, types.ID(r.PathValue("org"))), c.ID)
	if err != nil {
		if errors.Is(err, docgen.ErrNotImplemented) {
			writeError(w, http.StatusNotImplemented, "not_implemented", "docgen not implemented")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"bundle": bundle})
}

func (s *Server) handleLimitation(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	dg, ok := s.docgenOr503(w)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	inv, err := repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		s.fail(w, err)
		return
	}
	debtor, err := repo.GetDebtor(ctx, c.DebtorID)
	if err != nil {
		s.fail(w, err)
		return
	}
	deadline, known := dg.LimitationDeadline(inv, debtor)
	resp := map[string]any{"known": known}
	if known && !deadline.IsZero() {
		resp["deadline"] = deadline.UTC().Format("2006-01-02")
	}
	writeJSON(w, http.StatusOK, resp)
}

// --- approvals, agent telemetry, autonomy ---

func (s *Server) handleGetApproval(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	appr, err := ext.GetApproval(r.Context(), types.ID(r.PathValue("aid")))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": appr})
}

func (s *Server) handleListAgentRuns(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	limit := parseIntQuery(r, "limit", 100)
	if limit <= 0 {
		limit = 100
	}
	runs, err := ext.ListAgentRuns(ctx, c.ID, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if runs == nil {
		runs = []types.AgentRun{}
	}
	calls, err := ext.ListLLMCalls(ctx, c.ID, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if calls == nil {
		calls = []types.LLMCall{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "llm_calls": calls})
}

func (s *Server) handleCaseAgent(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ag, ok := s.agentOr503(w)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	res, err := ag.Run(withOrgID(ctx, types.ID(r.PathValue("org"))), c.ID, agent.TriggerManual)
	if err != nil {
		if errors.Is(err, agent.ErrNotImplemented) {
			writeError(w, http.StatusNotImplemented, "not_implemented", "agent not implemented")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

type putAutonomyRequest struct {
	Autonomy string `json:"autonomy"`
}

func validAutonomy(a types.Autonomy) bool {
	switch a {
	case types.AutonomyDraftOnly, types.AutonomyApproveSensitive, types.AutonomyAutonomousWithinMandate:
		return true
	}
	return false
}

func (s *Server) handlePutAutonomy(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req putAutonomyRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	autonomy := types.Autonomy(strings.TrimSpace(req.Autonomy))
	if !validAutonomy(autonomy) {
		writeError(w, http.StatusBadRequest, "invalid_autonomy", "autonomy must be draft_only, approve_sensitive or autonomous_within_mandate")
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	c.Autonomy = autonomy
	updated, err := ext.UpdateCase(ctx, c)
	if err != nil {
		s.fail(w, err)
		return
	}
	if updated.ID == "" {
		updated = c
	}
	writeJSON(w, http.StatusOK, map[string]any{"case": updated})
}

// --- provider configuration ---

type providerView struct {
	Provider      string    `json:"provider"`
	Kind          string    `json:"kind"`
	BaseURL       string    `json:"base_url"`
	Model         string    `json:"model"`
	Enabled       bool      `json:"enabled"`
	TosAckVersion int       `json:"tos_ack_version"`
	HasSecret     bool      `json:"has_secret"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func viewProvider(c store.ProviderConfig) providerView {
	return providerView{
		Provider:      c.Provider,
		Kind:          c.Kind,
		BaseURL:       c.BaseURL,
		Model:         c.Model,
		Enabled:       c.Enabled,
		TosAckVersion: c.TosAckVer,
		HasSecret:     len(c.Secret) > 0,
		UpdatedAt:     c.UpdatedAt,
	}
}

func validProviderKind(k string) bool {
	switch k {
	case providers.KindOpenAI, providers.KindAnthropic, providers.KindOpenAICompat,
		providers.KindCodexOAuth, providers.KindClaudeOAuth:
		return true
	}
	return false
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	orgID := types.ID(r.PathValue("org"))
	list, err := ce.ListProviderConfigs(r.Context(), orgID)
	if err != nil {
		if isNotFound(err) {
			list = nil
		} else {
			s.fail(w, err)
			return
		}
	}
	views := make([]providerView, 0, len(list))
	for _, c := range list {
		views = append(views, viewProvider(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": views})
}

type putProviderRequest struct {
	Kind    string  `json:"kind"`
	BaseURL string  `json:"base_url"`
	Model   string  `json:"model"`
	APIKey  *string `json:"api_key"`
	Enabled bool    `json:"enabled"`
	TosAck  bool    `json:"tos_ack"`
}

func (s *Server) handlePutProvider(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	sealer, ok := s.sealerOr503(w)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "provider name is required")
		return
	}
	var req putProviderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if !validProviderKind(kind) {
		writeError(w, http.StatusBadRequest, "invalid_kind", "unknown provider kind")
		return
	}
	if (kind == providers.KindCodexOAuth || kind == providers.KindClaudeOAuth) && !req.TosAck {
		writeError(w, http.StatusBadRequest, "tos_ack_required", "tos_ack must be true for this provider kind")
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))
	existing, err := ce.GetProviderConfig(ctx, orgID, name)
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
		existing = store.ProviderConfig{}
	}
	secret := existing.Secret
	if req.APIKey != nil && *req.APIKey != "" {
		sealed, err := sealer.Seal(string(orgID), []byte(*req.APIKey))
		if err != nil {
			s.fail(w, err)
			return
		}
		secret = sealed
	}
	now := s.nowTime()
	createdAt := existing.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	tosVer := 0
	if req.TosAck {
		tosVer = 1
	}
	cfg := store.ProviderConfig{
		OrgID:     orgID,
		Provider:  name,
		Kind:      kind,
		BaseURL:   strings.TrimSpace(req.BaseURL),
		Model:     strings.TrimSpace(req.Model),
		Secret:    secret,
		OAuthMeta: existing.OAuthMeta,
		TosAckVer: tosVer,
		Enabled:   req.Enabled,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
	if err := ce.PutProviderConfig(ctx, cfg); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": viewProvider(cfg)})
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	err := ce.DeleteProviderConfig(r.Context(), types.ID(r.PathValue("org")), strings.TrimSpace(r.PathValue("name")))
	if err != nil && !isNotFound(err) {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func providerConfigForGateway(c store.ProviderConfig, secret []byte) providers.Config {
	pc := providers.Config{
		Kind:    c.Kind,
		BaseURL: c.BaseURL,
		Model:   c.Model,
	}
	if len(secret) > 0 {
		if c.Kind == providers.KindCodexOAuth || c.Kind == providers.KindClaudeOAuth {
			pc.AccessToken = string(secret)
		} else {
			pc.APIKey = string(secret)
		}
	}
	return pc
}

func (s *Server) handleTestProvider(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	sealer, ok := s.sealerOr503(w)
	if !ok {
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))
	cfg, err := ce.GetProviderConfig(ctx, orgID, strings.TrimSpace(r.PathValue("name")))
	if err != nil {
		s.fail(w, err)
		return
	}
	var secret []byte
	if len(cfg.Secret) > 0 {
		secret, err = sealer.Open(string(orgID), cfg.Secret)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ready": false, "error": err.Error()})
			return
		}
	}
	gw, err := s.providerFactory(providerConfigForGateway(cfg, secret))
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ready": false, "error": err.Error()})
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := gw.Ready(probeCtx); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ready": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ready": true})
}

func (s *Server) handleProviderNotice(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subscription_oauth_warning": "Subscription OAuth use is opt-in and may violate provider terms of service.",
	})
}

// --- mail configuration ---

type mailView struct {
	Kind      string `json:"kind"`
	Address   string `json:"address"`
	Meta      any    `json:"meta"`
	HasSecret bool   `json:"has_secret"`
}

func metaRawString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return s
	}
	return string(trimmed)
}

func metaValue(meta string) any {
	if meta == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(meta), &v); err == nil {
		return v
	}
	return meta
}

func viewMail(c store.MailConfig) mailView {
	return mailView{Kind: c.Kind, Address: c.Address, Meta: metaValue(c.Meta), HasSecret: len(c.Secret) > 0}
}

func (s *Server) handleGetMail(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	cfg, err := ce.GetMailConfig(r.Context(), types.ID(r.PathValue("org")))
	if err != nil {
		if isNotFound(err) {
			writeJSON(w, http.StatusOK, map[string]any{"mail": nil})
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mail": viewMail(cfg)})
}

type putMailRequest struct {
	Kind    string          `json:"kind"`
	Address string          `json:"address"`
	Secret  json.RawMessage `json:"secret"`
	Meta    json.RawMessage `json:"meta"`
}

func (s *Server) handlePutMail(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	sealer, ok := s.sealerOr503(w)
	if !ok {
		return
	}
	var req putMailRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "gmail" && kind != "smtp" && kind != "graph" {
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind must be gmail, graph or smtp")
		return
	}
	address := strings.TrimSpace(req.Address)
	if address == "" {
		writeError(w, http.StatusBadRequest, "invalid_address", "address is required")
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))
	existing, err := ce.GetMailConfig(ctx, orgID)
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
		existing = store.MailConfig{}
	}
	secret := existing.Secret
	rawSecret := bytes.TrimSpace(req.Secret)
	if len(rawSecret) > 0 && !bytes.Equal(rawSecret, []byte("null")) {
		sealed, err := sealer.Seal(string(orgID), rawSecret)
		if err != nil {
			s.fail(w, err)
			return
		}
		secret = sealed
	}
	meta := existing.Meta
	if rawMeta := bytes.TrimSpace(req.Meta); len(rawMeta) > 0 && !bytes.Equal(rawMeta, []byte("null")) {
		meta = metaRawString(req.Meta)
	}
	now := s.nowTime()
	createdAt := existing.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	cfg := store.MailConfig{
		OrgID:     orgID,
		Kind:      kind,
		Address:   address,
		Secret:    secret,
		Meta:      meta,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
	if err := ce.PutMailConfig(ctx, cfg); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mail": viewMail(cfg)})
}

func (s *Server) handleDeleteMail(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	if err := ce.DeleteMailConfig(r.Context(), types.ID(r.PathValue("org"))); err != nil && !isNotFound(err) {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestMail(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	sealer, ok := s.sealerOr503(w)
	if !ok {
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))
	cfg, err := ce.GetMailConfig(ctx, orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var secret []byte
	if len(cfg.Secret) > 0 {
		secret, err = sealer.Open(string(orgID), cfg.Secret)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	}
	mc := mail.Config{Kind: cfg.Kind, Address: cfg.Address}
	if len(secret) > 0 {
		mc.Secret = json.RawMessage(secret)
	}
	if _, err := mail.NewTransport(mc); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- discovery configuration ---

type tregView struct {
	Mode      string `json:"mode"`
	HasSecret bool   `json:"has_secret"`
}

func (s *Server) handleGetDiscovery(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	cfg, err := ce.GetTregConfig(r.Context(), types.ID(r.PathValue("org")))
	if err != nil {
		if isNotFound(err) {
			writeJSON(w, http.StatusOK, map[string]any{"treg": nil})
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"treg": tregView{Mode: cfg.Mode, HasSecret: len(cfg.Secret) > 0}})
}

type putDiscoveryRequest struct {
	Mode  string  `json:"mode"`
	Token *string `json:"token"`
}

func (s *Server) handlePutDiscovery(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ce, ok := s.ctrlExtOr503(w)
	if !ok {
		return
	}
	sealer, ok := s.sealerOr503(w)
	if !ok {
		return
	}
	var req putDiscoveryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "end_user", "own_token", "platform":
	default:
		writeError(w, http.StatusBadRequest, "invalid_mode", "mode must be end_user, own_token or platform")
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))
	existing, err := ce.GetTregConfig(ctx, orgID)
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
		existing = store.TregConfig{}
	}
	secret := existing.Secret
	if req.Token != nil && strings.TrimSpace(*req.Token) != "" {
		sealed, err := sealer.Seal(string(orgID), []byte(*req.Token))
		if err != nil {
			s.fail(w, err)
			return
		}
		secret = sealed
	}
	now := s.nowTime()
	createdAt := existing.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	cfg := store.TregConfig{
		OrgID:     orgID,
		Mode:      mode,
		Secret:    secret,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
	if err := ce.PutTregConfig(ctx, cfg); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"treg": tregView{Mode: cfg.Mode, HasSecret: len(cfg.Secret) > 0}})
}

// --- do-not-contact list ---

func (s *Server) handleListDNC(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	limit := parseIntQuery(r, "limit", 200)
	if limit <= 0 {
		limit = 200
	}
	offset := parseIntQuery(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	entries, err := ext.ListDNC(r.Context(), limit, offset)
	if err != nil {
		s.fail(w, err)
		return
	}
	if entries == nil {
		entries = []types.DNCEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

type createDNCRequest struct {
	Scope     string `json:"scope"`
	ValueNorm string `json:"value_norm"`
	Reason    string `json:"reason"`
}

func (s *Server) handleCreateDNC(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req createDNCRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	switch scope {
	case "email", "phone", "person", "domain":
	default:
		writeError(w, http.StatusBadRequest, "invalid_scope", "scope must be email, phone, person or domain")
		return
	}
	value := strings.TrimSpace(req.ValueNorm)
	if value == "" {
		writeError(w, http.StatusBadRequest, "invalid_value", "value_norm is required")
		return
	}
	reason := strings.ToLower(strings.TrimSpace(req.Reason))
	switch reason {
	case "opt_out", "treg_451", "human", "complaint":
	default:
		writeError(w, http.StatusBadRequest, "invalid_reason", "reason must be opt_out, treg_451, human or complaint")
		return
	}
	created, err := ext.AddDNC(r.Context(), types.DNCEntry{
		ID:        types.NewID("dnc"),
		Scope:     scope,
		ValueNorm: value,
		Reason:    reason,
		CreatedAt: s.nowTime(),
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	if created.ID == "" {
		created.ID = types.NewID("dnc")
	}
	writeJSON(w, http.StatusCreated, map[string]any{"entry": created})
}

// --- small helpers ---
