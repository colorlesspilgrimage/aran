package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

var fixedNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func testNow() time.Time { return fixedNow }

type fakeRepo struct {
	store.FullOrg

	mu           sync.Mutex
	cases        map[types.ID]types.Case
	invoices     map[types.ID]types.Invoice
	debtors      map[types.ID]types.Debtor
	contacts     []types.DebtorContact
	budgets      map[string]types.Budget
	cache        map[string]types.LookupCacheEntry
	lookupCalls  []types.LookupCall
	approvals    []types.Approval
	dnc          map[string]types.DNCEntry
	nextContact  int
	nextApproval int
	nextDNC      int
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		cases:    map[types.ID]types.Case{},
		invoices: map[types.ID]types.Invoice{},
		debtors:  map[types.ID]types.Debtor{},
		budgets:  map[string]types.Budget{},
		cache:    map[string]types.LookupCacheEntry{},
		dnc:      map[string]types.DNCEntry{},
	}
}

func budgetKey(scope, ref string) string { return scope + "\x00" + ref }
func dncKey(scope, value string) string {
	return scope + "\x00" + strings.ToLower(strings.TrimSpace(value))
}

func (r *fakeRepo) GetCase(ctx context.Context, id types.ID) (types.Case, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.cases[id]
	if !ok {
		return types.Case{}, fmt.Errorf("%w: case %s", store.ErrNotFound, id)
	}
	return c, nil
}

func (r *fakeRepo) GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	inv, ok := r.invoices[id]
	if !ok {
		return types.Invoice{}, fmt.Errorf("%w: invoice %s", store.ErrNotFound, id)
	}
	return inv, nil
}

func (r *fakeRepo) GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.debtors[id]
	if !ok {
		return types.Debtor{}, fmt.Errorf("%w: debtor %s", store.ErrNotFound, id)
	}
	return d, nil
}

func (r *fakeRepo) ListContacts(ctx context.Context, debtorID types.ID) ([]types.DebtorContact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]types.DebtorContact, 0, len(r.contacts))
	for _, c := range r.contacts {
		if c.DebtorID == debtorID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (r *fakeRepo) CreateContact(ctx context.Context, c types.DebtorContact) (types.DebtorContact, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.contacts {
		existing := r.contacts[i]
		if existing.DebtorID == c.DebtorID && existing.Kind == c.Kind && existing.Value == c.Value {
			existing.Role = c.Role
			existing.Source = c.Source
			existing.Verification = c.Verification
			existing.Confidence = c.Confidence
			if c.VerifiedAt != nil {
				existing.VerifiedAt = c.VerifiedAt
			}
			r.contacts[i] = existing
			return existing, nil
		}
	}
	if c.ID == "" {
		r.nextContact++
		c.ID = types.ID(fmt.Sprintf("ct_%d", r.nextContact))
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = fixedNow
	}
	r.contacts = append(r.contacts, c)
	return c, nil
}

func (r *fakeRepo) GetBudget(ctx context.Context, scope, ref string) (types.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.budgets[budgetKey(scope, ref)]
	if !ok {
		return types.Budget{}, fmt.Errorf("%w: budget %s/%s", store.ErrNotFound, scope, ref)
	}
	return b, nil
}

func (r *fakeRepo) AddBudgetSpend(ctx context.Context, scope, ref string, micro int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := budgetKey(scope, ref)
	b := r.budgets[key]
	b.Scope = scope
	b.Ref = ref
	b.SpentMicro += micro
	r.budgets[key] = b
	return nil
}

func (r *fakeRepo) GetLookupCache(ctx context.Context, inputHash string) (types.LookupCacheEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.cache[inputHash]
	if !ok {
		return types.LookupCacheEntry{}, fmt.Errorf("%w: cache %s", store.ErrNotFound, inputHash)
	}
	return e, nil
}

func (r *fakeRepo) PutLookupCache(ctx context.Context, e types.LookupCacheEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cache[e.InputHash] = e
	return nil
}

func (r *fakeRepo) RecordLookupCall(ctx context.Context, c types.LookupCall) (types.LookupCall, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.ID == "" {
		c.ID = types.NewID("lkp")
	}
	r.lookupCalls = append(r.lookupCalls, c)
	return c, nil
}

func (r *fakeRepo) IsDNC(ctx context.Context, scope, valueNorm string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.dnc[dncKey(scope, valueNorm)]
	return ok, nil
}

func (r *fakeRepo) AddDNC(ctx context.Context, e types.DNCEntry) (types.DNCEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := dncKey(e.Scope, e.ValueNorm)
	if existing, ok := r.dnc[key]; ok {
		if e.Reason != "" {
			existing.Reason = e.Reason
		}
		if e.CaseID != "" {
			existing.CaseID = e.CaseID
		}
		r.dnc[key] = existing
		return existing, nil
	}
	if e.ID == "" {
		r.nextDNC++
		e.ID = types.ID(fmt.Sprintf("dnc_%d", r.nextDNC))
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = fixedNow
	}
	r.dnc[key] = e
	return e, nil
}

func (r *fakeRepo) CreateApproval(ctx context.Context, a types.Approval) (types.Approval, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.ID == "" {
		r.nextApproval++
		a.ID = types.ID(fmt.Sprintf("appr_%d", r.nextApproval))
	}
	if a.State == "" {
		a.State = "pending"
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = fixedNow
	}
	r.approvals = append(r.approvals, a)
	return a, nil
}

func (r *fakeRepo) seedBudget(scope, ref string, limit, spent int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.budgets[budgetKey(scope, ref)] = types.Budget{
		Scope: scope, Ref: ref, LimitMicro: limit, SpentMicro: spent,
	}
}

func (r *fakeRepo) seedDNC(scope, value, reason string, caseID types.ID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dnc[dncKey(scope, value)] = types.DNCEntry{
		ID: types.NewID("dnc"), Scope: scope, ValueNorm: normValue(value),
		Reason: reason, CaseID: caseID, CreatedAt: fixedNow,
	}
}

func (r *fakeRepo) snapshotContacts() []types.DebtorContact {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]types.DebtorContact(nil), r.contacts...)
}

