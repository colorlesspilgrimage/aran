package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

type migrator interface {
	Migrate(context.Context) error
}

// --- orgs ---

type createOrgRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleCreateOrg(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	var req createOrgRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "name is required")
		return
	}
	ctx := r.Context()
	org, err := s.ctrl.CreateOrg(ctx, name, p.user.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	repo, err := s.opener.OpenOrgRepo(ctx, org.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if m, ok := repo.(migrator); ok {
		if err := m.Migrate(ctx); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"org": org})
}

// --- invites ---

type createInviteRequest struct {
	Email string     `json:"email"`
	Role  types.Role `json:"role"`
}

type inviteView struct {
	ID        types.ID   `json:"id"`
	Email     string     `json:"email"`
	Role      types.Role `json:"role"`
	ExpiresAt time.Time  `json:"expires_at"`
}

func parseRole(s string) (types.Role, bool) {
	switch types.Role(strings.TrimSpace(s)) {
	case types.RoleOwner:
		return types.RoleOwner, true
	case types.RoleApprover:
		return types.RoleApprover, true
	case types.RoleViewer:
		return types.RoleViewer, true
	}
	return "", false
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	p, _, _, ok := s.orgForOwner(w, r)
	if !ok {
		return
	}
	var req createInviteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	email := normalizeEmail(req.Email)
	if !validEmail(email) {
		writeError(w, http.StatusBadRequest, "invalid_email", "valid email is required")
		return
	}
	role, valid := parseRole(string(req.Role))
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_role", "role must be owner, approver or viewer")
		return
	}
	raw, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create invite")
		return
	}
	orgID := types.ID(r.PathValue("org"))
	now := s.nowTime()
	expires := now.Add(inviteTTL)
	inv, err := s.ctrl.CreateInvite(r.Context(), orgID, email, role, hashToken(raw), expires)
	if err != nil {
		s.fail(w, err)
		return
	}
	if inv.ExpiresAt.IsZero() {
		inv.ExpiresAt = expires
	}
	if inv.ID == "" {
		inv.ID = types.NewID("invite")
	}
	view := inviteView{ID: inv.ID, Email: inv.Email, Role: inv.Role, ExpiresAt: inv.ExpiresAt}
	if view.Email == "" {
		view.Email = email
	}
	if view.Role == "" {
		view.Role = role
	}
	resp := map[string]any{"invite": view}
	if s.cfg.DevMode {
		resp["token"] = raw
		if err := s.sendInviteEmail(r.Context(), p, orgID, email, raw); err != nil {
			fmt.Fprintf(s.logw, "aran: dev invite mail failed for %s in org %s: %v\n", email, orgID, err)
		}
		writeJSON(w, http.StatusCreated, resp)
		return
	}
	if err := s.sendInviteEmail(r.Context(), p, orgID, email, raw); err != nil {
		// The invite is already persisted; surface the delivery failure rather
		// than rolling it back. Missing mail config is reported as unavailable.
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusServiceUnavailable, "mail_unavailable", "mail transport is not configured")
			return
		}
		writeError(w, http.StatusBadGateway, "mail_send_failed", "could not send invite email")
		return
	}
	writeJSON(w, http.StatusCreated, resp)
}

// inviteOrgName resolves a human-readable org name for the invite email,
// falling back to the org id when it cannot be looked up cheaply.
func (s *Server) inviteOrgName(ctx context.Context, orgID, userID types.ID) string {
	orgs, err := s.ctrl.OrgsForUser(ctx, userID)
	if err == nil {
		for _, o := range orgs {
			if o.ID == orgID && strings.TrimSpace(o.Name) != "" {
				return o.Name
			}
		}
	}
	return string(orgID)
}

