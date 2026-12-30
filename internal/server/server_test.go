package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

var errFakeNotFound = errors.New("not found")

// --- fake control + org store ---

type sessionRec struct {
	userID  types.ID
	expires time.Time
}

type codeRec struct {
	hash    string
	expires time.Time
}

type fakeControl struct {
	now func() time.Time

	users        map[types.ID]types.User
	usersByEmail map[string]types.ID

	orgs     map[types.ID]types.Org
	orgOrder []types.ID

	memberships map[string]types.Role // org|user

	sessions     map[string]sessionRec
	codes        map[string]codeRec
	invites      map[types.ID]types.Invite
	inviteTokens map[string]types.ID
	tokens       map[string]types.APIToken
	repos        map[types.ID]*fakeOrg
	orgRepos     map[types.ID]store.OrgRepo

	providerConfigs map[types.ID]map[string]store.ProviderConfig
	mailConfigs     map[types.ID]store.MailConfig
	tregConfigs     map[types.ID]store.TregConfig
}

func newFakeControl() *fakeControl {
	return &fakeControl{
		now:             func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) },
		users:           map[types.ID]types.User{},
		usersByEmail:    map[string]types.ID{},
		orgs:            map[types.ID]types.Org{},
		memberships:     map[string]types.Role{},
		sessions:        map[string]sessionRec{},
		codes:           map[string]codeRec{},
		invites:         map[types.ID]types.Invite{},
		inviteTokens:    map[string]types.ID{},
		tokens:          map[string]types.APIToken{},
		repos:           map[types.ID]*fakeOrg{},
		providerConfigs: map[types.ID]map[string]store.ProviderConfig{},
		mailConfigs:     map[types.ID]store.MailConfig{},
		tregConfigs:     map[types.ID]store.TregConfig{},
	}
}

func memKey(orgID, userID types.ID) string { return string(orgID) + "|" + string(userID) }

func (f *fakeControl) CreateUser(ctx context.Context, email, name string) (types.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if id, ok := f.usersByEmail[email]; ok {
		return f.users[id], nil
	}
	u := types.User{ID: types.NewID("usr"), Email: email, Name: name, CreatedAt: f.now()}
	f.users[u.ID] = u
	f.usersByEmail[email] = u.ID
	return u, nil
}

func (f *fakeControl) UserByEmail(ctx context.Context, email string) (types.User, error) {
	id, ok := f.usersByEmail[strings.ToLower(strings.TrimSpace(email))]
	if !ok {
		return types.User{}, errFakeNotFound
	}
	return f.users[id], nil
}

func (f *fakeControl) UserByID(ctx context.Context, id types.ID) (types.User, error) {
	u, ok := f.users[id]
	if !ok {
		return types.User{}, errFakeNotFound
	}
	return u, nil
}

func (f *fakeControl) CreateOrg(ctx context.Context, name string, ownerID types.ID) (types.Org, error) {
	o := types.Org{ID: types.NewID("org"), Name: name, CreatedAt: f.now()}
	f.orgs[o.ID] = o
	f.orgOrder = append(f.orgOrder, o.ID)
	f.repos[o.ID] = newFakeOrg()
	f.memberships[memKey(o.ID, ownerID)] = types.RoleOwner
	return o, nil
}

func (f *fakeControl) AddMembership(ctx context.Context, orgID, userID types.ID, role types.Role) error {
	if _, ok := f.orgs[orgID]; !ok {
		return errFakeNotFound
	}
	if _, ok := f.users[userID]; !ok {
		return errFakeNotFound
	}
	f.memberships[memKey(orgID, userID)] = role
	return nil
}

func (f *fakeControl) Membership(ctx context.Context, orgID, userID types.ID) (types.Membership, error) {
	role, ok := f.memberships[memKey(orgID, userID)]
	if !ok {
		return types.Membership{}, errFakeNotFound
	}
	return types.Membership{OrgID: orgID, UserID: userID, Role: role, CreatedAt: f.now()}, nil
}

func (f *fakeControl) OrgsForUser(ctx context.Context, userID types.ID) ([]types.Org, error) {
	out := []types.Org{}
	for _, id := range f.orgOrder {
		if _, ok := f.memberships[memKey(id, userID)]; ok {
			out = append(out, f.orgs[id])
		}
	}
	return out, nil
}

func (f *fakeControl) CreateSession(ctx context.Context, userID types.ID, tokenHash string, expires time.Time) error {
	f.sessions[tokenHash] = sessionRec{userID: userID, expires: expires}
	return nil
}

func (f *fakeControl) SessionUser(ctx context.Context, tokenHash string, now time.Time) (types.User, error) {
	rec, ok := f.sessions[tokenHash]
	if !ok || now.After(rec.expires) {
		return types.User{}, errFakeNotFound
	}
	return f.UserByID(ctx, rec.userID)
}