func (r *fakeRepo) snapshotBudgets() map[string]types.Budget {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]types.Budget, len(r.budgets))
	for k, v := range r.budgets {
		out[k] = v
	}
	return out
}

type fakeProvider struct {
	mu         sync.Mutex
	queries    []Query
	verifies   []string
	result     Result
	findErr    error
	verifyFn   func(string) (Verification, error)
	verifyWait time.Duration
	active     int
	maxActive  int
}

func (p *fakeProvider) FindContacts(ctx context.Context, q Query) (Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queries = append(p.queries, q)
	return p.result, p.findErr
}

func (p *fakeProvider) VerifyEmail(ctx context.Context, email string) (Verification, error) {
	p.mu.Lock()
	p.verifies = append(p.verifies, email)
	p.active++
	if p.active > p.maxActive {
		p.maxActive = p.active
	}
	fn := p.verifyFn
	wait := p.verifyWait
	p.mu.Unlock()

	if wait > 0 {
		time.Sleep(wait)
	}
	var v Verification
	var err error
	if fn != nil {
		v, err = fn(email)
	} else {
		v = Verification{Verdict: "valid"}
	}

	p.mu.Lock()
	p.active--
	p.mu.Unlock()
	return v, err
}

func (p *fakeProvider) ResolveCompany(ctx context.Context, name, domain string) (CompanyInfo, error) {
	return CompanyInfo{}, ErrNotImplemented
}

func (p *fakeProvider) snapshotQueries() []Query {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Query(nil), p.queries...)
}

func (p *fakeProvider) snapshotVerifies() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.verifies...)
}

type fixture struct {
	repo      *fakeRepo
	provider  *fakeProvider
	caseID    types.ID
	debtorID  types.ID
	invoiceID types.ID
}

func newFixture() *fixture {
	f := &fixture{
		repo:      newFakeRepo(),
		provider:  &fakeProvider{},
		caseID:    types.ID("case_test"),
		debtorID:  types.ID("dbr_test"),
		invoiceID: types.ID("inv_test"),
	}
	f.repo.cases[f.caseID] = types.Case{
		ID: f.caseID, InvoiceID: f.invoiceID, DebtorID: f.debtorID,
		State: types.StateContactDiscovery, OpenedAt: fixedNow,
	}
	f.repo.invoices[f.invoiceID] = types.Invoice{
		ID: f.invoiceID, DebtorID: f.debtorID, Number: "INV-1",
		AmountCents: 10000, IssueDate: types.Date("2026-11-01"),
		DueDate: types.Date("2026-12-01"),
	}
	f.repo.debtors[f.debtorID] = types.Debtor{
		ID: f.debtorID, Kind: types.DebtorBusiness, Name: "Acme", LegalName: "Acme LLC",
	}
	return f
}

