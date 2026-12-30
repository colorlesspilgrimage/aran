// Package docgen renders legal documents and evidence bundles for a case from
// the jurisdiction pack's templates, and computes limitation deadlines.
package docgen

import (
	"context"
	"errors"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ErrNotImplemented is returned by the contract stubs until docgen lands.
var ErrNotImplemented = errors.New("docgen: not implemented")

type Config struct {
	Repo    store.FullOrg
	Pack    *legal.Pack
	PackDir string // directory holding pack.yaml and templates/, e.g. "packs/us"
	OutDir  string // root directory for rendered documents and bundles
	Now     func() time.Time
}

type Generator struct{ cfg Config }

func New(cfg Config) *Generator { return &Generator{cfg: cfg} }

// Generate renders the pack document of the given kind (demand_letter |
// pre_action | small_claims_packet) for the case, writes it under OutDir, and
// records a legal_doc row. It does not send anything.
func (g *Generator) Generate(ctx context.Context, caseID types.ID, kind string, approvalID types.ID, actor string) (types.LegalDoc, error) {
	return types.LegalDoc{}, ErrNotImplemented
}

// Bundle zips the case record (invoice, evidence, transitions, messages,
// approvals, documents, audit trail) into OutDir and records an evidence_bundle.
func (g *Generator) Bundle(ctx context.Context, caseID types.ID) (types.EvidenceBundle, error) {
	return types.EvidenceBundle{}, ErrNotImplemented
}

// LimitationDeadline returns the date after which the claim is time-barred
// under the pack's rules for the debtor's state, if the pack knows the state.
func (g *Generator) LimitationDeadline(inv types.Invoice, debtor types.Debtor) (time.Time, bool) {
	return time.Time{}, false
}

// Kinds lists the document kinds a pack provides.
func (g *Generator) Kinds() []string {
	return []string{"demand_letter", "pre_action", "small_claims_packet"}
}
