package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/domain"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// processDiscovery runs contact discovery for cases waiting on it, then
// advances the case when a verified email was found or escalates when nothing
// usable was found.
func (e *Engine) processDiscovery(ctx context.Context, now time.Time, rep *Report) {
	if e.cfg.Discovery == nil || e.cfg.Repo == nil {
		return
	}
	cases, err := e.cfg.Repo.ListCases(ctx, types.CaseFilter{States: []types.CaseState{types.StateContactDiscovery}, Limit: 1000})
	if err != nil {
		rep.addErr(fmt.Sprintf("list contact_discovery cases: %v", err))
		return
	}
	for _, c := range cases {
		if _, perr := e.cfg.Repo.PendingApprovalForCase(ctx, c.ID); perr == nil {
			continue
		}
		if derr := e.cfg.Discovery.Discover(ctx, c.ID); derr != nil {
			rep.addErr(fmt.Sprintf("case %s: discovery: %v", c.ID, derr))
			continue
		}
		// Reload: the discovery runner may have recorded contacts.
		contacts, cerr := e.cfg.Repo.ListContacts(ctx, c.DebtorID)
		if cerr != nil {
			rep.addErr(fmt.Sprintf("case %s: list contacts: %v", c.ID, cerr))
			continue
		}
		hasValid, hasCandidate := false, false
		for _, ct := range contacts {
			if ct.Kind != types.ContactEmail || strings.TrimSpace(ct.Value) == "" {
				continue
			}
			switch ct.Verification {
			case types.VerifValid:
				dnc, dncErr := e.cfg.Repo.IsDNC(ctx, "email", strings.ToLower(strings.TrimSpace(ct.Value)))
				if dncErr == nil && !dnc {
					hasValid = true
				}
				hasCandidate = true
			case types.VerifCatchAll, types.VerifRisky, types.VerifUnknown, types.VerifUnchecked:
				hasCandidate = true
			}
		}
		if hasValid {
			dec, tr, updated, terr := e.applyTransition(ctx, c, types.EvContactFound, domain.Facts{
				ContactFound:    true,
				ContactVerified: true,
				Now:             now,
			}, "system", "verified contact found", now)
			if terr != nil {
				if !isNoTransition(terr) {
					rep.addErr(fmt.Sprintf("case %s: contact found: %v", c.ID, terr))
				}
				continue
			}
			if dec.Gate == "" && tr != nil {
				updated.NextActionAt = nil
				updated.NextActionKind = ""
				if _, uerr := e.cfg.Repo.UpdateCase(ctx, updated); uerr != nil {
					rep.addErr(fmt.Sprintf("case %s: update after contact found: %v", c.ID, uerr))
				}
			}
			continue
		}
		if hasCandidate {
			// An unverified/catch-all contact needs the approval the discovery
			// runner raised; never escalate or auto-contact it here.
			continue
		}
		dec, _, _, terr := e.applyTransition(ctx, c, types.EvContactNotFound, domain.Facts{
			ContactFound: false,
			Now:          now,
		}, "system", "no contact found", now)
		if terr != nil {
			if !isNoTransition(terr) {
				rep.addErr(fmt.Sprintf("case %s: contact not found: %v", c.ID, terr))
			}
			continue
		}
		if dec.Gate != "" {
			if aerr := e.createEscalationApproval(ctx, c, types.EvContactNotFound, dec.Gate, "contact discovery found no contact", now); aerr != nil {
				rep.addErr(fmt.Sprintf("case %s: escalation approval: %v", c.ID, aerr))
			}
		}
	}
}
