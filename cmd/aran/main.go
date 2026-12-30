package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/server"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(os.Args[2:])
	case "worker":
		err = runWorker(os.Args[2:])
	case "migrate":
		err = runMigrate(os.Args[2:])
	case "admin":
		err = runAdmin(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "aran %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aran <serve|worker|migrate|admin> [flags]")
	fmt.Fprintln(os.Stderr, "  serve   [ -addr ADDR ] [ -control PATH ] [ -orgs DIR ] [ -dev ] [ -public-url URL ] [ -worker ]")
	fmt.Fprintln(os.Stderr, "  worker  [ -control PATH ] [ -interval DURATION ]")
	fmt.Fprintln(os.Stderr, "  migrate [ -control PATH ] [ -orgs DIR ]")
	fmt.Fprintln(os.Stderr, "  admin   create-user | create-org | list-orgs | tick [flags]")
}

// fullOrg combines the core OrgRepo with the extended OrgExt surface. It is
// built from two embedded interfaces so it compiles even before a store
// implementation exposes OrgExt.
type fullOrg struct {
	store.OrgRepo
	store.OrgExt
}

// multiEngine implements server.Engine for all orgs by opening the org's
// engine on demand. The org id travels in the request context.
type multiEngine struct {
	ctrl *store.Control
	pack *legal.Pack
}

var _ server.Engine = (*multiEngine)(nil)

func loadUSPack() *legal.Pack {
	for _, p := range []string{"packs/us/pack.yaml", "../packs/us/pack.yaml", "../../packs/us/pack.yaml"} {
		if pk, err := legal.LoadFile(p); err == nil {
			return pk
		}
	}
	return &legal.Pack{
		ID:           "us",
		Version:      1,
		Jurisdiction: "US",
		Reviewed:     false,
		QuietHours:   legal.QuietHours{Start: "08:00", End: "21:00", TZ: "debtor_local"},
		FrequencyCap: legal.FrequencyCap{Contacts: 7, Days: 7},
		EscalationLadder: []legal.LadderStep{
			{Level: 1, Kind: "demand_letter", Template: "us/demand_letter", WaitDays: 10},
		},
	}
}

func (m *multiEngine) openEngine(ctx context.Context, orgID types.ID) (*engine.Engine, func(), error) {
	org, err := m.ctrl.OpenOrg(ctx, orgID)
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = org.Close() }
	repo := &fullOrg{OrgRepo: org}
	if ext, ok := store.AsExt(org); ok {
		repo.OrgExt = ext
	}
	fake := mail.NewFakeMail()
	eng := engine.New(engine.Config{
		Repo:         repo,
		Mail:         fake,
		Inbound:      fake,
		Pack:         m.pack,
		Now:          time.Now,
		FromAddress:  "billing@aran.local",
		ReplyDomain:  "aran.local",
		OrgName:      string(orgID),
		DailySendCap: 25,
	})
	return eng, cleanup, nil
}

func (m *multiEngine) engineForCtx(ctx context.Context) (*engine.Engine, func(), error) {
	orgID, ok := server.OrgIDFromContext(ctx)
	if !ok || orgID == "" {
		return nil, nil, errors.New("aran: engine call without org context")
	}
	return m.openEngine(ctx, orgID)
}

func (m *multiEngine) Tick(ctx context.Context) (engine.Report, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.Report{}, err
	}
	defer cleanup()
	return eng.Tick(ctx)
}

func (m *multiEngine) ProcessCase(ctx context.Context, caseID types.ID, actor string) (engine.Report, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.Report{}, err
	}
	defer cleanup()
	return eng.ProcessCase(ctx, caseID, actor)
}

func (m *multiEngine) RecordPayment(ctx context.Context, in engine.PaymentInput) (engine.PaymentResult, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.PaymentResult{}, err
	}
	defer cleanup()
	return eng.RecordPayment(ctx, in)
}

func (m *multiEngine) ImportInvoicesCSV(ctx context.Context, r io.Reader, actor string) (engine.ImportReport, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.ImportReport{}, err
	}
	defer cleanup()
	return eng.ImportInvoicesCSV(ctx, r, actor)
}

func (m *multiEngine) Metrics(ctx context.Context) (types.Metrics, []types.AgingBucket, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return types.Metrics{}, nil, err
	}
	defer cleanup()
	return eng.Metrics(ctx)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	control := fs.String("control", "control.sqlite", "control database path")
	orgs := fs.String("orgs", "orgs", "directory holding per-org databases")
	dev := fs.Bool("dev", false, "development mode (log login codes, no Secure cookies)")
	publicURL := fs.String("public-url", "", "external base URL")
	worker := fs.Bool("worker", false, "run the engine tick loop in a background goroutine")
	interval := fs.Duration("interval", 30*time.Second, "worker tick interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	engCtrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer engCtrl.Close()
	me := &multiEngine{ctrl: engCtrl, pack: loadUSPack()}
	h, err := server.New(server.Config{
		ControlPath: *control,
		OrgsDir:     *orgs,
		DevMode:     *dev,
		PublicURL:   *publicURL,
		Engine:      me,
	})
	if err != nil {
		return err
	}
	if *worker {
		go runWorkerLoop(ctx, engCtrl, me, *interval, os.Stdout)
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}
	fmt.Printf("aran listening on %s\n", *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runWorker(args []string) error {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	interval := fs.Duration("interval", 30*time.Second, "tick interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	me := &multiEngine{ctrl: ctrl, pack: loadUSPack()}
	fmt.Printf("aran worker started (interval %s)\n", *interval)
	runWorkerLoop(ctx, ctrl, me, *interval, os.Stdout)
	return nil
}

func runWorkerLoop(ctx context.Context, lister orgLister, me *multiEngine, interval time.Duration, logw io.Writer) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	tickOnce := func() {
		orgs, err := lister.ListOrgs(ctx)
		if err != nil {
			fmt.Fprintf(logw, "aran worker: list orgs: %v\n", err)
			return
		}
		for _, o := range orgs {
			eng, cleanup, err := me.openEngine(ctx, o.ID)
			if err != nil {
				fmt.Fprintf(logw, "aran worker: open org %s: %v\n", o.ID, err)
				continue
			}
			rep, err := eng.Tick(ctx)
			cleanup()
			if err != nil {
				fmt.Fprintf(logw, "aran worker: tick org %s: %v\n", o.ID, err)
				continue
			}
			fmt.Fprintf(logw, "aran worker: tick org %s: jobs=%d overdue=%d reminders=%d escalated=%d sent=%d inbound=%d payments=%d errors=%d\n",
				o.ID, rep.Jobs, rep.Overdue, rep.Reminders, rep.Escalated, rep.Sent, rep.Inbound, rep.Payments, len(rep.Errors))
		}
	}
	tickOnce()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tickOnce()
		}
	}
}

