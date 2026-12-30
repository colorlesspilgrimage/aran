package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

var _ ControlExt = (*Control)(nil)

// --- helpers ---

func configBoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func isForeignKeyConstraint(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "foreign key constraint")
}

// missingOrg wraps a foreign-key violation as ErrNotFound while keeping the
// underlying sqlite constraint error in the chain.
func missingOrg(orgID types.ID, err error) error {
	return fmt.Errorf("%w: org %s does not exist: %w", ErrNotFound, orgID, err)
}

func configTime(s string) (time.Time, error) {
	return parseTime(s)
}

// --- provider config ---

const providerConfigCols = `provider, kind, base_url, model, secret_ciphertext, oauth_meta, tos_ack_version, enabled, created_at, updated_at`

func scanProviderConfig(sc rowScanner, orgID types.ID) (ProviderConfig, error) {
	var cfg ProviderConfig
	var secret []byte
	var tosAck, enabled int
	var created, updated string
	if err := sc.Scan(&cfg.Provider, &cfg.Kind, &cfg.BaseURL, &cfg.Model,
		&secret, &cfg.OAuthMeta, &tosAck, &enabled, &created, &updated); err != nil {
		return ProviderConfig{}, err
	}
	ct, err := configTime(created)
	if err != nil {
		return ProviderConfig{}, err
	}
	ut, err := configTime(updated)
	if err != nil {
		return ProviderConfig{}, err
	}
	cfg.OrgID = orgID
	cfg.Secret = secret
	cfg.TosAckVer = tosAck
	cfg.Enabled = enabled != 0
	cfg.CreatedAt = ct
	cfg.UpdatedAt = ut
	return cfg, nil
}

func (c *Control) PutProviderConfig(ctx context.Context, cfg ProviderConfig) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	now := fmtTime(c.now())
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO org_provider_config
			(org_id, provider, kind, base_url, model, secret_ciphertext, oauth_meta, tos_ack_version, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(org_id, provider) DO UPDATE SET
			kind = excluded.kind,
			base_url = excluded.base_url,
			model = excluded.model,
			secret_ciphertext = excluded.secret_ciphertext,
			oauth_meta = excluded.oauth_meta,
			tos_ack_version = excluded.tos_ack_version,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at`,
		string(cfg.OrgID), cfg.Provider, cfg.Kind, cfg.BaseURL, cfg.Model,
		cfg.Secret, cfg.OAuthMeta, cfg.TosAckVer, configBoolInt(cfg.Enabled), now, now)
	if err != nil {
		if isForeignKeyConstraint(err) {
			return missingOrg(cfg.OrgID, err)
		}
		return fmt.Errorf("store: put provider config: %w", err)
	}
	return nil
}

func (c *Control) GetProviderConfig(ctx context.Context, orgID types.ID, provider string) (ProviderConfig, error) {
	if c == nil || c.db == nil {
		return ProviderConfig{}, errors.New("store: control database is not open")
	}
	row := c.db.QueryRowContext(ctx,
		`SELECT `+providerConfigCols+` FROM org_provider_config WHERE org_id = ? AND provider = ?`,
		string(orgID), provider)
	cfg, err := scanProviderConfig(row, orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return ProviderConfig{}, notFound(fmt.Sprintf("provider config org=%s provider=%s", orgID, provider))
	}
	if err != nil {
		return ProviderConfig{}, fmt.Errorf("store: get provider config: %w", err)
	}
	return cfg, nil
}

func (c *Control) ListProviderConfigs(ctx context.Context, orgID types.ID) ([]ProviderConfig, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("store: control database is not open")
	}
	rows, err := c.db.QueryContext(ctx,
		`SELECT `+providerConfigCols+` FROM org_provider_config WHERE org_id = ? ORDER BY provider ASC`,
		string(orgID))
	if err != nil {
		return nil, fmt.Errorf("store: list provider configs: %w", err)
	}
	defer rows.Close()

	out := []ProviderConfig{}
	for rows.Next() {
		cfg, err := scanProviderConfig(rows, orgID)
		if err != nil {
			return nil, fmt.Errorf("store: scan provider config: %w", err)
		}
		out = append(out, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list provider configs: %w", err)
	}
	return out, nil
}

func (c *Control) DeleteProviderConfig(ctx context.Context, orgID types.ID, provider string) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	if _, err := c.db.ExecContext(ctx,
		`DELETE FROM org_provider_config WHERE org_id = ? AND provider = ?`,
		string(orgID), provider); err != nil {
		return fmt.Errorf("store: delete provider config: %w", err)
	}
	return nil
}

// --- mail config ---

const mailConfigCols = `kind, address, secret_ciphertext, meta, created_at, updated_at`

func scanMailConfig(sc rowScanner, orgID types.ID) (MailConfig, error) {
	var cfg MailConfig
	var secret []byte
	var created, updated string
	if err := sc.Scan(&cfg.Kind, &cfg.Address, &secret, &cfg.Meta, &created, &updated); err != nil {
		return MailConfig{}, err
	}
	ct, err := configTime(created)
	if err != nil {
		return MailConfig{}, err
	}
	ut, err := configTime(updated)
	if err != nil {
		return MailConfig{}, err
	}
	cfg.OrgID = orgID
	cfg.Secret = secret
	cfg.CreatedAt = ct
	cfg.UpdatedAt = ut
	return cfg, nil
}

func (c *Control) PutMailConfig(ctx context.Context, cfg MailConfig) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	now := fmtTime(c.now())
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO org_mail_config
			(org_id, kind, address, secret_ciphertext, meta, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(org_id) DO UPDATE SET
			kind = excluded.kind,
			address = excluded.address,
			secret_ciphertext = excluded.secret_ciphertext,
			meta = excluded.meta,
			updated_at = excluded.updated_at`,
		string(cfg.OrgID), cfg.Kind, cfg.Address, cfg.Secret, cfg.Meta, now, now)
	if err != nil {
		if isForeignKeyConstraint(err) {
			return missingOrg(cfg.OrgID, err)
		}
		return fmt.Errorf("store: put mail config: %w", err)
	}
	return nil
}

