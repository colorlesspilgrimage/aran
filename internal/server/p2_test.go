package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/agent"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/secrets"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- fake control config surface ---

var _ store.ControlExt = (*fakeControl)(nil)

func (f *fakeControl) PutProviderConfig(ctx context.Context, c store.ProviderConfig) error {
	if f.providerConfigs[c.OrgID] == nil {
		f.providerConfigs[c.OrgID] = map[string]store.ProviderConfig{}
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = f.now()
	}
	c.UpdatedAt = f.now()
	f.providerConfigs[c.OrgID][c.Provider] = c
	return nil
}

func (f *fakeControl) GetProviderConfig(ctx context.Context, orgID types.ID, provider string) (store.ProviderConfig, error) {
	c, ok := f.providerConfigs[orgID][provider]
	if !ok {
		return store.ProviderConfig{}, errFakeNotFound
	}
	return c, nil
}

func (f *fakeControl) ListProviderConfigs(ctx context.Context, orgID types.ID) ([]store.ProviderConfig, error) {
	m := f.providerConfigs[orgID]
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]store.ProviderConfig, 0, len(names))
	for _, name := range names {
		out = append(out, m[name])
	}
	return out, nil
}

func (f *fakeControl) DeleteProviderConfig(ctx context.Context, orgID types.ID, provider string) error {
	if _, ok := f.providerConfigs[orgID][provider]; !ok {
		return errFakeNotFound
	}
	delete(f.providerConfigs[orgID], provider)
	return nil
}

func (f *fakeControl) PutMailConfig(ctx context.Context, c store.MailConfig) error {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = f.now()
	}
	c.UpdatedAt = f.now()
	f.mailConfigs[c.OrgID] = c
	return nil
}

func (f *fakeControl) GetMailConfig(ctx context.Context, orgID types.ID) (store.MailConfig, error) {
	c, ok := f.mailConfigs[orgID]
	if !ok {
		return store.MailConfig{}, errFakeNotFound
	}
	return c, nil
}

func (f *fakeControl) DeleteMailConfig(ctx context.Context, orgID types.ID) error {
	if _, ok := f.mailConfigs[orgID]; !ok {
		return errFakeNotFound
	}
	delete(f.mailConfigs, orgID)
	return nil
}

func (f *fakeControl) PutTregConfig(ctx context.Context, c store.TregConfig) error {
	if c.CreatedAt.IsZero() {
		c.CreatedAt = f.now()
	}
	c.UpdatedAt = f.now()
	f.tregConfigs[c.OrgID] = c
	return nil
}

func (f *fakeControl) GetTregConfig(ctx context.Context, orgID types.ID) (store.TregConfig, error) {
	c, ok := f.tregConfigs[orgID]
	if !ok {
		return store.TregConfig{}, errFakeNotFound
	}
	return c, nil
}

func (f *fakeControl) DeleteTregConfig(ctx context.Context, orgID types.ID) error {
	if _, ok := f.tregConfigs[orgID]; !ok {
		return errFakeNotFound
	}
	delete(f.tregConfigs, orgID)
	return nil
}

// --- fake org UpdateCase ---

func (o *fakeOrg) UpdateCase(ctx context.Context, c types.Case) (types.Case, error) {
	if _, ok := o.cases[c.ID]; !ok {
		return types.Case{}, errFakeNotFound
	}
	o.cases[c.ID] = c
	return c, nil
}

// --- P2 fakes ---

type fakeDocgen struct {
	outDir      string
	repoFor     func(types.ID) *fakeOrg
	known       bool
	deadline    time.Time
	generateErr error
	bundleErr   error
}

func (d *fakeDocgen) Generate(ctx context.Context, caseID types.ID, kind string, approvalID types.ID, actor string) (types.LegalDoc, error) {
	if d.generateErr != nil {
		return types.LegalDoc{}, d.generateErr
	}
	if err := os.MkdirAll(d.outDir, 0o755); err != nil {
		return types.LegalDoc{}, err
	}
	path := filepath.Join(d.outDir, string(caseID)+"-"+kind+".md")
	content := []byte("# " + kind + " for " + string(caseID) + "\n")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return types.LegalDoc{}, err
	}
	sum := sha256.Sum256(content)
	doc := types.LegalDoc{
		ID:           types.NewID("doc"),
		CaseID:       caseID,
		PackID:       "us",
		Kind:         kind,
		TemplateID:   "us/" + kind,
		RenderedPath: path,
		SHA256:       hex.EncodeToString(sum[:]),
		ApprovalID:   approvalID,
		CreatedAt:    time.Now().UTC(),
	}
	if orgID, ok := OrgIDFromContext(ctx); ok && d.repoFor != nil {
		if repo := d.repoFor(orgID); repo != nil {
			stored, err := repo.CreateLegalDoc(ctx, doc)
			if err != nil {
				return types.LegalDoc{}, err
			}
			if stored.ID != "" {
				doc.ID = stored.ID
			}
		}
	}
	return doc, nil
}