func (f *fixture) runner(mutate func(*RunnerConfig)) *Runner {
	cfg := RunnerConfig{
		Repo:     f.repo,
		Provider: f.provider,
		Now:      testNow,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return NewRunner(cfg)
}

func TestDiscoverHappyPathValidEmail(t *testing.T) {
	f := newFixture()
	f.provider.result = Result{
		Contacts: []Contact{{
			Kind: "email", Value: "Owner@Acme.com", Role: "owner",
			Source: toolEmailFind, Verification: "unverified", Confidence: 0.9,
		}},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 120, Outcome: "ok"}},
		CostMicro: 120,
	}
	f.provider.verifyFn = func(email string) (Verification, error) {
		if email != "Owner@Acme.com" {
			t.Fatalf("unexpected verify email %q", email)
		}
		return Verification{Verdict: "valid"}, nil
	}

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 1 || res.Recorded != 1 || res.Contactable != 1 ||
		res.NeedsApproval != 0 || res.DNCCreated != 0 || res.CostMicro != 120 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.Calls) != 1 || res.Calls[0] != toolEmailFind {
		t.Fatalf("calls = %v, want [%s]", res.Calls, toolEmailFind)
	}

	contacts := f.repo.snapshotContacts()
	if len(contacts) != 1 {
		t.Fatalf("contacts = %d, want 1", len(contacts))
	}
	c := contacts[0]
	if c.DebtorID != f.debtorID || c.Kind != types.ContactEmail || c.Value != "Owner@Acme.com" ||
		c.Role != "owner" || c.Source != toolEmailFind || c.Verification != types.VerifValid ||
		c.Confidence != 0.9 || !c.IsPrimary {
		t.Fatalf("contact = %+v", c)
	}
	if got := f.provider.snapshotVerifies(); len(got) != 1 || got[0] != "Owner@Acme.com" {
		t.Fatalf("verify calls = %v", got)
	}
	if got := f.provider.snapshotQueries(); len(got) != 1 {
		t.Fatalf("find calls = %d, want 1", len(got))
	}
	if len(f.repo.lookupCalls) != 1 {
		t.Fatalf("lookup calls = %d, want 1", len(f.repo.lookupCalls))
	}
	lk := f.repo.lookupCalls[0]
	if lk.CaseID != f.caseID || lk.ToolID != toolEmailFind || lk.CallID != "call_1" ||
		lk.Outcome != "ok" || lk.CostMicro != 120 || len(lk.InputHash) != 64 {
		t.Fatalf("lookup call = %+v", lk)
	}
	var q Query
	if err := json.Unmarshal([]byte(lk.Params), &q); err != nil {
		t.Fatalf("params json: %v", err)
	}
	if q.Name != "Acme" || q.Company != "Acme LLC" {
		t.Fatalf("params query = %+v", q)
	}

	budgets := f.repo.snapshotBudgets()
	if b := budgets[budgetKey("case", string(f.caseID))]; b.SpentMicro != 120 {
		t.Fatalf("case budget = %+v, want spent 120", b)
	}
	if b := budgets[budgetKey("org", "2026-12-30")]; b.SpentMicro != 120 {
		t.Fatalf("org budget = %+v, want spent 120", b)
	}
	if b := budgets[budgetKey("lookup_count", "2026-12-30")]; b.SpentMicro != 1 {
		t.Fatalf("lookup_count budget = %+v, want spent 1", b)
	}
	if len(f.repo.approvals) != 0 {
		t.Fatalf("approvals = %d, want 0", len(f.repo.approvals))
	}
}

