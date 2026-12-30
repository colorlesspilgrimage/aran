package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- ControlRepo ---

func (c *Control) CreateUser(ctx context.Context, email, name string) (types.User, error) {
	if c == nil || c.db == nil {
		return types.User{}, errors.New("store: control database is not open")
	}
	u := types.User{
		ID:        types.NewID("usr"),
		Email:     email,
		Name:      name,
		CreatedAt: c.now(),
	}
	_, err := c.db.ExecContext(ctx,
		`INSERT INTO user (id, email, name, created_at) VALUES (?, ?, ?, ?)`,
		string(u.ID), u.Email, u.Name, fmtTime(u.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.User{}, duplicate(fmt.Sprintf("user email %q", email), err)
		}
		return types.User{}, fmt.Errorf("store: create user: %w", err)
	}
	return u, nil
}

const userCols = `id, email, name, created_at`

func scanUser(sc rowScanner) (types.User, error) {
	var u types.User
	var id, email, name, created string
	if err := sc.Scan(&id, &email, &name, &created); err != nil {
		return types.User{}, err
	}
	t, err := parseTime(created)
	if err != nil {
		return types.User{}, err
	}
	u = types.User{ID: types.ID(id), Email: email, Name: name, CreatedAt: t}
	return u, nil
}

func (c *Control) UserByEmail(ctx context.Context, email string) (types.User, error) {
	if c == nil || c.db == nil {
		return types.User{}, errors.New("store: control database is not open")
	}
	// email column is COLLATE NOCASE, so = matches case-insensitively.
	u, err := scanUser(c.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM user WHERE email = ?`, email))
	if errors.Is(err, sql.ErrNoRows) {
		return types.User{}, notFound("user by email " + email)
	}
	if err != nil {
		return types.User{}, fmt.Errorf("store: user by email: %w", err)
	}
	return u, nil
}

func (c *Control) UserByID(ctx context.Context, id types.ID) (types.User, error) {
	if c == nil || c.db == nil {
		return types.User{}, errors.New("store: control database is not open")
	}
	u, err := scanUser(c.db.QueryRowContext(ctx,
		`SELECT `+userCols+` FROM user WHERE id = ?`, string(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return types.User{}, notFound("user " + id.String())
	}
	if err != nil {
		return types.User{}, fmt.Errorf("store: user by id: %w", err)
	}
	return u, nil
}

func (c *Control) CreateOrg(ctx context.Context, name string, ownerID types.ID) (types.Org, error) {
	if c == nil || c.db == nil {
		return types.Org{}, errors.New("store: control database is not open")
	}
	now := c.now()
	org := types.Org{
		ID:        types.NewID("org"),
		Name:      name,
		CreatedAt: now,
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return types.Org{}, fmt.Errorf("store: create org: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO org (id, name, created_at) VALUES (?, ?, ?)`,
		string(org.ID), org.Name, fmtTime(now)); err != nil {
		return types.Org{}, fmt.Errorf("store: insert org: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO membership (org_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		string(org.ID), string(ownerID), string(types.RoleOwner), fmtTime(now)); err != nil {
		return types.Org{}, fmt.Errorf("store: insert owner membership: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.Org{}, fmt.Errorf("store: create org commit: %w", err)
	}
	return org, nil
}

func (c *Control) AddMembership(ctx context.Context, orgID, userID types.ID, role types.Role) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	_, err := c.db.ExecContext(ctx,
		`INSERT INTO membership (org_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		string(orgID), string(userID), string(role), fmtTime(c.now()))
	if err != nil {
		if isUniqueConstraint(err) {
			return duplicate(fmt.Sprintf("membership org=%s user=%s", orgID, userID), err)
		}
		return fmt.Errorf("store: add membership: %w", err)
	}
	return nil
}

func (c *Control) Membership(ctx context.Context, orgID, userID types.ID) (types.Membership, error) {
	if c == nil || c.db == nil {
		return types.Membership{}, errors.New("store: control database is not open")
	}
	var role, created string
	err := c.db.QueryRowContext(ctx,
		`SELECT role, created_at FROM membership WHERE org_id = ? AND user_id = ?`,
		string(orgID), string(userID)).Scan(&role, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return types.Membership{}, notFound(fmt.Sprintf("membership org=%s user=%s", orgID, userID))
	}
	if err != nil {
		return types.Membership{}, fmt.Errorf("store: membership: %w", err)
	}
	t, err := parseTime(created)
	if err != nil {
		return types.Membership{}, err
	}
	return types.Membership{
		OrgID:     orgID,
		UserID:    userID,
		Role:      types.Role(role),
		CreatedAt: t,
	}, nil
}

func (c *Control) OrgsForUser(ctx context.Context, userID types.ID) ([]types.Org, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("store: control database is not open")
	}
	rows, err := c.db.QueryContext(ctx, `
		SELECT o.id, o.name, o.created_at, o.rowid
		FROM org o JOIN membership m ON m.org_id = o.id
		WHERE m.user_id = ?`, string(userID))
	if err != nil {
		return nil, fmt.Errorf("store: orgs for user: %w", err)
	}
	defer rows.Close()

	type orgRow struct {
		org   types.Org
		rowid int64
	}
	var out []orgRow
	for rows.Next() {
		var id, name, created string
		var rowid int64
		if err := rows.Scan(&id, &name, &created, &rowid); err != nil {
			return nil, fmt.Errorf("store: scan org: %w", err)
		}
		t, err := parseTime(created)
		if err != nil {
			return nil, err
		}
		out = append(out, orgRow{org: types.Org{ID: types.ID(id), Name: name, CreatedAt: t}, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.org.CreatedAt.Equal(b.org.CreatedAt) {
			return a.org.CreatedAt.Before(b.org.CreatedAt)
		}
		return a.rowid < b.rowid
	})
	orgs := make([]types.Org, len(out))
	for i := range out {
		orgs[i] = out[i].org
	}
	return orgs, nil
}

// ListOrgs returns every org in the control database, oldest first. It is an
// additive helper on the concrete store (not part of ControlRepo) used by the
// admin and migrate commands.
func (c *Control) ListOrgs(ctx context.Context) ([]types.Org, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("store: control database is not open")
	}
	rows, err := c.db.QueryContext(ctx, `SELECT id, name, created_at, rowid FROM org`)
	if err != nil {
		return nil, fmt.Errorf("store: list orgs: %w", err)
	}
	defer rows.Close()

	type orgRow struct {
		org   types.Org
		rowid int64
	}
	var out []orgRow
	for rows.Next() {
		var id, name, created string
		var rowid int64
		if err := rows.Scan(&id, &name, &created, &rowid); err != nil {
			return nil, fmt.Errorf("store: scan org: %w", err)
		}
		t, err := parseTime(created)
		if err != nil {
			return nil, err
		}
		out = append(out, orgRow{org: types.Org{ID: types.ID(id), Name: name, CreatedAt: t}, rowid: rowid})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.org.CreatedAt.Equal(b.org.CreatedAt) {
			return a.org.CreatedAt.Before(b.org.CreatedAt)
		}
		return a.rowid < b.rowid
	})
	orgs := make([]types.Org, len(out))
	for i := range out {
		orgs[i] = out[i].org
	}
	return orgs, nil
}

func (c *Control) CreateSession(ctx context.Context, userID types.ID, tokenHash string, expires time.Time) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	_, err := c.db.ExecContext(ctx,
		`INSERT INTO session (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		tokenHash, string(userID), fmtTime(expires), fmtTime(c.now()))
	if err != nil {
		if isUniqueConstraint(err) {
			return duplicate("session token", err)
		}
		return fmt.Errorf("store: create session: %w", err)
	}
	return nil
}

func (c *Control) SessionUser(ctx context.Context, tokenHash string, now time.Time) (types.User, error) {
	if c == nil || c.db == nil {
		return types.User{}, errors.New("store: control database is not open")
	}
	var u types.User
	var id, email, name, created, expires string
	err := c.db.QueryRowContext(ctx, `
		SELECT u.id, u.email, u.name, u.created_at, s.expires_at
		FROM session s JOIN user u ON u.id = s.user_id
		WHERE s.token_hash = ?`, tokenHash).Scan(&id, &email, &name, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return types.User{}, notFound("session")
	}
	if err != nil {
		return types.User{}, fmt.Errorf("store: session user: %w", err)
	}
	exp, err := parseTime(expires)
	if err != nil {
		return types.User{}, err
	}
	if !exp.After(now) {
		return types.User{}, fmt.Errorf("%w: session expired at %s", ErrExpired, exp.Format(timeLayout))
	}
	ct, err := parseTime(created)
	if err != nil {
		return types.User{}, err
	}
	u = types.User{ID: types.ID(id), Email: email, Name: name, CreatedAt: ct}
	return u, nil
}

func (c *Control) DeleteSession(ctx context.Context, tokenHash string) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	if _, err := c.db.ExecContext(ctx, `DELETE FROM session WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("store: delete session: %w", err)
	}
	return nil
}

func (c *Control) CreateLoginCode(ctx context.Context, email, codeHash string, expires time.Time) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	// One active code per email: re-issuing replaces the row and resets attempts.
	_, err := c.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO login_code (email, code_hash, expires_at, attempts, created_at)
		VALUES (?, ?, ?, 0, ?)`,
		email, codeHash, fmtTime(expires), fmtTime(c.now()))
	if err != nil {
		return fmt.Errorf("store: create login code: %w", err)
	}
	return nil
}

func (c *Control) ConsumeLoginCode(ctx context.Context, email, codeHash string, now time.Time) (bool, error) {
	if c == nil || c.db == nil {
		return false, errors.New("store: control database is not open")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("store: consume login code: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var storedHash, expiresStr string
	var attempts int
	err = tx.QueryRowContext(ctx,
		`SELECT code_hash, expires_at, attempts FROM login_code WHERE email = ?`, email).
		Scan(&storedHash, &expiresStr, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: read login code: %w", err)
	}
	exp, err := parseTime(expiresStr)
	if err != nil {
		return false, err
	}
	if !exp.After(now) || attempts >= 5 {
		return false, nil
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(codeHash)) != 1 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE login_code SET attempts = attempts + 1 WHERE email = ?`, email); err != nil {
			return false, fmt.Errorf("store: bump login code attempts: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("store: consume login code commit: %w", err)
		}
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM login_code WHERE email = ?`, email); err != nil {
		return false, fmt.Errorf("store: delete login code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("store: consume login code commit: %w", err)
	}
	return true, nil
}

func (c *Control) CreateInvite(ctx context.Context, orgID types.ID, email string, role types.Role, tokenHash string, expires time.Time) (types.Invite, error) {
	if c == nil || c.db == nil {
		return types.Invite{}, errors.New("store: control database is not open")
	}
	inv := types.Invite{
		ID:        types.NewID("inv"),
		OrgID:     orgID,
		Email:     email,
		Role:      role,
		ExpiresAt: expires.UTC(),
		CreatedAt: c.now(),
	}
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO invite (id, org_id, email, role, token_hash, expires_at, accepted_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, NULL, ?)`,
		string(inv.ID), string(inv.OrgID), inv.Email, string(inv.Role), tokenHash,
		fmtTime(inv.ExpiresAt), fmtTime(inv.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.Invite{}, duplicate("invite token", err)
		}
		return types.Invite{}, fmt.Errorf("store: create invite: %w", err)
	}
	return inv, nil
}

func (c *Control) InviteByToken(ctx context.Context, tokenHash string) (types.Invite, error) {
	if c == nil || c.db == nil {
		return types.Invite{}, errors.New("store: control database is not open")
	}
	var inv types.Invite
	var id, orgID, email, role, expires, created string
	var accepted sql.NullString
	err := c.db.QueryRowContext(ctx, `
		SELECT id, org_id, email, role, expires_at, accepted_at, created_at
		FROM invite WHERE token_hash = ?`, tokenHash).
		Scan(&id, &orgID, &email, &role, &expires, &accepted, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return types.Invite{}, notFound("invite token")
	}
	if err != nil {
		return types.Invite{}, fmt.Errorf("store: invite by token: %w", err)
	}
	exp, err := parseTime(expires)
	if err != nil {
		return types.Invite{}, err
	}
	acc, err := parseTimePtr(accepted)
	if err != nil {
		return types.Invite{}, err
	}
	ct, err := parseTime(created)
	if err != nil {
		return types.Invite{}, err
	}
	inv = types.Invite{
		ID:         types.ID(id),
		OrgID:      types.ID(orgID),
		Email:      email,
		Role:       types.Role(role),
		ExpiresAt:  exp,
		AcceptedAt: acc,
		CreatedAt:  ct,
	}
	return inv, nil
}

func (c *Control) AcceptInvite(ctx context.Context, inviteID, userID types.ID, now time.Time) error {
	if c == nil || c.db == nil {
		return errors.New("store: control database is not open")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: accept invite: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var orgID, role, expires string
	var accepted sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT org_id, role, expires_at, accepted_at FROM invite WHERE id = ?`,
		string(inviteID)).Scan(&orgID, &role, &expires, &accepted)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("invite " + inviteID.String())
	}
	if err != nil {
		return fmt.Errorf("store: read invite: %w", err)
	}
	if accepted.Valid && accepted.String != "" {
		return fmt.Errorf("%w: invite %s", ErrInviteUsed, inviteID)
	}
	exp, err := parseTime(expires)
	if err != nil {
		return err
	}
	if !exp.After(now) {
		return fmt.Errorf("%w: invite %s expired at %s", ErrExpired, inviteID, exp.Format(timeLayout))
	}
	nowStr := fmtTime(now)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO membership (org_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		orgID, string(userID), role, nowStr); err != nil {
		if isUniqueConstraint(err) {
			return duplicate("membership", err)
		}
		return fmt.Errorf("store: insert invite membership: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE invite SET accepted_at = ? WHERE id = ?`, nowStr, string(inviteID)); err != nil {
		return fmt.Errorf("store: mark invite accepted: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: accept invite commit: %w", err)
	}
	return nil
}

func (c *Control) CreateAPIToken(ctx context.Context, orgID, userID types.ID, name, tokenHash string) (types.APIToken, error) {
	if c == nil || c.db == nil {
		return types.APIToken{}, errors.New("store: control database is not open")
	}
	tok := types.APIToken{
		ID:        types.NewID("tok"),
		OrgID:     orgID,
		UserID:    userID,
		Name:      name,
		CreatedAt: c.now(),
	}
	_, err := c.db.ExecContext(ctx, `
		INSERT INTO api_token (id, org_id, user_id, name, token_hash, created_at, last_used_at)
		VALUES (?, ?, ?, ?, ?, ?, NULL)`,
		string(tok.ID), string(tok.OrgID), string(tok.UserID), tok.Name, tokenHash, fmtTime(tok.CreatedAt))
	if err != nil {
		if isUniqueConstraint(err) {
			return types.APIToken{}, duplicate("api token", err)
		}
		return types.APIToken{}, fmt.Errorf("store: create api token: %w", err)
	}
	return tok, nil
}

func (c *Control) APITokenByHash(ctx context.Context, tokenHash string) (types.APIToken, error) {
	if c == nil || c.db == nil {
		return types.APIToken{}, errors.New("store: control database is not open")
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return types.APIToken{}, fmt.Errorf("store: api token by hash: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`UPDATE api_token SET last_used_at = ? WHERE token_hash = ?`,
		fmtTime(c.now()), tokenHash)
	if err != nil {
		return types.APIToken{}, fmt.Errorf("store: touch api token: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return types.APIToken{}, err
	}
	if n == 0 {
		return types.APIToken{}, notFound("api token")
	}
	var tok types.APIToken
	var id, orgID, userID, name, created string
	err = tx.QueryRowContext(ctx,
		`SELECT id, org_id, user_id, name, created_at FROM api_token WHERE token_hash = ?`, tokenHash).
		Scan(&id, &orgID, &userID, &name, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return types.APIToken{}, notFound("api token")
	}
	if err != nil {
		return types.APIToken{}, fmt.Errorf("store: read api token: %w", err)
	}
	ct, err := parseTime(created)
	if err != nil {
		return types.APIToken{}, err
	}
	tok = types.APIToken{
		ID:        types.ID(id),
		OrgID:     types.ID(orgID),
		UserID:    types.ID(userID),
		Name:      name,
		CreatedAt: ct,
	}
	if err := tx.Commit(); err != nil {
		return types.APIToken{}, fmt.Errorf("store: api token commit: %w", err)
	}
	return tok, nil
}