func (s *Server) sendInviteEmail(ctx context.Context, p principal, orgID types.ID, to, raw string) error {
	if s.cfg.Mail == nil {
		return store.ErrNotFound
	}
	orgName := s.inviteOrgName(ctx, orgID, p.user.ID)
	inviter := p.user.Email
	if name := strings.TrimSpace(p.user.Name); name != "" && inviter != "" {
		inviter = fmt.Sprintf("%s <%s>", name, inviter)
	}
	if inviter == "" {
		inviter = "An administrator"
	}
	base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	acceptURL := base + "/invite/" + url.PathEscape(raw)

	subject := fmt.Sprintf("You're invited to join %s on aran", orgName)
	var b strings.Builder
	fmt.Fprintf(&b, "%s has invited you to join %s on aran.\n\n", inviter, orgName)
	b.WriteString("Accept your invite:\n")
	b.WriteString(acceptURL)
	b.WriteString("\n\nThis invite expires in 7 days.\n")

	from := "aran@localhost"
	if s.ctrlExt != nil {
		if mc, err := s.ctrlExt.GetMailConfig(ctx, orgID); err == nil && strings.TrimSpace(mc.Address) != "" {
			from = strings.TrimSpace(mc.Address)
		}
	}
	_, err := s.cfg.Mail.Send(withOrgID(ctx, orgID), mail.Outbound{
		To:      to,
		Subject: subject,
		Body:    b.String(),
		Headers: map[string]string{"From": from},
	})
	return err
}

func (s *Server) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	raw := strings.TrimSpace(r.PathValue("token"))
	if raw == "" {
		writeError(w, http.StatusNotFound, "not_found", "invite not found")
		return
	}
	ctx := r.Context()
	inv, err := s.ctrl.InviteByToken(ctx, hashToken(raw))
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "invite not found")
			return
		}
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	if inv.AcceptedAt != nil {
		writeError(w, http.StatusConflict, "invite_accepted", "invite already accepted")
		return
	}
	if !inv.ExpiresAt.IsZero() && now.After(inv.ExpiresAt) {
		writeError(w, http.StatusGone, "invite_expired", "invite expired")
		return
	}
	if err := s.ctrl.AcceptInvite(ctx, inv.ID, p.user.ID, now); err != nil {
		s.fail(w, err)
		return
	}
	m, err := s.ctrl.Membership(ctx, inv.OrgID, p.user.ID)
	if err != nil {
		// AcceptInvite succeeded; fall back to the invite's role.
		m = types.Membership{OrgID: inv.OrgID, UserID: p.user.ID, Role: inv.Role}
	}
	writeJSON(w, http.StatusOK, map[string]any{"membership": m})
}

// --- API tokens ---

type createTokenRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	p, _, _, ok := s.orgForOwner(w, r)
	if !ok {
		return
	}
	var req createTokenRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "name is required")
		return
	}
	raw, err := randomToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not create token")
		return
	}
	orgID := types.ID(r.PathValue("org"))
	tok, err := s.ctrl.CreateAPIToken(r.Context(), orgID, p.user.ID, name, hashToken(raw))
	if err != nil {
		s.fail(w, err)
		return
	}
	if tok.ID == "" {
		tok.ID = types.NewID("tok")
	}
	if tok.Name == "" {
		tok.Name = name
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":    tok.ID,
		"name":  tok.Name,
		"token": raw,
	})
}

// --- cases ---