func (f *fakeControl) DeleteSession(ctx context.Context, tokenHash string) error {
	delete(f.sessions, tokenHash)
	return nil
}

func (f *fakeControl) CreateLoginCode(ctx context.Context, email, codeHash string, expires time.Time) error {
	f.codes[strings.ToLower(email)] = codeRec{hash: codeHash, expires: expires}
	return nil
}

func (f *fakeControl) ConsumeLoginCode(ctx context.Context, email, codeHash string, now time.Time) (bool, error) {
	rec, ok := f.codes[strings.ToLower(email)]
	if !ok || rec.hash != codeHash || now.After(rec.expires) {
		return false, nil
	}
	delete(f.codes, strings.ToLower(email))
	return true, nil
}

func (f *fakeControl) CreateInvite(ctx context.Context, orgID types.ID, email string, role types.Role, tokenHash string, expires time.Time) (types.Invite, error) {
	inv := types.Invite{
		ID:        types.NewID("invite"),
		OrgID:     orgID,
		Email:     strings.ToLower(email),
		Role:      role,
		ExpiresAt: expires,
		CreatedAt: f.now(),
	}
	f.invites[inv.ID] = inv
	f.inviteTokens[tokenHash] = inv.ID
	return inv, nil
}

func (f *fakeControl) InviteByToken(ctx context.Context, tokenHash string) (types.Invite, error) {
	id, ok := f.inviteTokens[tokenHash]
	if !ok {
		return types.Invite{}, errFakeNotFound
	}
	inv, ok := f.invites[id]
	if !ok {
		return types.Invite{}, errFakeNotFound
	}
	return inv, nil
}

func (f *fakeControl) AcceptInvite(ctx context.Context, inviteID, userID types.ID, now time.Time) error {
	inv, ok := f.invites[inviteID]
	if !ok {
		return errFakeNotFound
	}
	inv.AcceptedAt = &now
	f.invites[inviteID] = inv
	f.memberships[memKey(inv.OrgID, userID)] = inv.Role
	return nil
}

func (f *fakeControl) CreateAPIToken(ctx context.Context, orgID, userID types.ID, name, tokenHash string) (types.APIToken, error) {
	t := types.APIToken{
		ID:        types.NewID("tok"),
		OrgID:     orgID,
		UserID:    userID,
		Name:      name,
		CreatedAt: f.now(),
	}
	f.tokens[tokenHash] = t
	return t, nil
}

func (f *fakeControl) APITokenByHash(ctx context.Context, tokenHash string) (types.APIToken, error) {
	t, ok := f.tokens[tokenHash]
	if !ok {
		return types.APIToken{}, errFakeNotFound
	}
	return t, nil
}

func (f *fakeControl) OpenOrgRepo(ctx context.Context, orgID types.ID) (store.OrgRepo, error) {
	if repo, ok := f.orgRepos[orgID]; ok {
		return repo, nil
	}
	repo, ok := f.repos[orgID]
	if !ok {
		repo = newFakeOrg()
		f.repos[orgID] = repo
	}
	return repo, nil
}

// --- fake org repo ---

type fakeOrg struct {
	*fakeOrgExt

	debtors    map[types.ID]types.Debtor
	debtorSeq  []types.ID
	invoices   map[types.ID]types.Invoice
	invoiceSeq []types.ID
	cases      map[types.ID]types.Case
	caseSeq    []types.ID
	trans      map[types.ID][]types.CaseTransition
}

func newFakeOrg() *fakeOrg {
	return &fakeOrg{
		fakeOrgExt: newFakeOrgExt(),
		debtors:    map[types.ID]types.Debtor{},
		invoices:   map[types.ID]types.Invoice{},
		cases:      map[types.ID]types.Case{},
		trans:      map[types.ID][]types.CaseTransition{},
	}
}

func (o *fakeOrg) CreateDebtor(ctx context.Context, d types.Debtor) (types.Debtor, error) {
	if d.ID == "" {
		d.ID = types.NewID("deb")
	}
	o.debtors[d.ID] = d
	o.debtorSeq = append(o.debtorSeq, d.ID)
	return d, nil
}

func (o *fakeOrg) GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error) {
	d, ok := o.debtors[id]
	if !ok {
		return types.Debtor{}, errFakeNotFound
	}
	return d, nil
}

func (o *fakeOrg) ListDebtors(ctx context.Context, limit, offset int) ([]types.Debtor, error) {
	out := []types.Debtor{}
	for i, id := range o.debtorSeq {
		if i < offset {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, o.debtors[id])
	}
	return out, nil
}

