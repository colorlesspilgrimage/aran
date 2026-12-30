package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

var ErrNotImplemented = errors.New("discovery: not implemented")

// Query is what we know about the debtor before a lookup.
type Query struct {
	Name    string `json:"name,omitempty"`
	Company string `json:"company,omitempty"`
	Domain  string `json:"domain,omitempty"`
	Email   string `json:"email,omitempty"`
	Phone   string `json:"phone,omitempty"`
	Address string `json:"address,omitempty"`
}

type Contact struct {
	Kind         string  `json:"kind"` // email | phone | address | social
	Value        string  `json:"value"`
	Role         string  `json:"role,omitempty"`
	Source       string  `json:"source"` // e.g. treg.people.email.find
	Verification string  `json:"verification"`
	Confidence   float64 `json:"confidence"`
}

type CallRecord struct {
	ToolID    string `json:"tool_id"`
	CallID    string `json:"call_id"`
	CostMicro int64  `json:"cost_micro"`
	Outcome   string `json:"outcome"`
}

type Result struct {
	Contacts  []Contact    `json:"contacts"`
	Calls     []CallRecord `json:"calls"`
	CostMicro int64        `json:"cost_micro"`
}

type Verification struct {
	Verdict string          `json:"verdict"` // valid | catch_all | risky | unknown | invalid
	Raw     json.RawMessage `json:"raw,omitempty"`
}

type CompanyInfo struct {
	Name       string   `json:"name"`
	RegistryID string   `json:"registry_id,omitempty"`
	Status     string   `json:"status,omitempty"`
	Officers   []string `json:"officers,omitempty"`
	Owners     []string `json:"owners,omitempty"`
}

// Provider is a contact-discovery backend. The Treg implementation is the only one in v1.
type Provider interface {
	FindContacts(ctx context.Context, q Query) (Result, error)
	VerifyEmail(ctx context.Context, email string) (Verification, error)
	ResolveCompany(ctx context.Context, name, domain string) (CompanyInfo, error)
}

// Config for the Treg client.
type Config struct {
	BaseURL    string  `json:"base_url"` // default https://treg.to
	Token      string  `json:"token"`
	EndUser    string  `json:"end_user,omitempty"` // Managed Auth: X-Treg-End-User
	MaxCostUSD float64 `json:"max_cost_usd"`       // X-Treg-Route-Max-Cost per call
	HTTPClient *http.Client
}

// NewTreg returns a Provider backed by the Treg HTTP API.
func NewTreg(cfg Config) (Provider, error) {
	return nil, ErrNotImplemented
}
