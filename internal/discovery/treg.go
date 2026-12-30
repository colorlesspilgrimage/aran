package discovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Defaults for the Treg client.
const (
	DefaultBaseURL    = "https://treg.to"
	DefaultMaxCostUSD = 0.05
	DefaultTimeout    = 30 * time.Second
)

// Routed tool ids used by this package.
const (
	toolEmailFind    = "treg.people.email.find"
	toolEmailVerify  = "treg.people.email.verify"
	toolPhoneFind    = "treg.people.phone.find"
	toolPeopleSearch = "treg.people.search"
	toolRegistry     = "corpoapi.companies.registry.search"
	toolOfficers     = "corpoapi.companies.officers"
	toolOwners       = "corpoapi.companies.owners"
)

// Sentinel errors returned (directly or via wrapping) by the Treg client.
var (
	ErrOptedOut    = errors.New("discovery: opted out")
	ErrPending     = errors.New("discovery: pending")
	ErrBudget      = errors.New("discovery: budget exceeded")
	ErrRateLimited = errors.New("discovery: rate limited")
)

// APIError is a non-success response from Treg or an upstream provider.
// WhoseError is true when treg itself refused the call (X-Treg-Error: 1).
type APIError struct {
	Status     int    `json:"status"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message,omitempty"`
	WhoseError bool   `json:"whose_error,omitempty"`
	CallID     string `json:"call_id,omitempty"`
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	who := "provider"
	if e.WhoseError {
		who = "treg"
	}
	parts := []string{fmt.Sprintf("discovery: %s error %d", who, e.Status)}
	if e.Code != "" {
		parts = append(parts, e.Code)
	}
	if e.Message != "" {
		parts = append(parts, e.Message)
	}
	return strings.Join(parts, ": ")
}

// Is maps status codes onto the package sentinels so callers can use
// errors.Is(err, ErrOptedOut) and friends without unwrapping manually.
func (e *APIError) Is(target error) bool {
	if e == nil {
		return false
	}
	switch target {
	case ErrOptedOut:
		return e.Status == http.StatusUnavailableForLegalReasons
	case ErrBudget:
		return e.Status == http.StatusPaymentRequired
	case ErrRateLimited:
		return e.Status == http.StatusTooManyRequests
	case ErrPending:
		return e.Status == http.StatusAccepted
	}
	return false
}

// PendingError reports a 202 pending call. CallID is the Treg call id to poll
// or store; do not re-call the tool.
type PendingError struct {
	CallID string
	API    *APIError
}

func (e *PendingError) Error() string {
	if e.CallID != "" {
		return fmt.Sprintf("discovery: treg call pending (call id %s)", e.CallID)
	}
	return "discovery: treg call pending"
}

func (e *PendingError) Unwrap() []error {
	if e.API != nil {
		return []error{ErrPending, e.API}
	}
	return []error{ErrPending}
}

// RateLimitError reports a 429 and the Retry-After delay from the response.
type RateLimitError struct {
	RetryAfter time.Duration
	API        *APIError
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("discovery: treg rate limited (retry after %s)", e.RetryAfter)
	}
	return "discovery: treg rate limited"
}

func (e *RateLimitError) Unwrap() []error {
	if e.API != nil {
		return []error{ErrRateLimited, e.API}
	}
	return []error{ErrRateLimited}
}

type tregVerification struct {
	Verdict string `json:"verdict"`
	Checked *bool  `json:"checked,omitempty"`
}

type tregMeta struct {
	ServedBy     string            `json:"served_by"`
	ChargedMicro json.Number       `json:"charged_micro"`
	CallID       string            `json:"call_id"`
	Outcome      string            `json:"outcome"`
	Verification *tregVerification `json:"verification"`
	DomainMatch  json.RawMessage   `json:"domain_match"`
}

type tregClient struct {
	baseURL    string
	token      string
	endUser    string
	maxCost    float64
	httpClient *http.Client
	cache      *Cache
}

func newTreg(cfg Config) (Provider, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = DefaultBaseURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("discovery: invalid treg base URL %q", cfg.BaseURL)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("discovery: invalid treg base URL scheme %q", u.Scheme)
	}
	base = strings.TrimRight(base, "/")

	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: DefaultTimeout}
	}
	maxCost := cfg.MaxCostUSD
	if maxCost == 0 {
		maxCost = DefaultMaxCostUSD
	}
	return &tregClient{
		baseURL:    base,
		token:      cfg.Token,
		endUser:    cfg.EndUser,
		maxCost:    maxCost,
		httpClient: hc,
		cache:      NewCache(DefaultCacheTTL),
	}, nil
}