func (o *fakeOrg) CreateInvoice(ctx context.Context, inv types.Invoice) (types.Invoice, error) {
	if inv.ID == "" {
		inv.ID = types.NewID("inv")
	}
	o.invoices[inv.ID] = inv
	o.invoiceSeq = append(o.invoiceSeq, inv.ID)
	return inv, nil
}

func (o *fakeOrg) GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error) {
	inv, ok := o.invoices[id]
	if !ok {
		return types.Invoice{}, errFakeNotFound
	}
	return inv, nil
}

func (o *fakeOrg) ListInvoices(ctx context.Context, limit, offset int) ([]types.Invoice, error) {
	out := []types.Invoice{}
	for i, id := range o.invoiceSeq {
		if i < offset {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, o.invoices[id])
	}
	return out, nil
}

func (o *fakeOrg) CreateCase(ctx context.Context, c types.Case) (types.Case, error) {
	if c.ID == "" {
		c.ID = types.NewID("case")
	}
	o.cases[c.ID] = c
	o.caseSeq = append(o.caseSeq, c.ID)
	return c, nil
}

func (o *fakeOrg) GetCase(ctx context.Context, id types.ID) (types.Case, error) {
	c, ok := o.cases[id]
	if !ok {
		return types.Case{}, errFakeNotFound
	}
	return c, nil
}

func (o *fakeOrg) ListCases(ctx context.Context, f types.CaseFilter) ([]types.Case, error) {
	out := []types.Case{}
	stateOK := func(s types.CaseState) bool {
		if len(f.States) == 0 {
			return true
		}
		for _, want := range f.States {
			if s == want {
				return true
			}
		}
		return false
	}
	for i, id := range o.caseSeq {
		if i < f.Offset {
			continue
		}
		c := o.cases[id]
		if !stateOK(c.State) {
			continue
		}
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
		out = append(out, c)
	}
	return out, nil
}

func (o *fakeOrg) RecordTransition(ctx context.Context, tr types.CaseTransition) (types.Case, error) {
	c, ok := o.cases[tr.CaseID]
	if !ok {
		return types.Case{}, errFakeNotFound
	}
	if tr.ID == "" {
		tr.ID = types.NewID("tr")
	}
	o.trans[tr.CaseID] = append(o.trans[tr.CaseID], tr)
	c.State = tr.To
	o.cases[c.ID] = c
	return c, nil
}

func (o *fakeOrg) ListTransitions(ctx context.Context, caseID types.ID) ([]types.CaseTransition, error) {
	return append([]types.CaseTransition{}, o.trans[caseID]...), nil
}

func (o *fakeOrg) AppendAudit(ctx context.Context, ev audit.Event) (audit.Event, error) {
	ev.Seq = int64(len(o.audit) + 1)
	o.audit = append(o.audit, ev)
	return ev, nil
}
func (o *fakeOrg) ListAudit(ctx context.Context, afterSeq int64, limit int) ([]audit.Event, error) {
	return nil, nil
}
func (o *fakeOrg) VerifyAudit(ctx context.Context) error { return nil }
func (o *fakeOrg) EnqueueJob(ctx context.Context, j types.Job) error {
	return nil
}
func (o *fakeOrg) ClaimDueJobs(ctx context.Context, now time.Time, limit int) ([]types.Job, error) {
	return nil, nil
}
func (o *fakeOrg) CompleteJob(ctx context.Context, id types.ID, jobErr error) error { return nil }

var _ store.ControlRepo = (*fakeControl)(nil)
var _ store.Opener = (*fakeControl)(nil)
var _ store.OrgRepo = (*fakeOrg)(nil)

// --- test harness ---

type testEnv struct {
	t   *testing.T
	fc  *fakeControl
	h   http.Handler
	log *bytes.Buffer
	eng *fakeEngine
}

func newTestEnv(t *testing.T, dev bool) *testEnv {
	t.Helper()
	return newTestEnvWithUI(t, dev, t.TempDir())
}

func newTestEnvWithUI(t *testing.T, dev bool, uiDir string) *testEnv {
	t.Helper()
	fc := newFakeControl()
	var logBuf bytes.Buffer
	eng := newFakeEngine()
	h, err := NewWithDeps(Config{
		DevMode:   dev,
		UIDir:     uiDir,
		LogWriter: &logBuf,
		Now:       fc.now,
		Engine:    eng,
	}, fc, fc)
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return &testEnv{t: t, fc: fc, h: h, log: &logBuf, eng: eng}
}

func newTestEnvNoEngine(t *testing.T) *testEnv {
	t.Helper()
	fc := newFakeControl()
	var logBuf bytes.Buffer
	h, err := NewWithDeps(Config{
		DevMode:   true,
		UIDir:     t.TempDir(),
		LogWriter: &logBuf,
		Now:       fc.now,
	}, fc, fc)
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return &testEnv{t: t, fc: fc, h: h, log: &logBuf}
}

