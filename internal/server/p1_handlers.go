package server

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

const maxCSVBytes = 4 << 20

// requireExt returns the repo's extension interface, answering 501 when the
// repository does not implement it.
func (s *Server) requireExt(w http.ResponseWriter, repo store.OrgRepo) (store.OrgExt, bool) {
	ext, ok := store.AsExt(repo)
	if !ok {
		s.fail(w, store.ErrNotImplemented)
		return nil, false
	}
	return ext, true
}

// --- metrics ---

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	ctx := withOrgID(r.Context(), types.ID(r.PathValue("org")))
	m, aging, err := eng.Metrics(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	if aging == nil {
		aging = []types.AgingBucket{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"metrics": m, "aging": aging})
}

// --- case detail extras ---

func caseExtraArrays(ctx context.Context, repo store.OrgRepo, c types.Case, inv types.Invoice) (map[string]any, error) {
	messages := []types.Message{}
	contacts := []types.DebtorContact{}
	payments := []types.Payment{}
	approvals := []types.Approval{}
	ptps := []types.PTP{}
	settlements := []types.Settlement{}
	disputes := []types.Dispute{}
	legalDocs := []types.LegalDoc{}

	if ext, ok := store.AsExt(repo); ok {
		var err error
		if messages, err = ext.ListMessages(ctx, c.ID, 200); err != nil {
			return nil, err
		}
		if messages == nil {
			messages = []types.Message{}
		}
		if contacts, err = ext.ListContacts(ctx, c.DebtorID); err != nil {
			return nil, err
		}
		if contacts == nil {
			contacts = []types.DebtorContact{}
		}
		if payments, err = ext.ListPayments(ctx, inv.ID); err != nil {
			return nil, err
		}
		if payments == nil {
			payments = []types.Payment{}
		}
		if approvals, err = ext.ListApprovals(ctx, types.ApprovalFilter{CaseID: c.ID, Limit: 200}); err != nil {
			return nil, err
		}
		if approvals == nil {
			approvals = []types.Approval{}
		}
		if ptps, err = ext.ListPTPs(ctx, c.ID); err != nil {
			return nil, err
		}
		if ptps == nil {
			ptps = []types.PTP{}
		}
		if settlements, err = ext.ListSettlements(ctx, c.ID); err != nil {
			return nil, err
		}
		if settlements == nil {
			settlements = []types.Settlement{}
		}
		if disputes, err = ext.ListDisputes(ctx, c.ID); err != nil {
			return nil, err
		}
		if disputes == nil {
			disputes = []types.Dispute{}
		}
		if legalDocs, err = ext.ListLegalDocs(ctx, c.ID); err != nil {
			return nil, err
		}
		if legalDocs == nil {
			legalDocs = []types.LegalDoc{}
		}
	}

	return map[string]any{
		"messages":    messages,
		"contacts":    contacts,
		"payments":    payments,
		"approvals":   approvals,
		"ptps":        ptps,
		"settlements": settlements,
		"disputes":    disputes,
		"legal_docs":  legalDocs,
	}, nil
}

// --- case run ---

func (s *Server) handleCaseRun(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	rep, err := eng.ProcessCase(withOrgID(ctx, types.ID(r.PathValue("org"))), c.ID, humanActor(p))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

// --- payments ---

type recordPaymentRequest struct {
	AmountCents int64  `json:"amount_cents"`
	PaidAt      string `json:"paid_at"`
	Method      string `json:"method"`
	Reference   string `json:"reference"`
}

func (s *Server) handleRecordPayment(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	var req recordPaymentRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.AmountCents <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_amount", "amount_cents must be positive")
		return
	}
	paidAt := s.nowTime()
	if raw := strings.TrimSpace(req.PaidAt); raw != "" {
		t, err := parseTimeOrDate(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_paid_at", "paid_at must be RFC3339 or YYYY-MM-DD")
			return
		}
		paidAt = t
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
	actor := humanActor(p)
	in := engine.PaymentInput{
		CaseID:      c.ID,
		InvoiceID:   inv.ID,
		AmountCents: req.AmountCents,
		PaidAt:      paidAt,
		Method:      strings.TrimSpace(req.Method),
		Reference:   strings.TrimSpace(req.Reference),
		Source:      "manual",
		MatchedBy:   "manual",
		Actor:       actor,
	}
	res, err := eng.RecordPayment(withOrgID(ctx, types.ID(r.PathValue("org"))), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"payment":    res.Payment,
		"invoice":    res.Invoice,
		"case":       res.Case,
		"transition": res.Transition,
	})
}

// --- messages ---

type createMessageRequest struct {
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	ContactID string `json:"contact_id"`
}

