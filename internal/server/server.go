package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/secrets"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

var ErrNotImplemented = errors.New("server: not implemented")

const (
	sessionCookieName = "aran_session"
	sessionTTL        = 30 * 24 * time.Hour
	loginCodeTTL      = 10 * time.Minute
	inviteTTL         = 7 * 24 * time.Hour
	maxBodyBytes      = 1 << 20
)

// Config configures the HTTP server.
type Config struct {
	ControlPath string // path to control.sqlite
	OrgsDir     string // directory holding <org_id>.sqlite files
	DevMode     bool   // log login codes instead of mailing them
	PublicURL   string // external base URL, used for links

	// Optional additions (zero values pick sensible defaults).
	UIDir     string    // static UI bundle directory; default "./ui/dist"
	LogWriter io.Writer // where dev login codes / notices go; default os.Stderr
	Now       func() time.Time

	// Engine backs the P1 endpoints (metrics, payments, import, tick, run).
	// Nil disables them with 503 engine_unavailable.
	Engine Engine

	// P2–P4 services. Nil disables the endpoints that depend on them with
	// 503 code "unavailable".
	Agent     Agent
	Docgen    Docgen
	Discovery Discovery
	Sealer    *secrets.Sealer
	// ControlExt is the optional per-org provider/mail/discovery config
	// surface. When nil, NewWithDeps uses ctrl when it implements it.
	ControlExt store.ControlExt
	// OutDir is the render root for legal documents; downloads outside it
	// are refused.
	OutDir string
	// ProviderFactory builds a gateway for the provider test endpoint;
	// nil defaults to providers.New.
	ProviderFactory func(providers.Config) (providers.Gateway, error)

	// P5 product surfaces.
	// ApprovalSecret is the HMAC key used to sign approval action links. Empty
	// disables signed links with 503 code "approval_links_unavailable".
	ApprovalSecret []byte
	// BaseURL is the public origin used in emailed approval links.
	BaseURL string
	// Mail sends approval notification email. Nil returns 503 "mail_unavailable".
	Mail mail.Transport
	// Logger, when non-nil, receives structured log records (e.g. dev OTP codes).
	Logger *slog.Logger
}

type Server struct {
	cfg             Config
	ctrl            store.ControlRepo
	opener          store.Opener
	mux             *http.ServeMux
	logw            io.Writer
	now             func() time.Time
	engine          Engine
	agent           Agent
	docgen          Docgen
	discovery       Discovery
	sealer          *secrets.Sealer
	ctrlExt         store.ControlExt
	outDir          string
	providerFactory func(providers.Config) (providers.Gateway, error)
	logger          *slog.Logger
	authLimiter     *rateLimiter
	verifyLimiter   *rateLimiter
}

// New builds the HTTP handler: /api routes, /ui static bundle, and session auth.
func New(cfg Config) (http.Handler, error) {
	ctrl, err := store.OpenControl(context.Background(), cfg.ControlPath)
	if err != nil {
		return nil, err
	}
	return NewWithDeps(cfg, ctrl, ctrl)
}

// NewWithDeps builds the HTTP handler over explicit control/opener implementations.
// It is used by tests and lets callers supply an already-open store.
func NewWithDeps(cfg Config, ctrl store.ControlRepo, opener store.Opener) (http.Handler, error) {
	if ctrl == nil {
		return nil, errors.New("server: nil control repo")
	}
	if opener == nil {
		return nil, errors.New("server: nil org opener")
	}
	s := &Server{
		cfg:             cfg,
		ctrl:            ctrl,
		opener:          opener,
		mux:             http.NewServeMux(),
		logw:            cfg.LogWriter,
		now:             cfg.Now,
		engine:          cfg.Engine,
		agent:           cfg.Agent,
		docgen:          cfg.Docgen,
		discovery:       cfg.Discovery,
		sealer:          cfg.Sealer,
		ctrlExt:         cfg.ControlExt,
		outDir:          cfg.OutDir,
		providerFactory: cfg.ProviderFactory,
		logger:          cfg.Logger,
	}
	if s.logw == nil {
		s.logw = os.Stderr
	}
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	if s.ctrlExt == nil {
		if e, ok := ctrl.(store.ControlExt); ok {
			s.ctrlExt = e
		}
	}
	if s.providerFactory == nil {
		s.providerFactory = providers.New
	}
	s.authLimiter = newRateLimiter(5, time.Minute, s.now)
	s.verifyLimiter = newRateLimiter(10, time.Minute, s.now)
	s.routes()
	return s.securityHeaders(s.withAccessLog(s.csrfGuard(s.mux))), nil
}