func (e *testEnv) do(method, path string, body any, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
	e.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) login(email string) *http.Cookie {
	e.t.Helper()
	e.log.Reset()
	rec := e.do(http.MethodPost, "/api/auth/request-code", map[string]string{"email": email}, nil, "")
	if rec.Code != http.StatusNoContent {
		e.t.Fatalf("request-code: status %d body %s", rec.Code, rec.Body.String())
	}
	code := e.lastLoginCode()
	rec = e.do(http.MethodPost, "/api/auth/verify", map[string]string{"email": email, "code": code}, nil, "")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("verify: status %d body %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			return c
		}
	}
	e.t.Fatalf("verify: no %s cookie", sessionCookieName)
	return nil
}

var codeRE = regexp.MustCompile(`login code for [^:]+: (\d{6})`)

func (e *testEnv) lastLoginCode() string {
	e.t.Helper()
	m := codeRE.FindAllStringSubmatch(e.log.String(), -1)
	if len(m) == 0 {
		e.t.Fatalf("no login code in log: %q", e.log.String())
	}
	return m[len(m)-1][1]
}

func (e *testEnv) seedUser(email string) types.User {
	e.t.Helper()
	u, err := e.fc.CreateUser(context.Background(), email, strings.Split(email, "@")[0])
	if err != nil {
		e.t.Fatalf("seed user: %v", err)
	}
	return u
}

func (e *testEnv) seedOrg(name string, owner types.User) types.Org {
	e.t.Helper()
	o, err := e.fc.CreateOrg(context.Background(), name, owner.ID)
	if err != nil {
		e.t.Fatalf("seed org: %v", err)
	}
	if err := e.fc.AddMembership(context.Background(), o.ID, owner.ID, types.RoleOwner); err != nil {
		e.t.Fatalf("seed membership: %v", err)
	}
	return o
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return m
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	m := decodeBody(t, rec)
	e, ok := m["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %s", rec.Body.String())
	}
	code, _ := e["code"].(string)
	if code == "" {
		t.Fatalf("missing error code: %s", rec.Body.String())
	}
	if _, ok := e["message"].(string); !ok {
		t.Fatalf("missing error message: %s", rec.Body.String())
	}
	return code
}

