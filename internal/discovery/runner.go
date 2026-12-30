package discovery

import (
	"context"
	"errors"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ErrNotImplemented is returned by the runner stub until it lands.
var ErrNotImplemented = errors.New("discovery: runner not implemented")

// RunnerConfig configures the discovery pipeline for one org.
type RunnerConfig struct {
	Repo            store.FullOrg
	Provider        Provider
	Now             func() time.Time
	MaxConcurrent   int      // lookups in flight per case (default 3)
	DailyLookupCap  int      // lookups per org per day (default 50)
	CaseBudgetMicro int64    // per-case lookup budget in micro-dollars (default $0.50)
	AutoContact     []string // verification verdicts that may be contacted without approval (default ["valid"])
}

// Runner turns a case into contacts: build a query from what we know, check
// DNC, spend budget, call the provider, verify, gate, and record.
type Runner struct{ cfg RunnerConfig }

func NewRunner(cfg RunnerConfig) *Runner { return &Runner{cfg: cfg} }

// DiscoverResult summarizes one discovery pass.
type DiscoverResult struct {
	Found         int      `json:"found"`
	Recorded      int      `json:"recorded"`
	Contactable   int      `json:"contactable"`
	NeedsApproval int      `json:"needs_approval"`
	DNCCreated    int      `json:"dnc_created"`
	CostMicro     int64    `json:"cost_micro"`
	Calls         []string `json:"calls,omitempty"`
}

// Discover runs the pipeline for one case.
func (r *Runner) Discover(ctx context.Context, caseID types.ID) (DiscoverResult, error) {
	return DiscoverResult{}, ErrNotImplemented
}
