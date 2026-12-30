package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ErrNotImplemented is returned by the runner stub until it lands.
var ErrNotImplemented = errors.New("discovery: runner not implemented")

const (
	defaultMaxConcurrent   = 3
	defaultDailyLookupCap  = 50
	defaultCaseBudgetMicro = 500_000 // $0.50
	approvalKindLowConf    = "low_confidence_first_contact"
	dncReasonTreg451       = "treg_451"
)

// RunnerConfig configures the discovery pipeline for one org.
type RunnerConfig struct {
	Repo            store.FullOrg
	Provider        Provider
	Now             func() time.Time
	MaxConcurrent   int      // lookups in flight per case (default 3)
	DailyLookupCap  int      // lookups per org per day (default 50)
	CaseBudgetMicro int64    // per-case lookup budget in micro-dollars (default $0.50)
	AutoContact     []string // verification verdicts that may be contacted without approval (default ["valid"])
}

// Runner turns a case into contacts: build a query from what we know, check
// DNC, spend budget, call the provider, verify, gate, and record.
type Runner struct{ cfg RunnerConfig }

func NewRunner(cfg RunnerConfig) *Runner { return &Runner{cfg: cfg} }

// DiscoverResult summarizes one discovery pass.
type DiscoverResult struct {
	Found         int      `json:"found"`
	Recorded      int      `json:"recorded"`
	Contactable   int      `json:"contactable"`
	NeedsApproval int      `json:"needs_approval"`
	DNCCreated    int      `json:"dnc_created"`
	CostMicro     int64    `json:"cost_micro"`
	Calls         []string `json:"calls,omitempty"`
}