func TestDiscoverCatchAllAndRiskyNeedApprovalOnce(t *testing.T) {
	f := newFixture()
	f.provider.result = Result{
		Contacts: []Contact{
			{Kind: "email", Value: "a@acme.com", Source: toolEmailFind, Verification: "catch_all", Confidence: 0.5},
			{Kind: "email", Value: "b@acme.com", Source: toolEmailFind, Verification: "risky", Confidence: 0.4},
		},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 80, Outcome: "ok"}},
		CostMicro: 80,
	}

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 2 || res.Recorded != 2 || res.Contactable != 0 || res.NeedsApproval != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := f.provider.snapshotVerifies(); len(got) != 0 {
		t.Fatalf("verify calls = %v, want none for explicit verdicts", got)
	}
	contacts := f.repo.snapshotContacts()
	if len(contacts) != 2 {
		t.Fatalf("contacts = %d, want 2", len(contacts))
	}
	if contacts[0].Verification != types.VerifCatchAll || !contacts[0].IsPrimary {
		t.Fatalf("first contact = %+v", contacts[0])
	}
	if contacts[1].Verification != types.VerifRisky || contacts[1].IsPrimary {
		t.Fatalf("second contact = %+v", contacts[1])
	}
	if len(f.repo.approvals) != 1 {
		t.Fatalf("approvals = %d, want 1 (at most one per case per pass)", len(f.repo.approvals))
	}
	a := f.repo.approvals[0]
	if a.CaseID != f.caseID || a.Kind != "low_confidence_first_contact" || a.State != "pending" {
		t.Fatalf("approval = %+v", a)
	}
	if a.IdempotencyKey != "discovery:"+string(contacts[0].ID) {
		t.Fatalf("idempotency key = %q", a.IdempotencyKey)
	}
	if !strings.Contains(a.Recommendation, "a@acme.com") {
		t.Fatalf("recommendation = %q", a.Recommendation)
	}
	var payload struct {
		ContactID    string  `json:"contact_id"`
		Value        string  `json:"value"`
		Verification string  `json:"verification"`
		Confidence   float64 `json:"confidence"`
	}
	if err := json.Unmarshal(a.Payload, &payload); err != nil {
		t.Fatalf("approval payload: %v", err)
	}
	if payload.ContactID != string(contacts[0].ID) || payload.Value != "a@acme.com" ||
		payload.Verification != "catch_all" || payload.Confidence != 0.5 {
		t.Fatalf("approval payload = %+v", payload)
	}
}

func TestDiscoverDNCHitSkipped(t *testing.T) {
	f := newFixture()
	f.repo.seedDNC("email", "blocked@example.com", "human", f.caseID)
	f.provider.result = Result{
		Contacts: []Contact{{
			Kind: "email", Value: "Blocked@Example.com", Source: toolEmailFind,
			Verification: "valid", Confidence: 0.9,
		}},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
		CostMicro: 10,
	}

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 1 || res.Recorded != 0 || res.Contactable != 0 || res.NeedsApproval != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(f.repo.snapshotContacts()) != 0 {
		t.Fatalf("contacts = %d, want 0", len(f.repo.snapshotContacts()))
	}
}

func TestDiscover451CreatesDNCAndContinues(t *testing.T) {
	f := newFixture()
	f.provider.result = Result{
		Contacts: []Contact{
			{Kind: "email", Value: "Opted@Example.com", Source: toolEmailFind, Verification: "unverified", Confidence: 0.7},
			{Kind: "email", Value: "Valid@Example.com", Source: toolEmailFind, Verification: "unverified", Confidence: 0.8},
		},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 20, Outcome: "ok"}},
		CostMicro: 20,
	}
	f.provider.verifyFn = func(email string) (Verification, error) {
		if strings.EqualFold(email, "Opted@Example.com") {
			return Verification{}, &APIError{Status: 451, WhoseError: true, CallID: "call_1"}
		}
		return Verification{Verdict: "valid"}, nil
	}

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 2 || res.Recorded != 1 || res.Contactable != 1 ||
		res.NeedsApproval != 0 || res.DNCCreated != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(f.repo.dnc) != 1 {
		t.Fatalf("dnc entries = %d, want 1", len(f.repo.dnc))
	}
	d := f.repo.dnc[dncKey("email", "opted@example.com")]
	if d.Scope != "email" || d.ValueNorm != "opted@example.com" ||
		d.Reason != "treg_451" || d.CaseID != f.caseID {
		t.Fatalf("dnc entry = %+v", d)
	}
	contacts := f.repo.snapshotContacts()
	if len(contacts) != 1 || contacts[0].Value != "Valid@Example.com" ||
		contacts[0].Verification != types.VerifValid || !contacts[0].IsPrimary {
		t.Fatalf("contacts = %+v", contacts)
	}
}