func (s *Server) nowTime() time.Time { return s.now().UTC() }

func (s *Server) routes() {
	m := s.mux

	// Unauthenticated health check, wired before any auth routes.
	m.HandleFunc("GET /api/health", s.handleHealth)

	m.HandleFunc("POST /api/auth/request-code", s.rateLimitAuth(s.handleRequestCode))
	m.HandleFunc("POST /api/auth/verify", s.rateLimitVerify(s.handleVerify))
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)

	m.HandleFunc("GET /api/me", s.handleMe)

	m.HandleFunc("POST /api/orgs", s.handleCreateOrg)
	m.HandleFunc("POST /api/orgs/{org}/invites", s.handleCreateInvite)
	m.HandleFunc("POST /api/invites/{token}/accept", s.handleAcceptInvite)
	m.HandleFunc("POST /api/orgs/{org}/tokens", s.handleCreateToken)

	m.HandleFunc("GET /api/orgs/{org}/cases", s.handleListCases)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}", s.handleGetCase)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/transitions", s.handleTransition)

	m.HandleFunc("GET /api/orgs/{org}/debtors", s.handleListDebtors)
	m.HandleFunc("POST /api/orgs/{org}/debtors", s.handleCreateDebtor)

	m.HandleFunc("GET /api/orgs/{org}/invoices", s.handleListInvoices)
	m.HandleFunc("POST /api/orgs/{org}/invoices", s.handleCreateInvoice)
	m.HandleFunc("GET /api/orgs/{org}/invoices/{id}", s.handleGetInvoice)

	// P1 silent-path surface.
	m.HandleFunc("GET /api/orgs/{org}/metrics", s.handleMetrics)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/run", s.handleCaseRun)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/payments", s.handleRecordPayment)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/messages", s.handleListMessages)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/messages", s.handleCreateMessage)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/timeline", s.handleCaseTimeline)
	m.HandleFunc("GET /api/orgs/{org}/debtors/{id}/contacts", s.handleListContacts)
	m.HandleFunc("POST /api/orgs/{org}/debtors/{id}/contacts", s.handleCreateContact)
	m.HandleFunc("GET /api/orgs/{org}/playbook", s.handleGetPlaybook)
	m.HandleFunc("PUT /api/orgs/{org}/playbook", s.handlePutPlaybook)
	m.HandleFunc("GET /api/orgs/{org}/settings", s.handleGetSettings)
	m.HandleFunc("PUT /api/orgs/{org}/settings", s.handlePutSettings)
	m.HandleFunc("POST /api/orgs/{org}/import/invoices", s.handleImportInvoices)
	m.HandleFunc("POST /api/orgs/{org}/import/payments", s.handleImportPayments)
	m.HandleFunc("POST /api/orgs/{org}/import/stripe", s.handleImportStripe)
	m.HandleFunc("GET /api/orgs/{org}/inbound/unmatched", s.handleListUnmatchedInbound)
	m.HandleFunc("DELETE /api/orgs/{org}/inbound/unmatched/{id}", s.handleDeleteUnmatchedInbound)
	m.HandleFunc("POST /api/orgs/{org}/engine/tick", s.handleEngineTick)
	m.HandleFunc("GET /api/orgs/{org}/approvals", s.handleListApprovals)
	m.HandleFunc("POST /api/orgs/{org}/approvals/{id}/decide", s.handleDecideApproval)

	// P2–P4 surface.
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/mandate", s.handleGetMandate)
	m.HandleFunc("PUT /api/orgs/{org}/cases/{id}/mandate", s.handlePutMandate)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/settlements", s.handleListSettlements)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/settlements", s.handleCreateSettlement)
	m.HandleFunc("POST /api/orgs/{org}/settlements/{sid}/accept", s.handleAcceptSettlement)
	m.HandleFunc("POST /api/orgs/{org}/settlements/{sid}/void", s.handleVoidSettlement)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/disputes", s.handleListDisputes)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/disputes", s.handleCreateDispute)
	m.HandleFunc("POST /api/orgs/{org}/disputes/{did}/resolve", s.handleResolveDispute)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/legal-docs", s.handleListLegalDocs)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/legal-docs", s.handleGenerateLegalDoc)
	m.HandleFunc("GET /api/orgs/{org}/legal-docs/{did}/download", s.handleDownloadLegalDoc)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/bundle", s.handleCreateBundle)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/limitation", s.handleLimitation)
	m.HandleFunc("GET /api/orgs/{org}/approvals/{aid}", s.handleGetApproval)
	m.HandleFunc("GET /api/orgs/{org}/cases/{id}/agent-runs", s.handleListAgentRuns)
	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/agent", s.handleCaseAgent)
	m.HandleFunc("PUT /api/orgs/{org}/cases/{id}/autonomy", s.handlePutAutonomy)
	m.HandleFunc("GET /api/orgs/{org}/providers", s.handleListProviders)
	m.HandleFunc("PUT /api/orgs/{org}/providers/{name}", s.handlePutProvider)
	m.HandleFunc("DELETE /api/orgs/{org}/providers/{name}", s.handleDeleteProvider)
	m.HandleFunc("POST /api/orgs/{org}/providers/{name}/test", s.handleTestProvider)
	m.HandleFunc("GET /api/orgs/{org}/providers/notice", s.handleProviderNotice)
	m.HandleFunc("GET /api/orgs/{org}/mail", s.handleGetMail)
	m.HandleFunc("PUT /api/orgs/{org}/mail", s.handlePutMail)
	m.HandleFunc("DELETE /api/orgs/{org}/mail", s.handleDeleteMail)
	m.HandleFunc("POST /api/orgs/{org}/mail/test", s.handleTestMail)
	m.HandleFunc("GET /api/orgs/{org}/discovery", s.handleGetDiscovery)
	m.HandleFunc("PUT /api/orgs/{org}/discovery", s.handlePutDiscovery)
	m.HandleFunc("GET /api/orgs/{org}/dnc", s.handleListDNC)
	m.HandleFunc("POST /api/orgs/{org}/dnc", s.handleCreateDNC)

	// P5 product surface.
	m.HandleFunc("GET /api/orgs/{org}/reports/summary", s.handleReportSummary)
	m.HandleFunc("GET /api/orgs/{org}/export/cases.csv", s.handleExportCasesCSV)
	m.HandleFunc("GET /api/orgs/{org}/export/invoices.csv", s.handleExportInvoicesCSV)
	m.HandleFunc("GET /api/orgs/{org}/export/payments.csv", s.handleExportPaymentsCSV)
	m.HandleFunc("GET /api/orgs/{org}/export.zip", s.handleExportZip)

	m.HandleFunc("POST /api/orgs/{org}/approvals/{id}/notify", s.handleNotifyApproval)
	m.HandleFunc("GET /api/approvals/act", s.handleApprovalAct)

	m.HandleFunc("POST /api/orgs/{org}/cases/{id}/payment-link", s.handleCreatePaymentLink)
	m.HandleFunc("POST /api/webhooks/stripe/{org}", s.handleStripeWebhook)

	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "route not found")
	})

	m.HandleFunc("GET /ui", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ui/", http.StatusFound)
	})
	m.HandleFunc("GET /ui/", s.handleUI)
	// Invite emails link to /invite/<token>; hand the token to the SPA, which
	// shows the accept screen after sign-in.
	m.HandleFunc("GET /invite/{token}", func(w http.ResponseWriter, r *http.Request) {
		tok := r.PathValue("token")
		http.Redirect(w, r, "/ui/?invite="+url.QueryEscape(tok), http.StatusFound)
	})
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ui/", http.StatusFound)
	})
}