func (c *Control) GetMailConfig(ctx context.Context, orgID types.ID) (MailConfig, error) {
	if c == nil || c.db == nil {
		return MailConfig{}, errors.New("store: control database is not open")
	}
	row := c.db.QueryRowContext(ctx,
		`SELECT `+mailConfigCols+` FROM org_mail_config WHERE org_id = ?`, string(orgID))
	cfg, err := scanMailConfig(row, orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return MailConfig{}, notFound(fmt.Sprintf("mail config org=%s", orgID))
	}
	if err != nil {
		return MailConfig{}, fmt.Errorf("store: get mail config: %w", err)
	}
	return cfg, nil
}

func (c *Control) DeleteMailConfig(ctx context.Context, orgID types.ID) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	if _, err := c.db.ExecContext(ctx,
		`DELETE FROM org_mail_config WHERE org_id = ?`, string(orgID)); err != nil {
		return fmt.Errorf("store: delete mail config: %w", err)
	}
	return nil
}

// --- treg config ---

const tregConfigCols = `mode, secret_ciphertext, created_at, updated_at`

func scanTregConfig(sc rowScanner, orgID types.ID) (TregConfig, error) {
	var cfg TregConfig
	var secret []byte
	var created, updated string
	if err := sc.Scan(&cfg.Mode, &secret, &created, &updated); err != nil {
		return TregConfig{}, err
	}
	ct, err := configTime(created)
	if err != nil {
		return TregConfig{}, err
	}
	ut, err := configTime(updated)
	if err != nil {
		return TregConfig{}, err
	}
	cfg.OrgID = orgID
	cfg.Secret = secret
	cfg.CreatedAt = ct
	cfg.UpdatedAt = ut
	return cfg, nil
}

func (c *Control) PutTregConfig(ctx context.Context, cfg TregConfig) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	now := fmtTime(c.now())
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO org_treg_config
			(org_id, mode, secret_ciphertext, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(org_id) DO UPDATE SET
			mode = excluded.mode,
			secret_ciphertext = excluded.secret_ciphertext,
			updated_at = excluded.updated_at`,
		string(cfg.OrgID), cfg.Mode, cfg.Secret, now, now)
	if err != nil {
		if isForeignKeyConstraint(err) {
			return missingOrg(cfg.OrgID, err)
		}
		return fmt.Errorf("store: put treg config: %w", err)
	}
	return nil
}

func (c *Control) GetTregConfig(ctx context.Context, orgID types.ID) (TregConfig, error) {
	if c == nil || c.db == nil {
		return TregConfig{}, errors.New("store: control database is not open")
	}
	row := c.db.QueryRowContext(ctx,
		`SELECT `+tregConfigCols+` FROM org_treg_config WHERE org_id = ?`, string(orgID))
	cfg, err := scanTregConfig(row, orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return TregConfig{}, notFound(fmt.Sprintf("treg config org=%s", orgID))
	}
	if err != nil {
		return TregConfig{}, fmt.Errorf("store: get treg config: %w", err)
	}
	return cfg, nil
}

func (c *Control) DeleteTregConfig(ctx context.Context, orgID types.ID) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	if _, err := c.db.ExecContext(ctx,
		`DELETE FROM org_treg_config WHERE org_id = ?`, string(orgID)); err != nil {
		return fmt.Errorf("store: delete treg config: %w", err)
	}
	return nil
}