type orgLister interface {
	ListOrgs(ctx context.Context) ([]types.Org, error)
}

func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	orgs := fs.String("orgs", "orgs", "directory holding per-org databases")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()

	ids, err := orgIDs(ctx, ctrl, *orgs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		org, err := ctrl.OpenOrg(ctx, id)
		if err != nil {
			return fmt.Errorf("open org %s: %w", id, err)
		}
		if err := org.Migrate(ctx); err != nil {
			_ = org.Close()
			return fmt.Errorf("migrate org %s: %w", id, err)
		}
		if err := org.Close(); err != nil {
			return fmt.Errorf("close org %s: %w", id, err)
		}
	}
	fmt.Printf("migrated control and %d org database(s)\n", len(ids))
	return nil
}

func orgIDs(ctx context.Context, ctrl *store.Control, orgsDir string) ([]types.ID, error) {
	if l, ok := any(ctrl).(orgLister); ok {
		orgs, err := l.ListOrgs(ctx)
		if err != nil {
			return nil, err
		}
		ids := make([]types.ID, 0, len(orgs))
		for _, o := range orgs {
			ids = append(ids, o.ID)
		}
		return ids, nil
	}
	if orgsDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(orgsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]types.ID, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sqlite") {
			continue
		}
		ids = append(ids, types.ID(strings.TrimSuffix(e.Name(), ".sqlite")))
	}
	return ids, nil
}

func runAdmin(args []string) error {
	if len(args) < 1 {
		usage()
		return errors.New("admin requires a subcommand: create-user, create-org, list-orgs, tick")
	}
	switch args[0] {
	case "create-user":
		return adminCreateUser(args[1:])
	case "create-org":
		return adminCreateOrg(args[1:])
	case "list-orgs":
		return adminListOrgs(args[1:])
	case "tick":
		return adminTick(args[1:])
	default:
		usage()
		return fmt.Errorf("unknown admin subcommand %q", args[0])
	}
}

func adminCreateUser(args []string) error {
	fs := flag.NewFlagSet("admin create-user", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	email := fs.String("email", "", "user email")
	name := fs.String("name", "", "user display name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*email) == "" {
		return errors.New("-email is required")
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	u, err := ctrl.CreateUser(ctx, strings.TrimSpace(*email), strings.TrimSpace(*name))
	if err != nil {
		return err
	}
	fmt.Printf("%s\t%s\n", u.ID, u.Email)
	return nil
}

func adminCreateOrg(args []string) error {
	fs := flag.NewFlagSet("admin create-org", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	orgsDir := fs.String("orgs", "orgs", "directory holding per-org databases")
	name := fs.String("name", "", "org name")
	ownerEmail := fs.String("owner-email", "", "email of the user who owns the org")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return errors.New("-name is required")
	}
	if strings.TrimSpace(*ownerEmail) == "" {
		return errors.New("-owner-email is required")
	}
	_ = orgsDir // org DB location is owned by the store handle
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	owner, err := ctrl.UserByEmail(ctx, strings.TrimSpace(*ownerEmail))
	if err != nil {
		return fmt.Errorf("owner %s: %w (create with 'aran admin create-user' first)", *ownerEmail, err)
	}
	org, err := ctrl.CreateOrg(ctx, strings.TrimSpace(*name), owner.ID)
	if err != nil {
		return err
	}
	o, err := ctrl.OpenOrg(ctx, org.ID)
	if err != nil {
		return err
	}
	if err := o.Migrate(ctx); err != nil {
		_ = o.Close()
		return err
	}
	if err := o.Close(); err != nil {
		return err
	}
	fmt.Printf("%s\t%s\n", org.ID, org.Name)
	return nil
}

func adminListOrgs(args []string) error {
	fs := flag.NewFlagSet("admin list-orgs", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	l, ok := any(ctrl).(orgLister)
	if !ok {
		return errors.New("store does not expose ListOrgs; contract change needed")
	}
	orgs, err := l.ListOrgs(ctx)
	if err != nil {
		return err
	}
	for _, o := range orgs {
		fmt.Printf("%s\t%s\n", o.ID, o.Name)
	}
	return nil
}

func adminTick(args []string) error {
	fs := flag.NewFlagSet("admin tick", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	orgID := fs.String("org", "", "org id to tick")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*orgID) == "" {
		return errors.New("-org is required")
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	me := &multiEngine{ctrl: ctrl, pack: loadUSPack()}
	eng, cleanup, err := me.openEngine(ctx, types.ID(strings.TrimSpace(*orgID)))
	if err != nil {
		return err
	}
	defer cleanup()
	rep, err := eng.Tick(ctx)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
