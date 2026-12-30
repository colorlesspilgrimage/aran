package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "audit":
		if len(os.Args) < 3 {
			usage()
			os.Exit(2)
		}
		switch os.Args[2] {
		case "verify":
			if err := runAuditVerify(os.Args[3:]); err != nil {
				fmt.Fprintf(os.Stderr, "aranctl audit verify: %v\n", err)
				os.Exit(1)
			}
		default:
			usage()
			os.Exit(2)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aranctl audit verify -control PATH -org ORGID")
}

func runAuditVerify(args []string) error {
	fs := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	orgID := fs.String("org", "", "org id whose audit chain to verify")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *orgID == "" {
		return errors.New("-org is required")
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()

	repo, err := ctrl.OpenOrgRepo(ctx, types.ID(*orgID))
	if err != nil {
		return err
	}
	if err := repo.VerifyAudit(ctx); err != nil {
		var broken *audit.ErrChainBroken
		if errors.As(err, &broken) {
			return fmt.Errorf("BROKEN at seq %d: %s", broken.Seq, broken.Reason)
		}
		return err
	}
	fmt.Println("OK")
	return nil
}
