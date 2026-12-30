package store

import (
	"context"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ProviderConfig is one org's configured model provider. Secret holds the
// sealed ciphertext (nil when the provider uses OAuth tokens only).
type ProviderConfig struct {
	OrgID     types.ID
	Provider  string // org-chosen name, e.g. "anthropic-main"
	Kind      string // openai | anthropic | openai_compat | codex_oauth | claude_oauth
	BaseURL   string
	Model     string
	Secret    []byte
	OAuthMeta string
	TosAckVer int
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// MailConfig is the org's sending mailbox.
type MailConfig struct {
	OrgID     types.ID
	Kind      string // gmail | smtp
	Address   string
	Secret    []byte
	Meta      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TregConfig is the org's contact-discovery credentials.
type TregConfig struct {
	OrgID     types.ID
	Mode      string // end_user | own_token | platform
	Secret    []byte
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ControlExt is the control-database surface beyond identity and tenancy:
// per-org provider, mail and lookup configuration.
type ControlExt interface {
	PutProviderConfig(ctx context.Context, c ProviderConfig) error
	GetProviderConfig(ctx context.Context, orgID types.ID, provider string) (ProviderConfig, error)
	ListProviderConfigs(ctx context.Context, orgID types.ID) ([]ProviderConfig, error)
	DeleteProviderConfig(ctx context.Context, orgID types.ID, provider string) error

	PutMailConfig(ctx context.Context, c MailConfig) error
	GetMailConfig(ctx context.Context, orgID types.ID) (MailConfig, error)
	DeleteMailConfig(ctx context.Context, orgID types.ID) error

	PutTregConfig(ctx context.Context, c TregConfig) error
	GetTregConfig(ctx context.Context, orgID types.ID) (TregConfig, error)
	DeleteTregConfig(ctx context.Context, orgID types.ID) error
}

// ControlExtOf returns the extended control surface when available.
func ControlExtOf(c *Control) (ControlExt, bool) {
	e, ok := any(c).(ControlExt)
	return e, ok
}