// --- responses & request helpers ---

type errorEnvelope struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorEnvelope{Error: apiError{Code: code, Message: message}})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds 1MB")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
		return false
	}
	return true
}

var (
	errUnauthorized = errors.New("unauthorized")
	errForbidden    = errors.New("forbidden")
	errOrgNotFound  = errors.New("org not found")
)

func isNotFound(err error) bool {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, sql.ErrNoRows) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "no such")
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotImplemented), errors.Is(err, domain.ErrNotImplemented):
		writeError(w, http.StatusNotImplemented, "not_implemented", "not implemented")
	case isNotFound(err):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	default:
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// --- token / hash helpers ---

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomLoginCode() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	n := (uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])) % 1000000
	return fmt.Sprintf("%06d", n), nil
}

func normalizeEmail(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func validEmail(s string) bool {
	s = normalizeEmail(s)
	at := strings.IndexByte(s, '@')
	return at > 0 && at < len(s)-1 && !strings.ContainsAny(s, " \t\r\n")
}

// --- roles & org auth ---

type principal struct {
	user     types.User
	viaToken bool
	tokenOrg types.ID
}

func roleRank(r types.Role) int {
	switch r {
	case types.RoleOwner:
		return 3
	case types.RoleApprover:
		return 2
	case types.RoleViewer:
		return 1
	}
	return 0
}

func roleAtLeast(got, min types.Role) bool { return roleRank(got) >= roleRank(min) }

func (s *Server) authenticate(r *http.Request) (principal, error) {
	ctx := r.Context()
	if h := r.Header.Get("Authorization"); h != "" {
		const prefix = "bearer "
		if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
			raw := strings.TrimSpace(h[len(prefix):])
			if raw == "" {
				return principal{}, errUnauthorized
			}
			tok, err := s.ctrl.APITokenByHash(ctx, hashToken(raw))
			if err != nil {
				if errors.Is(err, store.ErrNotImplemented) {
					return principal{}, err
				}
				return principal{}, errUnauthorized
			}
			user, err := s.ctrl.UserByID(ctx, tok.UserID)
			if err != nil {
				if errors.Is(err, store.ErrNotImplemented) {
					return principal{}, err
				}
				return principal{}, errUnauthorized
			}
			return principal{user: user, viaToken: true, tokenOrg: tok.OrgID}, nil
		}
		return principal{}, errUnauthorized
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return principal{}, errUnauthorized
	}
	user, err := s.ctrl.SessionUser(ctx, hashToken(c.Value), s.nowTime())
	if err != nil {
		if errors.Is(err, store.ErrNotImplemented) {
			return principal{}, err
		}
		return principal{}, errUnauthorized
	}
	return principal{user: user}, nil
}

