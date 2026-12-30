package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) Advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func (f *fakeClock) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = t
}

func baseTime() time.Time {
	return time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func openTestControl(t *testing.T) (*Control, string, *fakeClock) {
	t.Helper()
	dir := t.TempDir()
	c, err := OpenControl(testCtx(t), filepath.Join(dir, "control.sqlite"))
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	clk := &fakeClock{now: baseTime()}
	c.SetClock(clk.Now)
	return c, dir, clk
}

var testOrgSeq int

func newTestOrg(t *testing.T, c *Control, clk *fakeClock) (*Org, types.Org, types.User) {
	t.Helper()
	ctx := testCtx(t)
	testOrgSeq++
	u, err := c.CreateUser(ctx, fmt.Sprintf("owner%d@example.com", testOrgSeq), "Owner")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := c.CreateOrg(ctx, fmt.Sprintf("Org %d", testOrgSeq), u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	o, err := c.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrg: %v", err)
	}
	t.Cleanup(func() { _ = o.Close() })
	return o, org, u
}

func TestOpenControlPragmasAndMigrationsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "control.sqlite")
	ctx := testCtx(t)

	c, err := OpenControl(ctx, path)
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	defer c.Close()

	var fk, busy, syncMode int
	var journal string
	if err := c.db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatalf("pragma foreign_keys: %v", err)
	}
	if err := c.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal); err != nil {
		t.Fatalf("pragma journal_mode: %v", err)
	}
	if err := c.db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busy); err != nil {
		t.Fatalf("pragma busy_timeout: %v", err)
	}
	if err := c.db.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&syncMode); err != nil {
		t.Fatalf("pragma synchronous: %v", err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
	if !strings.EqualFold(journal, "wal") {
		t.Errorf("journal_mode = %q, want wal", journal)
	}
	if busy != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busy)
	}
	if syncMode != 1 {
		t.Errorf("synchronous = %d, want 1 (NORMAL)", syncMode)
	}

	var count int
	var appliedAt string
	if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*), MIN(applied_at) FROM schema_migrations`).Scan(&count, &appliedAt); err != nil {
		t.Fatalf("schema_migrations: %v", err)
	}
	if count != 1 {
		t.Fatalf("control schema_migrations count = %d, want 1", count)
	}
	if _, err := parseTime(appliedAt); err != nil {
		t.Fatalf("applied_at not RFC3339Nano: %v", err)
	}

	// Reopening must be idempotent: migration already applied, no error.
	if err := c.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	c2, err := OpenControl(ctx, path)
	if err != nil {
		t.Fatalf("reopen control: %v", err)
	}
	defer c2.Close()
	if err := c2.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("schema_migrations after reopen: %v", err)
	}
	if count != 1 {
		t.Fatalf("control schema_migrations count after reopen = %d, want 1", count)
	}

	// Org migrations: created on OpenOrg, idempotent on re-run/reopen.
	clk := &fakeClock{now: baseTime()}
	c2.SetClock(clk.Now)
	u, err := c2.CreateUser(ctx, "mig@example.com", "Mig")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := c2.CreateOrg(ctx, "Mig Org", u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	o, err := c2.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrg: %v", err)
	}
	if err := o.Migrate(ctx); err != nil {
		t.Fatalf("Migrate second run: %v", err)
	}
	if err := o.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("org schema_migrations: %v", err)
	}
	if count < 1 {
		t.Fatalf("org schema_migrations count = %d, want >= 1", count)
	}
	if err := o.Close(); err != nil {
		t.Fatalf("close org: %v", err)
	}
	o2, err := c2.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("reopen org: %v", err)
	}
	defer o2.Close()
	if err := o2.Migrate(ctx); err != nil {
		t.Fatalf("Migrate after reopen: %v", err)
	}
	if err := o2.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("org schema_migrations after reopen: %v", err)
	}
	if count < 1 {
		t.Fatalf("org schema_migrations count after reopen = %d, want >= 1", count)
	}
}

func TestDefaultClockIsUTC(t *testing.T) {
	ctx := testCtx(t)
	dir := t.TempDir()
	c, err := OpenControl(ctx, filepath.Join(dir, "control.sqlite"))
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	defer c.Close()
	before := time.Now().Add(-time.Second)
	u, err := c.CreateUser(ctx, "clock@example.com", "Clock")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	after := time.Now().Add(time.Second)
	if u.CreatedAt.Location() != time.UTC {
		t.Errorf("CreatedAt location = %v, want UTC", u.CreatedAt.Location())
	}
	if u.CreatedAt.Before(before) || u.CreatedAt.After(after) {
		t.Errorf("CreatedAt %v not within test window", u.CreatedAt)
	}
	org, err := c.CreateOrg(ctx, "Clock Org", u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	o, err := c.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrg: %v", err)
	}
	defer o.Close()
	if got := o.Now(); got.IsZero() {
		t.Errorf("org Now() is zero")
	}
}

func TestControlUsersOrgs(t *testing.T) {
	c, dir, clk := openTestControl(t)
	ctx := testCtx(t)

	u1, err := c.CreateUser(ctx, "Alice@Example.com", "Alice")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if !strings.HasPrefix(string(u1.ID), "usr_") || len(u1.ID) < 8 {
		t.Errorf("user id = %q, want usr_ prefix", u1.ID)
	}
	if !u1.CreatedAt.Equal(clk.Now()) {
		t.Errorf("user CreatedAt = %v, want %v", u1.CreatedAt, clk.Now())
	}

	got, err := c.UserByEmail(ctx, "alice@example.com")
	if err != nil {
		t.Fatalf("UserByEmail lower: %v", err)
	}
	if got.ID != u1.ID || got.Name != "Alice" {
		t.Errorf("UserByEmail = %+v, want %+v", got, u1)
	}
	got2, err := c.UserByEmail(ctx, "ALICE@EXAMPLE.COM")
	if err != nil {
		t.Fatalf("UserByEmail upper: %v", err)
	}
	if got2.ID != u1.ID {
		t.Errorf("UserByEmail case-insensitive mismatch: %q vs %q", got2.ID, u1.ID)
	}

	if _, err := c.UserByEmail(ctx, "nobody@example.com"); !errors.Is(err, ErrNotFound) || !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("UserByEmail missing err = %v, want ErrNotFound/sql.ErrNoRows", err)
	}
	gotByID, err := c.UserByID(ctx, u1.ID)
	if err != nil || gotByID.ID != u1.ID {
		t.Errorf("UserByID = %+v, %v", gotByID, err)
	}
	if _, err := c.UserByID(ctx, types.NewID("usr")); !errors.Is(err, ErrNotFound) {
		t.Errorf("UserByID missing err = %v, want ErrNotFound", err)
	}
	if _, err := c.CreateUser(ctx, "ALICE@example.com", "Dup"); err == nil {
		t.Errorf("CreateUser duplicate email succeeded, want error")
	}

	u2, err := c.CreateUser(ctx, "bob@example.com", "Bob")
	if err != nil {
		t.Fatalf("CreateUser u2: %v", err)
	}

	clk.Advance(time.Minute)
	org1, err := c.CreateOrg(ctx, "Acme", u1.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	if !strings.HasPrefix(string(org1.ID), "org_") {
		t.Errorf("org id = %q, want org_ prefix", org1.ID)
	}
	if !org1.CreatedAt.Equal(clk.Now()) {
		t.Errorf("org CreatedAt = %v, want %v", org1.CreatedAt, clk.Now())
	}
	m, err := c.Membership(ctx, org1.ID, u1.ID)
	if err != nil {
		t.Fatalf("Membership owner: %v", err)
	}
	if m.Role != types.RoleOwner {
		t.Errorf("owner role = %q, want owner", m.Role)
	}
	if !m.CreatedAt.Equal(clk.Now()) {
		t.Errorf("membership CreatedAt = %v, want %v", m.CreatedAt, clk.Now())
	}
	// CreateOrg must not create the org database.
	if _, err := os.Stat(filepath.Join(dir, "orgs")); !os.IsNotExist(err) {
		t.Errorf("orgs dir exists after CreateOrg (err=%v), want absent", err)
	}

	if err := c.AddMembership(ctx, org1.ID, u2.ID, types.RoleApprover); err != nil {
		t.Fatalf("AddMembership: %v", err)
	}
	m2, err := c.Membership(ctx, org1.ID, u2.ID)
	if err != nil || m2.Role != types.RoleApprover {
		t.Fatalf("Membership approver = %+v, %v", m2, err)
	}
	if err := c.AddMembership(ctx, org1.ID, u2.ID, types.RoleViewer); !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate AddMembership err = %v, want ErrDuplicate", err)
	}
	if _, err := c.Membership(ctx, org1.ID, types.NewID("usr")); !errors.Is(err, ErrNotFound) {
		t.Errorf("Membership missing err = %v, want ErrNotFound", err)
	}

	orgs, err := c.OrgsForUser(ctx, u1.ID)
	if err != nil {
		t.Fatalf("OrgsForUser u1: %v", err)
	}
	if len(orgs) != 1 || orgs[0].ID != org1.ID {
		t.Errorf("OrgsForUser u1 = %+v", orgs)
	}
	orgs2, err := c.OrgsForUser(ctx, u2.ID)
	if err != nil || len(orgs2) != 1 || orgs2[0].ID != org1.ID {
		t.Errorf("OrgsForUser u2 = %+v, %v", orgs2, err)
	}

	clk.Advance(time.Minute)
	org2, err := c.CreateOrg(ctx, "Beta", u1.ID)
	if err != nil {
		t.Fatalf("CreateOrg org2: %v", err)
	}
	orgs, err = c.OrgsForUser(ctx, u1.ID)
	if err != nil {
		t.Fatalf("OrgsForUser u1 two: %v", err)
	}
	if len(orgs) != 2 || orgs[0].ID != org1.ID || orgs[1].ID != org2.ID {
		t.Errorf("OrgsForUser u1 two = %+v", orgs)
	}
	if orgs3, err := c.OrgsForUser(ctx, types.NewID("usr")); err != nil || len(orgs3) != 0 {
		t.Errorf("OrgsForUser unknown = %+v, %v", orgs3, err)
	}
}

func TestSessions(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)

	u, err := c.CreateUser(ctx, "sess@example.com", "Sess")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	now := clk.Now()
	exp := now.Add(time.Hour)
	if err := c.CreateSession(ctx, u.ID, "token-hash", exp); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	got, err := c.SessionUser(ctx, "token-hash", now)
	if err != nil {
		t.Fatalf("SessionUser: %v", err)
	}
	if got.ID != u.ID || got.Email != u.Email {
		t.Errorf("SessionUser = %+v, want user %+v", got, u)
	}
	if _, err := c.SessionUser(ctx, "token-hash", exp.Add(-time.Nanosecond)); err != nil {
		t.Errorf("SessionUser just before expiry: %v", err)
	}
	if _, err := c.SessionUser(ctx, "token-hash", exp); !errors.Is(err, ErrExpired) {
		t.Errorf("SessionUser at expiry err = %v, want ErrExpired", err)
	}
	if _, err := c.SessionUser(ctx, "token-hash", exp.Add(time.Second)); !errors.Is(err, ErrExpired) {
		t.Errorf("SessionUser after expiry err = %v, want ErrExpired", err)
	}
	if _, err := c.SessionUser(ctx, "missing-token", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("SessionUser missing err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteSession(ctx, "token-hash"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := c.SessionUser(ctx, "token-hash", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("SessionUser after delete err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteSession(ctx, "missing-token"); err != nil {
		t.Errorf("DeleteSession missing: %v", err)
	}
}

func TestLoginCodes(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)

	now := clk.Now()
	exp := now.Add(10 * time.Minute)
	if err := c.CreateLoginCode(ctx, "User@Example.com", "code-hash", exp); err != nil {
		t.Fatalf("CreateLoginCode: %v", err)
	}
	attemptsOf := func(email string) int {
		t.Helper()
		var n int
		if err := c.db.QueryRowContext(ctx, `SELECT attempts FROM login_code WHERE email = ?`, email).Scan(&n); err != nil {
			t.Fatalf("read attempts: %v", err)
		}
		return n
	}

	ok, err := c.ConsumeLoginCode(ctx, "user@example.com", "wrong", now)
	if err != nil || ok {
		t.Fatalf("Consume wrong = %v, %v; want false, nil", ok, err)
	}
	if n := attemptsOf("User@Example.com"); n != 1 {
		t.Errorf("attempts = %d, want 1", n)
	}
	for i := 0; i < 3; i++ {
		ok, err = c.ConsumeLoginCode(ctx, "USER@example.com", "wrong", now)
		if err != nil || ok {
			t.Fatalf("Consume wrong %d = %v, %v", i, ok, err)
		}
	}
	if n := attemptsOf("user@example.com"); n != 4 {
		t.Errorf("attempts = %d, want 4", n)
	}
	ok, err = c.ConsumeLoginCode(ctx, "user@example.com", "wrong", now)
	if err != nil || ok {
		t.Fatalf("Consume 5th wrong = %v, %v", ok, err)
	}
	if n := attemptsOf("user@example.com"); n != 5 {
		t.Errorf("attempts = %d, want 5", n)
	}
	// Once attempts >= 5 even the correct code is rejected.
	ok, err = c.ConsumeLoginCode(ctx, "user@example.com", "code-hash", now)
	if err != nil || ok {
		t.Fatalf("Consume correct after lockout = %v, %v; want false, nil", ok, err)
	}
	// Re-issuing resets attempts.
	if err := c.CreateLoginCode(ctx, "user@example.com", "code-hash-2", exp); err != nil {
		t.Fatalf("reissue CreateLoginCode: %v", err)
	}
	if n := attemptsOf("user@example.com"); n != 0 {
		t.Errorf("attempts after reissue = %d, want 0", n)
	}
	ok, err = c.ConsumeLoginCode(ctx, "User@Example.com", "code-hash-2", now.Add(time.Minute))
	if err != nil || !ok {
		t.Fatalf("Consume correct = %v, %v; want true, nil", ok, err)
	}
	var remaining int
	if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM login_code WHERE email = ?`, "user@example.com").Scan(&remaining); err != nil {
		t.Fatalf("count login_code: %v", err)
	}
	if remaining != 0 {
		t.Errorf("login_code rows after success = %d, want 0", remaining)
	}
	ok, err = c.ConsumeLoginCode(ctx, "user@example.com", "code-hash-2", now)
	if err != nil || ok {
		t.Errorf("Consume after success = %v, %v; want false, nil", ok, err)
	}

	// Expiry boundaries.
	if err := c.CreateLoginCode(ctx, "late@example.com", "h", now.Add(time.Minute)); err != nil {
		t.Fatalf("CreateLoginCode late: %v", err)
	}
	ok, err = c.ConsumeLoginCode(ctx, "late@example.com", "h", now.Add(time.Minute))
	if err != nil || ok {
		t.Errorf("Consume at expiry = %v, %v; want false, nil", ok, err)
	}
	ok, err = c.ConsumeLoginCode(ctx, "late@example.com", "h", now.Add(2*time.Minute))
	if err != nil || ok {
		t.Errorf("Consume after expiry = %v, %v; want false, nil", ok, err)
	}
	if err := c.CreateLoginCode(ctx, "ok@example.com", "h2", now.Add(time.Minute)); err != nil {
		t.Fatalf("CreateLoginCode ok: %v", err)
	}
	ok, err = c.ConsumeLoginCode(ctx, "ok@example.com", "h2", now.Add(59*time.Second))
	if err != nil || !ok {
		t.Errorf("Consume before expiry = %v, %v; want true, nil", ok, err)
	}
	ok, err = c.ConsumeLoginCode(ctx, "ghost@example.com", "h", now)
	if err != nil || ok {
		t.Errorf("Consume unknown email = %v, %v; want false, nil", ok, err)
	}
}