func mapKeys(m map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

// --- tests ---

func TestLoginCodeFlowDev(t *testing.T) {
	e := newTestEnv(t, true)

	// No cookie => 401 with envelope.
	rec := e.do(http.MethodGet, "/api/me", nil, nil, "")
	wantError(t, rec, http.StatusUnauthorized)

	e.log.Reset()
	rec = e.do(http.MethodPost, "/api/auth/request-code", map[string]string{"email": "Alice@Example.com"}, nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("request-code status = %d, want 204", rec.Code)
	}
	if !strings.Contains(e.log.String(), "alice@example.com") {
		t.Fatalf("dev log missing email/code: %q", e.log.String())
	}
	code := e.lastLoginCode()
	if len(code) != 6 {
		t.Fatalf("code %q not 6 digits", code)
	}

	// Wrong code fails.
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	rec = e.do(http.MethodPost, "/api/auth/verify", map[string]string{"email": "alice@example.com", "code": wrong}, nil, "")
	if got := wantError(t, rec, http.StatusUnauthorized); got != "invalid_code" {
		t.Fatalf("error code = %q", got)
	}

	// Correct code creates the user, sets cookie, returns 200 {user}.
	rec = e.do(http.MethodPost, "/api/auth/verify", map[string]string{"email": "alice@example.com", "code": code}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("verify status = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	user, ok := body["user"].(map[string]any)
	if !ok {
		t.Fatalf("verify response missing user: %s", rec.Body.String())
	}
	keys := mapKeys(user)
	for _, k := range []string{"id", "email", "name"} {
		if !keys[k] {
			t.Fatalf("user missing %q: %v", k, keys)
		}
	}
	if len(keys) != 3 {
		t.Fatalf("user keys = %v, want id,email,name", keys)
	}
	if user["email"] != "alice@example.com" {
		t.Fatalf("email = %v", user["email"])
	}

	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie set")
	}
	if !cookie.HttpOnly {
		t.Fatal("cookie not HttpOnly")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("SameSite = %v, want Lax", cookie.SameSite)
	}
	if cookie.Secure {
		t.Fatal("dev cookie should not be Secure")
	}
	if cookie.Path != "/" {
		t.Fatalf("cookie Path = %q", cookie.Path)
	}

	// Cookie authenticates /api/me with the exact shape.
	rec = e.do(http.MethodGet, "/api/me", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/me status = %d body %s", rec.Code, rec.Body.String())
	}
	me := decodeBody(t, rec)
	meUser := me["user"].(map[string]any)
	if len(mapKeys(meUser)) != 3 {
		t.Fatalf("me.user keys = %v", mapKeys(meUser))
	}
	orgs, ok := me["orgs"].([]any)
	if !ok || len(orgs) != 0 {
		t.Fatalf("me.orgs = %v, want empty array", me["orgs"])
	}

	// Existing user is not distinguishable from unknown at request-code.
	rec = e.do(http.MethodPost, "/api/auth/request-code", map[string]string{"email": "alice@example.com"}, nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("second request-code status = %d, want 204", rec.Code)
	}
	knownLog := e.log.String()
	e.log.Reset()
	rec = e.do(http.MethodPost, "/api/auth/request-code", map[string]string{"email": "nobody@example.com"}, nil, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unknown request-code status = %d, want 204", rec.Code)
	}
	if (knownLog == "") != (e.log.String() == "") {
		t.Fatal("known and unknown users logged differently")
	}

	// Logout clears the cookie and invalidates the session.
	rec = e.do(http.MethodPost, "/api/auth/logout", nil, cookie, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", rec.Code)
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("logout did not clear cookie: %v", rec.Result().Cookies())
	}
	rec = e.do(http.MethodGet, "/api/me", nil, cookie, "")
	wantError(t, rec, http.StatusUnauthorized)
}

func TestVerifyCookieSecureWhenNotDev(t *testing.T) {
	e := newTestEnv(t, false)
	ctx := context.Background()
	_ = e.fc.CreateLoginCode(ctx, "bob@example.com", hashToken("123456"), e.fc.now().Add(time.Minute))
	rec := e.do(http.MethodPost, "/api/auth/verify", map[string]string{"email": "bob@example.com", "code": "123456"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("verify status = %d body %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName {
			if !c.Secure {
				t.Fatal("non-dev cookie must be Secure")
			}
			return
		}
	}
	t.Fatal("no session cookie")
}

func TestBearerAuthAndScope(t *testing.T) {
	e := newTestEnv(t, true)
	u := e.seedUser("owner@example.com")
	orgA := e.seedOrg("Org A", u)
	orgB := e.seedOrg("Org B", u)
	const raw = "secret-api-token"
	h := hashToken(raw)
	if _, err := e.fc.CreateAPIToken(context.Background(), orgA.ID, u.ID, "cli", h); err != nil {
		t.Fatal(err)
	}

	rec := e.do(http.MethodGet, "/api/orgs/"+string(orgA.ID)+"/cases", nil, nil, raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer org A cases = %d body %s", rec.Code, rec.Body.String())
	}
	cases, ok := decodeBody(t, rec)["cases"].([]any)
	if !ok || len(cases) != 0 {
		t.Fatalf("cases = %v", decodeBody(t, rec)["cases"])
	}

	rec = e.do(http.MethodGet, "/api/me", nil, nil, raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer /api/me = %d body %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgA.ID)+"/cases", nil, nil, "wrong-token")
	wantError(t, rec, http.StatusUnauthorized)

	// Token is scoped to org A even though its user owns org B.
	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgB.ID)+"/cases", nil, nil, raw)
	wantError(t, rec, http.StatusNotFound)
}

func TestRoleEnforcement(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	viewer := e.seedUser("viewer@example.com")
	approver := e.seedUser("approver@example.com")
	org := e.seedOrg("Acme", owner)
	ctx := context.Background()
	if err := e.fc.AddMembership(ctx, org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if err := e.fc.AddMembership(ctx, org.ID, approver.ID, types.RoleApprover); err != nil {
		t.Fatal(err)
	}
	ownerCookie := e.login("owner@example.com")
	viewerCookie := e.login("viewer@example.com")
	approverCookie := e.login("approver@example.com")
	base := "/api/orgs/" + string(org.ID)

	// Viewer can read.
	rec := e.do(http.MethodGet, base+"/debtors", nil, viewerCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer GET debtors = %d body %s", rec.Code, rec.Body.String())
	}
	// Viewer cannot write anywhere.
	writes := []struct {
		path string
		body any
	}{
		{base + "/debtors", map[string]any{"kind": "business", "name": "D"}},
		{base + "/invoices", map[string]any{"number": "1", "debtor_id": "deb_x", "amount_cents": 100, "due_date": "2026-01-01"}},
		{base + "/cases/case_x/transitions", map[string]any{"event": "payment_full", "reason": "r"}},
		{base + "/invites", map[string]any{"email": "x@example.com", "role": "viewer"}},
		{base + "/tokens", map[string]any{"name": "cli"}},
	}
	for _, w := range writes {
		rec = e.do(http.MethodPost, w.path, w.body, viewerCookie, "")
		if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
			t.Fatalf("viewer POST %s code = %q", w.path, code)
		}
	}

	// Approver can write debtors, but not owner-only routes.
	rec = e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "Debtor Co"}, approverCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("approver POST debtors = %d body %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{base + "/invites", base + "/tokens"} {
		body := map[string]any{"email": "x@example.com", "role": "viewer"}
		if strings.HasSuffix(path, "/tokens") {
			body = map[string]any{"name": "cli"}
		}
		rec = e.do(http.MethodPost, path, body, approverCookie, "")
		wantError(t, rec, http.StatusForbidden)
	}

	// Owner can create invites and tokens.
	rec = e.do(http.MethodPost, base+"/invites", map[string]any{"email": "new@example.com", "role": "approver"}, ownerCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner invite = %d body %s", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodPost, base+"/tokens", map[string]any{"name": "cli"}, ownerCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner token = %d body %s", rec.Code, rec.Body.String())
	}
	tokBody := decodeBody(t, rec)
	if tokBody["id"] == "" || tokBody["name"] != "cli" || tokBody["token"] == "" {
		t.Fatalf("token response = %s", rec.Body.String())
	}
}