func canonicalJSON(params any) ([]byte, error) {
	if params == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(params)
}

func hashToolParams(toolID string, body []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(toolID))
	h.Write(body)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func cacheKey(toolID string, body []byte) string {
	sum := hashToolParams(toolID, body)
	return hex.EncodeToString(sum[:])
}

func idempotencyKey(toolID string, body []byte) string {
	sum := hashToolParams(toolID, body)
	return "aran-" + hex.EncodeToString(sum[:])[:32]
}

// call performs one Treg HTTP call and returns the call record plus the raw
// provider response body. It does not consult the cache.
func (c *tregClient) call(ctx context.Context, toolID string, params any) (CallRecord, json.RawMessage, error) {
	body, err := canonicalJSON(params)
	if err != nil {
		return CallRecord{ToolID: toolID}, nil, fmt.Errorf("discovery: encode params for %s: %w", toolID, err)
	}
	return c.callBody(ctx, toolID, body)
}

func (c *tregClient) callBody(ctx context.Context, toolID string, body []byte) (CallRecord, json.RawMessage, error) {
	rec := CallRecord{ToolID: toolID}
	endpoint := c.baseURL + "/call/" + url.PathEscape(toolID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return rec, nil, fmt.Errorf("discovery: build request for %s: %w", toolID, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.endUser != "" {
		req.Header.Set("X-Treg-End-User", c.endUser)
	}
	req.Header.Set("X-Treg-Route-Max-Cost", strconv.FormatFloat(c.maxCost, 'f', -1, 64))
	req.Header.Set("Idempotency-Key", idempotencyKey(toolID, body))

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return rec, nil, fmt.Errorf("discovery: treg call %s: %w", toolID, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return rec, nil, fmt.Errorf("discovery: read treg response for %s: %w", toolID, err)
	}
	rawJSON := json.RawMessage(append([]byte(nil), raw...))

	meta := extractTregMeta(raw)
	rec.CallID = strings.TrimSpace(resp.Header.Get("X-Treg-Call-Id"))
	if rec.CallID == "" {
		rec.CallID = meta.CallID
	}
	if micro, ok := parseIntHeader(resp.Header.Get("X-Treg-Cost-Micro")); ok {
		rec.CostMicro = micro
	} else if micro, ok := meta.chargedMicro(); ok {
		rec.CostMicro = micro
	}

	resultState := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Treg-Result-State")))
	whose := strings.TrimSpace(resp.Header.Get("X-Treg-Error")) == "1" || bodySaysTregError(raw)
	rec.Outcome = responseOutcome(meta.Outcome, resultState, resp.StatusCode)

	switch resp.StatusCode {
	case http.StatusAccepted:
		apiErr := parseAPIError(resp.StatusCode, raw, whose, rec.CallID)
		if rec.Outcome == "" {
			rec.Outcome = "pending"
		}
		return rec, rawJSON, &PendingError{CallID: rec.CallID, API: apiErr}
	case http.StatusUnavailableForLegalReasons:
		apiErr := parseAPIError(resp.StatusCode, raw, whose, rec.CallID)
		return rec, rawJSON, apiErr
	case http.StatusPaymentRequired:
		apiErr := parseAPIError(resp.StatusCode, raw, whose, rec.CallID)
		return rec, rawJSON, apiErr
	case http.StatusTooManyRequests:
		apiErr := parseAPIError(resp.StatusCode, raw, whose, rec.CallID)
		return rec, rawJSON, &RateLimitError{
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), raw),
			API:        apiErr,
		}
	}

	if resultState == "empty" || strings.EqualFold(meta.Outcome, "empty") {
		rec.Outcome = "empty"
		return rec, rawJSON, nil
	}
	if resp.StatusCode >= 400 {
		apiErr := parseAPIError(resp.StatusCode, raw, whose, rec.CallID)
		return rec, rawJSON, apiErr
	}
	if rec.Outcome == "" {
		rec.Outcome = "ok"
	}
	return rec, rawJSON, nil
}