func (s *Server) handleCreateMessage(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req createMessageRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Body) == "" {
		writeError(w, http.StatusBadRequest, "invalid_body", "body is required")
		return
	}
	ctx := r.Context()
	c, err := repo.GetCase(ctx, types.ID(r.PathValue("id")))
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	msg := types.Message{
		ID:          types.NewID("msg"),
		CaseID:      c.ID,
		Direction:   "outbound",
		Channel:     "email",
		ContactID:   types.ID(strings.TrimSpace(req.ContactID)),
		Subject:     strings.TrimSpace(req.Subject),
		BodyText:    req.Body,
		Status:      "queued",
		EvidenceIDs: []types.ID{},
		At:          now,
	}
	created, err := ext.CreateMessage(ctx, msg)
	if err != nil {
		s.fail(w, err)
		return
	}
	if created.ID == "" {
		created.ID = msg.ID
	}
	out := types.OutboxItem{
		ID:             types.NewID("out"),
		MessageID:      created.ID,
		IdempotencyKey: "manual:" + string(created.ID),
		State:          "pending",
		CreatedAt:      now,
	}
	if _, err := ext.EnqueueOutbox(ctx, out); err != nil {
		s.fail(w, err)
		return
	}
	payload, _ := json.Marshal(created)
	if _, err := repo.AppendAudit(ctx, audit.Event{
		At:      now,
		Actor:   humanActor(p),
		Kind:    "message.manual",
		CaseID:  c.ID,
		Payload: payload,
	}); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"message": created})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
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
	messages := []types.Message{}
	if ext, ok := store.AsExt(repo); ok {
		limit := parseIntQuery(r, "limit", 200)
		if limit <= 0 {
			limit = 200
		}
		messages, err = ext.ListMessages(ctx, c.ID, limit)
		if err != nil {
			s.fail(w, err)
			return
		}
		if messages == nil {
			messages = []types.Message{}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages})
}

// --- contacts ---