func TestDiscoverBudgetExhaustedNoProviderCalls(t *testing.T) {
	f := newFixture()
	f.repo.seedBudget("case", string(f.caseID), 100, 100)
	f.provider.result = Result{
		Contacts:  []Contact{{Kind: "email", Value: "a@acme.com", Source: toolEmailFind, Verification: "valid"}},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
		CostMicro: 10,
	}

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 0 || res.Recorded != 0 || res.CostMicro != 0 || len(res.Calls) != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := f.provider.snapshotQueries(); len(got) != 0 {
		t.Fatalf("find calls = %d, want 0", len(got))
	}
	if got := f.provider.snapshotVerifies(); len(got) != 0 {
		t.Fatalf("verify calls = %d, want 0", len(got))
	}
	if len(f.repo.lookupCalls) != 0 {
		t.Fatalf("lookup calls = %d, want 0", len(f.repo.lookupCalls))
	}
}

func TestDiscoverDailyCapRefusesCalls(t *testing.T) {
	f := newFixture()
	f.repo.seedBudget("lookup_count", "2026-12-30", 0, 2)
	f.provider.result = Result{
		Contacts:  []Contact{{Kind: "email", Value: "a@acme.com", Source: toolEmailFind, Verification: "valid"}},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
		CostMicro: 10,
	}
	r := f.runner(func(cfg *RunnerConfig) { cfg.DailyLookupCap = 2 })

	res, err := r.Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 0 || res.Recorded != 0 || res.CostMicro != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := f.provider.snapshotQueries(); len(got) != 0 {
		t.Fatalf("find calls = %d, want 0", len(got))
	}
}

func TestDiscoverCacheHitNoProviderCallNoCost(t *testing.T) {
	f := newFixture()
	// Pre-populate the lookup cache for the query this case will build.
	q := buildQuery(f.repo.debtors[f.debtorID], nil)
	qJSON, err := json.Marshal(q)
	if err != nil {
		t.Fatalf("marshal query: %v", err)
	}
	inputHash := cacheKey(toolPeopleSearch, qJSON)
	cachedResult := Result{
		Contacts: []Contact{{
			Kind: "email", Value: "a@acme.com", Source: toolEmailFind,
			Verification: "valid", Confidence: 0.9,
		}},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 75, Outcome: "ok"}},
		CostMicro: 75,
	}
	raw, err := json.Marshal(cachedResult)
	if err != nil {
		t.Fatalf("marshal cached result: %v", err)
	}
	if err := f.repo.PutLookupCache(context.Background(), types.LookupCacheEntry{
		InputHash: inputHash,
		Result:    string(raw),
		Verdict:   "ok",
		At:        fixedNow,
	}); err != nil {
		t.Fatalf("PutLookupCache: %v", err)
	}
	f.provider.findErr = errors.New("provider must not be called on cache hit")

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 1 || res.Recorded != 1 || res.Contactable != 1 {
		t.Fatalf("result = %+v", res)
	}
	if res.CostMicro != 0 || len(res.Calls) != 0 {
		t.Fatalf("cache hit should cost 0 and make no calls: %+v", res)
	}
	if got := f.provider.snapshotQueries(); len(got) != 0 {
		t.Fatalf("find calls = %d, want 0 (cache hit must not call provider)", len(got))
	}
	if got := f.provider.snapshotVerifies(); len(got) != 0 {
		t.Fatalf("verify calls = %d, want 0", len(got))
	}
	if len(f.repo.lookupCalls) != 0 {
		t.Fatalf("lookup calls = %d, want 0 (no RecordLookupCall on cache hit)", len(f.repo.lookupCalls))
	}
	if len(f.repo.snapshotBudgets()) != 0 {
		t.Fatalf("budgets changed on cache hit: %+v", f.repo.snapshotBudgets())
	}
	contacts := f.repo.snapshotContacts()
	if len(contacts) != 1 || contacts[0].Value != "a@acme.com" ||
		contacts[0].Verification != types.VerifValid || !contacts[0].IsPrimary {
		t.Fatalf("contacts = %+v", contacts)
	}
}

