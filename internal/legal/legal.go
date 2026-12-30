// Package legal loads, validates and renders jurisdiction playbook packs.
// See docs/01-implementation-plan.md §7.
package legal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrInvalidPack reports a pack that failed validation (or could not contain a
// single valid YAML document).
var ErrInvalidPack = errors.New("legal: invalid pack")

// allowedLadderKinds is the closed set of escalation rung kinds.
var allowedLadderKinds = map[string]bool{
	"demand_letter":       true,
	"pre_action":          true,
	"statutory_demand":    true,
	"small_claims_packet": true,
	"other":               true,
}

// allowedDisclosures is the closed set of disclosure identifiers.
var allowedDisclosures = map[string]bool{
	"identify_creditor":   true,
	"automated_assistant": true,
	"opt_out_line":        true,
}

// Pack is a jurisdiction playbook. See docs/01-implementation-plan.md §7.
type Pack struct {
	ID           string `yaml:"id" json:"id"`
	Version      int    `yaml:"version" json:"version"`
	Jurisdiction string `yaml:"jurisdiction" json:"jurisdiction"`
	Reviewed     bool   `yaml:"reviewed" json:"reviewed"`

	QuietHours   QuietHours   `yaml:"quiet_hours" json:"quiet_hours"`
	FrequencyCap FrequencyCap `yaml:"frequency_cap" json:"frequency_cap"`
	ConsumerMode ConsumerMode `yaml:"consumer_mode" json:"consumer_mode"`

	States           map[string]StateRules `yaml:"states" json:"states"`
	EscalationLadder []LadderStep          `yaml:"escalation_ladder" json:"escalation_ladder"`
	Disclosures      []string              `yaml:"disclosures" json:"disclosures"`
	BannedPhrases    []string              `yaml:"banned_phrases" json:"banned_phrases"`
}

type QuietHours struct {
	Start string `yaml:"start" json:"start"`
	End   string `yaml:"end" json:"end"`
	TZ    string `yaml:"tz" json:"tz"` // "debtor_local" | IANA name
}

type FrequencyCap struct {
	Contacts int `yaml:"contacts" json:"contacts"`
	Days     int `yaml:"days" json:"days"`
}

type ConsumerMode struct {
	SMS                          bool `yaml:"sms" json:"sms"`
	ThirdPartyContact            bool `yaml:"third_party_contact" json:"third_party_contact"`
	IdentityConfirmationRequired bool `yaml:"identity_confirmation_required" json:"identity_confirmation_required"`
}

type StateRules struct {
	LimitationYears LimitationYears `yaml:"limitation_years" json:"limitation_years"`
	SmallClaims     SmallClaims     `yaml:"small_claims" json:"small_claims"`
	Interest        Interest        `yaml:"interest" json:"interest"`
}

type LimitationYears struct {
	Written       int `yaml:"written" json:"written"`
	Oral          int `yaml:"oral" json:"oral"`
	AccountStated int `yaml:"account_stated" json:"account_stated"`
}

type SmallClaims struct {
	Court          string `yaml:"court" json:"court"`
	LimitCents     int64  `yaml:"limit_cents" json:"limit_cents"`
	FilingFeeCents int64  `yaml:"filing_fee_cents" json:"filing_fee_cents"`
}

type Interest struct {
	LegalRateBps     int  `yaml:"legal_rate_bps" json:"legal_rate_bps"`
	RequiresContract bool `yaml:"requires_contract" json:"requires_contract"`
}

type LadderStep struct {
	Level    int    `yaml:"level" json:"level"`
	Kind     string `yaml:"kind" json:"kind"`
	Template string `yaml:"template" json:"template"`
	WaitDays int    `yaml:"wait_days" json:"wait_days"`
}

// Load parses a pack from YAML bytes and validates it. Unknown keys, including
// keys nested inside known sections, are rejected.
func Load(data []byte) (*Pack, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var p Pack
	if err := dec.Decode(&p); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: empty pack data", ErrInvalidPack)
		}
		return nil, fmt.Errorf("legal: parse pack: %w", err)
	}

	var extra any
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, fmt.Errorf("%w: multiple YAML documents in one pack", ErrInvalidPack)
	case !errors.Is(err, io.EOF):
		return nil, fmt.Errorf("legal: parse pack: %w", err)
	}

	if err := Validate(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// LoadFile reads and validates a pack file.
func LoadFile(path string) (*Pack, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("legal: read pack %s: %w", path, err)
	}
	p, err := Load(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// Validate checks required fields, quiet hours, frequency caps, ladder ordering,
// state codes, disclosures and banned phrases. An empty states map is allowed:
// state-specific legal values are never defaulted or invented, they must be
// sourced from primary authority and counsel-reviewed before being added.
func Validate(p *Pack) error {
	if p == nil {
		return fmt.Errorf("%w: nil pack", ErrInvalidPack)
	}
	if strings.TrimSpace(p.ID) == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidPack)
	}
	if p.Version <= 0 {
		return fmt.Errorf("%w: version must be a positive integer, got %d", ErrInvalidPack, p.Version)
	}
	if strings.TrimSpace(p.Jurisdiction) == "" {
		return fmt.Errorf("%w: jurisdiction is required", ErrInvalidPack)
	}

	// Quiet hours: HH:MM, start strictly before end.
	start, err := parseHHMM(p.QuietHours.Start)
	if err != nil {
		return fmt.Errorf("%w: quiet_hours.start: %v", ErrInvalidPack, err)
	}
	end, err := parseHHMM(p.QuietHours.End)
	if err != nil {
		return fmt.Errorf("%w: quiet_hours.end: %v", ErrInvalidPack, err)
	}
	if start >= end {
		return fmt.Errorf("%w: quiet_hours: start %s must be before end %s", ErrInvalidPack, p.QuietHours.Start, p.QuietHours.End)
	}

	// Frequency cap.
	if p.FrequencyCap.Contacts <= 0 {
		return fmt.Errorf("%w: frequency_cap.contacts must be > 0, got %d", ErrInvalidPack, p.FrequencyCap.Contacts)
	}
	if p.FrequencyCap.Days <= 0 {
		return fmt.Errorf("%w: frequency_cap.days must be > 0, got %d", ErrInvalidPack, p.FrequencyCap.Days)
	}

	// Escalation ladder: levels 1..n contiguous and in order.
	if len(p.EscalationLadder) == 0 {
		return fmt.Errorf("%w: escalation_ladder must contain at least one step", ErrInvalidPack)
	}
	for i, step := range p.EscalationLadder {
		wantLevel := i + 1
		if step.Level != wantLevel {
			return fmt.Errorf("%w: escalation_ladder[%d]: level must be %d (levels contiguous from 1), got %d", ErrInvalidPack, i, wantLevel, step.Level)
		}
		if !allowedLadderKinds[step.Kind] {
			return fmt.Errorf("%w: escalation_ladder[%d] (level %d): unknown kind %q", ErrInvalidPack, i, step.Level, step.Kind)
		}
		if strings.TrimSpace(step.Template) == "" {
			return fmt.Errorf("%w: escalation_ladder[%d] (level %d): template is required", ErrInvalidPack, i, step.Level)
		}
		if step.WaitDays < 0 {
			return fmt.Errorf("%w: escalation_ladder[%d] (level %d): wait_days must be >= 0, got %d", ErrInvalidPack, i, step.Level, step.WaitDays)
		}
	}

	// States: two-letter uppercase codes; empty map allowed.
	for code := range p.States {
		if !isUpperStateCode(code) {
			return fmt.Errorf("%w: states: key %q is not a two-letter uppercase code", ErrInvalidPack, code)
		}
	}

	// Disclosures: subset of the known identifiers.
	for i, d := range p.Disclosures {
		if !allowedDisclosures[d] {
			return fmt.Errorf("%w: disclosures[%d]: unknown disclosure %q", ErrInvalidPack, i, d)
		}
	}

	// Banned phrases: every entry non-empty.
	for i, phrase := range p.BannedPhrases {
		if strings.TrimSpace(phrase) == "" {
			return fmt.Errorf("%w: banned_phrases[%d]: phrase must be a non-empty string", ErrInvalidPack, i)
		}
	}

	return nil
}

// parseHHMM parses a strict HH:MM clock time into minutes since midnight.
func parseHHMM(s string) (int, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("want HH:MM, got %q", s)
	}
	for _, i := range [4]int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("want HH:MM, got %q", s)
		}
	}
	h := int(s[0]-'0')*10 + int(s[1]-'0')
	m := int(s[3]-'0')*10 + int(s[4]-'0')
	if h > 23 || m > 59 {
		return 0, fmt.Errorf("want HH:MM, got %q", s)
	}
	return h*60 + m, nil
}

func isUpperStateCode(code string) bool {
	if len(code) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		if code[i] < 'A' || code[i] > 'Z' {
			return false
		}
	}
	return true
}