func TestOrgIsolation404(t *testing.T) {
	e := newTestEnv(t, true)
	u1 := e.seedUser("a@example.com")
	u2 := e.seedUser("b@example.com")
	orgA := e.seedOrg("Org A", u1)
	orgB := e.seedOrg("Org B", u2)
	c1 := e.login("a@example.com")
	c2 := e.login("b@example.com")

	// Create a case in org A via API.
	rec := e.do(http.MethodPost, "/api/orgs/"+string(orgA.ID)+"/debtors", map[string]any{"kind": "business", "name": "D"}, c1, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create debtor = %d body %s", rec.Code, rec.Body.String())
	}
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, "/api/orgs/"+string(orgA.ID)+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 1000, "due_date": "2026-01-01",
	}, c1, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invoice = %d body %s", rec.Code, rec.Body.String())
	}
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	// User 2 cannot read org A's list or case (404, not 403).
	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgA.ID)+"/cases", nil, c2, "")
	wantError(t, rec, http.StatusNotFound)
	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgA.ID)+"/cases/"+caseID, nil, c2, "")
	wantError(t, rec, http.StatusNotFound)
	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgA.ID)+"/invoices/"+caseID, nil, c2, "")
	wantError(t, rec, http.StatusNotFound)

	// Org B's repo does not contain org A's case id.
	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgB.ID)+"/cases/"+caseID, nil, c2, "")
	wantError(t, rec, http.StatusNotFound)

	// User 1 reads own case.
	rec = e.do(http.MethodGet, "/api/orgs/"+string(orgA.ID)+"/cases/"+caseID, nil, c1, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("owner GET case = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestInviteAccept(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	ownerCookie := e.login("owner@example.com")

	rec := e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/invites", map[string]any{
		"email": "Bob@Example.com", "role": "approver",
	}, ownerCookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	token, _ := body["token"].(string)
	if token == "" {
		t.Fatalf("dev invite missing token: %s", rec.Body.String())
	}
	invite, _ := body["invite"].(map[string]any)
	keys := mapKeys(invite)
	for _, k := range []string{"id", "email", "role", "expires_at"} {
		if !keys[k] {
			t.Fatalf("invite missing %q: %v", k, keys)
		}
	}
	if invite["email"] != "bob@example.com" || invite["role"] != "approver" {
		t.Fatalf("invite = %v", invite)
	}

	bobCookie := e.login("bob@example.com")
	rec = e.do(http.MethodPost, "/api/invites/"+token+"/accept", nil, bobCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("accept status = %d body %s", rec.Code, rec.Body.String())
	}
	m, ok := decodeBody(t, rec)["membership"].(map[string]any)
	if !ok || m["role"] != "approver" || m["org_id"] != string(org.ID) {
		t.Fatalf("membership = %s", rec.Body.String())
	}

	// /api/me now lists the org with role, exact shape.
	rec = e.do(http.MethodGet, "/api/me", nil, bobCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/me = %d body %s", rec.Code, rec.Body.String())
	}
	me := decodeBody(t, rec)
	orgs := me["orgs"].([]any)
	if len(orgs) != 1 {
		t.Fatalf("orgs = %v", orgs)
	}
	orgView := orgs[0].(map[string]any)
	if len(mapKeys(orgView)) != 3 || orgView["id"] != string(org.ID) || orgView["name"] != "Acme" || orgView["role"] != "approver" {
		t.Fatalf("org view = %v", orgView)
	}

	// Bob can now read org cases.
	rec = e.do(http.MethodGet, "/api/orgs/"+string(org.ID)+"/cases", nil, bobCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("bob GET cases = %d body %s", rec.Code, rec.Body.String())
	}

	// Re-accepting is a conflict.
	rec = e.do(http.MethodPost, "/api/invites/"+token+"/accept", nil, bobCookie, "")
	wantError(t, rec, http.StatusConflict)
}