func TestDiscoverQueryBuiltFromDebtorAndContacts(t *testing.T) {
	f := newFixture()
	f.repo.contacts = append(f.repo.contacts,
		types.DebtorContact{ID: "ct_email", DebtorID: f.debtorID, Kind: types.ContactEmail, Value: "Billing@Acme.COM"},
		types.DebtorContact{ID: "ct_phone", DebtorID: f.debtorID, Kind: types.ContactPhone, Value: "+1 555 0100"},
		types.DebtorContact{ID: "ct_addr", DebtorID: f.debtorID, Kind: types.ContactAddress, Value: "1 Main St, Austin TX"},
	)
	f.provider.result = Result{
		Contacts: []Contact{{
			Kind: "email", Value: "new@acme.com", Source: toolEmailFind, Verification: "valid",
		}},
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 5, Outcome: "ok"}},
		CostMicro: 5,
	}

	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Recorded != 1 {
		t.Fatalf("result = %+v", res)
	}
	queries := f.provider.snapshotQueries()
	if len(queries) != 1 {
		t.Fatalf("find calls = %d, want 1", len(queries))
	}
	q := queries[0]
	if q.Name != "Acme" || q.Company != "Acme LLC" || q.Domain != "acme.com" ||
		q.Email != "Billing@Acme.COM" || q.Phone != "+1 555 0100" ||
		q.Address != "1 Main St, Austin TX" {
		t.Fatalf("query = %+v", q)
	}
	// The debtor already had an email contact, so the discovered one is not primary.
	contacts := f.repo.snapshotContacts()
	if len(contacts) != 4 {
		t.Fatalf("contacts = %d, want 4", len(contacts))
	}
	if contacts[3].IsPrimary {
		t.Fatalf("new contact should not be primary when debtor already has an email: %+v", contacts[3])
	}
}

func TestDiscoverQueryNameFallsBackToLegalName(t *testing.T) {
	f := newFixture()
	d := f.repo.debtors[f.debtorID]
	d.Kind = types.DebtorConsumer
	d.Name = ""
	d.LegalName = "Jane Doe"
	f.repo.debtors[f.debtorID] = d
	f.provider.result = Result{}

	if _, err := f.runner(nil).Discover(context.Background(), f.caseID); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	q := f.provider.snapshotQueries()[0]
	if q.Name != "Jane Doe" || q.Company != "" {
		t.Fatalf("query = %+v", q)
	}
}

func TestDiscoverVerificationVerdictMapping(t *testing.T) {
	cases := []struct {
		name     string
		provided string
		want     types.Verification
	}{
		{"valid", "valid", types.VerifValid},
		{"catch_all", "catch_all", types.VerifCatchAll},
		{"risky", "risky", types.VerifRisky},
		{"invalid", "invalid", types.VerifInvalid},
		{"unknown", "unknown", types.VerifUnknown},
		{"deliverable_alias", "deliverable", types.VerifValid},
		{"catchall_alias", "catchall", types.VerifCatchAll},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.provider.result = Result{
				Contacts: []Contact{{
					Kind: "email", Value: "a@acme.com", Source: toolEmailFind,
					Verification: tc.provided, Confidence: 0.5,
				}},
				Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
				CostMicro: 10,
			}
			if _, err := f.runner(nil).Discover(context.Background(), f.caseID); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			contacts := f.repo.snapshotContacts()
			if len(contacts) != 1 || contacts[0].Verification != tc.want {
				t.Fatalf("contact verification = %+v, want %s", contacts, tc.want)
			}
			if got := f.provider.snapshotVerifies(); len(got) != 0 {
				t.Fatalf("explicit verdict should not call VerifyEmail: %v", got)
			}
		})
	}
}

