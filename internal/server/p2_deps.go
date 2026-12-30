package server

import (
	"context"
	"net/http"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/agent"
	"github.com/colorlesspilgrimage/aran/internal/secrets"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Agent is the narrow slice of the agent runtime the HTTP API depends on.
// *agent.Runtime satisfies it in production; tests use a fake.
type Agent interface {
	Run(ctx context.Context, caseID types.ID, trigger agent.Trigger) (agent.RunResult, error)
}

// Docgen is the narrow slice of document generation the HTTP API depends on.
// *docgen.Generator satisfies it in production; tests use a fake.
type Docgen interface {
	Generate(ctx context.Context, caseID types.ID, kind string, approvalID types.ID, actor string) (types.LegalDoc, error)
	Bundle(ctx context.Context, caseID types.ID) (types.EvidenceBundle, error)
	LimitationDeadline(inv types.Invoice, debtor types.Debtor) (time.Time, bool)
}

// Discovery is the narrow contact-discovery hook exposed for wiring/tests.
type Discovery interface {
	Discover(ctx context.Context, caseID types.ID) error
}

func writeUnavailable(w http.ResponseWriter, what string) {
	writeError(w, http.StatusServiceUnavailable, "unavailable", what+" is not configured")
}

func (s *Server) agentOr503(w http.ResponseWriter) (Agent, bool) {
	if s.agent == nil {
		writeUnavailable(w, "agent")
		return nil, false
	}
	return s.agent, true
}

func (s *Server) docgenOr503(w http.ResponseWriter) (Docgen, bool) {
	if s.docgen == nil {
		writeUnavailable(w, "docgen")
		return nil, false
	}
	return s.docgen, true
}

func (s *Server) sealerOr503(w http.ResponseWriter) (*secrets.Sealer, bool) {
	if s.sealer == nil {
		writeUnavailable(w, "secrets")
		return nil, false
	}
	return s.sealer, true
}

func (s *Server) ctrlExtOr503(w http.ResponseWriter) (store.ControlExt, bool) {
	if s.ctrlExt == nil {
		writeUnavailable(w, "control configuration")
		return nil, false
	}
	return s.ctrlExt, true
}
