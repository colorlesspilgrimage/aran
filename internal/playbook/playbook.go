// Package playbook holds the org's collection policy: how late invoices are
// chased, when a case escalates, and what the agent may do on its own.
package playbook

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Rung is one reminder step in the silent-path dunning ladder.
type Rung struct {
	Level     int    `json:"level"`      // 1-based, contiguous
	AfterDays int    `json:"after_days"` // days after the invoice due date
	Template  string `json:"template"`   // template id, e.g. "reminder_1"
	Channel   string `json:"channel"`    // email
}

// Thresholds drive deterministic escalation and write-off decisions.
type Thresholds struct {
	EscalateOverCents int64 `json:"escalate_over_cents"`  // escalate once overdue amount is at least this (0 = any)
	EscalateAfterDays int   `json:"escalate_after_days"`  // escalate once this many days past due
	WriteOffAfterDays int   `json:"write_off_after_days"` // suggest write-off after this many days with no contact
	QuietDaysAfterPTP int   `json:"quiet_days_after_ptp"` // days after a broken PTP before resuming outreach
}

// Playbook is the typed body stored in types.Playbook.Body.
type Playbook struct {
	Name             string             `json:"name"`
	Jurisdiction     string             `json:"jurisdiction"` // "US"
	Tone             string             `json:"tone"`         // firm | neutral | friendly
	Ladder           []Rung             `json:"ladder"`
	Thresholds       Thresholds         `json:"thresholds"`
	DefaultAutonomy  types.Autonomy     `json:"default_autonomy"`
	DailySendCap     int                `json:"daily_send_cap"`
	DiscoveryEnabled bool               `json:"discovery_enabled"`
	OfferSettlement  bool               `json:"offer_settlement"`  // creditor may propose a settlement
	InviteSettlement bool               `json:"invite_settlement"` // debtor may propose one
	QuietHours       legal.QuietHours   `json:"quiet_hours"`
	FrequencyCap     legal.FrequencyCap `json:"frequency_cap"`
	Escalation       []legal.LadderStep `json:"escalation_ladder"`
	BannedPhrases    []string           `json:"banned_phrases"`
	Disclosures      []string           `json:"disclosures"`
}

// Default returns the starting playbook for a jurisdiction, built from the pack.
func Default(pack *legal.Pack) Playbook {
	pb := Playbook{
		Name:             "Default",
		Jurisdiction:     "US",
		Tone:             "firm",
		Thresholds:       Thresholds{EscalateOverCents: 0, EscalateAfterDays: 60, WriteOffAfterDays: 180, QuietDaysAfterPTP: 7},
		DefaultAutonomy:  types.AutonomyApproveSensitive,
		DailySendCap:     25,
		DiscoveryEnabled: true,
		OfferSettlement:  true,
		InviteSettlement: true,
	}
	if pack != nil {
		pb.Jurisdiction = pack.Jurisdiction
		pb.QuietHours = pack.QuietHours
		pb.FrequencyCap = pack.FrequencyCap
		pb.Escalation = pack.EscalationLadder
		pb.BannedPhrases = pack.BannedPhrases
		pb.Disclosures = pack.Disclosures
	}
	pb.Ladder = []Rung{
		{Level: 1, AfterDays: 1, Template: "reminder_1", Channel: "email"},
		{Level: 2, AfterDays: 7, Template: "reminder_2", Channel: "email"},
		{Level: 3, AfterDays: 14, Template: "reminder_3", Channel: "email"},
	}
	return pb
}

// Parse decodes a stored playbook body, filling defaults for missing fields.
func Parse(body []byte, pack *legal.Pack) (Playbook, error) {
	pb := Default(pack)
	if len(body) == 0 {
		return pb, nil
	}
	if err := json.Unmarshal(body, &pb); err != nil {
		return Playbook{}, fmt.Errorf("playbook: parse: %w", err)
	}
	if err := Validate(pb); err != nil {
		return Playbook{}, err
	}
	return pb, nil
}

// Validate checks the invariants the engine relies on.
func Validate(pb Playbook) error {
	if pb.Jurisdiction == "" {
		return errors.New("playbook: jurisdiction is required")
	}
	switch pb.Tone {
	case "firm", "neutral", "friendly":
	default:
		return fmt.Errorf("playbook: unknown tone %q", pb.Tone)
	}
	if len(pb.Ladder) == 0 {
		return errors.New("playbook: ladder must have at least one rung")
	}
	for i, r := range pb.Ladder {
		if r.Level != i+1 {
			return fmt.Errorf("playbook: ladder levels must be contiguous from 1 (got %d at index %d)", r.Level, i)
		}
		if r.Template == "" {
			return fmt.Errorf("playbook: rung %d needs a template", r.Level)
		}
		if r.AfterDays < 0 {
			return fmt.Errorf("playbook: rung %d after_days must be >= 0", r.Level)
		}
		if r.Channel == "" {
			return fmt.Errorf("playbook: rung %d needs a channel", r.Level)
		}
	}
	switch pb.DefaultAutonomy {
	case types.AutonomyDraftOnly, types.AutonomyApproveSensitive, types.AutonomyAutonomousWithinMandate:
	default:
		return fmt.Errorf("playbook: unknown autonomy %q", pb.DefaultAutonomy)
	}
	if pb.DailySendCap <= 0 {
		return errors.New("playbook: daily_send_cap must be > 0")
	}
	if pb.Thresholds.EscalateAfterDays < 0 || pb.Thresholds.WriteOffAfterDays < 0 {
		return errors.New("playbook: thresholds must be >= 0")
	}
	return nil
}

// NextRung returns the rung that should fire for a case given how many days past
// due it is and the last rung already sent. ok is false when nothing is due.
func (pb Playbook) NextRung(daysPastDue, currentRung int) (Rung, bool) {
	var next Rung
	found := false
	for _, r := range pb.Ladder {
		if r.Level <= currentRung {
			continue
		}
		if daysPastDue >= r.AfterDays {
			if !found || r.AfterDays < next.AfterDays {
				next = r
				found = true
			}
		}
	}
	return next, found
}

// RungAt returns the rung with the given level.
func (pb Playbook) RungAt(level int) (Rung, bool) {
	for _, r := range pb.Ladder {
		if r.Level == level {
			return r, true
		}
	}
	return Rung{}, false
}

// ShouldEscalate reports whether thresholds say the case is ready to escalate.
func (pb Playbook) ShouldEscalate(outstandingCents int64, daysPastDue int) bool {
	if pb.Thresholds.EscalateAfterDays > 0 && daysPastDue >= pb.Thresholds.EscalateAfterDays {
		return true
	}
	if pb.Thresholds.EscalateOverCents > 0 && outstandingCents >= pb.Thresholds.EscalateOverCents && daysPastDue > 0 {
		return true
	}
	return false
}

// ReminderDay is the calendar date a rung becomes due for a due date.
func (pb Playbook) ReminderDay(due types.Date, r Rung) time.Time {
	return due.Time().AddDate(0, 0, r.AfterDays)
}
