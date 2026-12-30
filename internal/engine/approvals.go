package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

type approvalPayload struct {
	Event     string `json:"event"`
	CaseID    string `json:"case_id"`
	Level     int    `json:"level"`
	DocKind   string `json:"recommended_doc_kind"`
	Reason    string `json:"reason"`
	FromState string `json:"from"`
}

// processApprovals executes transitions whose gate was cleared by an approved
// human decision. Engines only act on legal_doc_send approvals that carry an
// escalation transition; other approval kinds are handled by their owner.
func (e *Engine) processApprovals(ctx context.Context, now time.Time, rep *Report) {
	if e.cfg.Repo == nil {
		return
	}
	approvals, err := e.cfg.Repo.ListApprovals(ctx, types.ApprovalFilter{State: "approved", Limit: 1000})
	if err != nil {
		rep.addErr(fmt.Sprintf("list approved approvals: %v", err))
		return
	}
	for _, apr := range approvals {
		if apr.Kind != "legal_doc_send" {
			continue
		}
		var payload approvalPayload
		_ = json.Unmarshal(apr.Payload, &payload)
		ev := types.Event(strings.TrimSpace(payload.Event))
		if ev == "" {
			if strings.Contains(apr.IdempotencyKey, "contact_not_found") {
				ev = types.EvContactNotFound
			} else if strings.Contains(apr.IdempotencyKey, "escalation:") || payload.Level > 0 || payload.DocKind != "" {
				ev = types.EvEscalate
			}
		}
		if ev != types.EvContactNotFound && ev != types.EvEscalate {
			continue
		}
		c, cerr := e.cfg.Repo.GetCase(ctx, apr.CaseID)
		if cerr != nil || c.State.Terminal() {
			continue
		}
		facts := domain.Facts{
			EscalateThreshold: true,
			ReplyHostile:      true,
			Refused:           true,
			ContactFound:      false,
			Now:               now,
		}
		// Only apply the transition that matches the case's current state.
		switch ev {
		case types.EvContactNotFound:
			if c.State != types.StateContactDiscovery {
				continue
			}
		case types.EvEscalate:
			switch c.State {
			case types.StatePastDue, types.StateInContact, types.StateNegotiating, types.StateDisputed:
			default:
				continue
			}
		}
		dec, tr, updated, terr := e.applyTransitionApproved(ctx, c, ev, facts, "system", "approved escalation", now)
		if terr != nil {
			if !isNoTransition(terr) {
				rep.addErr(fmt.Sprintf("case %s: apply approved %s: %v", c.ID, ev, terr))
			}
			continue
		}
		if tr == nil {
			continue
		}
		updated.EscalationLevel++
		updated.NextActionAt = nil
		updated.NextActionKind = ""
		if _, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr != nil {
			rep.addErr(fmt.Sprintf("case %s: update after approval: %v", c.ID, uerr))
		}
		if dec.To == types.StateEscalated {
			rep.Escalated++
		}
	}
}