func (d *fakeDocgen) Bundle(ctx context.Context, caseID types.ID) (types.EvidenceBundle, error) {
	if d.bundleErr != nil {
		return types.EvidenceBundle{}, d.bundleErr
	}
	if err := os.MkdirAll(d.outDir, 0o755); err != nil {
		return types.EvidenceBundle{}, err
	}
	path := filepath.Join(d.outDir, string(caseID)+".zip")
	if err := os.WriteFile(path, []byte("bundle"), 0o644); err != nil {
		return types.EvidenceBundle{}, err
	}
	b := types.EvidenceBundle{
		ID:        types.NewID("bun"),
		CaseID:    caseID,
		Path:      path,
		SHA256:    "deadbeef",
		CreatedAt: time.Now().UTC(),
	}
	if orgID, ok := OrgIDFromContext(ctx); ok && d.repoFor != nil {
		if repo := d.repoFor(orgID); repo != nil {
			stored, err := repo.CreateBundle(ctx, b)
			if err != nil {
				return types.EvidenceBundle{}, err
			}
			if stored.ID != "" {
				b.ID = stored.ID
			}
		}
	}
	return b, nil
}

func (d *fakeDocgen) LimitationDeadline(inv types.Invoice, debtor types.Debtor) (time.Time, bool) {
	return d.deadline, d.known
}

type agentCall struct {
	CaseID  types.ID
	Trigger agent.Trigger
}

type fakeAgent struct {
	calls  []agentCall
	result agent.RunResult
	err    error
}

func (a *fakeAgent) Run(ctx context.Context, caseID types.ID, trigger agent.Trigger) (agent.RunResult, error) {
	a.calls = append(a.calls, agentCall{CaseID: caseID, Trigger: trigger})
	if a.err != nil {
		return agent.RunResult{}, a.err
	}
	return a.result, nil
}

type fakeDiscovery struct{}

func (fakeDiscovery) Discover(ctx context.Context, caseID types.ID) error { return nil }

type fakeGateway struct {
	name       string
	cfg        providers.Config
	readyErr   error
	readyCalls int
}

func (g *fakeGateway) Name() string { return g.name }
func (g *fakeGateway) Ready(ctx context.Context) error {
	g.readyCalls++
	return g.readyErr
}
func (g *fakeGateway) Complete(ctx context.Context, req providers.Request) (providers.Response, error) {
	return providers.Response{}, nil
}

type fakeProviderFactory struct {
	lastCfg  providers.Config
	gw       *fakeGateway
	buildErr error
	readyErr error
}

func (f *fakeProviderFactory) build(cfg providers.Config) (providers.Gateway, error) {
	f.lastCfg = cfg
	if f.buildErr != nil {
		return nil, f.buildErr
	}
	gw := &fakeGateway{name: cfg.Kind, cfg: cfg, readyErr: f.readyErr}
	f.gw = gw
	return gw, nil
}

// --- harness ---

type p2Env struct {
	*testEnv
	sealer    *secrets.Sealer
	agent     *fakeAgent
	docgen    *fakeDocgen
	discovery fakeDiscovery
	factory   *fakeProviderFactory
	outDir    string
}

func newP2Env(t *testing.T) *p2Env {
	t.Helper()
	fc := newFakeControl()
	var logBuf bytes.Buffer
	eng := newFakeEngine()
	sealer, err := secrets.New(bytes.Repeat([]byte{0x42}, 32))
	if err != nil {
		t.Fatalf("sealer: %v", err)
	}
	outDir := t.TempDir()
	ag := &fakeAgent{result: agent.RunResult{Outcome: "sent", CaseState: types.StateInContact, ModelCalls: 1, Detail: "ok"}}
	dg := &fakeDocgen{outDir: outDir}
	dg.repoFor = func(id types.ID) *fakeOrg { return fc.repos[id] }
	fac := &fakeProviderFactory{}
	h, err := NewWithDeps(Config{
		DevMode:         true,
		UIDir:           t.TempDir(),
		LogWriter:       &logBuf,
		Now:             fc.now,
		Engine:          eng,
		Agent:           ag,
		Docgen:          dg,
		Discovery:       fakeDiscovery{},
		Sealer:          sealer,
		OutDir:          outDir,
		ProviderFactory: fac.build,
	}, fc, fc)
	if err != nil {
		t.Fatalf("NewWithDeps: %v", err)
	}
	return &p2Env{
		testEnv: &testEnv{t: t, fc: fc, h: h, log: &logBuf, eng: eng},
		sealer:  sealer,
		agent:   ag,
		docgen:  dg,
		factory: fac,
		outDir:  outDir,
	}
}

type p2Fixture struct {
	env     *p2Env
	owner   types.User
	org     types.Org
	cookie  *http.Cookie
	base    string
	debtor  string
	invoice string
	c       string
	repo    *fakeOrg
}

func newP2Fixture(t *testing.T) *p2Fixture {
	t.Helper()
	e := newP2Env(t)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)

	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "Debtor Co"}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create debtor = %d body %s", rec.Code, rec.Body.String())
	}
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 10000, "due_date": "2026-01-01",
	}, cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invoice = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	invID := body["invoice"].(map[string]any)["id"].(string)
	caseID := body["case"].(map[string]any)["id"].(string)
	repo, ok := e.fc.repos[org.ID]
	if !ok {
		t.Fatalf("missing fake repo for org %s", org.ID)
	}
	return &p2Fixture{
		env: e, owner: owner, org: org, cookie: cookie, base: base,
		debtor: debtorID, invoice: invID, c: caseID, repo: repo,
	}
}

// --- tests ---