func TestInviteTokenOmittedOutsideDev(t *testing.T) {
	e := newP5EnvWith(t, func(c *Config) { c.DevMode = false })
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	ctx := context.Background()
	raw, _ := randomToken(32)
	_ = e.fc.CreateSession(ctx, owner.ID, hashToken(raw), e.fc.now().Add(time.Hour))
	cookie := &http.Cookie{Name: sessionCookieName, Value: raw}

	rec := e.do(http.MethodPost, "/api/orgs/"+string(org.ID)+"/invites", map[string]any{
		"email": "x@example.com", "role": "viewer",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if _, ok := body["token"]; ok {
		t.Fatalf("non-dev invite leaked token: %s", rec.Body.String())
	}
	sent := e.mail.Sent()
	if len(sent) != 1 {
		t.Fatalf("invite mail sent = %d, want 1", len(sent))
	}
	if !strings.Contains(sent[0].Body, "http://127.0.0.1:8080/invite/") {
		t.Fatalf("invite mail missing accept URL: %q", sent[0].Body)
	}
}

func TestInvoiceAndCaseCreation(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)

	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{
		"kind": "business", "name": "Debtor Co", "legal_name": "Debtor Company LLC",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create debtor = %d body %s", rec.Code, rec.Body.String())
	}
	debtor := decodeBody(t, rec)["debtor"].(map[string]any)
	debtorID := debtor["id"].(string)

	rec = e.do(http.MethodGet, base+"/debtors", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list debtors = %d", rec.Code)
	}
	if got := decodeBody(t, rec)["debtors"].([]any); len(got) != 1 {
		t.Fatalf("debtors len = %d", len(got))
	}

	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number":       "INV-100",
		"debtor_id":    debtorID,
		"amount_cents": 12345,
		"currency":     "usd",
		"issue_date":   "2026-01-01",
		"due_date":     "2026-01-31",
		"description":  "Website build",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invoice = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	inv := body["invoice"].(map[string]any)
	c := body["case"].(map[string]any)
	if inv["number"] != "INV-100" || inv["currency"] != "USD" || inv["status"] != "open" {
		t.Fatalf("invoice = %v", inv)
	}
	if inv["amount_cents"].(float64) != 12345 || inv["debtor_id"] != debtorID {
		t.Fatalf("invoice fields = %v", inv)
	}
	if c["state"] != "open" || c["autonomy"] != "approve_sensitive" || c["invoice_id"] != inv["id"] {
		t.Fatalf("case = %v", c)
	}
	invoiceID := inv["id"].(string)
	caseID := c["id"].(string)

	rec = e.do(http.MethodGet, base+"/invoices/"+invoiceID, nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get invoice = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["invoice"].(map[string]any)["id"] != invoiceID {
		t.Fatalf("wrong invoice")
	}
	rec = e.do(http.MethodGet, base+"/invoices", nil, cookie, "")
	if rec.Code != http.StatusOK || len(decodeBody(t, rec)["invoices"].([]any)) != 1 {
		t.Fatalf("list invoices = %d body %s", rec.Code, rec.Body.String())
	}

	rec = e.do(http.MethodGet, base+"/cases?state=open", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list cases open = %d", rec.Code)
	}
	if got := decodeBody(t, rec)["cases"].([]any); len(got) != 1 {
		t.Fatalf("open cases len = %d", len(got))
	}
	rec = e.do(http.MethodGet, base+"/cases?state=paid_late", nil, cookie, "")
	if got := decodeBody(t, rec)["cases"].([]any); len(got) != 0 {
		t.Fatalf("paid_late cases len = %d", len(got))
	}

	rec = e.do(http.MethodGet, base+"/cases/"+caseID, nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get case = %d body %s", rec.Code, rec.Body.String())
	}
	detail := decodeBody(t, rec)
	if detail["case"].(map[string]any)["id"] != caseID {
		t.Fatalf("detail case mismatch")
	}
	if detail["invoice"].(map[string]any)["id"] != invoiceID {
		t.Fatalf("detail invoice mismatch")
	}
	if trs, ok := detail["transitions"].([]any); !ok || len(trs) != 0 {
		t.Fatalf("transitions = %v", detail["transitions"])
	}

	// Validation error envelope.
	rec = e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "alien", "name": "X"}, cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_kind" {
		t.Fatalf("invalid kind code = %q", code)
	}
}