func (s *Server) handleListCases(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	f := types.CaseFilter{}
	if state := strings.TrimSpace(r.URL.Query().Get("state")); state != "" {
		f.States = []types.CaseState{types.CaseState(state)}
	}
	if limit := parseIntQuery(r, "limit", 100); limit > 0 {
		f.Limit = limit
	}
	if offset := parseIntQuery(r, "offset", 0); offset > 0 {
		f.Offset = offset
	}
	if lister, ok := repo.(store.CaseSummaryLister); ok {
		summaries, err := lister.ListCaseSummaries(r.Context(), f)
		if err != nil {
			s.fail(w, err)
			return
		}
		items := make([]caseListItem, 0, len(summaries))
		for _, sum := range summaries {
			items = append(items, caseListItem{
				Case:             sum.Case,
				InvoiceNumber:    sum.InvoiceNumber,
				DebtorName:       sum.DebtorName,
				AmountCents:      sum.AmountCents,
				OutstandingCents: sum.OutstandingCents,
				Currency:         sum.Currency,
				DueDate:          sum.DueDate,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"cases": items})
		return
	}
	cases, err := repo.ListCases(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	items := make([]caseListItem, 0, len(cases))
	for _, c := range cases {
		item := caseListItem{Case: c}
		if inv, ierr := repo.GetInvoice(r.Context(), c.InvoiceID); ierr == nil {
			item.InvoiceNumber = inv.Number
			item.AmountCents = inv.AmountCents
			item.OutstandingCents = inv.OutstandingCents()
			item.Currency = inv.Currency
			item.DueDate = string(inv.DueDate)
		}
		if d, derr := repo.GetDebtor(r.Context(), c.DebtorID); derr == nil {
			item.DebtorName = d.Name
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"cases": items})
}

// caseListItem is a case row plus the invoice and debtor details the case
// list shows, so the UI never has to display raw ids.
type caseListItem struct {
	types.Case
	InvoiceNumber    string `json:"invoice_number,omitempty"`
	DebtorName       string `json:"debtor_name,omitempty"`
	AmountCents      int64  `json:"amount_cents,omitempty"`
	OutstandingCents int64  `json:"outstanding_cents,omitempty"`
	Currency         string `json:"currency,omitempty"`
	DueDate          string `json:"due_date,omitempty"`
}

func (s *Server) handleGetCase(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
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
	trs, err := repo.ListTransitions(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if trs == nil {
		trs = []types.CaseTransition{}
	}
	resp := map[string]any{
		"case":        c,
		"invoice":     inv,
		"transitions": trs,
	}
	extras, err := caseExtraArrays(ctx, repo, c, inv)
	if err != nil {
		s.fail(w, err)
		return
	}
	for k, v := range extras {
		resp[k] = v
	}
	writeJSON(w, http.StatusOK, resp)
}

type transitionRequest struct {
	Event     string  `json:"event"`
	Reason    string  `json:"reason"`
	PaidCents *int64  `json:"paid_cents"`
	PaidAt    *string `json:"paid_at"`
}

func (s *Server) handleTransition(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	var req transitionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	event := strings.TrimSpace(req.Event)
	if event == "" {
		writeError(w, http.StatusBadRequest, "invalid_event", "event is required")
		return
	}
	var paidAt *time.Time
	if req.PaidAt != nil && strings.TrimSpace(*req.PaidAt) != "" {
		t, err := parseTimeOrDate(strings.TrimSpace(*req.PaidAt))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_paid_at", "paid_at must be RFC3339 or YYYY-MM-DD")
			return
		}
		paidAt = &t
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
	var paidCents int64
	if req.PaidCents != nil {
		paidCents = *req.PaidCents
	}
	now := s.nowTime()
	facts := domain.Facts{
		PaidCents:        paidCents,
		OutstandingCents: inv.OutstandingCents(),
		PaidAt:           paidAt,
		DueDate:          inv.DueDate,
		Now:              now,
	}
	decision, err := domain.Apply(c, types.Event(event), facts)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotImplemented):
			writeError(w, http.StatusNotImplemented, "not_implemented", "domain state machine not implemented")
		case errors.Is(err, domain.ErrNoTransition):
			writeError(w, http.StatusConflict, "no_transition", "no legal transition for this event")
		case errors.Is(err, domain.ErrTerminalState):
			writeError(w, http.StatusConflict, "terminal_state", "case is closed; no further transitions")
		default:
			s.fail(w, err)
		}
		return
	}
	if decision.Gate != "" {
		writeError(w, http.StatusConflict, "approval_required", "transition requires approval: "+decision.Gate)
		return
	}
	tr := types.CaseTransition{
		ID:          types.NewID("tr"),
		CaseID:      c.ID,
		From:        c.State,
		To:          decision.To,
		Event:       types.Event(event),
		Actor:       "human:" + string(p.user.ID),
		Reason:      req.Reason,
		EvidenceIDs: []types.ID{},
		At:          now,
	}
	updated, err := repo.RecordTransition(ctx, tr)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"case":       updated,
		"transition": tr,
	})
}

func parseTimeOrDate(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if d, err := types.ParseDate(s); err == nil {
		return d.Time().UTC(), nil
	}
	return time.Time{}, errors.New("invalid time")
}