// callCached serves an identical lookup from the in-memory cache when fresh;
// successful responses (including empty misses) are cached for 24h.
func (c *tregClient) callCached(ctx context.Context, toolID string, params any) (CallRecord, json.RawMessage, error) {
	body, err := canonicalJSON(params)
	if err != nil {
		return CallRecord{ToolID: toolID}, nil, fmt.Errorf("discovery: encode params for %s: %w", toolID, err)
	}
	key := cacheKey(toolID, body)
	if c.cache != nil {
		if cached, ok := c.cache.Get(key); ok {
			return CallRecord{ToolID: toolID, Outcome: "cache"}, json.RawMessage(cached), nil
		}
	}
	rec, raw, err := c.callBody(ctx, toolID, body)
	if err == nil && c.cache != nil {
		c.cache.Put(key, raw)
	}
	return rec, raw, err
}

func responseOutcome(metaOutcome, resultState string, status int) string {
	if o := strings.ToLower(strings.TrimSpace(metaOutcome)); o != "" {
		return o
	}
	if resultState == "empty" {
		return "empty"
	}
	if status >= 200 && status < 300 {
		return "ok"
	}
	return "error"
}

func parseIntHeader(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	return int64(f), true
}

func (m tregMeta) chargedMicro() (int64, bool) {
	s := strings.TrimSpace(m.ChargedMicro.String())
	if s == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(f), true
	}
	return 0, false
}

func extractTregMeta(body []byte) tregMeta {
	var m tregMeta
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil {
		return m
	}
	if raw, ok := top["_treg"]; ok {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

func parseAPIError(status int, body []byte, whose bool, callID string) *APIError {
	e := &APIError{
		Status:     status,
		Message:    http.StatusText(status),
		WhoseError: whose,
		CallID:     callID,
	}
	messageFromBody := false

	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		if txt := strings.TrimSpace(string(body)); txt != "" {
			e.Message = txt
		}
		return e
	}

	if v, ok := jsonString(obj["code"]); ok && v != "" {
		e.Code = v
	}
	if v, ok := jsonString(obj["error_code"]); ok && v != "" && e.Code == "" {
		e.Code = v
	}
	for _, k := range []string{"message", "detail", "error_description"} {
		if v, ok := jsonString(obj[k]); ok && v != "" {
			e.Message = v
			messageFromBody = true
			break
		}
	}
	if raw, ok := obj["error"]; ok {
		if s, ok := jsonString(raw); ok && s != "" {
			if e.Code == "" {
				e.Code = s
			}
			if !messageFromBody {
				e.Message = s
				messageFromBody = true
			}
		} else {
			var nested map[string]json.RawMessage
			if json.Unmarshal(raw, &nested) == nil {
				if e.Code == "" {
					if v, ok := jsonString(nested["code"]); ok && v != "" {
						e.Code = v
					} else if v, ok := jsonString(nested["error_code"]); ok && v != "" {
						e.Code = v
					}
				}
				if !messageFromBody {
					for _, k := range []string{"message", "detail"} {
						if v, ok := jsonString(nested[k]); ok && v != "" {
							e.Message = v
							messageFromBody = true
							break
						}
					}
				}
			}
		}
	}
	if w, ok := jsonString(obj["whose_error"]); ok && strings.EqualFold(w, "treg") {
		e.WhoseError = true
	}
	return e
}

func bodySaysTregError(body []byte) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return false
	}
	if w, ok := jsonString(obj["whose_error"]); ok && strings.EqualFold(w, "treg") {
		return true
	}
	return false
}

func jsonString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func parseRetryAfter(header string, body []byte) time.Duration {
	if h := strings.TrimSpace(header); h != "" {
		if secs, err := strconv.ParseFloat(h, 64); err == nil && secs >= 0 {
			return time.Duration(secs * float64(time.Second))
		}
		if t, err := http.ParseTime(h); err == nil {
			d := time.Until(t)
			if d < 0 {
				d = 0
			}
			return d
		}
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) == nil {
		for _, k := range []string{"retry_after", "retry_after_seconds"} {
			raw, ok := obj[k]
			if !ok {
				continue
			}
			var f float64
			if json.Unmarshal(raw, &f) == nil && f >= 0 {
				return time.Duration(f * float64(time.Second))
			}
			if s, ok := jsonString(raw); ok {
				if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 {
					return time.Duration(f * float64(time.Second))
				}
			}
		}
	}
	return 0
}