func TestMandatePutValidationAndGet(t *testing.T) {
	f := newP2Fixture(t)

	rec := f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/mandate", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get mandate = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["mandate"] != nil {
		t.Fatalf("initial mandate = %v, want nil", body["mandate"])
	}
	if hist, ok := body["history"].([]any); !ok || len(hist) != 0 {
		t.Fatalf("history = %v, want []", body["history"])
	}

	for _, bad := range []map[string]any{
		{"floor_cents": -1},
		{"max_installments": -2},
		{"floor_cents": 20000},
		{"floor_cents": 100, "expires_at": "2020-01-01T00:00:00Z"},
		{"floor_cents": 100, "expires_at": "not-a-date"},
	} {
		rec = f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/mandate", bad, f.cookie, "")
		if code := wantError(t, rec, http.StatusBadRequest); code == "" {
			t.Fatal("missing error code")
		}
	}

	rec = f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/mandate", map[string]any{
		"floor_cents": 6000, "currency": "usd", "max_installments": 3,
		"max_term_days": 60, "max_discount_bps": 2000, "allow_late_fee_waiver": true,
		"expires_at": "2027-01-01T00:00:00Z",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("put mandate = %d body %s", rec.Code, rec.Body.String())
	}
	mandate := decodeBody(t, rec)["mandate"].(map[string]any)
	id, _ := mandate["id"].(string)
	if id == "" || mandate["currency"] != "USD" || mandate["floor_cents"].(float64) != 6000 {
		t.Fatalf("mandate = %v", mandate)
	}
	if mandate["created_by"] != "human:"+string(f.owner.ID) {
		t.Fatalf("created_by = %v", mandate["created_by"])
	}
	if mandate["version"].(float64) != 1 {
		t.Fatalf("version = %v", mandate["version"])
	}

	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/mandate", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get mandate after put = %d body %s", rec.Code, rec.Body.String())
	}
	body = decodeBody(t, rec)
	got := body["mandate"].(map[string]any)
	if got["id"] != id || got["floor_cents"].(float64) != 6000 {
		t.Fatalf("current mandate = %v", got)
	}
	if hist := body["history"].([]any); len(hist) != 1 {
		t.Fatalf("history len = %d", len(hist))
	}
}

func TestSettlementWithinMandateAndBelowFloor(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/mandate", map[string]any{
		"floor_cents": 6000, "max_installments": 3, "max_term_days": 60,
		"expires_at": "2027-01-01T00:00:00Z",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("put mandate = %d body %s", rec.Code, rec.Body.String())
	}

	// Within mandate: no approval.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/settlements", map[string]any{
		"kind": "lump", "total_cents": 9000, "note": "wire transfer",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create settlement = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	set := body["settlement"].(map[string]any)
	if set["state"] != "proposed" || set["total_cents"].(float64) != 9000 || set["written_off_cents"].(float64) != 1000 {
		t.Fatalf("settlement = %v", set)
	}
	check := body["check"].(map[string]any)
	if check["allowed"] != true {
		t.Fatalf("check = %v", check)
	}
	if _, ok := body["approval_id"]; ok {
		t.Fatalf("unexpected approval_id for within-mandate settlement: %v", body["approval_id"])
	}
	if len(f.repo.approvals) != 0 {
		t.Fatalf("approvals = %d, want 0", len(f.repo.approvals))
	}

	// Below floor: approval created and idempotency key set.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/settlements", map[string]any{
		"kind": "lump", "total_cents": 4000,
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create below-floor settlement = %d body %s", rec.Code, rec.Body.String())
	}
	body = decodeBody(t, rec)
	check = body["check"].(map[string]any)
	if check["allowed"] != false {
		t.Fatalf("below-floor check = %v", check)
	}
	approvalID, _ := body["approval_id"].(string)
	if approvalID == "" {
		t.Fatalf("missing approval_id: %s", rec.Body.String())
	}
	appr, err := f.repo.GetApproval(context.Background(), types.ID(approvalID))
	if err != nil {
		t.Fatalf("approval not stored: %v", err)
	}
	if appr.Kind != "settlement_outside_mandate" || appr.State != "pending" {
		t.Fatalf("approval = %+v", appr)
	}
	settID := body["settlement"].(map[string]any)["id"].(string)
	if appr.IdempotencyKey != "settlement:"+settID {
		t.Fatalf("idempotency key = %q", appr.IdempotencyKey)
	}
	var payload map[string]any
	if err := json.Unmarshal(appr.Payload, &payload); err != nil {
		t.Fatalf("approval payload: %v", err)
	}
	if _, ok := payload["proposal"]; !ok {
		t.Fatalf("payload missing proposal: %s", appr.Payload)
	}
	if _, ok := payload["reasons"]; !ok {
		t.Fatalf("payload missing reasons: %s", appr.Payload)
	}

	rec = f.env.do(http.MethodGet, f.base+"/approvals/"+approvalID, nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get approval = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["approval"].(map[string]any)["id"] != approvalID {
		t.Fatalf("approval response = %s", rec.Body.String())
	}
}

