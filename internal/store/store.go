package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

var ErrNotImplemented = errors.New("store: not implemented")

// Clock returns the current time; tests inject a fixed clock.
type Clock func() time.Time

// Control is the control database handle.
type Control struct {
	db *sql.DB
}

// OpenControl opens (creating if needed) the control database at path and applies migrations.
func OpenControl(ctx context.Context, path string) (*Control, error) {
	return nil, ErrNotImplemented
}

func (c *Control) Close() error { return nil }

// Org is a handle to one creditor's database. Every org-scoped operation takes it;
// there is no ambient org.
type Org struct {
	ctrl  *Control
	orgID types.ID
	db    *sql.DB
	clock Clock
}

// OpenOrg opens the org's database file (creating it if needed) and applies migrations.
func (c *Control) OpenOrg(ctx context.Context, orgID types.ID) (*Org, error) {
	return nil, ErrNotImplemented
}

func (o *Org) OrgID() types.ID { return o.orgID }

// Now is the org handle's clock reading.
func (o *Org) Now() time.Time {
	if o != nil && o.clock != nil {
		return o.clock()
	}
	return time.Now().UTC()
}

func (o *Org) Close() error                      { return nil }
func (o *Org) Migrate(ctx context.Context) error { return ErrNotImplemented }

var _ ControlRepo = (*Control)(nil)
var _ OrgRepo = (*Org)(nil)
var _ Opener = (*Control)(nil)

// OpenOrgRepo returns the org's repo as the interface (see Opener).
func (c *Control) OpenOrgRepo(ctx context.Context, orgID types.ID) (OrgRepo, error) {
	return nil, ErrNotImplemented
}

// --- ControlRepo stubs (implemented in the store workstream) ---

func (c *Control) CreateUser(ctx context.Context, email, name string) (types.User, error) {
	return types.User{}, ErrNotImplemented
}
func (c *Control) UserByEmail(ctx context.Context, email string) (types.User, error) {
	return types.User{}, ErrNotImplemented
}
func (c *Control) UserByID(ctx context.Context, id types.ID) (types.User, error) {
	return types.User{}, ErrNotImplemented
}
func (c *Control) CreateOrg(ctx context.Context, name string, ownerID types.ID) (types.Org, error) {
	return types.Org{}, ErrNotImplemented
}
func (c *Control) AddMembership(ctx context.Context, orgID, userID types.ID, role types.Role) error {
	return ErrNotImplemented
}
func (c *Control) Membership(ctx context.Context, orgID, userID types.ID) (types.Membership, error) {
	return types.Membership{}, ErrNotImplemented
}
func (c *Control) OrgsForUser(ctx context.Context, userID types.ID) ([]types.Org, error) {
	return nil, ErrNotImplemented
}
func (c *Control) CreateSession(ctx context.Context, userID types.ID, tokenHash string, expires time.Time) error {
	return ErrNotImplemented
}
func (c *Control) SessionUser(ctx context.Context, tokenHash string, now time.Time) (types.User, error) {
	return types.User{}, ErrNotImplemented
}
func (c *Control) DeleteSession(ctx context.Context, tokenHash string) error {
	return ErrNotImplemented
}
func (c *Control) CreateLoginCode(ctx context.Context, email, codeHash string, expires time.Time) error {
	return ErrNotImplemented
}
func (c *Control) ConsumeLoginCode(ctx context.Context, email, codeHash string, now time.Time) (bool, error) {
	return false, ErrNotImplemented
}
func (c *Control) CreateInvite(ctx context.Context, orgID types.ID, email string, role types.Role, tokenHash string, expires time.Time) (types.Invite, error) {
	return types.Invite{}, ErrNotImplemented
}
func (c *Control) InviteByToken(ctx context.Context, tokenHash string) (types.Invite, error) {
	return types.Invite{}, ErrNotImplemented
}
func (c *Control) AcceptInvite(ctx context.Context, inviteID, userID types.ID, now time.Time) error {
	return ErrNotImplemented
}
func (c *Control) CreateAPIToken(ctx context.Context, orgID, userID types.ID, name, tokenHash string) (types.APIToken, error) {
	return types.APIToken{}, ErrNotImplemented
}
func (c *Control) APITokenByHash(ctx context.Context, tokenHash string) (types.APIToken, error) {
	return types.APIToken{}, ErrNotImplemented
}

// --- OrgRepo stubs (implemented in the store workstream) ---

func (o *Org) CreateDebtor(ctx context.Context, d types.Debtor) (types.Debtor, error) {
	return types.Debtor{}, ErrNotImplemented
}
func (o *Org) GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error) {
	return types.Debtor{}, ErrNotImplemented
}
func (o *Org) ListDebtors(ctx context.Context, limit, offset int) ([]types.Debtor, error) {
	return nil, ErrNotImplemented
}
func (o *Org) CreateInvoice(ctx context.Context, inv types.Invoice) (types.Invoice, error) {
	return types.Invoice{}, ErrNotImplemented
}
func (o *Org) GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error) {
	return types.Invoice{}, ErrNotImplemented
}
func (o *Org) ListInvoices(ctx context.Context, limit, offset int) ([]types.Invoice, error) {
	return nil, ErrNotImplemented
}
func (o *Org) CreateCase(ctx context.Context, c types.Case) (types.Case, error) {
	return types.Case{}, ErrNotImplemented
}
func (o *Org) GetCase(ctx context.Context, id types.ID) (types.Case, error) {
	return types.Case{}, ErrNotImplemented
}
func (o *Org) ListCases(ctx context.Context, f types.CaseFilter) ([]types.Case, error) {
	return nil, ErrNotImplemented
}
func (o *Org) RecordTransition(ctx context.Context, tr types.CaseTransition) (types.Case, error) {
	return types.Case{}, ErrNotImplemented
}
func (o *Org) ListTransitions(ctx context.Context, caseID types.ID) ([]types.CaseTransition, error) {
	return nil, ErrNotImplemented
}
func (o *Org) AppendAudit(ctx context.Context, ev audit.Event) (audit.Event, error) {
	return audit.Event{}, ErrNotImplemented
}
func (o *Org) ListAudit(ctx context.Context, afterSeq int64, limit int) ([]audit.Event, error) {
	return nil, ErrNotImplemented
}
func (o *Org) VerifyAudit(ctx context.Context) error             { return ErrNotImplemented }
func (o *Org) EnqueueJob(ctx context.Context, j types.Job) error { return ErrNotImplemented }
func (o *Org) ClaimDueJobs(ctx context.Context, now time.Time, limit int) ([]types.Job, error) {
	return nil, ErrNotImplemented
}
func (o *Org) CompleteJob(ctx context.Context, id types.ID, jobErr error) error {
	return ErrNotImplemented
}
