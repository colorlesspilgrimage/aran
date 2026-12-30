package server

import (
	"context"
	"io"
	"net/http"

	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Engine is the narrow slice of the worker engine the HTTP API depends on.
// *engine.Engine satisfies it in production; tests use an in-memory fake.
// When Engine is nil on Config, engine-backed endpoints answer 503 with
// code "engine_unavailable".
type Engine interface {
	Tick(ctx context.Context) (engine.Report, error)
	ProcessCase(ctx context.Context, caseID types.ID, actor string) (engine.Report, error)
	RecordPayment(ctx context.Context, in engine.PaymentInput) (engine.PaymentResult, error)
	ImportInvoicesCSV(ctx context.Context, r io.Reader, actor string) (engine.ImportReport, error)
	ImportPaymentsCSV(ctx context.Context, r io.Reader, actor string) (engine.PaymentImportReport, error)
	Metrics(ctx context.Context) (types.Metrics, []types.AgingBucket, error)
}

// orgIDCtxKey carries the org id of the request into engine calls. The
// production dispatcher uses OrgIDFromContext to pick the org's engine/repo.
type orgIDCtxKey struct{}

func withOrgID(ctx context.Context, orgID types.ID) context.Context {
	return context.WithValue(ctx, orgIDCtxKey{}, orgID)
}

// OrgIDFromContext returns the org id attached by the HTTP handlers for an
// engine call. It lets a multi-org Engine implementation route the call.
func OrgIDFromContext(ctx context.Context) (types.ID, bool) {
	id, ok := ctx.Value(orgIDCtxKey{}).(types.ID)
	return id, ok
}

func (s *Server) engineOr503(w http.ResponseWriter) (Engine, bool) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "engine_unavailable", "engine is not configured")
		return nil, false
	}
	return s.engine, true
}

// humanActor returns the audit/transition actor string for a human user.
func humanActor(p principal) string { return "human:" + string(p.user.ID) }
