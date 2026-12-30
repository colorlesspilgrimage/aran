package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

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
	fmt.Fprintln(os.Stderr, "usage: aran <serve|migrate|admin> [flags]")
	fmt.Fprintln(os.Stderr, "  serve   [ -addr ADDR ] [ -control PATH ] [ -orgs DIR ] [ -dev ] [ -public-url URL ]")
	fmt.Fprintln(os.Stderr, "  migrate [ -control PATH ] [ -orgs DIR ]")
	fmt.Fprintln(os.Stderr, "  admin   create-user | create-org | list-orgs [flags]")
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	control := fs.String("control", "control.sqlite", "control database path")
	orgs := fs.String("orgs", "orgs", "directory holding per-org databases")
	dev := fs.Bool("dev", false, "development mode (log login codes, no Secure cookies)")
	publicURL := fs.String("public-url", "", "external base URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, err := server.New(server.Config{
		ControlPath: *control,
		OrgsDir:     *orgs,
		DevMode:     *dev,
		PublicURL:   *publicURL,
	})
	if err != nil {
		return err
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
		return errors.New("admin requires a subcommand: create-user, create-org, list-orgs")
	}
	switch args[0] {
	case "create-user":
		return adminCreateUser(args[1:])
	case "create-org":
		return adminCreateOrg(args[1:])
	case "list-orgs":
		return adminListOrgs(args[1:])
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
	if err := ctrl.AddMembership(ctx, org.ID, owner.ID, types.RoleOwner); err != nil {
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