// Discover runs the pipeline for one case.
func (r *Runner) Discover(ctx context.Context, caseID types.ID) (DiscoverResult, error) {
	var result DiscoverResult
	if r == nil || r.cfg.Repo == nil {
		return result, errors.New("discovery: runner repo is nil")
	}
	if r.cfg.Provider == nil {
		return result, errors.New("discovery: runner provider is nil")
	}

	now := time.Now
	if r.cfg.Now != nil {
		now = r.cfg.Now
	}
	nowTime := now().UTC()
	date := nowTime.Format("2006-01-02")
	maxConcurrent := r.cfg.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = defaultMaxConcurrent
	}
	dailyCap := r.cfg.DailyLookupCap
	if dailyCap <= 0 {
		dailyCap = defaultDailyLookupCap
	}
	caseBudget := r.cfg.CaseBudgetMicro
	if caseBudget <= 0 {
		caseBudget = defaultCaseBudgetMicro
	}
	autoContact := make(map[string]bool)
	for _, v := range r.cfg.AutoContact {
		v = normalizeVerdictValue(v)
		if v != "" {
			autoContact[v] = true
		}
	}
	if len(autoContact) == 0 {
		autoContact["valid"] = true
	}

	c, err := r.cfg.Repo.GetCase(ctx, caseID)
	if err != nil {
		return result, fmt.Errorf("discovery: load case: %w", err)
	}
	if c.State.Terminal() {
		return result, nil
	}
	inv, err := r.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		return result, fmt.Errorf("discovery: load invoice: %w", err)
	}
	debtorID := c.DebtorID
	if debtorID == "" {
		debtorID = inv.DebtorID
	}
	debtor, err := r.cfg.Repo.GetDebtor(ctx, debtorID)
	if err != nil {
		return result, fmt.Errorf("discovery: load debtor: %w", err)
	}
	existing, err := r.cfg.Repo.ListContacts(ctx, debtor.ID)
	if err != nil {
		return result, fmt.Errorf("discovery: list contacts: %w", err)
	}

	q := buildQuery(debtor, existing)

	// Guardrail: per-case budget. An existing budget row with no positive limit
	// (e.g. one created lazily by AddBudgetSpend) falls back to the configured
	// default.
	caseLimit := caseBudget
	if b, err := r.cfg.Repo.GetBudget(ctx, "case", string(caseID)); err == nil {
		if b.LimitMicro > 0 {
			caseLimit = b.LimitMicro
		}
		if b.SpentMicro >= caseLimit {
			return result, nil
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return result, fmt.Errorf("discovery: load case budget: %w", err)
	}

	// Guardrail: daily org lookup cap. The count is tracked in a budget row
	// with scope "lookup_count", ref = UTC date (YYYY-MM-DD) and an effective
	// limit of DailyLookupCap. Every provider call increments the row by 1
	// through AddBudgetSpend; once spent reaches the limit new provider calls
	// are refused for the rest of the day.
	dailySpent := int64(0)
	if b, err := r.cfg.Repo.GetBudget(ctx, "lookup_count", date); err == nil {
		dailySpent = b.SpentMicro
	} else if !errors.Is(err, store.ErrNotFound) {
		return result, fmt.Errorf("discovery: load daily lookup budget: %w", err)
	}

	queryJSON, err := json.Marshal(q)
	if err != nil {
		return result, fmt.Errorf("discovery: encode query: %w", err)
	}
	// The aggregate people lookup is the cache unit; individual routed tools
	// used by the provider share this pass-level input hash.
	inputHash := cacheKey(toolPeopleSearch, queryJSON)

	var res Result
	cached := false
	cacheEntry, cacheErr := r.cfg.Repo.GetLookupCache(ctx, inputHash)
	switch {
	case cacheErr == nil:
		if err := json.Unmarshal([]byte(cacheEntry.Result), &res); err != nil {
			return result, fmt.Errorf("discovery: decode cached lookup: %w", err)
		}
		cached = true
	case errors.Is(cacheErr, store.ErrNotFound):
		// Miss: no cache entry for this query.
	default:
		return result, fmt.Errorf("discovery: load lookup cache: %w", cacheErr)
	}

	sem := make(chan struct{}, maxConcurrent)
	contacts := make([]Contact, 0, len(res.Contacts))

	if cached {
		// Reuse the cached provider result as-is: no spend and no lookup call
		// rows. The cached result was already verified on the miss that wrote it.
		contacts = append(contacts, res.Contacts...)
		result.Found = len(contacts)
	} else {
		// Guardrail: refuse new provider calls once the daily org cap is hit.
		if dailySpent >= int64(dailyCap) {
			return result, nil
		}

		findRes, findErr := func() (Result, error) {
			sem <- struct{}{}
			defer func() { <-sem }()
			return r.cfg.Provider.FindContacts(ctx, q)
		}()
		res = findRes
		if err := r.accountCalls(ctx, caseID, date, inputHash, string(queryJSON), res.Calls, res.CostMicro, nowTime, &result); err != nil {
			return result, err
		}
		if findErr != nil {
			if errors.Is(findErr, ErrOptedOut) {
				// A 451 opts the person out: record DNC for any known query
				// email/phone, then stop without retrying or erroring.
				for _, kv := range []struct{ scope, value string }{
					{"email", strings.TrimSpace(q.Email)},
					{"phone", strings.TrimSpace(q.Phone)},
				} {
					if kv.value == "" {
						continue
					}
					if _, err := r.cfg.Repo.AddDNC(ctx, types.DNCEntry{
						Scope:     kv.scope,
						ValueNorm: normValue(kv.value),
						Reason:    dncReasonTreg451,
						CaseID:    caseID,
						CreatedAt: nowTime,
					}); err != nil {
						return result, fmt.Errorf("discovery: record opted-out %s: %w", kv.scope, err)
					}
					result.DNCCreated++
				}
				return result, nil
			}
			return result, fmt.Errorf("discovery: find contacts: %w", findErr)
		}

		contacts = append(contacts, res.Contacts...)
		result.Found = len(contacts)

		// Verification gate: every email contact is verified unless the
		// provider already returned a verdict. Verification calls are bounded
		// by the per-case concurrency semaphore.
		type verifyOutcome struct {
			verdict string
			err     error
		}
		outcomes := make([]*verifyOutcome, len(contacts))
		var wg sync.WaitGroup
		for i := range contacts {
			if !strings.EqualFold(strings.TrimSpace(contacts[i].Kind), "email") {
				continue
			}
			if hasExplicitVerdict(contacts[i].Verification) {
				continue
			}
			email := strings.TrimSpace(contacts[i].Value)
			wg.Add(1)
			go func(idx int, email string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				v, err := r.cfg.Provider.VerifyEmail(ctx, email)
				outcomes[idx] = &verifyOutcome{verdict: v.Verdict, err: err}
			}(i, email)
		}
		wg.Wait()

		skipped := make([]bool, len(contacts))
		for i := range contacts {
			if outcomes[i] == nil {
				continue
			}
			out := outcomes[i]
			if out.err != nil {
				if errors.Is(out.err, ErrOptedOut) {
					if _, err := r.cfg.Repo.AddDNC(ctx, types.DNCEntry{
						Scope:     "email",
						ValueNorm: normValue(contacts[i].Value),
						Reason:    dncReasonTreg451,
						CaseID:    caseID,
						CreatedAt: nowTime,
					}); err != nil {
						return result, fmt.Errorf("discovery: record opted-out email: %w", err)
					}
					result.DNCCreated++
					skipped[i] = true
					continue
				}
				return result, fmt.Errorf("discovery: verify email %q: %w", contacts[i].Value, out.err)
			}
			verdict := strings.TrimSpace(out.verdict)
			if verdict == "" {
				verdict = "unknown"
			}
			contacts[i].Verification = verdict
		}

		// Cache the enriched result only after a successful lookup + verify.
		cacheRes := Result{
			Contacts:  contacts,
			Calls:     res.Calls,
			CostMicro: res.CostMicro,
		}
		raw, err := json.Marshal(cacheRes)
		if err != nil {
			return result, fmt.Errorf("discovery: encode lookup cache: %w", err)
		}
		if err := r.cfg.Repo.PutLookupCache(ctx, types.LookupCacheEntry{
			InputHash: inputHash,
			Result:    string(raw),
			Verdict:   "ok",
			At:        nowTime,
		}); err != nil {
			return result, fmt.Errorf("discovery: store lookup cache: %w", err)
		}

		// Drop opted-out contacts recorded during verification before the
		// recording pass below.
		for i := range skipped {
			if skipped[i] {
				contacts[i].Value = ""
				contacts[i].Kind = ""
			}
		}
	}

	hasEmail := false
	for _, c := range existing {
		if strings.EqualFold(strings.TrimSpace(string(c.Kind)), "email") {
			hasEmail = true
			break
		}
	}
	approvalRaised := false
	fallbackToolID := toolPeopleSearch
	for _, rec := range res.Calls {
		if strings.TrimSpace(rec.ToolID) != "" {
			fallbackToolID = rec.ToolID
			break
		}
	}

	for _, ct := range contacts {
		kind := strings.ToLower(strings.TrimSpace(ct.Kind))
		value := strings.TrimSpace(ct.Value)
		if kind == "" || value == "" {
			continue
		}
		if kind != "email" && kind != "phone" && kind != "address" && kind != "postal" && kind != "social" {
			continue
		}

		if kind == "email" || kind == "phone" {
			isDNC, err := r.cfg.Repo.IsDNC(ctx, kind, normValue(value))
			if err != nil {
				return result, fmt.Errorf("discovery: check dnc: %w", err)
			}
			if isDNC {
				continue
			}
		}

		verif := mapVerification(kind, ct.Verification)
		source := strings.TrimSpace(ct.Source)
		if source == "" {
			source = fallbackToolID
		}
		isPrimary := kind == "email" && !hasEmail &&
			(verif == types.VerifValid || verif == types.VerifCatchAll)

		created, err := r.cfg.Repo.CreateContact(ctx, types.DebtorContact{
			DebtorID:     debtor.ID,
			Kind:         types.ContactKind(kind),
			Value:        value,
			Role:         ct.Role,
			Source:       source,
			Verification: verif,
			Confidence:   ct.Confidence,
			IsPrimary:    isPrimary,
		})
		if err != nil {
			return result, fmt.Errorf("discovery: create contact: %w", err)
		}
		if kind == "email" {
			hasEmail = true
		}
		result.Recorded++

		if kind != "email" {
			continue
		}
		verdict := string(verif)
		if autoContact[verdict] {
			result.Contactable++
			continue
		}
		if verif != types.VerifCatchAll && verif != types.VerifRisky {
			continue
		}
		result.NeedsApproval++
		if approvalRaised {
			continue
		}
		payload, err := json.Marshal(struct {
			ContactID    string  `json:"contact_id"`
			Value        string  `json:"value"`
			Verification string  `json:"verification"`
			Confidence   float64 `json:"confidence"`
		}{
			ContactID:    string(created.ID),
			Value:        value,
			Verification: verdict,
			Confidence:   ct.Confidence,
		})
		if err != nil {
			return result, fmt.Errorf("discovery: encode approval payload: %w", err)
		}
		recommendation := fmt.Sprintf(
			"Contact %s at %s has %s verification (confidence %.2f); approve this low-confidence first contact before messaging.",
			created.ID, value, verdict, ct.Confidence,
		)
		if _, err := r.cfg.Repo.CreateApproval(ctx, types.Approval{
			CaseID:         caseID,
			Kind:           approvalKindLowConf,
			Payload:        payload,
			Recommendation: recommendation,
			State:          "pending",
			IdempotencyKey: "discovery:" + string(created.ID),
			CreatedAt:      nowTime,
		}); err != nil {
			return result, fmt.Errorf("discovery: create approval: %w", err)
		}
		approvalRaised = true
	}

	return result, nil
}