func parseIntQuery(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// --- debtors ---

type createDebtorRequest struct {
	Kind      types.DebtorKind `json:"kind"`
	Name      string           `json:"name"`
	LegalName string           `json:"legal_name"`
}

func (s *Server) handleListDebtors(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	limit := parseIntQuery(r, "limit", 100)
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	offset := parseIntQuery(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	debtors, err := repo.ListDebtors(r.Context(), limit, offset)
	if err != nil {
		s.fail(w, err)
		return
	}
	if debtors == nil {
		debtors = []types.Debtor{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"debtors": debtors})
}

func (s *Server) handleCreateDebtor(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	var req createDebtorRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_name", "name is required")
		return
	}
	kind := req.Kind
	if kind == "" {
		kind = types.DebtorBusiness
	}
	if kind != types.DebtorBusiness && kind != types.DebtorConsumer {
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind must be business or consumer")
		return
	}
	d := types.Debtor{
		ID:        types.NewID("deb"),
		Kind:      kind,
		Name:      name,
		LegalName: strings.TrimSpace(req.LegalName),
		CreatedAt: s.nowTime(),
	}
	created, err := repo.CreateDebtor(r.Context(), d)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"debtor": created})
}

// --- invoices ---

type createInvoiceRequest struct {
	Number      string `json:"number"`
	DebtorID    string `json:"debtor_id"`
	AmountCents int64  `json:"amount_cents"`
	Currency    string `json:"currency"`
	IssueDate   string `json:"issue_date"`
	DueDate     string `json:"due_date"`
	Description string `json:"description"`
}

func (s *Server) handleListInvoices(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	limit := parseIntQuery(r, "limit", 100)
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	offset := parseIntQuery(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	invoices, err := repo.ListInvoices(r.Context(), limit, offset)
	if err != nil {
		s.fail(w, err)
		return
	}
	if invoices == nil {
		invoices = []types.Invoice{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invoices": invoices})
}

func (s *Server) handleCreateInvoice(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	var req createInvoiceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	number := strings.TrimSpace(req.Number)
	if number == "" {
		writeError(w, http.StatusBadRequest, "invalid_number", "number is required")
		return
	}
	debtorID := types.ID(strings.TrimSpace(req.DebtorID))
	if !debtorID.Valid() {
		writeError(w, http.StatusBadRequest, "invalid_debtor", "debtor_id is required")
		return
	}
	if req.AmountCents <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_amount", "amount_cents must be positive")
		return
	}
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "USD"
	}
	now := s.nowTime()
	issueDate, err := types.ParseDate(strings.TrimSpace(req.IssueDate))
	if err != nil {
		if strings.TrimSpace(req.IssueDate) == "" {
			issueDate = types.DateOf(now)
		} else {
			writeError(w, http.StatusBadRequest, "invalid_issue_date", "issue_date must be YYYY-MM-DD")
			return
		}
	}
	dueDate, err := types.ParseDate(strings.TrimSpace(req.DueDate))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_due_date", "due_date must be YYYY-MM-DD")
		return
	}
	ctx := r.Context()
	if _, err := repo.GetDebtor(ctx, debtorID); err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "debtor_not_found", "debtor not found")
			return
		}
		s.fail(w, err)
		return
	}
	inv := types.Invoice{
		ID:          types.NewID("inv"),
		Number:      number,
		DebtorID:    debtorID,
		AmountCents: req.AmountCents,
		Currency:    currency,
		IssueDate:   issueDate,
		DueDate:     dueDate,
		Description: strings.TrimSpace(req.Description),
		Status:      "open",
		Source:      "manual",
		CreatedAt:   now,
	}
	createdInv, err := repo.CreateInvoice(ctx, inv)
	if err != nil {
		s.fail(w, err)
		return
	}
	c := types.Case{
		ID:        types.NewID("case"),
		InvoiceID: createdInv.ID,
		DebtorID:  createdInv.DebtorID,
		State:     types.StateOpen,
		Rung:      0,
		Autonomy:  types.AutonomyApproveSensitive,
		OpenedAt:  now,
	}
	createdCase, err := repo.CreateCase(ctx, c)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invoice": createdInv,
		"case":    createdCase,
	})
}

func (s *Server) handleGetInvoice(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	inv, err := repo.GetInvoice(r.Context(), types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invoice": inv})
}
