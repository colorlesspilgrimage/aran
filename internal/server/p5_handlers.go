package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/notify"
	"github.com/colorlesspilgrimage/aran/internal/payments"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- health ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   s.nowTime().Format(time.RFC3339),
	})
}

// --- reports ---

func (s *Server) handleReportSummary(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	now := s.nowTime()
	today := types.DateOf(now)
	from := types.DateOf(today.Time().AddDate(0, 0, -90))
	to := today

	if raw := strings.TrimSpace(r.URL.Query().Get("from")); raw != "" {
		d, err := types.ParseDate(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_date", "from must be YYYY-MM-DD")
			return
		}
		from = d
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("to")); raw != "" {
		d, err := types.ParseDate(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_date", "to must be YYYY-MM-DD")
			return
		}
		to = d
	}
	if from.Time().After(to.Time()) {
		writeError(w, http.StatusBadRequest, "invalid_range", "from must not be after to")
		return
	}

	ctx := r.Context()
	var m types.Metrics
	var aging []types.AgingBucket
	var err error
	if s.engine != nil {
		m, aging, err = s.engine.Metrics(withOrgID(ctx, types.ID(r.PathValue("org"))))
	} else {
		ext, hasExt := store.AsExt(repo)
		if !hasExt {
			s.fail(w, ErrNotImplemented)
			return
		}
		m, err = ext.ComputeMetrics(ctx)
		if err == nil {
			aging, err = ext.AgingBuckets(ctx, now)
		}
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if aging == nil {
		aging = []types.AgingBucket{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"metrics": m,
		"aging":   aging,
		"range": map[string]string{
			"from": string(from),
			"to":   string(to),
		},
	})
}

// --- approval links & notification ---

var errApprovalLinksUnavailable = errors.New("approval links unavailable")

// orgOwnerFinder is an optional control-repo extension used to resolve the
// fallback notification recipient when the request omits "to".
type orgOwnerFinder interface {
	OrgOwnerEmail(ctx context.Context, orgID types.ID) (string, error)
}

// approvalSigner builds the signer from ApprovalSecret. When the secret is
// empty it returns errApprovalLinksUnavailable.
func (s *Server) approvalSigner() (*notify.Signer, error) {
	if len(s.cfg.ApprovalSecret) == 0 {
		return nil, errApprovalLinksUnavailable
	}
	signer, err := notify.NewSigner(s.cfg.ApprovalSecret)
	if err != nil {
		return nil, err
	}
	return signer, nil
}

func failApprovalSigner(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errApprovalLinksUnavailable):
		writeError(w, http.StatusServiceUnavailable, "approval_links_unavailable", "approval links are not configured")
	case errors.Is(err, notify.ErrNotImplemented):
		writeError(w, http.StatusNotImplemented, "not_implemented", "approval links are not implemented")
	default:
		writeError(w, http.StatusInternalServerError, "internal", "could not configure approval links")
	}
}

type notifyApprovalRequest struct {
	To string `json:"to"`
}