// accountCalls records provider tool calls, books their cost and per-call
// daily count, and appends the tool ids made in this pass to result.Calls.
func (r *Runner) accountCalls(
	ctx context.Context,
	caseID types.ID,
	date, inputHash, paramsJSON string,
	calls []CallRecord,
	reportedCost int64,
	now time.Time,
	result *DiscoverResult,
) error {
	var callsCost int64
	for _, rec := range calls {
		if _, err := r.cfg.Repo.RecordLookupCall(ctx, types.LookupCall{
			CaseID:    caseID,
			ToolID:    rec.ToolID,
			InputHash: inputHash,
			Params:    paramsJSON,
			CostMicro: rec.CostMicro,
			CallID:    rec.CallID,
			Outcome:   rec.Outcome,
			At:        now,
		}); err != nil {
			return fmt.Errorf("discovery: record lookup call: %w", err)
		}
		if err := r.cfg.Repo.AddBudgetSpend(ctx, "case", string(caseID), rec.CostMicro); err != nil {
			return fmt.Errorf("discovery: book case budget: %w", err)
		}
		if err := r.cfg.Repo.AddBudgetSpend(ctx, "lookup_count", date, 1); err != nil {
			return fmt.Errorf("discovery: book daily lookup count: %w", err)
		}
		if err := r.cfg.Repo.AddBudgetSpend(ctx, "org", date, rec.CostMicro); err != nil {
			return fmt.Errorf("discovery: book org budget: %w", err)
		}
		callsCost += rec.CostMicro
		label := strings.TrimSpace(rec.ToolID)
		if label == "" {
			label = rec.CallID
		}
		result.Calls = append(result.Calls, label)
	}
	// If the provider reported a cost not covered by CallRecord rows, book the
	// difference too so spend is never lost.
	if extra := reportedCost - callsCost; extra > 0 {
		if err := r.cfg.Repo.AddBudgetSpend(ctx, "case", string(caseID), extra); err != nil {
			return fmt.Errorf("discovery: book case budget: %w", err)
		}
		if err := r.cfg.Repo.AddBudgetSpend(ctx, "org", date, extra); err != nil {
			return fmt.Errorf("discovery: book org budget: %w", err)
		}
		callsCost += extra
	}
	if len(calls) == 0 && reportedCost > 0 {
		if err := r.cfg.Repo.AddBudgetSpend(ctx, "lookup_count", date, 1); err != nil {
			return fmt.Errorf("discovery: book daily lookup count: %w", err)
		}
	}
	result.CostMicro = callsCost
	return nil
}