func isFatal(err error) bool {
	return errors.Is(err, ErrOptedOut) ||
		errors.Is(err, ErrPending) ||
		errors.Is(err, ErrBudget) ||
		errors.Is(err, ErrRateLimited)
}

// FindContacts queries the routed people tools that fit the query and parses
// the results into scored contacts.
func (c *tregClient) FindContacts(ctx context.Context, q Query) (Result, error) {
	res := Result{Contacts: []Contact{}, Calls: []CallRecord{}}
	for _, toolID := range selectTools(q) {
		params := paramsForTool(toolID, q)
		rec, raw, err := c.callCached(ctx, toolID, params)
		res.Calls = append(res.Calls, rec)
		if rec.CostMicro > 0 {
			res.CostMicro += rec.CostMicro
		}
		if err != nil {
			return res, err
		}
		res.Contacts = mergeContacts(res.Contacts, parseContacts(raw, toolID))
	}
	return res, nil
}

func selectTools(q Query) []string {
	var tools []string
	if q.Name != "" || q.Company != "" || q.Domain != "" {
		tools = append(tools, toolEmailFind)
	}
	if q.Phone != "" || q.Name != "" {
		tools = append(tools, toolPhoneFind)
	}
	if len(tools) == 0 {
		tools = append(tools, toolPeopleSearch)
	}
	return tools
}

func paramsForTool(toolID string, q Query) map[string]any {
	p := map[string]any{}
	switch toolID {
	case toolEmailFind:
		if q.Name != "" {
			p["full_name"] = q.Name
		}
		if q.Domain != "" {
			p["domain"] = q.Domain
		}
	case toolPhoneFind:
		if q.Name != "" {
			p["full_name"] = q.Name
		}
		if q.Domain != "" {
			p["domain"] = q.Domain
		}
		if q.Email != "" {
			p["email"] = q.Email
		}
		if q.Phone != "" {
			p["phone"] = q.Phone
		}
	case toolPeopleSearch:
		if q.Name != "" {
			p["full_name"] = q.Name
		}
		if q.Domain != "" {
			p["company_domain"] = q.Domain
		}
		var parts []string
		for _, s := range []string{q.Company, q.Email, q.Phone, q.Address} {
			if s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			p["q"] = strings.Join(parts, " ")
		}
	}
	return p
}

// VerifyEmail calls treg.people.email.verify and maps the verdict. A response
// with no recognizable verdict is reported as "unknown".
func (c *tregClient) VerifyEmail(ctx context.Context, email string) (Verification, error) {
	params := map[string]any{"email": strings.TrimSpace(email)}
	_, raw, err := c.callCached(ctx, toolEmailVerify, params)
	if err != nil {
		return Verification{}, err
	}
	verdict := extractVerifyVerdict(raw)
	v := Verification{Verdict: verdict}
	if len(raw) > 0 {
		v.Raw = append(json.RawMessage(nil), raw...)
	}
	return v, nil
}

// ResolveCompany looks the company up in the registry, then fetches officers
// and owners. Partial failures leave the fields collected so far and only
// return an error when nothing succeeded (or a fatal client error occurs).
func (c *tregClient) ResolveCompany(ctx context.Context, name, domain string) (CompanyInfo, error) {
	info := CompanyInfo{Name: strings.TrimSpace(name)}
	var firstErr error
	successes := 0

	query := strings.TrimSpace(name)
	if query == "" {
		query = strings.TrimSpace(domain)
	}
	searchParams := map[string]any{}
	if query != "" {
		searchParams["query"] = query
	}
	_, raw, err := c.callCached(ctx, toolRegistry, searchParams)
	var jurisdiction, number string
	if err != nil {
		firstErr = err
		if isFatal(err) {
			return info, err
		}
	} else {
		successes++
		info, jurisdiction, number = parseRegistryInfo(raw, info.Name)
		if jurisdiction != "" && number != "" {
			roleParams := map[string]any{"jurisdiction": jurisdiction, "company_number": number}
			return c.companyRoles(ctx, info, roleParams, successes, firstErr)
		}
	}

	companyName := info.Name
	if companyName == "" {
		companyName = strings.TrimSpace(name)
	}
	roleParams := map[string]any{}
	if companyName != "" {
		roleParams["company_name"] = companyName
		roleParams["name"] = companyName
	}
	return c.companyRoles(ctx, info, roleParams, successes, firstErr)
}