func (s *Server) requireAuth(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, err := s.authenticate(r)
	if err != nil {
		if errors.Is(err, errUnauthorized) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "authentication required")
		} else {
			s.fail(w, err)
		}
		return principal{}, false
	}
	return p, true
}

// resolveOrg authenticates membership and returns an org-scoped repo. Non-members get
// errOrgNotFound (mapped to 404) so org existence is not disclosed.
func (s *Server) resolveOrg(r *http.Request, p principal, orgID types.ID, minRole types.Role) (store.OrgRepo, types.Membership, error) {
	ctx := r.Context()
	if p.viaToken && p.tokenOrg != orgID {
		return nil, types.Membership{}, errOrgNotFound
	}
	m, err := s.ctrl.Membership(ctx, orgID, p.user.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotImplemented) {
			return nil, types.Membership{}, err
		}
		return nil, types.Membership{}, errOrgNotFound
	}
	if m.Role == "" {
		return nil, types.Membership{}, errOrgNotFound
	}
	if !roleAtLeast(m.Role, minRole) {
		return nil, types.Membership{}, errForbidden
	}
	repo, err := s.opener.OpenOrgRepo(ctx, orgID)
	if err != nil {
		return nil, types.Membership{}, err
	}
	return repo, m, nil
}

func (s *Server) orgForRead(w http.ResponseWriter, r *http.Request) (principal, store.OrgRepo, types.Membership, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, nil, types.Membership{}, false
	}
	repo, m, err := s.resolveOrg(r, p, types.ID(r.PathValue("org")), types.RoleViewer)
	if err != nil {
		s.failOrgErr(w, err)
		return principal{}, nil, types.Membership{}, false
	}
	return p, repo, m, true
}

func (s *Server) orgForWrite(w http.ResponseWriter, r *http.Request) (principal, store.OrgRepo, types.Membership, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, nil, types.Membership{}, false
	}
	repo, m, err := s.resolveOrg(r, p, types.ID(r.PathValue("org")), types.RoleApprover)
	if err != nil {
		s.failOrgErr(w, err)
		return principal{}, nil, types.Membership{}, false
	}
	return p, repo, m, true
}

func (s *Server) orgForOwner(w http.ResponseWriter, r *http.Request) (principal, store.OrgRepo, types.Membership, bool) {
	p, ok := s.requireAuth(w, r)
	if !ok {
		return principal{}, nil, types.Membership{}, false
	}
	repo, m, err := s.resolveOrg(r, p, types.ID(r.PathValue("org")), types.RoleOwner)
	if err != nil {
		s.failOrgErr(w, err)
		return principal{}, nil, types.Membership{}, false
	}
	return p, repo, m, true
}

func (s *Server) failOrgErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "insufficient role")
	case errors.Is(err, errOrgNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	default:
		s.fail(w, err)
	}
}
