package store

import (
	"context"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ControlRepo is the control database: orgs, users, auth. Implemented by *Control.
type ControlRepo interface {
	CreateUser(ctx context.Context, email, name string) (types.User, error)
	UserByEmail(ctx context.Context, email string) (types.User, error)
	UserByID(ctx context.Context, id types.ID) (types.User, error)

	// CreateOrg creates the org and its owner membership in one transaction.
	CreateOrg(ctx context.Context, name string, ownerID types.ID) (types.Org, error)
	AddMembership(ctx context.Context, orgID, userID types.ID, role types.Role) error
	Membership(ctx context.Context, orgID, userID types.ID) (types.Membership, error)
	OrgsForUser(ctx context.Context, userID types.ID) ([]types.Org, error)

	CreateSession(ctx context.Context, userID types.ID, tokenHash string, expires time.Time) error
	SessionUser(ctx context.Context, tokenHash string, now time.Time) (types.User, error)
	DeleteSession(ctx context.Context, tokenHash string) error

	CreateLoginCode(ctx context.Context, email, codeHash string, expires time.Time) error
	ConsumeLoginCode(ctx context.Context, email, codeHash string, now time.Time) (bool, error)

	CreateInvite(ctx context.Context, orgID types.ID, email string, role types.Role, tokenHash string, expires time.Time) (types.Invite, error)
	InviteByToken(ctx context.Context, tokenHash string) (types.Invite, error)
	AcceptInvite(ctx context.Context, inviteID, userID types.ID, now time.Time) error

	CreateAPIToken(ctx context.Context, orgID, userID types.ID, name, tokenHash string) (types.APIToken, error)
	APITokenByHash(ctx context.Context, tokenHash string) (types.APIToken, error)
}

// Opener opens an org-scoped repo. Implemented by *Control; tests fake it.
type Opener interface {
	OpenOrgRepo(ctx context.Context, orgID types.ID) (OrgRepo, error)
}

// OrgRepo is one creditor's database. Implemented by *Org.
type OrgRepo interface {
	CreateDebtor(ctx context.Context, d types.Debtor) (types.Debtor, error)
	GetDebtor(ctx context.Context, id types.ID) (types.Debtor, error)
	ListDebtors(ctx context.Context, limit, offset int) ([]types.Debtor, error)

	CreateInvoice(ctx context.Context, inv types.Invoice) (types.Invoice, error)
	GetInvoice(ctx context.Context, id types.ID) (types.Invoice, error)
	ListInvoices(ctx context.Context, limit, offset int) ([]types.Invoice, error)

	CreateCase(ctx context.Context, c types.Case) (types.Case, error)
	GetCase(ctx context.Context, id types.ID) (types.Case, error)
	ListCases(ctx context.Context, f types.CaseFilter) ([]types.Case, error)

	// RecordTransition writes the transition row, updates the case row, and appends the
	// audit event, all in one transaction.
	RecordTransition(ctx context.Context, tr types.CaseTransition) (types.Case, error)
	ListTransitions(ctx context.Context, caseID types.ID) ([]types.CaseTransition, error)

	// AppendAudit fills seq/prev_hash/hash and appends. ListAudit returns events with seq > afterSeq in order.
	AppendAudit(ctx context.Context, ev audit.Event) (audit.Event, error)
	ListAudit(ctx context.Context, afterSeq int64, limit int) ([]audit.Event, error)
	VerifyAudit(ctx context.Context) error

	EnqueueJob(ctx context.Context, j types.Job) error
	ClaimDueJobs(ctx context.Context, now time.Time, limit int) ([]types.Job, error)
	CompleteJob(ctx context.Context, id types.ID, jobErr error) error
}