func (c *tregClient) companyRoles(ctx context.Context, info CompanyInfo, roleParams map[string]any, successes int, firstErr error) (CompanyInfo, error) {
	for _, step := range []struct {
		tool string
		dst  *[]string
	}{
		{toolOfficers, &info.Officers},
		{toolOwners, &info.Owners},
	} {
		_, raw, err := c.callCached(ctx, step.tool, roleParams)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if isFatal(err) {
				return info, err
			}
			continue
		}
		successes++
		*step.dst = parseNames(raw)
	}
	if successes == 0 && firstErr != nil {
		return info, firstErr
	}
	return info, nil
}

func parseRegistryInfo(raw []byte, fallbackName string) (CompanyInfo, string, string) {
	info := CompanyInfo{Name: fallbackName}
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return info, "", ""
	}
	// Prefer output when the routed envelope is present.
	if m, ok := root.(map[string]any); ok {
		if out, ok := m["output"]; ok {
			root = out
		}
	}
	obj := findCompanyObject(root)
	if obj == nil {
		return info, "", ""
	}
	if v := firstString(obj, "legal_name", "company_name", "display_name", "name"); v != "" {
		info.Name = v
	} else if info.Name == "" {
		info.Name = fallbackName
	}
	info.RegistryID = firstString(obj, "registry_id", "company_number", "companyNumber", "id", "number", "registration_number", "cin")
	info.Status = firstString(obj, "status", "company_status", "registry_status", "state")
	jurisdiction := firstString(obj, "jurisdiction")
	number := firstString(obj, "company_number", "companyNumber", "registration_number", "registry_id")
	return info, jurisdiction, number
}

func findCompanyObject(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		if looksLikeCompany(x) {
			return x
		}
		for _, k := range []string{"data", "results", "companies", "items", "records", "output"} {
			if child, ok := x[k]; ok {
				if obj := findCompanyObject(child); obj != nil {
					return obj
				}
			}
		}
		for k, child := range x {
			if k == "_treg" || k == "raw" {
				continue
			}
			if obj := findCompanyObject(child); obj != nil {
				return obj
			}
		}
	case []any:
		for _, item := range x {
			if obj := findCompanyObject(item); obj != nil {
				return obj
			}
		}
	}
	return nil
}

func looksLikeCompany(m map[string]any) bool {
	if _, ok := m["company_number"]; ok {
		return true
	}
	if _, ok := m["companyNumber"]; ok {
		return true
	}
	if _, ok := m["registry_id"]; ok {
		return true
	}
	if _, ok := m["legal_name"]; ok {
		return true
	}
	if _, ok := m["company_name"]; ok {
		return true
	}
	return false
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

var nameListKeyOrder = []string{
	"officers", "owners", "names", "people", "data", "results", "items",
	"list", "shareholders", "declared_ubo", "calculated_ubo",
}

func orderedMapKeys(m map[string]any, priority []string) []string {
	keys := make([]string, 0, len(m))
	seen := make(map[string]bool, len(m))
	for _, k := range priority {
		if _, ok := m[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	rest := make([]string, 0, len(m)-len(keys))
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

func parseNames(raw []byte) []string {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	var names []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[strings.ToLower(s)] {
			return
		}
		seen[strings.ToLower(s)] = true
		names = append(names, s)
	}
	primary := map[string]bool{
		"name": true, "full_name": true, "officer_name": true, "person_name": true, "member_name": true,
	}
	listKeys := map[string]bool{
		"officers": true, "owners": true, "names": true, "people": true, "data": true,
		"results": true, "items": true, "list": true, "shareholders": true,
		"declared_ubo": true, "calculated_ubo": true,
	}
	var walk func(v any, parentKey string)
	walk = func(v any, parentKey string) {
		switch x := v.(type) {
		case map[string]any:
			for _, k := range orderedMapKeys(x, nameListKeyOrder) {
				child := x[k]
				if k == "_treg" || k == "raw" {
					continue
				}
				if ls, ok := child.(string); ok {
					if primary[k] {
						add(ls)
					}
					continue
				}
				walk(child, k)
			}
		case []any:
			for _, item := range x {
				if s, ok := item.(string); ok {
					if listKeys[parentKey] {
						add(s)
					}
					continue
				}
				walk(item, parentKey)
			}
		}
	}
	if m, ok := root.(map[string]any); ok {
		if out, ok := m["output"]; ok {
			walk(out, "output")
		} else {
			walk(m, "")
		}
	} else {
		walk(root, "")
	}
	if len(names) > 0 {
		return names
	}
	// Best-effort fallback for shapes that only use legal/display names.
	fallbackKeys := map[string]bool{
		"legal_name": true, "display_name": true, "company_name": true,
	}
	var walk2 func(v any)
	walk2 = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				if k == "_treg" || k == "raw" {
					continue
				}
				if s, ok := child.(string); ok {
					if fallbackKeys[k] {
						add(s)
					}
					continue
				}
				walk2(child)
			}
		case []any:
			for _, item := range x {
				walk2(item)
			}
		}
	}
	walk2(root)
	return names
}