func TestDiscoverVerifyEmailVerdictMapping(t *testing.T) {
	cases := []struct {
		verdict string
		want    types.Verification
	}{
		{"valid", types.VerifValid},
		{"catch_all", types.VerifCatchAll},
		{"risky", types.VerifRisky},
		{"invalid", types.VerifInvalid},
		{"unknown", types.VerifUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.verdict, func(t *testing.T) {
			f := newFixture()
			f.provider.result = Result{
				Contacts: []Contact{{
					Kind: "email", Value: "a@acme.com", Source: toolEmailFind,
					Verification: "unverified", Confidence: 0.5,
				}},
				Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
				CostMicro: 10,
			}
			f.provider.verifyFn = func(string) (Verification, error) {
				return Verification{Verdict: tc.verdict}, nil
			}
			if _, err := f.runner(nil).Discover(context.Background(), f.caseID); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			contacts := f.repo.snapshotContacts()
			if len(contacts) != 1 || contacts[0].Verification != tc.want {
				t.Fatalf("contact verification = %+v, want %s", contacts, tc.want)
			}
			if got := f.provider.snapshotVerifies(); len(got) != 1 {
				t.Fatalf("verify calls = %v, want 1", got)
			}
		})
	}
}

func TestDiscoverProviderErrorSurfaced(t *testing.T) {
	t.Run("find contacts", func(t *testing.T) {
		f := newFixture()
		f.provider.findErr = errors.New("boom find")
		_, err := f.runner(nil).Discover(context.Background(), f.caseID)
		if err == nil || !errors.Is(err, f.provider.findErr) {
			t.Fatalf("err = %v, want wrapping %v", err, f.provider.findErr)
		}
	})
	t.Run("verify email", func(t *testing.T) {
		f := newFixture()
		verifyErr := errors.New("boom verify")
		f.provider.result = Result{
			Contacts: []Contact{{
				Kind: "email", Value: "a@acme.com", Source: toolEmailFind,
				Verification: "unverified", Confidence: 0.5,
			}},
			Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
			CostMicro: 10,
		}
		f.provider.verifyFn = func(string) (Verification, error) {
			return Verification{}, verifyErr
		}
		_, err := f.runner(nil).Discover(context.Background(), f.caseID)
		if err == nil || !errors.Is(err, verifyErr) {
			t.Fatalf("err = %v, want wrapping %v", err, verifyErr)
		}
		if len(f.repo.snapshotContacts()) != 0 {
			t.Fatalf("contacts = %d, want 0 after verify error", len(f.repo.snapshotContacts()))
		}
	})
}

func TestDiscoverMaxConcurrentVerifications(t *testing.T) {
	f := newFixture()
	var contacts []Contact
	for i := 0; i < 5; i++ {
		contacts = append(contacts, Contact{
			Kind: "email", Value: fmt.Sprintf("u%d@acme.com", i),
			Source: toolEmailFind, Verification: "unverified", Confidence: 0.5,
		})
	}
	f.provider.result = Result{
		Contacts:  contacts,
		Calls:     []CallRecord{{ToolID: toolEmailFind, CallID: "call_1", CostMicro: 10, Outcome: "ok"}},
		CostMicro: 10,
	}
	f.provider.verifyWait = 20 * time.Millisecond
	f.provider.verifyFn = func(string) (Verification, error) {
		return Verification{Verdict: "valid"}, nil
	}
	r := f.runner(func(cfg *RunnerConfig) { cfg.MaxConcurrent = 2 })
	res, err := r.Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Recorded != 5 {
		t.Fatalf("result = %+v", res)
	}
	f.provider.mu.Lock()
	maxActive := f.provider.maxActive
	f.provider.mu.Unlock()
	if maxActive > 2 {
		t.Fatalf("max concurrent verifications = %d, want <= 2", maxActive)
	}
	if maxActive < 2 {
		t.Fatalf("max concurrent verifications = %d, want 2 (semaphore should allow configured concurrency)", maxActive)
	}
}

func TestDiscoverTerminalCaseSkipped(t *testing.T) {
	f := newFixture()
	c := f.repo.cases[f.caseID]
	c.State = types.StatePaidLate
	f.repo.cases[f.caseID] = c
	res, err := f.runner(nil).Discover(context.Background(), f.caseID)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if res.Found != 0 || res.Recorded != 0 {
		t.Fatalf("result = %+v", res)
	}
	if got := f.provider.snapshotQueries(); len(got) != 0 {
		t.Fatalf("provider called for terminal case: %v", got)
	}
}