func (s *Server) handleNotifyApproval(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	if len(s.cfg.ApprovalSecret) == 0 {
		failApprovalSigner(w, errApprovalLinksUnavailable)
		return
	}
	if s.cfg.Mail == nil {
		writeError(w, http.StatusServiceUnavailable, "mail_unavailable", "mail transport is not configured")
		return
	}
	signer, err := s.approvalSigner()
	if err != nil {
		failApprovalSigner(w, err)
		return
	}
	var req notifyApprovalRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))
	approvalID := types.ID(r.PathValue("id"))
	approval, err := ext.GetApproval(ctx, approvalID)
	if err != nil {
		s.fail(w, err)
		return
	}

	// Signed tokens carry only the approval id, so encode the org id as a
	// "<orgID>:<approvalID>" prefix on the id passed to notify.Links. The
	// public action handler splits on the first colon.
	tokenID := types.ID(string(orgID) + ":" + string(approvalID))
	now := s.nowTime()
	approveURL, refuseURL := notify.Links(s.cfg.BaseURL, signer, tokenID, now, 7*24*time.Hour)

	caseRef := string(approval.CaseID)
	if approval.CaseID != "" {
		if c, cerr := repo.GetCase(ctx, approval.CaseID); cerr == nil {
			if inv, ierr := repo.GetInvoice(ctx, c.InvoiceID); ierr == nil && strings.TrimSpace(inv.Number) != "" {
				caseRef = inv.Number
			}
		}
	}
	subject, body := notify.ComposeEmail(approval, caseRef, approveURL, refuseURL)

	to := normalizeEmail(req.To)
	if to == "" {
		if finder, ok := s.ctrl.(orgOwnerFinder); ok {
			if email, err := finder.OrgOwnerEmail(ctx, orgID); err == nil {
				to = normalizeEmail(email)
			}
		}
	}
	if !validEmail(to) {
		writeError(w, http.StatusBadRequest, "invalid_to", "a valid recipient email is required")
		return
	}

	from := "aran@localhost"
	if s.ctrlExt != nil {
		if mc, err := s.ctrlExt.GetMailConfig(ctx, orgID); err == nil && strings.TrimSpace(mc.Address) != "" {
			from = strings.TrimSpace(mc.Address)
		}
	}
	mailCtx := withOrgID(ctx, orgID)
	if _, err := s.cfg.Mail.Send(mailCtx, mail.Outbound{
		To:      to,
		Subject: subject,
		Body:    body,
		Headers: map[string]string{"From": from},
	}); err != nil {
		// A missing per-org mail config surfaces as ErrNotFound from the
		// sender; that means mail is not available for this org, not that
		// the approval is missing.
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusServiceUnavailable, "mail_unavailable", "mail transport is not configured for this organization")
			return
		}
		s.fail(w, err)
		return
	}

	payload, _ := json.Marshal(map[string]any{
		"approval_id": string(approvalID),
		"to":          to,
		"subject":     subject,
	})
	if _, err := repo.AppendAudit(ctx, audit.Event{
		At:      now,
		Actor:   humanActor(p),
		Kind:    "approval.notified",
		CaseID:  approval.CaseID,
		Payload: payload,
	}); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "to": to})
}