// --- contact parsing and scoring ---

func parseContacts(raw []byte, toolID string) []Contact {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	topVerdict := ""
	var scope any = root
	if m, ok := root.(map[string]any); ok {
		if t, ok := m["_treg"].(map[string]any); ok {
			if v, ok := t["verification"].(map[string]any); ok {
				if s, ok := v["verdict"].(string); ok {
					if nv, ok := normalizeVerdict(s); ok {
						topVerdict = nv
					}
				}
			}
		}
		if out, ok := m["output"]; ok {
			scope = out
		}
	}
	var out []Contact
	walkContacts(scope, toolID, topVerdict, &out)
	return out
}

func walkContacts(v any, toolID, topVerdict string, out *[]Contact) {
	switch x := v.(type) {
	case map[string]any:
		verdict := topVerdict
		if rv, ok := rowVerdict(x); ok {
			verdict = rv
		}
		if verdict == "" {
			verdict = "unverified"
		}
		role := firstString(x, "role", "title", "position", "job_title")
		base := contactFromRow(x, toolID, role, verdict)
		*out = append(*out, base...)
		for k, child := range x {
			if k == "_treg" || k == "raw" {
				continue
			}
			if isContactField(k) {
				// String values were consumed above; arrays of strings are
				// handled here with the row's role and verdict.
				switch child := child.(type) {
				case []any:
					for _, item := range child {
						if s, ok := item.(string); ok {
							s = strings.TrimSpace(s)
							if s == "" {
								continue
							}
							kind := "email"
							if isPhoneField(k) {
								kind = "phone"
							}
							*out = append(*out, Contact{
								Kind:         kind,
								Value:        s,
								Role:         role,
								Source:       toolID,
								Verification: verdict,
								Confidence:   confidenceFor(verdict, role),
							})
							continue
						}
						walkContacts(item, toolID, verdict, out)
					}
				case map[string]any:
					walkContacts(child, toolID, verdict, out)
				}
				continue
			}
			walkContacts(child, toolID, topVerdict, out)
		}
	case []any:
		for _, item := range x {
			walkContacts(item, toolID, topVerdict, out)
		}
	}
}

func contactFromRow(m map[string]any, toolID, role, verdict string) []Contact {
	var out []Contact
	for _, key := range []string{"email", "email_address", "work_email"} {
		if s, ok := m[key].(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, Contact{
					Kind:         "email",
					Value:        s,
					Role:         role,
					Source:       toolID,
					Verification: verdict,
					Confidence:   confidenceFor(verdict, role),
				})
			}
		}
	}
	for _, key := range []string{"phone", "phone_number", "mobile", "direct_phone"} {
		if s, ok := m[key].(string); ok {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, Contact{
					Kind:         "phone",
					Value:        s,
					Role:         role,
					Source:       toolID,
					Verification: verdict,
					Confidence:   confidenceFor(verdict, role),
				})
			}
		}
	}
	return out
}

func isEmailField(k string) bool {
	switch strings.ToLower(k) {
	case "email", "email_address", "work_email", "emails":
		return true
	}
	return false
}

func isPhoneField(k string) bool {
	switch strings.ToLower(k) {
	case "phone", "phone_number", "phone_numbers", "mobile", "direct_phone", "phones":
		return true
	}
	return false
}

func isContactField(k string) bool {
	return isEmailField(k) || isPhoneField(k)
}