func TestSettlementAcceptCreatesInstallmentsAndVoid(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/mandate", map[string]any{
		"floor_cents": 0, "max_installments": 3, "max_term_days": 90,
		"expires_at": "2027-01-01T00:00:00Z",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("put mandate = %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/settlements", map[string]any{
		"kind": "installments", "total_cents": 3000,
		"installments": []map[string]any{
			{"amount_cents": 1000, "due_date": "2027-01-15"},
			{"amount_cents": 1000, "due_date": "2027-02-15"},
			{"amount_cents": 1000, "due_date": "2027-03-15"},
		},
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create settlement = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["check"].(map[string]any)["allowed"] != true {
		t.Fatalf("check = %v", body["check"])
	}
	settID := body["settlement"].(map[string]any)["id"].(string)

	rec = f.env.do(http.MethodPost, f.base+"/settlements/"+settID+"/accept", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("accept = %d body %s", rec.Code, rec.Body.String())
	}
	body = decodeBody(t, rec)
	accepted := body["settlement"].(map[string]any)
	if accepted["state"] != "agreed" || accepted["agreed_at"] == nil {
		t.Fatalf("accepted settlement = %v", accepted)
	}
	insts := body["installments"].([]any)
	if len(insts) != 3 {
		t.Fatalf("installments len = %d", len(insts))
	}
	for i, raw := range insts {
		in := raw.(map[string]any)
		if in["seq"].(float64) != float64(i+1) || in["amount_cents"].(float64) != 1000 || in["state"] != "due" {
			t.Fatalf("installment %d = %v", i, in)
		}
		if in["settlement_id"] != settID {
			t.Fatalf("installment %d settlement_id = %v", i, in["settlement_id"])
		}
	}
	stored, _ := f.repo.ListInstallments(context.Background(), types.ID(settID))
	if len(stored) != 3 {
		t.Fatalf("stored installments = %d", len(stored))
	}

	// Create and void another settlement.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/settlements", map[string]any{
		"kind": "lump", "total_cents": 5000,
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create second settlement = %d body %s", rec.Code, rec.Body.String())
	}
	sett2 := decodeBody(t, rec)["settlement"].(map[string]any)["id"].(string)
	rec = f.env.do(http.MethodPost, f.base+"/settlements/"+sett2+"/void", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("void = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["settlement"].(map[string]any)["state"] != "voided" {
		t.Fatalf("void response = %s", rec.Body.String())
	}
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/settlements", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list settlements = %d body %s", rec.Code, rec.Body.String())
	}
	if list := decodeBody(t, rec)["settlements"].([]any); len(list) != 2 {
		t.Fatalf("settlements len = %d", len(list))
	}
}

func TestDisputesCreateResolve(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/disputes", map[string]any{
		"reason": "not my invoice", "claimed_cents": 5000,
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create dispute = %d body %s", rec.Code, rec.Body.String())
	}
	disp := decodeBody(t, rec)["dispute"].(map[string]any)
	id, _ := disp["id"].(string)
	if id == "" || disp["state"] != "open" || disp["reason"] != "not my invoice" || disp["claimed_cents"].(float64) != 5000 {
		t.Fatalf("dispute = %v", disp)
	}
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/disputes", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list disputes = %d body %s", rec.Code, rec.Body.String())
	}
	if list := decodeBody(t, rec)["disputes"].([]any); len(list) != 1 {
		t.Fatalf("disputes = %v", list)
	}
	rec = f.env.do(http.MethodPost, f.base+"/disputes/"+id+"/resolve", map[string]any{
		"outcome": "creditor", "note": "sent signed invoice",
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve dispute = %d body %s", rec.Code, rec.Body.String())
	}
	resolved := decodeBody(t, rec)["dispute"].(map[string]any)
	if resolved["state"] != "resolved_creditor" || resolved["closed_at"] == nil {
		t.Fatalf("resolved dispute = %v", resolved)
	}
	rec = f.env.do(http.MethodPost, f.base+"/disputes/"+id+"/resolve", map[string]any{"outcome": "bogus"}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_outcome" {
		t.Fatalf("bad outcome code = %q", code)
	}
	// conceded and escalated map to their states.
	for _, tc := range []struct{ outcome, state string }{
		{"conceded", "conceded"},
		{"escalated", "escalated"},
	} {
		rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/disputes", map[string]any{
			"reason": "r", "claimed_cents": 100,
		}, f.cookie, "")
		if rec.Code != http.StatusCreated {
			t.Fatalf("create dispute = %d body %s", rec.Code, rec.Body.String())
		}
		did := decodeBody(t, rec)["dispute"].(map[string]any)["id"].(string)
		rec = f.env.do(http.MethodPost, f.base+"/disputes/"+did+"/resolve", map[string]any{"outcome": tc.outcome}, f.cookie, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("resolve %s = %d body %s", tc.outcome, rec.Code, rec.Body.String())
		}
		if got := decodeBody(t, rec)["dispute"].(map[string]any)["state"]; got != tc.state {
			t.Fatalf("outcome %s state = %v, want %s", tc.outcome, got, tc.state)
		}
	}
}