func TestInvites(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)

	owner, err := c.CreateUser(ctx, "owner@example.com", "Owner")
	if err != nil {
		t.Fatalf("CreateUser owner: %v", err)
	}
	org, err := c.CreateOrg(ctx, "Invite Org", owner.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	invitee, err := c.CreateUser(ctx, "invitee@example.com", "Invitee")
	if err != nil {
		t.Fatalf("CreateUser invitee: %v", err)
	}
	now := clk.Now()
	exp := now.Add(24 * time.Hour)

	inv, err := c.CreateInvite(ctx, org.ID, "invitee@example.com", types.RoleApprover, "tok-hash-1", exp)
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	if !strings.HasPrefix(string(inv.ID), "inv_") {
		t.Errorf("invite id = %q, want inv_ prefix", inv.ID)
	}
	if inv.AcceptedAt != nil {
		t.Errorf("new invite AcceptedAt = %v, want nil", inv.AcceptedAt)
	}
	if !inv.ExpiresAt.Equal(exp) || !inv.CreatedAt.Equal(now) {
		t.Errorf("invite times = %v / %v, want %v / %v", inv.ExpiresAt, inv.CreatedAt, exp, now)
	}

	got, err := c.InviteByToken(ctx, "tok-hash-1")
	if err != nil {
		t.Fatalf("InviteByToken: %v", err)
	}
	if got.ID != inv.ID || got.OrgID != org.ID || got.Email != inv.Email || got.Role != types.RoleApprover || got.AcceptedAt != nil {
		t.Errorf("InviteByToken = %+v, want %+v", got, inv)
	}
	if _, err := c.InviteByToken(ctx, "missing-token"); !errors.Is(err, ErrNotFound) {
		t.Errorf("InviteByToken missing err = %v, want ErrNotFound", err)
	}

	acceptAt := now.Add(time.Minute)
	if err := c.AcceptInvite(ctx, inv.ID, invitee.ID, acceptAt); err != nil {
		t.Fatalf("AcceptInvite: %v", err)
	}
	m, err := c.Membership(ctx, org.ID, invitee.ID)
	if err != nil {
		t.Fatalf("Membership after invite: %v", err)
	}
	if m.Role != types.RoleApprover || !m.CreatedAt.Equal(acceptAt) {
		t.Errorf("membership after accept = %+v", m)
	}
	got, err = c.InviteByToken(ctx, "tok-hash-1")
	if err != nil {
		t.Fatalf("InviteByToken accepted: %v", err)
	}
	if got.AcceptedAt == nil || !got.AcceptedAt.Equal(acceptAt) {
		t.Errorf("accepted_at = %v, want %v", got.AcceptedAt, acceptAt)
	}
	if err := c.AcceptInvite(ctx, inv.ID, invitee.ID, acceptAt.Add(time.Minute)); !errors.Is(err, ErrInviteUsed) {
		t.Errorf("AcceptInvite again err = %v, want ErrInviteUsed", err)
	}

	// Expired invite rejected, no membership.
	exp2 := now.Add(30 * time.Minute)
	inv2, err := c.CreateInvite(ctx, org.ID, "late@example.com", types.RoleViewer, "tok-hash-2", exp2)
	if err != nil {
		t.Fatalf("CreateInvite expired: %v", err)
	}
	u3, err := c.CreateUser(ctx, "late@example.com", "Late")
	if err != nil {
		t.Fatalf("CreateUser late: %v", err)
	}
	if err := c.AcceptInvite(ctx, inv2.ID, u3.ID, exp2); !errors.Is(err, ErrExpired) {
		t.Errorf("AcceptInvite expired err = %v, want ErrExpired", err)
	}
	got2, err := c.InviteByToken(ctx, "tok-hash-2")
	if err != nil {
		t.Fatalf("InviteByToken expired: %v", err)
	}
	if got2.AcceptedAt != nil {
		t.Errorf("expired invite AcceptedAt = %v, want nil", got2.AcceptedAt)
	}
	if _, err := c.Membership(ctx, org.ID, u3.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("membership leaked from expired invite: %v", err)
	}

	if err := c.AcceptInvite(ctx, types.NewID("inv"), invitee.ID, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("AcceptInvite unknown err = %v, want ErrNotFound", err)
	}

	// A fresh viewer invite still works.
	u4, err := c.CreateUser(ctx, "viewer@example.com", "Viewer")
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	inv3, err := c.CreateInvite(ctx, org.ID, "viewer@example.com", types.RoleViewer, "tok-hash-3", now.Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInvite viewer: %v", err)
	}
	if err := c.AcceptInvite(ctx, inv3.ID, u4.ID, now.Add(time.Minute)); err != nil {
		t.Fatalf("AcceptInvite viewer: %v", err)
	}
	m4, err := c.Membership(ctx, org.ID, u4.ID)
	if err != nil || m4.Role != types.RoleViewer {
		t.Errorf("viewer membership = %+v, %v", m4, err)
	}
}

