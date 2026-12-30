package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/colorlesspilgrimage/aran/internal/types"
	"github.com/colorlesspilgrimage/aran/migrations"
)

var ErrNotImplemented = errors.New("store: not implemented")

// Sentinel errors returned (wrapped) by repository methods.
var (
	ErrNotFound   = errors.New("store: not found")
	ErrExpired    = errors.New("store: expired")
	ErrDuplicate  = errors.New("store: duplicate")
	ErrInviteUsed = errors.New("store: invite already accepted")
)

// Clock returns the current time; tests inject a fixed clock.
type Clock func() time.Time

// Control is the control database handle.
type Control struct {
	db    *sql.DB
	path  string
	clock Clock
}

// OpenControl opens (creating if needed) the control database at path and applies migrations.
func OpenControl(ctx context.Context, path string) (*Control, error) {
	if path == "" {
		return nil, errors.New("store: empty control database path")
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("store: create control db dir %q: %w", dir, err)
		}
	}
	db, err := openSQLite(ctx, path)
	if err != nil {
		return nil, err
	}
	c := &Control{db: db, path: path}
	if err := runMigrations(ctx, db, "control", c.now); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: migrate control db: %w", err)
	}
	return c, nil
}

// SetClock overrides the control handle's clock. Intended for tests.
func (c *Control) SetClock(clk Clock) { c.clock = clk }

// Close closes the underlying control database.
func (c *Control) Close() error {
	if c == nil || c.db == nil {
		return nil
	}
	return c.db.Close()
}

func (c *Control) now() time.Time {
	if c != nil && c.clock != nil {
		return c.clock().UTC()
	}
	return time.Now().UTC()
}

// Org is a handle to one creditor's database. Every org-scoped operation takes it;
// there is no ambient org.
type Org struct {
	ctrl  *Control
	orgID types.ID
	db    *sql.DB
	clock Clock

	auditMu sync.Mutex
}

// OrgDBPath returns the on-disk path of the org's database file.
func (c *Control) OrgDBPath(orgID types.ID) string {
	base := ""
	if c != nil {
		base = filepath.Dir(c.path)
	}
	return filepath.Join(base, "orgs", string(orgID)+".sqlite")
}

// OpenOrg opens the org's database file (creating it if needed) and applies migrations.
func (c *Control) OpenOrg(ctx context.Context, orgID types.ID) (*Org, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("store: control database is not open")
	}
	if orgID == "" {
		return nil, errors.New("store: empty org id")
	}
	s := string(orgID)
	if strings.ContainsAny(s, `/\`) || strings.Contains(s, "..") {
		return nil, fmt.Errorf("store: invalid org id %q", s)
	}
	p := c.OrgDBPath(orgID)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, fmt.Errorf("store: create org db dir: %w", err)
	}
	db, err := openSQLite(ctx, p)
	if err != nil {
		return nil, err
	}
	o := &Org{ctrl: c, orgID: orgID, db: db, clock: c.clock}
	if err := o.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: migrate org db %s: %w", orgID, err)
	}
	return o, nil
}

func (o *Org) OrgID() types.ID { return o.orgID }

// SetClock overrides the org handle's clock. Intended for tests.
func (o *Org) SetClock(clk Clock) { o.clock = clk }

// Now is the org handle's clock reading.
func (o *Org) Now() time.Time {
	if o != nil && o.clock != nil {
		return o.clock()
	}
	return time.Now().UTC()
}

func (o *Org) nowUTC() time.Time { return o.Now().UTC() }

func (o *Org) Close() error {
	if o == nil || o.db == nil {
		return nil
	}
	return o.db.Close()
}

func (o *Org) Migrate(ctx context.Context) error {
	if o == nil || o.db == nil {
		return errors.New("store: org database is not open")
	}
	return runMigrations(ctx, o.db, "org", o.nowUTC)
}

func (o *Org) ready() error {
	if o == nil || o.db == nil {
		return errors.New("store: org database is not open")
	}
	return nil
}

var _ ControlRepo = (*Control)(nil)
var _ OrgRepo = (*Org)(nil)
var _ Opener = (*Control)(nil)

// OpenOrgRepo returns the org's repo as the interface (see Opener).
func (c *Control) OpenOrgRepo(ctx context.Context, orgID types.ID) (OrgRepo, error) {
	o, err := c.OpenOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return o, nil
}

// --- SQLite setup ---

func openSQLite(ctx context.Context, p string) (*sql.DB, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, fmt.Errorf("store: resolve db path %q: %w", p, err)
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	q := u.Query()
	// Applied to every connection the pool opens.
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	u.RawQuery = q.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("store: open db %q: %w", p, err)
	}
	// One connection serialises writers in-process and keeps transactions
	// simple; WAL still allows other processes to read.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: ping db %q: %w", p, err)
	}
	return db, nil
}

// --- migrations ---

func runMigrations(ctx context.Context, db *sql.DB, dir string, now func() time.Time) error {
	entries, err := fs.ReadDir(migrations.FS, dir)
	if err != nil {
		return fmt.Errorf("read embedded migrations %q: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		version, err := migrationVersion(name)
		if err != nil {
			return err
		}
		if err := applyMigration(ctx, db, dir, name, version, now); err != nil {
			return fmt.Errorf("%s/%s: %w", dir, name, err)
		}
	}
	return nil
}

func migrationVersion(name string) (int, error) {
	base := strings.TrimSuffix(name, ".sql")
	prefix, _, _ := strings.Cut(base, "_")
	v, err := strconv.Atoi(prefix)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("store: bad migration filename %q", name)
	}
	return v, nil
}

func applyMigration(ctx context.Context, db *sql.DB, dir, name string, version int, now func() time.Time) error {
	sqlBytes, err := fs.ReadFile(migrations.FS, path.Join(dir, name))
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var tables int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&tables); err != nil {
		return err
	}
	if tables > 0 {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM schema_migrations WHERE version = ?`, version).Scan(&one)
		if err == nil {
			return tx.Commit() // already applied
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, string(sqlBytes)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		version, fmtTime(now())); err != nil {
		return err
	}
	return tx.Commit()
}

// --- shared helpers ---

const timeLayout = time.RFC3339Nano

func fmtTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(timeLayout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("store: parse time %q: %w", s, err)
	}
	return t.UTC(), nil
}

func fmtTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return fmtTime(*t)
}

func parseTimePtr(ns sql.NullString) (*time.Time, error) {
	if !ns.Valid || ns.String == "" {
		return nil, nil
	}
	t, err := parseTime(ns.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func notFound(what string) error {
	return fmt.Errorf("%w: %s: %w", ErrNotFound, what, sql.ErrNoRows)
}

func duplicate(what string, err error) error {
	return fmt.Errorf("%w: %s: %w", ErrDuplicate, what, err)
}

func isUniqueConstraint(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}

type rowScanner interface {
	Scan(dest ...any) error
}

// slicePage applies offset/limit to a slice. limit <= 0 means no limit.
func slicePage[T any](items []T, offset, limit int) []T {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return []T{}
	}
	items = items[offset:]
	if limit > 0 && limit < len(items) {
		items = items[:limit]
	}
	return items
}