func writeHTMLPage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html>
<html><head><meta charset="utf-8"><title>%s</title></head>
<body><h1>%s</h1><p>%s</p></body></html>
`, html.EscapeString(title), html.EscapeString(title), html.EscapeString(message))
}

func (s *Server) handleApprovalAct(w http.ResponseWriter, r *http.Request) {
	signer, err := s.approvalSigner()
	if err != nil {
		if errors.Is(err, errApprovalLinksUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "approval_links_unavailable", "approval links are not configured")
			return
		}
		failApprovalSigner(w, err)
		return
	}
	now := s.nowTime()
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		writeHTMLPage(w, http.StatusBadRequest, "Invalid link", "This approval link is invalid or has expired.")
		return
	}
	action, err := signer.Verify(token, now)
	if err != nil {
		writeHTMLPage(w, http.StatusBadRequest, "Invalid link", "This approval link is invalid or has expired.")
		return
	}

	orgPart, apprPart, found := strings.Cut(string(action.ApprovalID), ":")
	if !found || strings.TrimSpace(orgPart) == "" || strings.TrimSpace(apprPart) == "" {
		writeHTMLPage(w, http.StatusBadRequest, "Invalid link", "This approval link is invalid or has expired.")
		return
	}
	ctx := r.Context()
	repo, err := s.opener.OpenOrgRepo(ctx, types.ID(orgPart))
	if err != nil {
		writeHTMLPage(w, http.StatusBadRequest, "Invalid link", "This approval could not be found.")
		return
	}
	ext, ok := store.AsExt(repo)
	if !ok {
		writeHTMLPage(w, http.StatusServiceUnavailable, "Unavailable", "Approvals are not available for this organization.")
		return
	}
	approvalID := types.ID(apprPart)
	approval, err := ext.GetApproval(ctx, approvalID)
	if err != nil {
		if isNotFound(err) {
			writeHTMLPage(w, http.StatusBadRequest, "Not found", "This approval could not be found.")
		} else {
			writeHTMLPage(w, http.StatusInternalServerError, "Error", "Could not load the approval.")
		}
		return
	}
	if approval.State != "pending" {
		writeHTMLPage(w, http.StatusBadRequest, "Already decided", "This approval has already been decided.")
		return
	}

	// Prefer the decision carried in the signed token; fall back to the query
	// only when the token has no decision.
	state := strings.TrimSpace(action.Decision)
	if state == "" {
		switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("decision"))) {
		case "approve", "approved":
			state = notify.DecisionApprove
		case "refuse", "refused":
			state = notify.DecisionRefuse
		}
	}
	switch state {
	case "approve", notify.DecisionApprove:
		state = notify.DecisionApprove
	case "refuse", notify.DecisionRefuse:
		state = notify.DecisionRefuse
	default:
		writeHTMLPage(w, http.StatusBadRequest, "Invalid decision", "The approval decision is not valid.")
		return
	}

	if _, err := ext.DecideApproval(ctx, approvalID, state, "link:"+string(approvalID), "decided via signed link", now); err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "pending") || strings.Contains(msg, "decided") || strings.Contains(msg, "conflict") {
			writeHTMLPage(w, http.StatusBadRequest, "Already decided", "This approval has already been decided.")
			return
		}
		writeHTMLPage(w, http.StatusInternalServerError, "Error", "Could not record the approval decision.")
		return
	}
	if state == notify.DecisionApprove {
		writeHTMLPage(w, http.StatusOK, "Approval approved", "This approval has been approved.")
		return
	}
	writeHTMLPage(w, http.StatusOK, "Approval refused", "This approval has been refused.")
}

// --- Stripe payment links & webhook ---

type paymentLinkRequest struct {
	AmountCents int64  `json:"amount_cents"`
	SuccessURL  string `json:"success_url"`
}

func (s *Server) handleCreatePaymentLink(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req paymentLinkRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.AmountCents <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_amount", "amount_cents must be positive")
		return
	}
	ctx := r.Context()
	key, err := ext.GetSetting(ctx, "stripe_secret_key")
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
		key = ""
	}
	key = strings.TrimSpace(key)
	if key == "" {
		writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
		return
	}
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
	orgName, _ := ext.GetSetting(ctx, "org_name")
	orgName = strings.TrimSpace(orgName)
	desc := "Invoice " + strings.TrimSpace(inv.Number)
	if orgName != "" {
		desc += " from " + orgName
	}
	currency := strings.ToUpper(strings.TrimSpace(inv.Currency))
	if currency == "" {
		currency = "USD"
	}
	client, err := payments.New(key)
	if err != nil {
		switch {
		case errors.Is(err, payments.ErrNotConfigured):
			writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
		case errors.Is(err, payments.ErrNotImplemented):
			writeError(w, http.StatusNotImplemented, "not_implemented", "payments are not implemented")
		default:
			s.fail(w, err)
		}
		return
	}
	link, err := client.CreatePaymentLink(ctx, payments.LinkInput{
		AmountCents: req.AmountCents,
		Currency:    currency,
		Description: desc,
		CaseID:      string(c.ID),
		Reference:   inv.Number,
		SuccessURL:  strings.TrimSpace(req.SuccessURL),
	})
	if err != nil {
		switch {
		case errors.Is(err, payments.ErrNotConfigured):
			writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
		case errors.Is(err, payments.ErrNotImplemented):
			writeError(w, http.StatusNotImplemented, "not_implemented", "payments are not implemented")
		default:
			s.fail(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"link": link})
}

func (s *Server) handleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	orgID := types.ID(r.PathValue("org"))
	ctx := r.Context()
	repo, err := s.opener.OpenOrgRepo(ctx, orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	ext, ok := store.AsExt(repo)
	if !ok {
		s.fail(w, store.ErrNotImplemented)
		return
	}
	if r.ContentLength > maxBodyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 1MB")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 1MB")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_body", "could not read request body")
		return
	}
	secret, err := ext.GetSetting(ctx, "stripe_webhook_secret")
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
		secret = ""
	}
	event, err := payments.ParseWebhook(body, r.Header.Get("Stripe-Signature"), strings.TrimSpace(secret), s.nowTime())
	if err != nil {
		switch {
		case errors.Is(err, payments.ErrBadSignature):
			writeError(w, http.StatusBadRequest, "bad_signature", "invalid Stripe signature")
		case errors.Is(err, payments.ErrNotImplemented):
			writeError(w, http.StatusNotImplemented, "not_implemented", "payments are not implemented")
		default:
			writeError(w, http.StatusBadRequest, "invalid_webhook", "invalid Stripe webhook")
		}
		return
	}
	if !event.Paid || strings.TrimSpace(event.CaseID) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"received": true, "ignored": true})
		return
	}
	eventKey := ""
	if strings.TrimSpace(event.ID) != "" {
		eventKey = "stripe_event_" + strings.TrimSpace(event.ID)
		if v, err := ext.GetSetting(ctx, eventKey); err == nil && v != "" {
			writeJSON(w, http.StatusOK, map[string]any{"received": true, "duplicate": true})
			return
		} else if err != nil && !isNotFound(err) {
			s.fail(w, err)
			return
		}
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	ref := strings.TrimSpace(event.Reference)
	if ref == "" {
		ref = event.ID
	}
	res, err := eng.RecordPayment(withOrgID(ctx, orgID), engine.PaymentInput{
		CaseID:      types.ID(event.CaseID),
		AmountCents: event.AmountCents,
		Method:      "stripe",
		Reference:   ref,
		PaidAt:      event.At,
		Actor:       "stripe:webhook",
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	if eventKey != "" {
		if err := ext.SetSetting(ctx, eventKey, "1"); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": true, "case": res.Case})
}

// paymentsBaseURLOverride, when non-empty, overrides the Stripe API base URL
// used by handleImportStripe. It is empty in production and exists only so
// tests can point the handler at an httptest.Server.
var paymentsBaseURLOverride string

// handleImportStripe pulls the org's open Stripe invoices and feeds them
// through the same invoice CSV import path as a manual upload.
func (s *Server) handleImportStripe(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	ctx := r.Context()
	orgID := types.ID(r.PathValue("org"))

	key, err := ext.GetSetting(ctx, "stripe_secret_key")
	if err != nil {
		if !isNotFound(err) {
			s.fail(w, err)
			return
		}
		key = ""
	}
	key = strings.TrimSpace(key)
	if key == "" {
		writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
		return
	}

	var opts []payments.Option
	if paymentsBaseURLOverride != "" {
		opts = append(opts, payments.WithBaseURL(paymentsBaseURLOverride))
	}
	client, err := payments.New(key, opts...)
	if err != nil {
		switch {
		case errors.Is(err, payments.ErrNotConfigured):
			writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
		case errors.Is(err, payments.ErrNotImplemented):
			writeError(w, http.StatusNotImplemented, "not_implemented", "payments are not implemented")
		default:
			s.fail(w, err)
		}
		return
	}
	invoices, err := client.ListOpenInvoices(ctx)
	if err != nil {
		switch {
		case errors.Is(err, payments.ErrNotConfigured):
			writeError(w, http.StatusBadRequest, "stripe_not_configured", "Stripe is not configured for this organization")
		case errors.Is(err, payments.ErrNotImplemented):
			writeError(w, http.StatusNotImplemented, "not_implemented", "payments are not implemented")
		default:
			s.fail(w, err)
		}
		return
	}

	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{"number", "debtor_name", "debtor_email", "amount", "due_date", "issue_date", "description"})
	var skipped []string
	for _, inv := range invoices {
		number := strings.TrimSpace(inv.Number)
		if number == "" {
			skipped = append(skipped, fmt.Sprintf("stripe invoice %s: skipped (missing number)", inv.ID))
			continue
		}
		if inv.AmountCents <= 0 {
			skipped = append(skipped, fmt.Sprintf("stripe invoice %s (%s): skipped (amount_due <= 0)", inv.ID, number))
			continue
		}
		issueDate := ""
		if !inv.CreatedAt.IsZero() {
			issueDate = inv.CreatedAt.UTC().Format("2006-01-02")
		}
		_ = cw.Write([]string{
			number,
			inv.CustomerName,
			inv.CustomerEmail,
			fmt.Sprintf("c:%d", inv.AmountCents),
			inv.DueDate,
			issueDate,
			"Stripe invoice " + number,
		})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		s.fail(w, err)
		return
	}

	rep, err := eng.ImportInvoicesCSV(withOrgID(ctx, orgID), strings.NewReader(buf.String()), humanActor(p))
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(skipped) > 0 {
		rep.Errors = append(rep.Errors, skipped...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep, "invoices": len(invoices)})
}