func TestAPITokens(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)

	u, err := c.CreateUser(ctx, "tok@example.com", "Tok")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := c.CreateOrg(ctx, "Tok Org", u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	tok, err := c.CreateAPIToken(ctx, org.ID, u.ID, "cli", "token-hash")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if !strings.HasPrefix(string(tok.ID), "tok_") {
		t.Errorf("token id = %q, want tok_ prefix", tok.ID)
	}
	if tok.OrgID != org.ID || tok.UserID != u.ID || tok.Name != "cli" {
		t.Errorf("token = %+v", tok)
	}

	var lastUsed sql.NullString
	if err := c.db.QueryRowContext(ctx, `SELECT last_used_at FROM api_token WHERE token_hash = ?`, "token-hash").Scan(&lastUsed); err != nil {
		t.Fatalf("read last_used_at: %v", err)
	}
	if lastUsed.Valid {
		t.Errorf("last_used_at = %q before use, want NULL", lastUsed.String)
	}

	clk.Advance(time.Hour)
	got, err := c.APITokenByHash(ctx, "token-hash")
	if err != nil {
		t.Fatalf("APITokenByHash: %v", err)
	}
	if got.ID != tok.ID || got.OrgID != org.ID || got.UserID != u.ID || got.Name != "cli" || !got.CreatedAt.Equal(tok.CreatedAt) {
		t.Errorf("APITokenByHash = %+v, want %+v", got, tok)
	}
	if err := c.db.QueryRowContext(ctx, `SELECT last_used_at FROM api_token WHERE token_hash = ?`, "token-hash").Scan(&lastUsed); err != nil {
		t.Fatalf("read last_used_at after use: %v", err)
	}
	if !lastUsed.Valid {
		t.Fatalf("last_used_at still NULL after use")
	}
	lu, err := parseTime(lastUsed.String)
	if err != nil {
		t.Fatalf("last_used_at parse: %v", err)
	}
	if !lu.Equal(clk.Now()) {
		t.Errorf("last_used_at = %v, want %v", lu, clk.Now())
	}

	clk.Advance(time.Hour)
	if _, err := c.APITokenByHash(ctx, "token-hash"); err != nil {
		t.Fatalf("APITokenByHash second: %v", err)
	}
	if err := c.db.QueryRowContext(ctx, `SELECT last_used_at FROM api_token WHERE token_hash = ?`, "token-hash").Scan(&lastUsed); err != nil {
		t.Fatalf("read last_used_at second: %v", err)
	}
	lu2, err := parseTime(lastUsed.String)
	if err != nil {
		t.Fatalf("last_used_at parse second: %v", err)
	}
	if !lu2.Equal(clk.Now()) {
		t.Errorf("last_used_at second = %v, want %v", lu2, clk.Now())
	}
	if _, err := c.APITokenByHash(ctx, "missing-hash"); !errors.Is(err, ErrNotFound) {
		t.Errorf("APITokenByHash missing err = %v, want ErrNotFound", err)
	}
}

func TestOrgDebtors(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, org, _ := newTestOrg(t, c, clk)
	if o.OrgID() != org.ID {
		t.Errorf("OrgID = %q, want %q", o.OrgID(), org.ID)
	}
	if _, err := os.Stat(c.OrgDBPath(org.ID)); err != nil {
		t.Errorf("org db file missing at %s: %v", c.OrgDBPath(org.ID), err)
	}

	d1, err := o.CreateDebtor(ctx, types.Debtor{
		Kind: types.DebtorBusiness, Name: "Acme", LegalName: "Acme LLC", Notes: "net 30", RiskScore: 7,
	})
	if err != nil {
		t.Fatalf("CreateDebtor d1: %v", err)
	}
	if !strings.HasPrefix(string(d1.ID), "dbr_") {
		t.Errorf("debtor id = %q, want dbr_ prefix", d1.ID)
	}
	if !d1.CreatedAt.Equal(clk.Now()) {
		t.Errorf("d1 CreatedAt = %v, want %v", d1.CreatedAt, clk.Now())
	}
	clk.Advance(time.Hour)
	d2, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorConsumer, Name: "Bob"})
	if err != nil {
		t.Fatalf("CreateDebtor d2: %v", err)
	}
	clk.Advance(time.Hour)
	d3, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Cara"})
	if err != nil {
		t.Fatalf("CreateDebtor d3: %v", err)
	}

	got, err := o.GetDebtor(ctx, d1.ID)
	if err != nil {
		t.Fatalf("GetDebtor: %v", err)
	}
	if got.ID != d1.ID || got.Kind != d1.Kind || got.Name != d1.Name || got.LegalName != d1.LegalName ||
		got.RiskScore != d1.RiskScore || got.Notes != d1.Notes || !got.CreatedAt.Equal(d1.CreatedAt) {
		t.Errorf("GetDebtor = %+v, want %+v", got, d1)
	}
	if _, err := o.GetDebtor(ctx, types.NewID("dbr")); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetDebtor missing err = %v, want ErrNotFound", err)
	}

	list, err := o.ListDebtors(ctx, 10, 0)
	if err != nil {
		t.Fatalf("ListDebtors: %v", err)
	}
	if len(list) != 3 || list[0].ID != d3.ID || list[1].ID != d2.ID || list[2].ID != d1.ID {
		t.Errorf("ListDebtors order = %+v, want d3,d2,d1", idsOfDebtors(list))
	}
	page, err := o.ListDebtors(ctx, 1, 1)
	if err != nil {
		t.Fatalf("ListDebtors page: %v", err)
	}
	if len(page) != 1 || page[0].ID != d2.ID {
		t.Errorf("ListDebtors page = %+v, want d2", idsOfDebtors(page))
	}
	all, err := o.ListDebtors(ctx, 0, 0)
	if err != nil || len(all) != 3 {
		t.Errorf("ListDebtors no limit = %d, %v", len(all), err)
	}
	none, err := o.ListDebtors(ctx, 10, 10)
	if err != nil || len(none) != 0 {
		t.Errorf("ListDebtors offset past end = %d, %v", len(none), err)
	}
}