func (s *Server) handleListContacts(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	debtorID := types.ID(r.PathValue("id"))
	if _, err := repo.GetDebtor(ctx, debtorID); err != nil {
		s.fail(w, err)
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	contacts, err := ext.ListContacts(ctx, debtorID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if contacts == nil {
		contacts = []types.DebtorContact{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": contacts})
}

type createContactRequest struct {
	Kind      string `json:"kind"`
	Value     string `json:"value"`
	Role      string `json:"role"`
	IsPrimary bool   `json:"is_primary"`
}

func validContactKind(k string) bool {
	switch types.ContactKind(k) {
	case types.ContactEmail, types.ContactPhone, types.ContactAddress, types.ContactSocial, types.ContactPostal:
		return true
	}
	return false
}

func (s *Server) handleCreateContact(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req createContactRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if !validContactKind(kind) {
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind must be email, phone, address, social or postal")
		return
	}
	value := strings.TrimSpace(req.Value)
	if value == "" {
		writeError(w, http.StatusBadRequest, "invalid_value", "value is required")
		return
	}
	ctx := r.Context()
	debtorID := types.ID(r.PathValue("id"))
	if _, err := repo.GetDebtor(ctx, debtorID); err != nil {
		s.fail(w, err)
		return
	}
	now := s.nowTime()
	contact := types.DebtorContact{
		ID:           types.NewID("con"),
		DebtorID:     debtorID,
		Kind:         types.ContactKind(kind),
		Value:        value,
		Role:         strings.TrimSpace(req.Role),
		Source:       "manual",
		Verification: types.VerifUnchecked,
		Confidence:   1,
		IsPrimary:    req.IsPrimary,
		CreatedAt:    now,
	}
	created, err := ext.CreateContact(ctx, contact)
	if err != nil {
		s.fail(w, err)
		return
	}
	if created.ID == "" {
		created.ID = contact.ID
	}
	writeJSON(w, http.StatusCreated, map[string]any{"contact": created})
}

// --- playbook ---

func loadUSPack() *legal.Pack {
	for _, p := range []string{"packs/us/pack.yaml", "../packs/us/pack.yaml", "../../packs/us/pack.yaml"} {
		if pk, err := legal.LoadFile(p); err == nil {
			return pk
		}
	}
	return &legal.Pack{
		ID:           "us",
		Version:      1,
		Jurisdiction: "US",
		Reviewed:     false,
		QuietHours:   legal.QuietHours{Start: "08:00", End: "21:00", TZ: "debtor_local"},
		FrequencyCap: legal.FrequencyCap{Contacts: 7, Days: 7},
		EscalationLadder: []legal.LadderStep{
			{Level: 1, Kind: "demand_letter", Template: "us/demand_letter", WaitDays: 10},
		},
	}
}

func (s *Server) handleGetPlaybook(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	pack := loadUSPack()
	ctx := r.Context()
	stored, err := ext.GetPlaybook(ctx)
	var pb playbook.Playbook
	if err != nil {
		if isNotFound(err) {
			pb = playbook.Default(pack)
		} else {
			s.fail(w, err)
			return
		}
	} else {
		pb, err = playbook.Parse(stored.Body, pack)
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"playbook":      pb,
		"pack_reviewed": pack.Reviewed,
	})
}

type putPlaybookRequest struct {
	Playbook *playbook.Playbook `json:"playbook"`
}

func (s *Server) handlePutPlaybook(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req putPlaybookRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Playbook == nil {
		writeError(w, http.StatusBadRequest, "invalid_playbook", "playbook is required")
		return
	}
	pb := *req.Playbook
	if err := playbook.Validate(pb); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_playbook", err.Error())
		return
	}
	body, err := json.Marshal(pb)
	if err != nil {
		s.fail(w, err)
		return
	}
	name := strings.TrimSpace(pb.Name)
	if name == "" {
		name = "Default"
	}
	stored := types.Playbook{
		Name:      name,
		Version:   1,
		Body:      body,
		CreatedBy: humanActor(p),
		CreatedAt: s.nowTime(),
	}
	if _, err := ext.SavePlaybook(r.Context(), stored); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playbook": pb})
}

// --- settings ---

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	settings, err := ext.ListSettings(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if settings == nil {
		settings = map[string]string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var body map[string]string
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	keys := make([]string, 0, len(body))
	for k := range body {
		if strings.TrimSpace(k) == "" {
			writeError(w, http.StatusBadRequest, "invalid_key", "setting key is required")
			return
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := ext.SetSetting(ctx, k, body[k]); err != nil {
			s.fail(w, err)
			return
		}
	}
	settings, err := ext.ListSettings(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	if settings == nil {
		settings = map[string]string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// --- CSV import ---

func (s *Server) handleImportPayments(w http.ResponseWriter, r *http.Request) {
	p, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "text/csv" && mt != "text/plain") {
			writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be text/csv or text/plain")
			return
		}
	}
	if r.ContentLength > maxCSVBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 4MB")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVBytes)
	ctx := withOrgID(r.Context(), types.ID(r.PathValue("org")))
	rep, err := eng.ImportPaymentsCSV(ctx, r.Body, humanActor(p))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 4MB")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

func (s *Server) handleImportInvoices(w http.ResponseWriter, r *http.Request) {
	p, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || (mt != "text/csv" && mt != "text/plain") {
			writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be text/csv or text/plain")
			return
		}
	}
	if r.ContentLength > maxCSVBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 4MB")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVBytes)
	ctx := withOrgID(r.Context(), types.ID(r.PathValue("org")))
	rep, err := eng.ImportInvoicesCSV(ctx, r.Body, humanActor(p))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 4MB")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

// --- engine tick ---

func (s *Server) handleEngineTick(w http.ResponseWriter, r *http.Request) {
	_, _, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	eng, ok := s.engineOr503(w)
	if !ok {
		return
	}
	ctx := withOrgID(r.Context(), types.ID(r.PathValue("org")))
	rep, err := eng.Tick(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep})
}

// --- approvals ---

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	_, repo, _, ok := s.orgForRead(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	f := types.ApprovalFilter{State: strings.TrimSpace(r.URL.Query().Get("state"))}
	if limit := parseIntQuery(r, "limit", 100); limit > 0 {
		f.Limit = limit
	}
	if offset := parseIntQuery(r, "offset", 0); offset > 0 {
		f.Offset = offset
	}
	list, err := ext.ListApprovals(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	if list == nil {
		list = []types.Approval{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": list})
}

type decideApprovalRequest struct {
	State string `json:"state"`
	Note  string `json:"note"`
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	p, repo, _, ok := s.orgForWrite(w, r)
	if !ok {
		return
	}
	ext, ok := s.requireExt(w, repo)
	if !ok {
		return
	}
	var req decideApprovalRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	state := strings.ToLower(strings.TrimSpace(req.State))
	switch state {
	case "approved", "refused", "edited":
	default:
		writeError(w, http.StatusBadRequest, "invalid_state", "state must be approved, refused or edited")
		return
	}
	ctx := r.Context()
	id := types.ID(r.PathValue("id"))
	a, err := ext.GetApproval(ctx, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if a.State != "pending" {
		writeError(w, http.StatusConflict, "already_decided", "approval is not pending")
		return
	}
	updated, err := ext.DecideApproval(ctx, id, state, humanActor(p), strings.TrimSpace(req.Note), s.nowTime())
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "pending") || strings.Contains(msg, "decided") || strings.Contains(msg, "conflict") {
			writeError(w, http.StatusConflict, "already_decided", "approval is not pending")
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approval": updated})
}

// --- timeline ---

type timelineItem struct {
	Kind       string                `json:"kind"`
	At         time.Time             `json:"at"`
	ID         types.ID              `json:"id,omitempty"`
	Transition *types.CaseTransition `json:"transition,omitempty"`
	Message    *types.Message        `json:"message,omitempty"`
}

func (s *Server) handleCaseTimeline(w http.ResponseWriter, r *http.Request) {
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
	trs, err := repo.ListTransitions(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	messages := []types.Message{}
	if ext, ok := store.AsExt(repo); ok {
		messages, err = ext.ListMessages(ctx, c.ID, 200)
		if err != nil {
			s.fail(w, err)
			return
		}
		if messages == nil {
			messages = []types.Message{}
		}
	}
	items := make([]timelineItem, 0, len(trs)+len(messages))
	for i := range trs {
		tr := trs[i]
		items = append(items, timelineItem{Kind: "transition", At: tr.At, ID: tr.ID, Transition: &tr})
	}
	for i := range messages {
		m := messages[i]
		items = append(items, timelineItem{Kind: "message", At: m.At, ID: m.ID, Message: &m})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.Before(items[j].At) })
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