func TestLegalDocsGenerateApprovalDownloadBundleLimitation(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/legal-docs", map[string]any{"kind": "demand_letter"}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("generate legal doc = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	doc := body["legal_doc"].(map[string]any)
	docID, _ := doc["id"].(string)
	if docID == "" || doc["kind"] != "demand_letter" || doc["case_id"] != f.c {
		t.Fatalf("legal_doc = %v", doc)
	}
	rendered := doc["rendered_path"].(string)
	if !strings.HasPrefix(rendered, f.env.outDir) {
		t.Fatalf("rendered_path %q not under %q", rendered, f.env.outDir)
	}
	approvalID, _ := body["approval_id"].(string)
	if approvalID == "" {
		t.Fatalf("missing approval_id: %s", rec.Body.String())
	}
	appr, err := f.repo.GetApproval(context.Background(), types.ID(approvalID))
	if err != nil {
		t.Fatalf("get approval: %v", err)
	}
	if appr.Kind != "legal_doc_send" || appr.State != "pending" {
		t.Fatalf("approval = %+v", appr)
	}
	var payload map[string]any
	if err := json.Unmarshal(appr.Payload, &payload); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if payload["doc_id"] != docID || payload["kind"] != "demand_letter" || payload["case_id"] != f.c {
		t.Fatalf("approval payload = %v", payload)
	}

	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/legal-docs", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list legal docs = %d body %s", rec.Code, rec.Body.String())
	}
	if list := decodeBody(t, rec)["legal_docs"].([]any); len(list) != 1 {
		t.Fatalf("legal_docs = %v", list)
	}

	rec = f.env.do(http.MethodGet, f.base+"/legal-docs/"+docID+"/download", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("download = %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("content-type = %q", ct)
	}
	wantBody, _ := os.ReadFile(rendered)
	if rec.Body.String() != string(wantBody) {
		t.Fatalf("download body = %q, want %q", rec.Body.String(), wantBody)
	}

	// Outside OutDir is refused.
	outsideDir := t.TempDir()
	outsidePath := filepath.Join(outsideDir, "escape.md")
	if err := os.WriteFile(outsidePath, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = f.repo.CreateLegalDoc(context.Background(), types.LegalDoc{
		ID: "doc_outside", CaseID: types.ID(f.c), Kind: "demand_letter", RenderedPath: outsidePath,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = f.env.do(http.MethodGet, f.base+"/legal-docs/doc_outside/download", nil, f.cookie, "")
	if code := wantError(t, rec, http.StatusForbidden); code != "forbidden_path" {
		t.Fatalf("outside path code = %q", code)
	}

	// Missing file under OutDir is 404.
	_, err = f.repo.CreateLegalDoc(context.Background(), types.LegalDoc{
		ID: "doc_missing", CaseID: types.ID(f.c), Kind: "demand_letter",
		RenderedPath: filepath.Join(f.env.outDir, "missing.md"),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = f.env.do(http.MethodGet, f.base+"/legal-docs/doc_missing/download", nil, f.cookie, "")
	wantError(t, rec, http.StatusNotFound)

	// Bundle.
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/bundle", nil, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("bundle = %d body %s", rec.Code, rec.Body.String())
	}
	bundle := decodeBody(t, rec)["bundle"].(map[string]any)
	if bundle["case_id"] != f.c || bundle["id"] == "" {
		t.Fatalf("bundle = %v", bundle)
	}

	// Limitation.
	f.env.docgen.known = true
	deadline := time.Date(2030, 5, 1, 0, 0, 0, 0, time.UTC)
	f.env.docgen.deadline = deadline
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/limitation", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("limitation = %d body %s", rec.Code, rec.Body.String())
	}
	lim := decodeBody(t, rec)
	if lim["known"] != true || lim["deadline"] != "2030-05-01" {
		t.Fatalf("limitation = %v", lim)
	}
	f.env.docgen.known = false
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/limitation", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("limitation unknown = %d body %s", rec.Code, rec.Body.String())
	}
	lim = decodeBody(t, rec)
	if lim["known"] != false {
		t.Fatalf("unknown limitation = %v", lim)
	}
	if _, ok := lim["deadline"]; ok {
		t.Fatalf("unknown limitation should omit deadline: %v", lim)
	}
}

func TestProvidersLifecycleAndSealing(t *testing.T) {
	f := newP2Fixture(t)
	const plainKey = "sk-live-very-secret-key"

	rec := f.env.do(http.MethodPut, f.base+"/providers/main", map[string]any{
		"kind": "openai", "base_url": "https://api.example.com/v1", "model": "gpt-test",
		"api_key": plainKey, "enabled": true, "tos_ack": true,
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put provider = %d body %s", rec.Code, rec.Body.String())
	}
	stored, err := f.env.fc.GetProviderConfig(context.Background(), f.org.ID, "main")
	if err != nil {
		t.Fatalf("get stored provider: %v", err)
	}
	if len(stored.Secret) == 0 {
		t.Fatal("stored secret is empty")
	}
	if bytes.Equal(stored.Secret, []byte(plainKey)) || bytes.Contains(stored.Secret, []byte(plainKey)) {
		t.Fatalf("stored secret contains plaintext: %q", stored.Secret)
	}
	decrypted, err := f.env.sealer.Open(string(f.org.ID), stored.Secret)
	if err != nil {
		t.Fatalf("decrypt stored secret: %v", err)
	}
	if string(decrypted) != plainKey {
		t.Fatalf("decrypted = %q, want %q", decrypted, plainKey)
	}
	if _, err := f.env.sealer.Open("other-org", stored.Secret); err == nil {
		t.Fatal("secret opened with wrong org binding")
	}

	rec = f.env.do(http.MethodGet, f.base+"/providers", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list providers = %d body %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), plainKey) {
		t.Fatalf("GET providers leaked secret: %s", rec.Body.String())
	}
	list := decodeBody(t, rec)["providers"].([]any)
	if len(list) != 1 {
		t.Fatalf("providers = %v", list)
	}
	pv := list[0].(map[string]any)
	for _, k := range []string{"provider", "kind", "base_url", "model", "enabled", "tos_ack_version", "has_secret", "updated_at"} {
		if _, ok := pv[k]; !ok {
			t.Fatalf("provider view missing %q: %v", k, pv)
		}
	}
	if pv["provider"] != "main" || pv["has_secret"] != true || pv["enabled"] != true {
		t.Fatalf("provider view = %v", pv)
	}
	if _, ok := pv["api_key"]; ok {
		t.Fatalf("provider view contains api_key: %v", pv)
	}
	if _, ok := pv["secret"]; ok {
		t.Fatalf("provider view contains secret: %v", pv)
	}

	// OAuth kinds require tos_ack.
	for _, kind := range []string{"codex_oauth", "claude_oauth"} {
		rec = f.env.do(http.MethodPut, f.base+"/providers/oauth-"+kind, map[string]any{
			"kind": kind, "base_url": "https://api.example.com", "enabled": true,
		}, f.cookie, "")
		if code := wantError(t, rec, http.StatusBadRequest); code != "tos_ack_required" {
			t.Fatalf("%s tos_ack code = %q", kind, code)
		}
	}
	rec = f.env.do(http.MethodPut, f.base+"/providers/oauth-ok", map[string]any{
		"kind": "codex_oauth", "base_url": "https://api.example.com", "enabled": true,
		"tos_ack": true, "api_key": "oauth-token",
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("oauth provider with tos_ack = %d body %s", rec.Code, rec.Body.String())
	}

	// Test endpoint builds from stored config and calls the injected gateway.
	rec = f.env.do(http.MethodPost, f.base+"/providers/main/test", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("test provider = %d body %s", rec.Code, rec.Body.String())
	}
	resp := decodeBody(t, rec)
	if resp["ready"] != true {
		t.Fatalf("provider test response = %v", resp)
	}
	if f.env.factory.gw == nil || f.env.factory.gw.readyCalls != 1 {
		t.Fatalf("fake gateway not used: %+v", f.env.factory.gw)
	}
	if f.env.factory.lastCfg.APIKey != plainKey || f.env.factory.lastCfg.Kind != "openai" {
		t.Fatalf("gateway config = %+v", f.env.factory.lastCfg)
	}
	f.env.factory.readyErr = errors.New("bad key")
	rec = f.env.do(http.MethodPost, f.base+"/providers/main/test", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("test provider failure = %d body %s", rec.Code, rec.Body.String())
	}
	resp = decodeBody(t, rec)
	if resp["ready"] != false || !strings.Contains(resp["error"].(string), "bad key") {
		t.Fatalf("provider test failure response = %v", resp)
	}

	// Delete returns 204.
	rec = f.env.do(http.MethodDelete, f.base+"/providers/main", nil, f.cookie, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete provider = %d body %s", rec.Code, rec.Body.String())
	}
	if _, err := f.env.fc.GetProviderConfig(context.Background(), f.org.ID, "main"); !isNotFound(err) {
		t.Fatalf("provider still stored or unexpected err: %v", err)
	}

	rec = f.env.do(http.MethodGet, f.base+"/providers/notice", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("notice = %d body %s", rec.Code, rec.Body.String())
	}
	warning, _ := decodeBody(t, rec)["subscription_oauth_warning"].(string)
	if warning == "" || !strings.Contains(strings.ToLower(warning), "opt-in") || !strings.Contains(strings.ToLower(warning), "terms") {
		t.Fatalf("notice = %q", warning)
	}
}

func TestMailConfigNoSecretLeakAndTest(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodGet, f.base+"/mail", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get mail initial = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["mail"] != nil {
		t.Fatalf("initial mail = %s", rec.Body.String())
	}
	rec = f.env.do(http.MethodPost, f.base+"/mail/test", nil, f.cookie, "")
	wantError(t, rec, http.StatusNotFound)

	const secretPW = "smtp-secret-pw"
	rec = f.env.do(http.MethodPut, f.base+"/mail", map[string]any{
		"kind":    "smtp",
		"address": "billing@acme.test",
		"secret": map[string]any{
			"host": "smtp.example.com", "port": 587, "username": "u", "password": secretPW,
		},
		"meta": map[string]any{"from_name": "Acme"},
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put mail = %d body %s", rec.Code, rec.Body.String())
	}
	stored, err := f.env.fc.GetMailConfig(context.Background(), f.org.ID)
	if err != nil {
		t.Fatalf("stored mail: %v", err)
	}
	if bytes.Contains(stored.Secret, []byte(secretPW)) || bytes.Contains(stored.Secret, []byte("smtp.example.com")) {
		t.Fatalf("stored mail secret is not sealed: %q", stored.Secret)
	}
	pt, err := f.env.sealer.Open(string(f.org.ID), stored.Secret)
	if err != nil {
		t.Fatalf("open mail secret: %v", err)
	}
	if !bytes.Contains(pt, []byte(secretPW)) {
		t.Fatalf("decrypted mail secret = %s", pt)
	}

	rec = f.env.do(http.MethodGet, f.base+"/mail", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get mail = %d body %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secretPW) {
		t.Fatalf("GET mail leaked secret: %s", rec.Body.String())
	}
	mv := decodeBody(t, rec)["mail"].(map[string]any)
	for _, k := range []string{"kind", "address", "meta", "has_secret"} {
		if _, ok := mv[k]; !ok {
			t.Fatalf("mail view missing %q: %v", k, mv)
		}
	}
	if mv["kind"] != "smtp" || mv["address"] != "billing@acme.test" || mv["has_secret"] != true {
		t.Fatalf("mail view = %v", mv)
	}
	if _, ok := mv["secret"]; ok {
		t.Fatalf("mail view contains secret: %v", mv)
	}

	rec = f.env.do(http.MethodPost, f.base+"/mail/test", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mail test = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["ok"] != true {
		t.Fatalf("mail test valid = %s", rec.Body.String())
	}

	// Invalid SMTP config reports ok=false and an error.
	rec = f.env.do(http.MethodPut, f.base+"/mail", map[string]any{
		"kind": "smtp", "address": "billing@acme.test", "secret": map[string]any{"host": ""},
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put invalid mail = %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.env.do(http.MethodPost, f.base+"/mail/test", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mail test invalid = %d body %s", rec.Code, rec.Body.String())
	}
	resp := decodeBody(t, rec)
	if resp["ok"] != false || resp["error"] == "" {
		t.Fatalf("mail test invalid response = %v", resp)
	}

	rec = f.env.do(http.MethodDelete, f.base+"/mail", nil, f.cookie, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete mail = %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.env.do(http.MethodGet, f.base+"/mail", nil, f.cookie, "")
	if decodeBody(t, rec)["mail"] != nil {
		t.Fatalf("mail after delete = %s", rec.Body.String())
	}
}

func TestDiscoveryConfig(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodGet, f.base+"/discovery", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get discovery initial = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["treg"] != nil {
		t.Fatalf("initial treg = %s", rec.Body.String())
	}
	const token = "treg-secret-token"
	rec = f.env.do(http.MethodPut, f.base+"/discovery", map[string]any{
		"mode": "own_token", "token": token,
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put discovery = %d body %s", rec.Code, rec.Body.String())
	}
	stored, err := f.env.fc.GetTregConfig(context.Background(), f.org.ID)
	if err != nil {
		t.Fatalf("stored treg: %v", err)
	}
	if bytes.Contains(stored.Secret, []byte(token)) {
		t.Fatalf("stored treg secret is plaintext: %q", stored.Secret)
	}
	pt, err := f.env.sealer.Open(string(f.org.ID), stored.Secret)
	if err != nil || string(pt) != token {
		t.Fatalf("decrypt treg secret = %q, err %v", pt, err)
	}
	rec = f.env.do(http.MethodGet, f.base+"/discovery", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get discovery = %d body %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), token) {
		t.Fatalf("GET discovery leaked token: %s", rec.Body.String())
	}
	tr := decodeBody(t, rec)["treg"].(map[string]any)
	if tr["mode"] != "own_token" || tr["has_secret"] != true {
		t.Fatalf("treg view = %v", tr)
	}
	rec = f.env.do(http.MethodPut, f.base+"/discovery", map[string]any{"mode": "bogus"}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_mode" {
		t.Fatalf("invalid mode code = %q", code)
	}
}

func TestDNCCreateList(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodPost, f.base+"/dnc", map[string]any{
		"scope": "email", "value_norm": "person@example.com", "reason": "opt_out",
	}, f.cookie, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create dnc = %d body %s", rec.Code, rec.Body.String())
	}
	entry := decodeBody(t, rec)["entry"].(map[string]any)
	if entry["id"] == "" || entry["scope"] != "email" || entry["value_norm"] != "person@example.com" || entry["reason"] != "opt_out" {
		t.Fatalf("entry = %v", entry)
	}
	rec = f.env.do(http.MethodGet, f.base+"/dnc", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list dnc = %d body %s", rec.Code, rec.Body.String())
	}
	entries := decodeBody(t, rec)["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["value_norm"] != "person@example.com" {
		t.Fatalf("entries = %v", entries)
	}
	rec = f.env.do(http.MethodPost, f.base+"/dnc", map[string]any{
		"scope": "fax", "value_norm": "x", "reason": "opt_out",
	}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_scope" {
		t.Fatalf("invalid scope code = %q", code)
	}
}

func TestAgentRunsAndManualRun(t *testing.T) {
	f := newP2Fixture(t)
	ctx := context.Background()
	if _, err := f.repo.CreateAgentRun(ctx, types.AgentRun{
		CaseID: types.ID(f.c), Trigger: "scheduler", Outcome: "sent", ModelCalls: 2, CostMicro: 123,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.RecordLLMCall(ctx, types.LLMCall{
		CaseID: types.ID(f.c), Task: "plan_next_action", Provider: "openai", Model: "gpt", CostMicro: 10,
	}); err != nil {
		t.Fatal(err)
	}
	rec := f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/agent-runs", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("agent-runs = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	runs := body["runs"].([]any)
	calls := body["llm_calls"].([]any)
	if len(runs) != 1 || len(calls) != 1 {
		t.Fatalf("agent-runs body = %v", body)
	}
	if runs[0].(map[string]any)["outcome"] != "sent" || calls[0].(map[string]any)["task"] != "plan_next_action" {
		t.Fatalf("runs/calls = %v / %v", runs, calls)
	}

	f.env.agent.result = agent.RunResult{Outcome: "approval_requested", CaseState: types.StateNegotiating, ModelCalls: 1}
	rec = f.env.do(http.MethodPost, f.base+"/cases/"+f.c+"/agent", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("run agent = %d body %s", rec.Code, rec.Body.String())
	}
	res := decodeBody(t, rec)["result"].(map[string]any)
	if res["outcome"] != "approval_requested" || res["case_state"] != "negotiating" {
		t.Fatalf("result = %v", res)
	}
	if len(f.env.agent.calls) != 1 {
		t.Fatalf("agent calls = %d", len(f.env.agent.calls))
	}
	if call := f.env.agent.calls[0]; call.CaseID != types.ID(f.c) || call.Trigger != agent.TriggerManual {
		t.Fatalf("agent call = %+v", call)
	}
}

func TestAutonomyPutAndViewerForbidden(t *testing.T) {
	f := newP2Fixture(t)
	rec := f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/autonomy", map[string]any{
		"autonomy": "draft_only",
	}, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("put autonomy = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["case"].(map[string]any)["autonomy"] != "draft_only" {
		t.Fatalf("autonomy response = %s", rec.Body.String())
	}
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c, nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get case = %d body %s", rec.Code, rec.Body.String())
	}
	if decodeBody(t, rec)["case"].(map[string]any)["autonomy"] != "draft_only" {
		t.Fatalf("case autonomy not persisted: %s", rec.Body.String())
	}
	rec = f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/autonomy", map[string]any{
		"autonomy": "yolo",
	}, f.cookie, "")
	if code := wantError(t, rec, http.StatusBadRequest); code != "invalid_autonomy" {
		t.Fatalf("invalid autonomy code = %q", code)
	}

	// Viewer is read-only.
	viewer := f.env.seedUser("viewer@example.com")
	if err := f.env.fc.AddMembership(context.Background(), f.org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	viewerCookie := f.env.login("viewer@example.com")
	rec = f.env.do(http.MethodGet, f.base+"/cases/"+f.c+"/mandate", nil, viewerCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer get mandate = %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/mandate", map[string]any{"floor_cents": 100}, viewerCookie, "")
	if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
		t.Fatalf("viewer put mandate code = %q", code)
	}
	rec = f.env.do(http.MethodPut, f.base+"/cases/"+f.c+"/autonomy", map[string]any{"autonomy": "draft_only"}, viewerCookie, "")
	if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
		t.Fatalf("viewer put autonomy code = %q", code)
	}
	rec = f.env.do(http.MethodGet, f.base+"/providers", nil, viewerCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer get providers = %d body %s", rec.Code, rec.Body.String())
	}
}

func TestUnknownOrg404P2(t *testing.T) {
	f := newP2Fixture(t)
	base := "/api/orgs/org_missing"
	reqs := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, base + "/cases/" + f.c + "/mandate", nil},
		{http.MethodPut, base + "/cases/" + f.c + "/mandate", map[string]any{"floor_cents": 0}},
		{http.MethodGet, base + "/providers", nil},
		{http.MethodGet, base + "/mail", nil},
		{http.MethodGet, base + "/discovery", nil},
		{http.MethodGet, base + "/dnc", nil},
		{http.MethodPost, base + "/cases/" + f.c + "/legal-docs", map[string]any{"kind": "demand_letter"}},
		{http.MethodGet, base + "/cases/" + f.c + "/agent-runs", nil},
	}
	for _, rq := range reqs {
		rec := f.env.do(rq.method, rq.path, rq.body, f.cookie, "")
		wantError(t, rec, http.StatusNotFound)
	}
}

func TestNilServicesReturn503Unavailable(t *testing.T) {
	e := newTestEnv(t, true)
	owner := e.seedUser("owner@example.com")
	org := e.seedOrg("Acme", owner)
	cookie := e.login("owner@example.com")
	base := "/api/orgs/" + string(org.ID)
	rec := e.do(http.MethodPost, base+"/debtors", map[string]any{"kind": "business", "name": "D"}, cookie, "")
	debtorID := decodeBody(t, rec)["debtor"].(map[string]any)["id"].(string)
	rec = e.do(http.MethodPost, base+"/invoices", map[string]any{
		"number": "INV-1", "debtor_id": debtorID, "amount_cents": 1000, "due_date": "2026-01-01",
	}, cookie, "")
	caseID := decodeBody(t, rec)["case"].(map[string]any)["id"].(string)

	reqs := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, base + "/cases/" + caseID + "/agent", nil},
		{http.MethodPost, base + "/cases/" + caseID + "/legal-docs", map[string]any{"kind": "demand_letter"}},
		{http.MethodPost, base + "/cases/" + caseID + "/bundle", nil},
		{http.MethodGet, base + "/cases/" + caseID + "/limitation", nil},
		{http.MethodPut, base + "/providers/main", map[string]any{"kind": "openai", "tos_ack": true}},
		{http.MethodPut, base + "/mail", map[string]any{"kind": "smtp", "address": "a@b.test"}},
		{http.MethodPut, base + "/discovery", map[string]any{"mode": "own_token"}},
		{http.MethodPost, base + "/providers/main/test", nil},
		{http.MethodPost, base + "/mail/test", nil},
	}
	for _, rq := range reqs {
		rec = e.do(rq.method, rq.path, rq.body, cookie, "")
		if code := wantError(t, rec, http.StatusServiceUnavailable); code != "unavailable" {
			t.Fatalf("%s %s code = %q", rq.method, rq.path, code)
		}
	}
}