func idsOfDebtors(ds []types.Debtor) []types.ID {
	out := make([]types.ID, len(ds))
	for i, d := range ds {
		out[i] = d.ID
	}
	return out
}

func TestOrgInvoices(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, _, _ := newTestOrg(t, c, clk)

	d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	inv1, err := o.CreateInvoice(ctx, types.Invoice{
		Number: "INV-001", DebtorID: d.ID, AmountCents: 12345,
		IssueDate: types.Date("2026-01-01"), DueDate: types.Date("2026-01-31"),
		TermsDays: 30, Description: "Consulting",
	})
	if err != nil {
		t.Fatalf("CreateInvoice inv1: %v", err)
	}
	if !strings.HasPrefix(string(inv1.ID), "inv_") {
		t.Errorf("invoice id = %q, want inv_ prefix", inv1.ID)
	}
	if inv1.Status != "open" || inv1.Currency != "USD" || inv1.Source != "manual" {
		t.Errorf("invoice defaults = %+v", inv1)
	}
	if !inv1.CreatedAt.Equal(clk.Now()) {
		t.Errorf("inv1 CreatedAt = %v, want %v", inv1.CreatedAt, clk.Now())
	}

	// Raw storage format: dates YYYY-MM-DD, timestamps RFC3339Nano UTC.
	var issueRaw, dueRaw, createdRaw string
	if err := o.db.QueryRowContext(ctx,
		`SELECT issue_date, due_date, created_at FROM invoice WHERE id = ?`, string(inv1.ID)).
		Scan(&issueRaw, &dueRaw, &createdRaw); err != nil {
		t.Fatalf("read invoice raw: %v", err)
	}
	if issueRaw != "2026-01-01" || dueRaw != "2026-01-31" {
		t.Errorf("dates stored as %q / %q, want YYYY-MM-DD", issueRaw, dueRaw)
	}
	if !strings.HasSuffix(createdRaw, "Z") {
		t.Errorf("created_at = %q, want UTC RFC3339Nano", createdRaw)
	}
	parsedCreated, err := time.Parse(time.RFC3339Nano, createdRaw)
	if err != nil || !parsedCreated.Equal(clk.Now()) {
		t.Errorf("created_at parse = %v, %v", parsedCreated, err)
	}

	clk.Advance(time.Minute)
	inv2, err := o.CreateInvoice(ctx, types.Invoice{
		Number: "INV-002", DebtorID: d.ID, AmountCents: 5000, ExternalRef: "stripe-in_123",
		IssueDate: types.Date("2026-01-02"), DueDate: types.Date("2026-02-01"),
	})
	if err != nil {
		t.Fatalf("CreateInvoice inv2: %v", err)
	}
	clk.Advance(time.Minute)
	inv3, err := o.CreateInvoice(ctx, types.Invoice{
		Number: "INV-003", DebtorID: d.ID, AmountCents: 700,
		IssueDate: types.Date("2026-01-03"), DueDate: types.Date("2026-02-02"),
	})
	if err != nil {
		t.Fatalf("CreateInvoice inv3: %v", err)
	}

	// Duplicate non-empty external_ref is rejected by the unique index.
	_, err = o.CreateInvoice(ctx, types.Invoice{
		Number: "INV-DUP", DebtorID: d.ID, AmountCents: 1, ExternalRef: "stripe-in_123",
		IssueDate: types.Date("2026-01-04"), DueDate: types.Date("2026-02-03"),
	})
	if err == nil {
		t.Fatalf("duplicate external_ref succeeded, want error")
	}
	if !errors.Is(err, ErrDuplicate) || !strings.Contains(err.Error(), "external_ref") {
		t.Errorf("duplicate external_ref err = %v, want ErrDuplicate mentioning external_ref", err)
	}
	var invoiceCount int
	if err := o.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM invoice`).Scan(&invoiceCount); err != nil {
		t.Fatalf("count invoices: %v", err)
	}
	if invoiceCount != 3 {
		t.Errorf("invoice count = %d, want 3", invoiceCount)
	}

	got, err := o.GetInvoice(ctx, inv2.ID)
	if err != nil {
		t.Fatalf("GetInvoice: %v", err)
	}
	if got.Number != "INV-002" || got.DebtorID != d.ID || got.AmountCents != 5000 || got.ExternalRef != "stripe-in_123" ||
		got.IssueDate != "2026-01-02" || got.DueDate != "2026-02-01" {
		t.Errorf("GetInvoice = %+v", got)
	}
	if _, err := o.GetInvoice(ctx, types.NewID("inv")); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetInvoice missing err = %v, want ErrNotFound", err)
	}

	list, err := o.ListInvoices(ctx, 10, 0)
	if err != nil {
		t.Fatalf("ListInvoices: %v", err)
	}
	if len(list) != 3 || list[0].ID != inv3.ID || list[1].ID != inv2.ID || list[2].ID != inv1.ID {
		t.Errorf("ListInvoices order = %v, want inv3,inv2,inv1", idsOfInvoices(list))
	}
	page, err := o.ListInvoices(ctx, 1, 1)
	if err != nil || len(page) != 1 || page[0].ID != inv2.ID {
		t.Errorf("ListInvoices page = %v, %v", idsOfInvoices(page), err)
	}
}

func idsOfInvoices(invs []types.Invoice) []types.ID {
	out := make([]types.ID, len(invs))
	for i, inv := range invs {
		out[i] = inv.ID
	}
	return out
}

func makeCase(t *testing.T, o *Org, ctx context.Context, debtorID types.ID, state types.CaseState, label string) types.Case {
	t.Helper()
	inv, err := o.CreateInvoice(ctx, types.Invoice{
		Number: label, DebtorID: debtorID, AmountCents: 1000,
		IssueDate: types.Date("2026-01-01"), DueDate: types.Date("2026-01-31"),
	})
	if err != nil {
		t.Fatalf("CreateInvoice %s: %v", label, err)
	}
	c, err := o.CreateCase(ctx, types.Case{InvoiceID: inv.ID, DebtorID: debtorID, State: state})
	if err != nil {
		t.Fatalf("CreateCase %s: %v", label, err)
	}
	return c
}

func TestOrgCasesList(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, _, _ := newTestOrg(t, c, clk)

	d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	c1 := makeCase(t, o, ctx, d.ID, types.StateOpen, "C-1")
	if !strings.HasPrefix(string(c1.ID), "case_") {
		t.Errorf("case id = %q, want case_ prefix", c1.ID)
	}
	if c1.Autonomy != types.AutonomyApproveSensitive {
		t.Errorf("default autonomy = %q", c1.Autonomy)
	}
	if !c1.OpenedAt.Equal(clk.Now()) {
		t.Errorf("OpenedAt = %v, want %v", c1.OpenedAt, clk.Now())
	}
	clk.Advance(time.Minute)
	c2 := makeCase(t, o, ctx, d.ID, types.StatePastDue, "C-2")
	clk.Advance(time.Minute)
	c3 := makeCase(t, o, ctx, d.ID, types.StateDisputed, "C-3")

	// Duplicate case for the same invoice is rejected.
	_, err = o.CreateCase(ctx, types.Case{InvoiceID: c1.InvoiceID, DebtorID: d.ID, State: types.StateOpen})
	if err == nil || !errors.Is(err, ErrDuplicate) {
		t.Errorf("duplicate case err = %v, want ErrDuplicate", err)
	}

	got, err := o.GetCase(ctx, c2.ID)
	if err != nil {
		t.Fatalf("GetCase: %v", err)
	}
	if got.InvoiceID != c2.InvoiceID || got.DebtorID != d.ID || got.State != types.StatePastDue ||
		got.Rung != 0 || got.Autonomy != types.AutonomyApproveSensitive || !got.OpenedAt.Equal(c2.OpenedAt) ||
		got.ClosedAt != nil || got.CloseReason != "" || got.NextActionAt != nil {
		t.Errorf("GetCase = %+v, want %+v", got, c2)
	}
	if _, err := o.GetCase(ctx, types.NewID("case")); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetCase missing err = %v, want ErrNotFound", err)
	}

	// State filter.
	filtered, err := o.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StatePastDue, types.StateDisputed}})
	if err != nil {
		t.Fatalf("ListCases filtered: %v", err)
	}
	if len(filtered) != 2 || filtered[0].ID != c3.ID || filtered[1].ID != c2.ID {
		t.Errorf("filtered cases = %v, want c3,c2", idsOfCases(filtered))
	}
	onlyOpen, err := o.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateOpen}})
	if err != nil || len(onlyOpen) != 1 || onlyOpen[0].ID != c1.ID {
		t.Errorf("open cases = %v, %v", idsOfCases(onlyOpen), err)
	}
	none, err := o.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateEscalated}})
	if err != nil || len(none) != 0 {
		t.Errorf("escalated cases = %v, %v", idsOfCases(none), err)
	}

	// Ordering + pagination before bulk insert.
	page, err := o.ListCases(ctx, types.CaseFilter{Limit: 1})
	if err != nil || len(page) != 1 || page[0].ID != c3.ID {
		t.Errorf("ListCases limit 1 = %v, %v", idsOfCases(page), err)
	}
	page2, err := o.ListCases(ctx, types.CaseFilter{Limit: 1, Offset: 1})
	if err != nil || len(page2) != 1 || page2[0].ID != c2.ID {
		t.Errorf("ListCases offset 1 = %v, %v", idsOfCases(page2), err)
	}

	// Default limit 50.
	for i := 0; i < 55; i++ {
		clk.Advance(time.Second)
		makeCase(t, o, ctx, d.ID, types.StateOpen, fmt.Sprintf("BULK-%02d", i))
	}
	// Total 58 cases: 56 open, 1 past_due, 1 disputed.
	def, err := o.ListCases(ctx, types.CaseFilter{})
	if err != nil {
		t.Fatalf("ListCases default: %v", err)
	}
	if len(def) != 50 {
		t.Errorf("default ListCases len = %d, want 50", len(def))
	}
	rest, err := o.ListCases(ctx, types.CaseFilter{Offset: 50})
	if err != nil {
		t.Fatalf("ListCases offset 50: %v", err)
	}
	if len(rest) != 8 {
		t.Errorf("ListCases offset 50 len = %d, want 8", len(rest))
	}
	openDefault, err := o.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateOpen}})
	if err != nil {
		t.Fatalf("ListCases open default: %v", err)
	}
	if len(openDefault) != 50 {
		t.Errorf("open default len = %d, want 50", len(openDefault))
	}
	openRest, err := o.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateOpen}, Offset: 50})
	if err != nil {
		t.Fatalf("ListCases open offset: %v", err)
	}
	if len(openRest) != 6 {
		t.Errorf("open offset 50 len = %d, want 6", len(openRest))
	}
}

func idsOfCases(cs []types.Case) []types.ID {
	out := make([]types.ID, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func TestTransitionsAndAudit(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, _, _ := newTestOrg(t, c, clk)

	d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	kase := makeCase(t, o, ctx, d.ID, types.StateOpen, "TR-1")
	t0 := clk.Now()

	// Unknown case is rejected.
	_, err = o.RecordTransition(ctx, types.CaseTransition{
		CaseID: types.NewID("case"), From: types.StateOpen, To: types.StatePastDue,
		Event: types.EvDueDatePassed, Actor: "system",
	})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("RecordTransition missing case err = %v, want ErrNotFound", err)
	}
	// Nothing was written on failure.
	events, err := o.ListAudit(ctx, 0, 10)
	if err != nil || len(events) != 0 {
		t.Errorf("audit events after failed transition = %d, %v", len(events), err)
	}

	// Non-terminal transition.
	updated, err := o.RecordTransition(ctx, types.CaseTransition{
		CaseID: kase.ID, From: types.StateOpen, To: types.StatePastDue,
		Event: types.EvDueDatePassed, Actor: "system", Reason: "due date passed",
		EvidenceIDs: []types.ID{"ev_aaa", "ev_bbb"},
	})
	if err != nil {
		t.Fatalf("RecordTransition 1: %v", err)
	}
	if updated.State != types.StatePastDue {
		t.Errorf("state after transition 1 = %q, want past_due", updated.State)
	}
	if updated.ClosedAt != nil || updated.CloseReason != "" {
		t.Errorf("non-terminal transition closed case: closed=%v reason=%q", updated.ClosedAt, updated.CloseReason)
	}

	trans, err := o.ListTransitions(ctx, kase.ID)
	if err != nil {
		t.Fatalf("ListTransitions: %v", err)
	}
	if len(trans) != 1 {
		t.Fatalf("transitions len = %d, want 1", len(trans))
	}
	tr1 := trans[0]
	if !strings.HasPrefix(string(tr1.ID), "tr_") {
		t.Errorf("transition id = %q, want tr_ prefix", tr1.ID)
	}
	if tr1.CaseID != kase.ID || tr1.From != types.StateOpen || tr1.To != types.StatePastDue ||
		tr1.Event != types.EvDueDatePassed || tr1.Actor != "system" || tr1.Reason != "due date passed" ||
		len(tr1.EvidenceIDs) != 2 || tr1.EvidenceIDs[0] != "ev_aaa" || tr1.EvidenceIDs[1] != "ev_bbb" ||
		!tr1.At.Equal(t0) {
		t.Errorf("transition 1 = %+v", tr1)
	}

	// Terminal transition closes the case.
	clk.Advance(time.Minute)
	closeAt := clk.Now()
	updated, err = o.RecordTransition(ctx, types.CaseTransition{
		CaseID: kase.ID, From: types.StatePastDue, To: types.StatePaidLate,
		Event: types.EvPaymentFull, Actor: "human:usr_x", Reason: "paid in full",
	})
	if err != nil {
		t.Fatalf("RecordTransition 2: %v", err)
	}
	if updated.State != types.StatePaidLate {
		t.Errorf("state after terminal transition = %q, want paid_late", updated.State)
	}
	if updated.ClosedAt == nil || !updated.ClosedAt.Equal(closeAt) {
		t.Errorf("ClosedAt = %v, want %v", updated.ClosedAt, closeAt)
	}
	if updated.CloseReason != "paid in full" {
		t.Errorf("CloseReason = %q, want paid in full", updated.CloseReason)
	}
	gotCase, err := o.GetCase(ctx, kase.ID)
	if err != nil {
		t.Fatalf("GetCase after transitions: %v", err)
	}
	if gotCase.State != types.StatePaidLate || gotCase.ClosedAt == nil || !gotCase.ClosedAt.Equal(closeAt) || gotCase.CloseReason != "paid in full" {
		t.Errorf("GetCase after terminal = %+v", gotCase)
	}

	trans, err = o.ListTransitions(ctx, kase.ID)
	if err != nil {
		t.Fatalf("ListTransitions 2: %v", err)
	}
	if len(trans) != 2 {
		t.Fatalf("transitions len = %d, want 2", len(trans))
	}
	if !trans[0].At.Before(trans[1].At) {
		t.Errorf("transitions not ordered at asc: %v, %v", trans[0].At, trans[1].At)
	}
	if trans[1].Reason != "paid in full" || trans[1].Actor != "human:usr_x" || trans[1].To != types.StatePaidLate {
		t.Errorf("transition 2 = %+v", trans[1])
	}
	if len(trans[1].EvidenceIDs) != 0 {
		t.Errorf("transition 2 evidence ids = %v, want empty", trans[1].EvidenceIDs)
	}

	// Raw transition timestamp is RFC3339Nano UTC.
	var rawAt string
	if err := o.db.QueryRowContext(ctx, `SELECT at FROM case_transition WHERE id = ?`, string(trans[1].ID)).Scan(&rawAt); err != nil {
		t.Fatalf("read transition at: %v", err)
	}
	if !strings.HasSuffix(rawAt, "Z") {
		t.Errorf("transition at = %q, want UTC RFC3339Nano", rawAt)
	}
	if parsed, err := parseTime(rawAt); err != nil || !parsed.Equal(closeAt) {
		t.Errorf("transition at parse = %v, %v", parsed, err)
	}

	// Audit chain: two event: one per transition, linked hashes, payload = transition JSON.
	events, err = o.ListAudit(ctx, 0, 10)
	if err != nil {
		t.Fatalf("ListAudit: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("audit events len = %d, want 2", len(events))
	}
	for i, ev := range events {
		if ev.Seq != int64(i+1) {
			t.Errorf("event %d seq = %d, want %d", i, ev.Seq, i+1)
		}
		if ev.Kind != "case.transition" {
			t.Errorf("event %d kind = %q, want case.transition", i, ev.Kind)
		}
		if !strings.HasPrefix(string(ev.ID), "ev_") {
			t.Errorf("event %d id = %q, want ev_ prefix", i, ev.ID)
		}
		if ev.CaseID != kase.ID {
			t.Errorf("event %d case_id = %q, want %q", i, ev.CaseID, kase.ID)
		}
		if len(ev.Hash) != 64 || len(ev.PrevHash) != 64 {
			t.Errorf("event %d hash lengths = %d/%d", i, len(ev.Hash), len(ev.PrevHash))
		}
	}
	if events[0].PrevHash != audit.GenesisHash {
		t.Errorf("event 1 prev_hash = %q, want genesis", events[0].PrevHash)
	}
	if events[1].PrevHash != events[0].Hash {
		t.Errorf("event 2 prev_hash != event 1 hash")
	}
	if events[0].Actor != "system" || !events[0].At.Equal(t0) {
		t.Errorf("event 1 actor/at = %q/%v", events[0].Actor, events[0].At)
	}
	var payloadTr types.CaseTransition
	if err := json.Unmarshal(events[0].Payload, &payloadTr); err != nil {
		t.Fatalf("unmarshal audit payload: %v", err)
	}
	if payloadTr.ID != tr1.ID || payloadTr.CaseID != kase.ID || payloadTr.From != types.StateOpen ||
		payloadTr.To != types.StatePastDue || payloadTr.Event != types.EvDueDatePassed ||
		payloadTr.Actor != "system" || payloadTr.Reason != "due date passed" ||
		len(payloadTr.EvidenceIDs) != 2 || !payloadTr.At.Equal(tr1.At) {
		t.Errorf("audit payload transition = %+v, want %+v", payloadTr, tr1)
	}

	// Pagination.
	first, err := o.ListAudit(ctx, 0, 1)
	if err != nil || len(first) != 1 || first[0].Seq != 1 {
		t.Errorf("ListAudit limit 1 = %+v, %v", first, err)
	}
	after, err := o.ListAudit(ctx, 1, 10)
	if err != nil || len(after) != 1 || after[0].Seq != 2 {
		t.Errorf("ListAudit after seq 1 = %+v, %v", after, err)
	}
	empty, err := o.ListAudit(ctx, 2, 10)
	if err != nil || len(empty) != 0 {
		t.Errorf("ListAudit after seq 2 = %d, %v", len(empty), err)
	}

	// Manual AppendAudit fills seq/prev/hash/id/at.
	appended, err := o.AppendAudit(ctx, audit.Event{
		Kind: "case.note", Actor: "human:usr_x", CaseID: kase.ID,
		Payload: json.RawMessage(`{"note":"called debtor"}`),
	})
	if err != nil {
		t.Fatalf("AppendAudit: %v", err)
	}
	if appended.Seq != 3 {
		t.Errorf("appended seq = %d, want 3", appended.Seq)
	}
	if appended.PrevHash != events[1].Hash {
		t.Errorf("appended prev_hash = %q, want %q", appended.PrevHash, events[1].Hash)
	}
	if !strings.HasPrefix(string(appended.ID), "ev_") {
		t.Errorf("appended id = %q, want ev_ prefix", appended.ID)
	}
	if !appended.At.Equal(clk.Now()) {
		t.Errorf("appended at = %v, want %v", appended.At, clk.Now())
	}
	if len(appended.Hash) != 64 {
		t.Errorf("appended hash len = %d, want 64", len(appended.Hash))
	}

	// Explicit id/at are preserved; canonical UTC at is used for the hash.
	fixedAt := t0.Add(5 * time.Minute)
	fixedID := types.NewID("ev")
	explicit, err := o.AppendAudit(ctx, audit.Event{
		ID: fixedID, At: fixedAt, Kind: "manual", Actor: "system",
		Payload: json.RawMessage(`{"x":1}`),
	})
	if err != nil {
		t.Fatalf("AppendAudit explicit: %v", err)
	}
	if explicit.Seq != 4 || explicit.ID != fixedID || !explicit.At.Equal(fixedAt) {
		t.Errorf("explicit event = %+v", explicit)
	}
	if explicit.PrevHash != appended.Hash {
		t.Errorf("explicit prev_hash mismatch")
	}

	if err := o.VerifyAudit(ctx); err != nil {
		t.Fatalf("VerifyAudit: %v", err)
	}
	events, err = o.ListAudit(ctx, 0, 100)
	if err != nil || len(events) != 4 {
		t.Fatalf("ListAudit all = %d, %v", len(events), err)
	}
	if err := audit.Verify(events); err != nil {
		t.Fatalf("audit.Verify on listed chain: %v", err)
	}
}

func setupAuditChain(t *testing.T) (*Org, types.Case) {
	t.Helper()
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)
	o, _, _ := newTestOrg(t, c, clk)
	d, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	kase := makeCase(t, o, ctx, d.ID, types.StateOpen, "CHAIN")
	steps := []struct {
		from, to types.CaseState
		ev       types.Event
	}{
		{types.StateOpen, types.StatePastDue, types.EvDueDatePassed},
		{types.StatePastDue, types.StateInContact, types.EvHumanReply},
		{types.StateInContact, types.StateNegotiating, types.EvNegotiating},
	}
	for _, s := range steps {
		clk.Advance(time.Minute)
		if _, err := o.RecordTransition(ctx, types.CaseTransition{
			CaseID: kase.ID, From: s.from, To: s.to, Event: s.ev, Actor: "agent", Reason: "step",
		}); err != nil {
			t.Fatalf("RecordTransition: %v", err)
		}
	}
	if err := o.VerifyAudit(ctx); err != nil {
		t.Fatalf("VerifyAudit clean: %v", err)
	}
	return o, kase
}

func TestAuditTamperDetection(t *testing.T) {
	t.Run("empty chain verifies", func(t *testing.T) {
		c, _, clk := openTestControl(t)
		o, _, _ := newTestOrg(t, c, clk)
		if err := o.VerifyAudit(testCtx(t)); err != nil {
			t.Errorf("VerifyAudit empty: %v", err)
		}
	})

	t.Run("payload tamper", func(t *testing.T) {
		o, _ := setupAuditChain(t)
		ctx := testCtx(t)
		if _, err := o.db.ExecContext(ctx, `UPDATE audit_event SET payload = '{"tampered":true}' WHERE seq = 2`); err != nil {
			t.Fatalf("tamper: %v", err)
		}
		err := o.VerifyAudit(ctx)
		if err == nil {
			t.Fatalf("VerifyAudit passed on tampered payload")
		}
		var eb *audit.ErrChainBroken
		if !errors.As(err, &eb) || eb.Seq != 2 {
			t.Errorf("VerifyAudit err = %v, want ErrChainBroken at seq 2", err)
		}
	})

	t.Run("hash tamper", func(t *testing.T) {
		o, _ := setupAuditChain(t)
		ctx := testCtx(t)
		if _, err := o.db.ExecContext(ctx, `UPDATE audit_event SET hash = 'deadbeef' WHERE seq = 1`); err != nil {
			t.Fatalf("tamper: %v", err)
		}
		err := o.VerifyAudit(ctx)
		var eb *audit.ErrChainBroken
		if !errors.As(err, &eb) || eb.Seq != 1 {
			t.Errorf("VerifyAudit err = %v, want ErrChainBroken at seq 1", err)
		}
	})

	t.Run("actor tamper", func(t *testing.T) {
		o, _ := setupAuditChain(t)
		ctx := testCtx(t)
		if _, err := o.db.ExecContext(ctx, `UPDATE audit_event SET actor = 'evil' WHERE seq = 3`); err != nil {
			t.Fatalf("tamper: %v", err)
		}
		err := o.VerifyAudit(ctx)
		var eb *audit.ErrChainBroken
		if !errors.As(err, &eb) || eb.Seq != 3 {
			t.Errorf("VerifyAudit err = %v, want ErrChainBroken at seq 3", err)
		}
	})

	t.Run("deleted middle event", func(t *testing.T) {
		o, _ := setupAuditChain(t)
		ctx := testCtx(t)
		if _, err := o.db.ExecContext(ctx, `DELETE FROM audit_event WHERE seq = 2`); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if err := o.VerifyAudit(ctx); err == nil {
			t.Errorf("VerifyAudit passed with a gap in seq")
		}
	})

	t.Run("deleted first event", func(t *testing.T) {
		o, _ := setupAuditChain(t)
		ctx := testCtx(t)
		if _, err := o.db.ExecContext(ctx, `DELETE FROM audit_event WHERE seq = 1`); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if err := o.VerifyAudit(ctx); err == nil {
			t.Errorf("VerifyAudit passed after deleting chain start")
		}
	})
}

func queryJob(t *testing.T, o *Org, ctx context.Context, id types.ID) types.Job {
	t.Helper()
	var j types.Job
	var idStr, caseID, runAt, payload string
	err := o.db.QueryRowContext(ctx,
		`SELECT id, kind, case_id, run_at, state, attempts, idempotency_key, payload, last_error FROM job WHERE id = ?`,
		string(id)).Scan(&idStr, &j.Kind, &caseID, &runAt, &j.State, &j.Attempts, &j.IdempotencyKey, &payload, &j.LastError)
	if err != nil {
		t.Fatalf("query job %s: %v", id, err)
	}
	parsed, err := parseTime(runAt)
	if err != nil {
		t.Fatalf("parse run_at: %v", err)
	}
	j.ID = types.ID(idStr)
	j.CaseID = types.ID(caseID)
	j.RunAt = parsed
	j.Payload = []byte(payload)
	return j
}

func listJobIDs(t *testing.T, o *Org, ctx context.Context, where string, args ...any) []types.ID {
	t.Helper()
	rows, err := o.db.QueryContext(ctx, `SELECT id FROM job `+where, args...)
	if err != nil {
		t.Fatalf("list job ids: %v", err)
	}
	defer rows.Close()
	var out []types.ID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan job id: %v", err)
		}
		out = append(out, types.ID(id))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("job ids rows: %v", err)
	}
	return out
}

func TestJobs(t *testing.T) {
	t.Run("enqueue defaults and idempotency", func(t *testing.T) {
		c, _, clk := openTestControl(t)
		ctx := testCtx(t)
		o, _, _ := newTestOrg(t, c, clk)
		t0 := clk.Now()

		if err := o.EnqueueJob(ctx, types.Job{Kind: "send_reminder", Payload: []byte(`{"case":"c1"}`)}); err != nil {
			t.Fatalf("EnqueueJob: %v", err)
		}
		ids := listJobIDs(t, o, ctx, `WHERE kind = ?`, "send_reminder")
		if len(ids) != 1 {
			t.Fatalf("jobs = %v, want 1", ids)
		}
		j := queryJob(t, o, ctx, ids[0])
		if !strings.HasPrefix(string(j.ID), "job_") {
			t.Errorf("job id = %q, want job_ prefix", j.ID)
		}
		if j.State != "queued" || j.Attempts != 0 || !j.RunAt.Equal(t0) {
			t.Errorf("default job = %+v", j)
		}
		if string(j.Payload) != `{"case":"c1"}` {
			t.Errorf("payload = %q", j.Payload)
		}

		// Idempotency key: second insert ignored, original kept.
		if err := o.EnqueueJob(ctx, types.Job{Kind: "k1", IdempotencyKey: "key-1", RunAt: t0.Add(time.Hour)}); err != nil {
			t.Fatalf("EnqueueJob idem 1: %v", err)
		}
		if err := o.EnqueueJob(ctx, types.Job{Kind: "k2", IdempotencyKey: "key-1", RunAt: t0}); err != nil {
			t.Fatalf("EnqueueJob idem 2: %v", err)
		}
		idemIDs := listJobIDs(t, o, ctx, `WHERE idempotency_key = ?`, "key-1")
		if len(idemIDs) != 1 {
			t.Fatalf("idempotent jobs = %d, want 1", len(idemIDs))
		}
		idemJob := queryJob(t, o, ctx, idemIDs[0])
		if idemJob.Kind != "k1" || !idemJob.RunAt.Equal(t0.Add(time.Hour)) {
			t.Errorf("idempotent job = %+v, want original k1", idemJob)
		}

		// Empty idempotency keys do not collide.
		for i := 0; i < 2; i++ {
			if err := o.EnqueueJob(ctx, types.Job{Kind: "plain"}); err != nil {
				t.Fatalf("EnqueueJob plain %d: %v", i, err)
			}
		}
		if n := len(listJobIDs(t, o, ctx, `WHERE idempotency_key = ''`)); n != 3 {
			t.Errorf("jobs with empty idempotency key = %d, want 3", n)
		}
	})

	t.Run("claim ordering and due time", func(t *testing.T) {
		c, _, clk := openTestControl(t)
		ctx := testCtx(t)
		o, _, _ := newTestOrg(t, c, clk)
		t0 := clk.Now()

		type spec struct {
			kind string
			at   time.Time
		}
		specs := []spec{
			{"late", t0.Add(-5 * time.Minute)},
			{"mid", t0.Add(10 * time.Second)},
			{"now", t0},
			{"future", t0.Add(time.Hour)},
			{"early", t0.Add(-10 * time.Minute)},
		}
		byKind := map[string]types.ID{}
		for _, s := range specs {
			if err := o.EnqueueJob(ctx, types.Job{Kind: s.kind, RunAt: s.at}); err != nil {
				t.Fatalf("EnqueueJob %s: %v", s.kind, err)
			}
			ids := listJobIDs(t, o, ctx, `WHERE kind = ?`, s.kind)
			if len(ids) != 1 {
				t.Fatalf("kind %s ids = %v", s.kind, ids)
			}
			byKind[s.kind] = ids[0]
		}

		claimed, err := o.ClaimDueJobs(ctx, t0, 10)
		if err != nil {
			t.Fatalf("ClaimDueJobs: %v", err)
		}
		if len(claimed) != 3 {
			t.Fatalf("claimed len = %d, want 3", len(claimed))
		}
		wantKinds := []string{"early", "late", "now"}
		for i, j := range claimed {
			if j.Kind != wantKinds[i] {
				t.Errorf("claimed[%d].Kind = %q, want %q", i, j.Kind, wantKinds[i])
			}
			if j.State != "running" || j.Attempts != 1 {
				t.Errorf("claimed[%d] state/attempts = %q/%d, want running/1", i, j.State, j.Attempts)
			}
		}
		// Persisted state and attempts.
		for _, k := range wantKinds {
			j := queryJob(t, o, ctx, byKind[k])
			if j.State != "running" || j.Attempts != 1 {
				t.Errorf("stored %s = %q/%d, want running/1", k, j.State, j.Attempts)
			}
		}
		for _, k := range []string{"mid", "future"} {
			j := queryJob(t, o, ctx, byKind[k])
			if j.State != "queued" || j.Attempts != 0 {
				t.Errorf("stored %s = %q/%d, want queued/0", k, j.State, j.Attempts)
			}
		}
		again, err := o.ClaimDueJobs(ctx, t0, 10)
		if err != nil || len(again) != 0 {
			t.Errorf("second claim = %d, %v; want 0", len(again), err)
		}
		atMin, err := o.ClaimDueJobs(ctx, t0.Add(time.Minute), 10)
		if err != nil || len(atMin) != 1 || atMin[0].Kind != "mid" || atMin[0].Attempts != 1 {
			t.Errorf("claim at +1m = %+v, %v", atMin, err)
		}
		atHour, err := o.ClaimDueJobs(ctx, t0.Add(2*time.Hour), 10)
		if err != nil || len(atHour) != 1 || atHour[0].Kind != "future" {
			t.Errorf("claim at +2h = %+v, %v", atHour, err)
		}
		// run_at equal to now is due (<=).
		if err := o.EnqueueJob(ctx, types.Job{Kind: "boundary", RunAt: t0}); err != nil {
			t.Fatalf("EnqueueJob boundary: %v", err)
		}
		boundary, err := o.ClaimDueJobs(ctx, t0, 10)
		if err != nil || len(boundary) != 1 || boundary[0].Kind != "boundary" {
			t.Errorf("boundary claim = %+v, %v", boundary, err)
		}
	})

	t.Run("claim limit", func(t *testing.T) {
		c, _, clk := openTestControl(t)
		ctx := testCtx(t)
		o, _, _ := newTestOrg(t, c, clk)
		t0 := clk.Now()
		for i := 0; i < 3; i++ {
			if err := o.EnqueueJob(ctx, types.Job{Kind: fmt.Sprintf("j%d", i), RunAt: t0.Add(time.Duration(i) * time.Second)}); err != nil {
				t.Fatalf("EnqueueJob: %v", err)
			}
		}
		got, err := o.ClaimDueJobs(ctx, t0.Add(time.Minute), 2)
		if err != nil || len(got) != 2 || got[0].Kind != "j0" || got[1].Kind != "j1" {
			t.Fatalf("claim limit 2 = %+v, %v", got, err)
		}
		got2, err := o.ClaimDueJobs(ctx, t0.Add(time.Minute), 2)
		if err != nil || len(got2) != 1 || got2[0].Kind != "j2" {
			t.Errorf("claim remaining = %+v, %v", got2, err)
		}
		none, err := o.ClaimDueJobs(ctx, t0, 0)
		if err != nil || len(none) != 0 {
			t.Errorf("claim limit 0 = %d, %v", len(none), err)
		}
	})

	t.Run("complete success and failure", func(t *testing.T) {
		c, _, clk := openTestControl(t)
		ctx := testCtx(t)
		o, _, _ := newTestOrg(t, c, clk)
		t0 := clk.Now()

		if err := o.EnqueueJob(ctx, types.Job{Kind: "ok", RunAt: t0}); err != nil {
			t.Fatalf("EnqueueJob ok: %v", err)
		}
		claimed, err := o.ClaimDueJobs(ctx, t0, 10)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("claim ok = %+v, %v", claimed, err)
		}
		okID := claimed[0].ID
		if err := o.CompleteJob(ctx, okID, nil); err != nil {
			t.Fatalf("CompleteJob ok: %v", err)
		}
		j := queryJob(t, o, ctx, okID)
		if j.State != "done" || j.LastError != "" || j.Attempts != 1 {
			t.Errorf("completed job = %+v", j)
		}

		if err := o.EnqueueJob(ctx, types.Job{Kind: "fail", RunAt: t0}); err != nil {
			t.Fatalf("EnqueueJob fail: %v", err)
		}
		if err := o.EnqueueJob(ctx, types.Job{Kind: "fail2", RunAt: t0}); err != nil {
			t.Fatalf("EnqueueJob fail2: %v", err)
		}
		claimed, err = o.ClaimDueJobs(ctx, t0, 10)
		if err != nil || len(claimed) != 2 {
			t.Fatalf("claim fail = %+v, %v", claimed, err)
		}
		failID := claimed[0].ID
		if err := o.CompleteJob(ctx, failID, errors.New("boom")); err != nil {
			t.Fatalf("CompleteJob fail: %v", err)
		}
		j = queryJob(t, o, ctx, failID)
		if j.State != "failed" || j.LastError != "boom" || j.Attempts != 1 {
			t.Errorf("failed job = %+v", j)
		}

		// Attempts >= 5 moves to dead.
		deadID := claimed[1].ID
		if err := o.CompleteJob(ctx, deadID, errors.New("fail 1")); err != nil {
			t.Fatalf("CompleteJob attempt 1: %v", err)
		}
		for attempt := 2; attempt <= 5; attempt++ {
			if _, err := o.db.ExecContext(ctx, `UPDATE job SET state = 'queued' WHERE id = ?`, string(deadID)); err != nil {
				t.Fatalf("requeue: %v", err)
			}
			reclaimed, err := o.ClaimDueJobs(ctx, t0.Add(time.Duration(attempt)*time.Minute), 10)
			if err != nil || len(reclaimed) != 1 || reclaimed[0].ID != deadID {
				t.Fatalf("reclaim attempt %d = %+v, %v", attempt, reclaimed, err)
			}
			if reclaimed[0].Attempts != attempt {
				t.Errorf("attempts = %d, want %d", reclaimed[0].Attempts, attempt)
			}
			if err := o.CompleteJob(ctx, deadID, fmt.Errorf("fail %d", attempt)); err != nil {
				t.Fatalf("CompleteJob attempt %d: %v", attempt, err)
			}
			j = queryJob(t, o, ctx, deadID)
			wantState := "failed"
			if attempt >= 5 {
				wantState = "dead"
			}
			if j.State != wantState || j.LastError != fmt.Sprintf("fail %d", attempt) {
				t.Errorf("after attempt %d: state/err = %q/%q, want %q", attempt, j.State, j.LastError, wantState)
			}
		}
		if j := queryJob(t, o, ctx, deadID); j.State != "dead" || j.Attempts != 5 {
			t.Errorf("dead job = %+v", j)
		}

		if err := o.CompleteJob(ctx, types.NewID("job"), nil); !errors.Is(err, ErrNotFound) {
			t.Errorf("CompleteJob missing err = %v, want ErrNotFound", err)
		}
	})
}

func TestOrgIsolation(t *testing.T) {
	c, dir, clk := openTestControl(t)
	ctx := testCtx(t)
	oA, orgA, _ := newTestOrg(t, c, clk)
	oB, orgB, _ := newTestOrg(t, c, clk)

	pathA := c.OrgDBPath(orgA.ID)
	pathB := c.OrgDBPath(orgB.ID)
	if pathA == pathB {
		t.Fatalf("org db paths collide: %s", pathA)
	}
	wantDir := filepath.Join(dir, "orgs")
	for _, p := range []string{pathA, pathB} {
		if filepath.Dir(p) != wantDir {
			t.Errorf("org db path %s not under %s", p, wantDir)
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			t.Errorf("org db file %s missing: %v", p, err)
		}
	}
	if !strings.HasSuffix(pathA, string(orgA.ID)+".sqlite") || !strings.HasSuffix(pathB, string(orgB.ID)+".sqlite") {
		t.Errorf("org db filenames = %s, %s", pathA, pathB)
	}

	dA, err := oA.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "A Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor A: %v", err)
	}
	if _, err := oB.GetDebtor(ctx, dA.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("org B sees org A debtor: err = %v", err)
	}
	listB, err := oB.ListDebtors(ctx, 10, 0)
	if err != nil || len(listB) != 0 {
		t.Errorf("org B debtors = %d, %v", len(listB), err)
	}
	dB, err := oB.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorConsumer, Name: "B Debtor"})
	if err != nil {
		t.Fatalf("CreateDebtor B: %v", err)
	}
	listA, err := oA.ListDebtors(ctx, 10, 0)
	if err != nil || len(listA) != 1 || listA[0].ID != dA.ID {
		t.Errorf("org A debtors = %+v, %v", listA, err)
	}

	// Audit chains are per org.
	evA, err := oA.AppendAudit(ctx, audit.Event{Kind: "k", Actor: "system", Payload: json.RawMessage(`{"org":"A"}`)})
	if err != nil {
		t.Fatalf("AppendAudit A: %v", err)
	}
	evB, err := oB.AppendAudit(ctx, audit.Event{Kind: "k", Actor: "system", Payload: json.RawMessage(`{"org":"B"}`)})
	if err != nil {
		t.Fatalf("AppendAudit B: %v", err)
	}
	if evA.Seq != 1 || evB.Seq != 1 {
		t.Errorf("first audit seq per org = %d/%d, want 1/1", evA.Seq, evB.Seq)
	}
	if evA.PrevHash != audit.GenesisHash || evB.PrevHash != audit.GenesisHash {
		t.Errorf("first prev_hash not genesis")
	}
	if evA.Hash == evB.Hash {
		t.Errorf("independent org chains produced identical hashes")
	}
	if err := oA.VerifyAudit(ctx); err != nil {
		t.Errorf("VerifyAudit A: %v", err)
	}
	if err := oB.VerifyAudit(ctx); err != nil {
		t.Errorf("VerifyAudit B: %v", err)
	}

	// Reopening org A from disk sees its data and does not see B's.
	oA2, err := c.OpenOrg(ctx, orgA.ID)
	if err != nil {
		t.Fatalf("reopen org A: %v", err)
	}
	defer oA2.Close()
	got, err := oA2.GetDebtor(ctx, dA.ID)
	if err != nil || got.Name != "A Debtor" {
		t.Errorf("reopened org A debtor = %+v, %v", got, err)
	}
	if _, err := oA2.GetDebtor(ctx, dB.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("reopened org A sees org B debtor: %v", err)
	}
	auditA, err := oA2.ListAudit(ctx, 0, 10)
	if err != nil || len(auditA) != 1 || auditA[0].Hash != evA.Hash {
		t.Errorf("reopened org A audit = %+v, %v", auditA, err)
	}
}

func TestOpenOrgRepoAndClock(t *testing.T) {
	c, _, clk := openTestControl(t)
	ctx := testCtx(t)

	u, err := c.CreateUser(ctx, "repo@example.com", "Repo")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := c.CreateOrg(ctx, "Repo Org", u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	repo, err := c.OpenOrgRepo(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrgRepo: %v", err)
	}
	o, ok := repo.(*Org)
	if !ok {
		t.Fatalf("OpenOrgRepo returned %T, want *Org", repo)
	}
	defer o.Close()
	if o.OrgID() != org.ID {
		t.Errorf("OrgID = %q, want %q", o.OrgID(), org.ID)
	}
	if !o.Now().Equal(clk.Now()) {
		t.Errorf("org clock = %v, want %v", o.Now(), clk.Now())
	}
	d, err := repo.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Via Repo"})
	if err != nil {
		t.Fatalf("CreateDebtor via repo: %v", err)
	}
	if !d.CreatedAt.Equal(clk.Now()) {
		t.Errorf("debtor CreatedAt = %v, want injected clock %v", d.CreatedAt, clk.Now())
	}
	if err := o.Close(); err != nil {
		t.Fatalf("close org: %v", err)
	}
	if _, err := o.CreateDebtor(ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "Closed"}); err == nil {
		t.Errorf("CreateDebtor on closed org succeeded, want error")
	}
}
