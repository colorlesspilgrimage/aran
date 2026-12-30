package legal

import "errors"

var ErrNotImplemented = errors.New("legal: not implemented")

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

// Load parses a pack from YAML bytes and validates it.
func Load(data []byte) (*Pack, error) { return nil, ErrNotImplemented }

// LoadFile reads and validates a pack file.
func LoadFile(path string) (*Pack, error) { return nil, ErrNotImplemented }

// Validate checks required fields, ladder ordering and state codes.
func Validate(p *Pack) error { return ErrNotImplemented }