func buildQuery(debtor types.Debtor, contacts []types.DebtorContact) Query {
	var q Query
	name := strings.TrimSpace(debtor.Name)
	legal := strings.TrimSpace(debtor.LegalName)
	q.Name = name
	if q.Name == "" {
		q.Name = legal
	}
	if debtor.Kind == types.DebtorBusiness {
		q.Company = legal
		if q.Company == "" {
			q.Company = name
		}
	}
	for _, c := range contacts {
		value := strings.TrimSpace(c.Value)
		if value == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(string(c.Kind))) {
		case "email":
			if q.Email == "" {
				q.Email = value
				q.Domain = domainFromEmail(value)
			}
		case "phone":
			if q.Phone == "" {
				q.Phone = value
			}
		case "address", "postal":
			if q.Address == "" {
				q.Address = value
			}
		}
	}
	if q.Domain == "" && q.Email != "" {
		q.Domain = domainFromEmail(q.Email)
	}
	return q
}

func domainFromEmail(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[at+1:]))
}

func normValue(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func normalizeVerdictValue(raw string) string {
	if nv, ok := normalizeVerdict(raw); ok {
		return nv
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func hasExplicitVerdict(raw string) bool {
	nv, ok := normalizeVerdict(raw)
	if !ok {
		return false
	}
	return nv != "unverified"
}

func mapVerification(kind, raw string) types.Verification {
	nv, ok := normalizeVerdict(raw)
	if !ok {
		nv = strings.ToLower(strings.TrimSpace(raw))
	}
	switch nv {
	case "valid":
		return types.VerifValid
	case "catch_all":
		return types.VerifCatchAll
	case "risky":
		return types.VerifRisky
	case "invalid":
		return types.VerifInvalid
	case "unknown":
		return types.VerifUnknown
	case "live":
		return types.VerifLive
	case "unchecked", "unverified", "":
		if kind == "email" {
			return types.VerifUnknown
		}
		return types.VerifUnchecked
	default:
		return types.VerifUnknown
	}
}