func rowVerdict(m map[string]any) (string, bool) {
	if v, ok := m["verification"]; ok {
		switch x := v.(type) {
		case map[string]any:
			if s, ok := x["verdict"].(string); ok {
				if nv, ok := normalizeVerdict(s); ok {
					return nv, true
				}
			}
		case string:
			if nv, ok := normalizeVerdict(x); ok {
				return nv, true
			}
		}
	}
	for _, k := range []string{"verdict", "email_status", "phone_status", "status"} {
		if s, ok := m[k].(string); ok {
			if nv, ok := normalizeVerdict(s); ok {
				return nv, true
			}
		}
	}
	return "", false
}

func normalizeVerdict(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "valid", "deliverable":
		return "valid", true
	case "catch_all", "catchall", "accept_all", "acceptall", "accept-all":
		return "catch_all", true
	case "risky":
		return "risky", true
	case "unknown":
		return "unknown", true
	case "invalid", "undeliverable", "dead", "bounced", "bounce", "hard_bounce":
		return "invalid", true
	case "unverified":
		return "unverified", true
	}
	return "", false
}

func confidenceFor(verdict, role string) float64 {
	base := 0.2
	switch verdict {
	case "valid":
		base = 0.9
	case "catch_all":
		base = 0.5
	case "risky":
		base = 0.4
	case "unknown":
		base = 0.3
	case "unverified":
		base = 0.2
	case "invalid":
		base = 0.0
	}
	if base > 0 && isSeniorRole(role) {
		base += 0.05
		if base > 1 {
			base = 1
		}
	}
	return base
}

func isSeniorRole(role string) bool {
	role = strings.ToLower(role)
	if role == "" {
		return false
	}
	return strings.Contains(role, "officer") ||
		strings.Contains(role, "owner") ||
		strings.Contains(role, "founder")
}

func mergeContacts(dst, src []Contact) []Contact {
	idx := make(map[string]int, len(dst))
	for i, c := range dst {
		idx[contactKey(c)] = i
	}
	for _, c := range src {
		k := contactKey(c)
		if i, ok := idx[k]; ok {
			existing := dst[i]
			if c.Confidence > existing.Confidence {
				dst[i] = c
			} else if c.Confidence == existing.Confidence && existing.Role == "" && c.Role != "" {
				existing.Role = c.Role
				dst[i] = existing
			}
			continue
		}
		idx[k] = len(dst)
		dst = append(dst, c)
	}
	return dst
}

func contactKey(c Contact) string {
	return strings.ToLower(c.Kind) + "\x00" + strings.ToLower(strings.TrimSpace(c.Value))
}

func extractVerifyVerdict(raw []byte) string {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return "unknown"
	}
	m, ok := root.(map[string]any)
	if !ok {
		return "unknown"
	}
	if t, ok := m["_treg"].(map[string]any); ok {
		if v, ok := t["verification"].(map[string]any); ok {
			if s, ok := v["verdict"].(string); ok {
				if nv, ok := normalizeVerdict(s); ok {
					return nv
				}
			}
		}
	}
	if scope, ok := m["output"]; ok {
		if v := findVerdictValue(scope); v != "" {
			return v
		}
	}
	if v := findVerdictValue(m); v != "" {
		return v
	}
	return "unknown"
}

func findVerdictValue(v any) string {
	switch x := v.(type) {
	case map[string]any:
		for _, k := range []string{"verdict", "email_status"} {
			if s, ok := x[k].(string); ok {
				if nv, ok := normalizeVerdict(s); ok {
					return nv
				}
			}
		}
		if ver, ok := x["verification"]; ok {
			if mm, ok := ver.(map[string]any); ok {
				if s, ok := mm["verdict"].(string); ok {
					if nv, ok := normalizeVerdict(s); ok {
						return nv
					}
				}
			}
		}
		for _, k := range []string{"status", "result"} {
			if s, ok := x[k].(string); ok {
				if nv, ok := normalizeVerdict(s); ok {
					return nv
				}
			}
		}
		for k, child := range x {
			if k == "_treg" || k == "raw" {
				continue
			}
			switch child.(type) {
			case map[string]any, []any:
				if got := findVerdictValue(child); got != "" {
					return got
				}
			}
		}
	case []any:
		for _, item := range x {
			if got := findVerdictValue(item); got != "" {
				return got
			}
		}
	}
	return ""
}