func TestTransitionEndpoint(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)

	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "D"}, cookie, "")
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 5000, "due_date": "2026-01-01",
	}, cookie, "")
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	// Paid in full on the due date -> paid_on_time, 200 with the updated case.
	rec = e.do(http.MethodPost, base+"/cases/"+caseID+"/transitions", map[string]any{
		"event":      "payment_full",
		"reason":     "paid in full",
		"paid_cents": 5000,
		"paid_at":    "2026-01-01T10:00:00Z",
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("transition = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if got := body["case"].(map[string]any)["state"]; got != "paid_on_time" {
		t.Fatalf("state = %v, want paid_on_time", got)
	}
	tr := body["transition"].(map[string]any)
	if tr["from_state"] != "open" || tr["to_state"] != "paid_on_time" {
		t.Fatalf("transition = %v", tr)
	}

	// A closed case refuses further transitions.
	rec = e.do(http.MethodPost, base+"/cases/"+caseID+"/transitions", map[string]any{
		"event": "payment_full", "reason": "again",
	}, cookie, "")
	if code := wantError(t, rec, http.StatusConflict); code != "terminal_state" {
		t.Fatalf("terminal error code = %q", code)
	}

	// An event with no legal transition for the current state is a 409.
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-2", "debtor_id": debtorID, "amount_cents": 5000, "due_date": "2026-01-01",
	}, cookie, "")
	case2 := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/cases/"+case2+"/transitions", map[string]any{
		"event": "settlement_accepted", "reason": "nope",
	}, cookie, "")
	if code := wantError(t, rec, http.StatusConflict); code != "no_transition" {
		t.Fatalf("no-transition code = %q", code)
	}

	// Missing event is a 400.
	rec = e.do(http.MethodPost, base+"/cases/"+case2+"/transitions", map[string]any{"reason": "x"}, cookie, "")
	wantError(t, rec, http.StatusBadRequest)
	// Bad paid_at is a 400.
	rec = e.do(http.MethodPost, base+"/cases/"+case2+"/transitions", map[string]any{
		"event": "payment_full", "paid_at": "not-a-time",
	}, cookie, "")
	wantError(t, rec, http.StatusBadRequest)
}

func TestCreateOrgAndMeWithRole(t *testing.T) {
	e := newTestEnv(t, true)
	cookie := e.login("founder@example.com")
	rec := e.do(http.MethodPost, "/api/orgs", map[string]any{"name": "Founder LLC"}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create org = %d body %s", rec.Code, rec.Body.String())
	}
	org := decodeBody(t, rec)["org"].(map[string]any)
	if org["name"] != "Founder LLC" || org["id"] == "" {
		t.Fatalf("org = %v", org)
	}
	rec = e.do(http.MethodGet, "/api/me", nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/me = %d", rec.Code)
	}
	me := decodeBody(t, rec)
	orgs := me["orgs"].([]any)
	if len(orgs) != 1 {
		t.Fatalf("orgs = %v", orgs)
	}
	ov := orgs[0].(map[string]any)
	if ov["id"] != org["id"] || ov["name"] != "Founder LLC" || ov["role"] != "owner" {
		t.Fatalf("org view = %v", ov)
	}

	// Empty name rejected.
	rec = e.do(http.MethodPost, "/api/orgs", map[string]any{"name": "  "}, cookie, "")
	wantError(t, rec, http.StatusBadRequest)
}

func TestStaticUIServing(t *testing.T) {
	uiDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(uiDir, "index.html"), []byte("INDEX PAGE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uiDir, "app.js"), []byte("console.log('hi')"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := newTestEnvWithUI(t, true, uiDir)

	rec := e.do(http.MethodGet, "/ui/", nil, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "INDEX PAGE") {
		t.Fatalf("/ui/ = %d %q", rec.Code, rec.Body.String())
	}
	rec = e.do(http.MethodGet, "/ui/app.js", nil, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("/ui/app.js = %d %q", rec.Code, rec.Body.String())
	}
	// SPA route falls back to index.html.
	rec = e.do(http.MethodGet, "/ui/cases/abc", nil, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "INDEX PAGE") {
		t.Fatalf("spa fallback = %d %q", rec.Code, rec.Body.String())
	}

	// Missing bundle => 404.
	missing := newTestEnvWithUI(t, true, filepath.Join(t.TempDir(), "nope"))
	rec = missing.do(http.MethodGet, "/ui/", nil, nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing ui status = %d, want 404", rec.Code)
	}
}

func TestBodyLimit(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	big := `{"kind":"business","name":"` + strings.Repeat("a", 1<<20) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/orgs/"+string(org.ID)+"/debtors", strings.NewReader(big))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("body limit status = %d body %s", rec.Code, rec.Body.String())
	}
}
