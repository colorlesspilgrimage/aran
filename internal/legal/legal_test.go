package legal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func shippedPath() string {
	return filepath.Join("..", "..", "packs", "us", "pack.yaml")
}

func shippedPack(t *testing.T) *Pack {
	t.Helper()
	p, err := LoadFile(shippedPath())
	if err != nil {
		t.Fatalf("LoadFile(%s): %v", shippedPath(), err)
	}
	return p
}

func TestLoadShippedUSPack(t *testing.T) {
	p, err := LoadFile(shippedPath())
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if p.ID != "us" || p.Version != 1 || p.Jurisdiction != "US" {
		t.Fatalf("unexpected identity: id=%q version=%d jurisdiction=%q", p.ID, p.Version, p.Jurisdiction)
	}
	if p.Reviewed {
		t.Fatal("shipped US pack must ship with reviewed: false until counsel signs off")
	}
	if p.QuietHours.Start != "08:00" || p.QuietHours.End != "21:00" || p.QuietHours.TZ != "debtor_local" {
		t.Fatalf("unexpected quiet hours: %+v", p.QuietHours)
	}
	if p.FrequencyCap.Contacts != 7 || p.FrequencyCap.Days != 7 {
		t.Fatalf("unexpected frequency cap: %+v", p.FrequencyCap)
	}
	if p.ConsumerMode.SMS || p.ConsumerMode.ThirdPartyContact || !p.ConsumerMode.IdentityConfirmationRequired {
		t.Fatalf("unexpected consumer mode: %+v", p.ConsumerMode)
	}
	if len(p.States) != 0 {
		t.Fatalf("shipped pack states must be empty (values must be sourced and counsel-reviewed), got %d entries", len(p.States))
	}
	if len(p.Disclosures) != 3 {
		t.Fatalf("want 3 disclosures, got %v", p.Disclosures)
	}

	wantLadder := []LadderStep{
		{Level: 1, Kind: "demand_letter", Template: "us/demand_letter", WaitDays: 10},
		{Level: 2, Kind: "pre_action", Template: "us/pre_action", WaitDays: 14},
		{Level: 3, Kind: "small_claims_packet", Template: "us/small_claims_packet", WaitDays: 0},
	}
	if len(p.EscalationLadder) != len(wantLadder) {
		t.Fatalf("want %d ladder steps, got %d", len(wantLadder), len(p.EscalationLadder))
	}
	for i, want := range wantLadder {
		if p.EscalationLadder[i] != want {
			t.Fatalf("ladder[%d] = %+v, want %+v", i, p.EscalationLadder[i], want)
		}
	}

	wantBanned := []string{
		"arrest", "police", "criminal", "jail", "prison",
		"we will sue", "sue you", "lawsuit has been filed",
		"this is a law firm", "attorney at law",
		"garnish", "credit bureau", "report you to", "process server", "ruin your credit",
	}
	if len(p.BannedPhrases) != len(wantBanned) {
		t.Fatalf("want %d banned phrases, got %d: %v", len(wantBanned), len(p.BannedPhrases), p.BannedPhrases)
	}
	for i, want := range wantBanned {
		if p.BannedPhrases[i] != want {
			t.Fatalf("banned_phrases[%d] = %q, want %q", i, p.BannedPhrases[i], want)
		}
	}

	// Load(data) must agree with LoadFile(path).
	data, err := os.ReadFile(shippedPath())
	if err != nil {
		t.Fatal(err)
	}
	fromBytes, err := Load(data)
	if err != nil {
		t.Fatalf("Load(data): %v", err)
	}
	if fromBytes.ID != p.ID || fromBytes.Version != p.Version || len(fromBytes.EscalationLadder) != len(p.EscalationLadder) {
		t.Fatalf("Load(data) differs from LoadFile: %+v vs %+v", fromBytes, p)
	}
}

func TestLoadFileMissing(t *testing.T) {
	_, err := LoadFile(filepath.Join(t.TempDir(), "nope.yaml"))
	if err == nil {
		t.Fatal("want error for missing pack file")
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	data, err := os.ReadFile(shippedPath())
	if err != nil {
		t.Fatal(err)
	}
	base := string(data)

	cases := map[string]string{
		"top-level": base + "\nbogus_key: true\n",
		"nested": strings.Replace(base,
			"  contacts: 7\n", "  contacts: 7\n  bogus_nested: 1\n", 1),
		"ladder step": strings.Replace(base,
			"    wait_days: 10\n", "    wait_days: 10\n    extra_field: x\n", 1),
		"states entry": strings.Replace(base,
			"states: {}", "states:\n  ZZ:\n    bogus_state_field: 1\n", 1),
	}
	for name, y := range cases {
		t.Run(name, func(t *testing.T) {
			if y == base {
				t.Fatal("test setup: replacement did not change the YAML")
			}
			if _, err := Load([]byte(y)); err == nil {
				t.Fatalf("want error for unknown key, got nil")
			}
		})
	}
}

func TestLoadRejectsEmptyAndMalformed(t *testing.T) {
	cases := map[string]string{
		"empty":         "",
		"whitespace":    "   \n\n",
		"bad yaml":      "id: [unclosed\n",
		"multiple docs": validPackYAML() + "\n---\nfoo: bar\n",
		"not a mapping": "- just\n- a\n- list\n",
	}
	for name, y := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load([]byte(y)); err == nil {
				t.Fatalf("want error, got nil")
			}
		})
	}
}

// validPackYAML is a minimal valid pack fixture for Load-level tests.
func validPackYAML() string {
	return `id: us
version: 1
jurisdiction: US
reviewed: false
quiet_hours: { start: "08:00", end: "21:00", tz: debtor_local }
frequency_cap: { contacts: 7, days: 7 }
consumer_mode: { sms: false, third_party_contact: false, identity_confirmation_required: true }
states: {}
escalation_ladder:
  - { level: 1, kind: demand_letter, template: us/demand_letter, wait_days: 10 }
disclosures: [ identify_creditor, automated_assistant, opt_out_line ]
banned_phrases: [ arrest ]
`
}

func TestLoadValidMinimalFixture(t *testing.T) {
	p, err := Load([]byte(validPackYAML()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if p.ID != "us" || len(p.EscalationLadder) != 1 {
		t.Fatalf("unexpected pack: %+v", p)
	}
}

func TestValidateNil(t *testing.T) {
	if err := Validate(nil); err == nil {
		t.Fatal("want error for nil pack")
	} else if !errors.Is(err, ErrInvalidPack) {
		t.Fatalf("want ErrInvalidPack, got %v", err)
	}
}

func TestValidateRequiredFields(t *testing.T) {
	cases := map[string]func(*Pack){
		"empty id":           func(p *Pack) { p.ID = "" },
		"blank id":           func(p *Pack) { p.ID = "  \t" },
		"zero version":       func(p *Pack) { p.Version = 0 },
		"negative version":   func(p *Pack) { p.Version = -1 },
		"empty jurisdiction": func(p *Pack) { p.Jurisdiction = "" },
		"blank jurisdiction": func(p *Pack) { p.Jurisdiction = "  " },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := shippedPack(t)
			mutate(p)
			err := Validate(p)
			if err == nil {
				t.Fatal("want validation error")
			}
			if !errors.Is(err, ErrInvalidPack) {
				t.Fatalf("want ErrInvalidPack, got %v", err)
			}
		})
	}
}

func TestValidateQuietHours(t *testing.T) {
	cases := map[string][2]string{
		"bad start format":    {"8:00", "21:00"},
		"bad end format":      {"08:00", "21:0"},
		"non numeric":         {"08:xx", "21:00"},
		"hour out of range":   {"24:00", "21:00"},
		"minute out of range": {"08:60", "21:00"},
		"start after end":     {"21:00", "08:00"},
		"start equals end":    {"08:00", "08:00"},
		"empty":               {"", ""},
		"seconds":             {"08:00:00", "21:00"},
	}
	for name, mc := range cases {
		t.Run(name, func(t *testing.T) {
			p := shippedPack(t)
			p.QuietHours.Start, p.QuietHours.End = mc[0], mc[1]
			if err := Validate(p); err == nil {
				t.Fatalf("want error for quiet hours %v", mc)
			}
		})
	}

	p := shippedPack(t)
	p.QuietHours.Start, p.QuietHours.End = "00:00", "23:59"
	if err := Validate(p); err != nil {
		t.Fatalf("want valid boundary quiet hours, got %v", err)
	}
}

func TestValidateFrequencyCap(t *testing.T) {
	cases := map[string]func(*Pack){
		"zero contacts":     func(p *Pack) { p.FrequencyCap.Contacts = 0 },
		"negative contacts": func(p *Pack) { p.FrequencyCap.Contacts = -1 },
		"zero days":         func(p *Pack) { p.FrequencyCap.Days = 0 },
		"negative days":     func(p *Pack) { p.FrequencyCap.Days = -3 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := shippedPack(t)
			mutate(p)
			if err := Validate(p); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestValidateLadder(t *testing.T) {
	cases := map[string]func(*Pack){
		"empty ladder": func(p *Pack) { p.EscalationLadder = nil },
		"starts at two": func(p *Pack) {
			p.EscalationLadder = []LadderStep{{Level: 2, Kind: "demand_letter", Template: "us/x", WaitDays: 1}}
		},
		"gap": func(p *Pack) {
			p.EscalationLadder = []LadderStep{
				{Level: 1, Kind: "demand_letter", Template: "us/x", WaitDays: 1},
				{Level: 3, Kind: "pre_action", Template: "us/y", WaitDays: 1},
			}
		},
		"duplicate level": func(p *Pack) {
			p.EscalationLadder = []LadderStep{
				{Level: 1, Kind: "demand_letter", Template: "us/x", WaitDays: 1},
				{Level: 1, Kind: "pre_action", Template: "us/y", WaitDays: 1},
			}
		},
		"out of order": func(p *Pack) {
			p.EscalationLadder = []LadderStep{
				{Level: 2, Kind: "pre_action", Template: "us/y", WaitDays: 1},
				{Level: 1, Kind: "demand_letter", Template: "us/x", WaitDays: 1},
			}
		},
		"level zero": func(p *Pack) {
			p.EscalationLadder[0].Level = 0
		},
		"level two after shipped": func(p *Pack) {
			p.EscalationLadder[1].Level = 4
		},
		"unknown kind":   func(p *Pack) { p.EscalationLadder[0].Kind = "lawsuit" },
		"empty kind":     func(p *Pack) { p.EscalationLadder[0].Kind = "" },
		"empty template": func(p *Pack) { p.EscalationLadder[0].Template = "" },
		"blank template": func(p *Pack) { p.EscalationLadder[0].Template = "   " },
		"negative wait":  func(p *Pack) { p.EscalationLadder[0].WaitDays = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := shippedPack(t)
			mutate(p)
			err := Validate(p)
			if err == nil {
				t.Fatal("want ladder validation error")
			}
			if !errors.Is(err, ErrInvalidPack) {
				t.Fatalf("want ErrInvalidPack, got %v", err)
			}
		})
	}
}

func TestValidateLadderAllKindsAccepted(t *testing.T) {
	kinds := []string{"demand_letter", "pre_action", "statutory_demand", "small_claims_packet", "other"}
	p := shippedPack(t)
	p.EscalationLadder = nil
	for i, k := range kinds {
		p.EscalationLadder = append(p.EscalationLadder, LadderStep{
			Level: i + 1, Kind: k, Template: "us/" + k, WaitDays: 0,
		})
	}
	if err := Validate(p); err != nil {
		t.Fatalf("want all contract kinds accepted, got %v", err)
	}
}

func TestValidateStates(t *testing.T) {
	for _, good := range []string{"CA", "NY", "DC"} {
		p := shippedPack(t)
		p.States = map[string]StateRules{good: {}}
		if err := Validate(p); err != nil {
			t.Fatalf("state %q should be valid, got %v", good, err)
		}
	}

	// Nil and empty maps are both allowed.
	p := shippedPack(t)
	p.States = nil
	if err := Validate(p); err != nil {
		t.Fatalf("nil states should be valid, got %v", err)
	}
	p.States = map[string]StateRules{}
	if err := Validate(p); err != nil {
		t.Fatalf("empty states should be valid, got %v", err)
	}

	for _, bad := range []string{"ca", "Ca", "CAL", "C", "C1", "C A", " C", "C-", ""} {
		p := shippedPack(t)
		p.States = map[string]StateRules{bad: {}}
		if err := Validate(p); err == nil {
			t.Fatalf("state key %q should be rejected", bad)
		}
	}
}

func TestValidateDisclosures(t *testing.T) {
	p := shippedPack(t)
	p.Disclosures = nil
	if err := Validate(p); err != nil {
		t.Fatalf("empty disclosures should be a valid subset: %v", err)
	}

	p.Disclosures = []string{"opt_out_line"}
	if err := Validate(p); err != nil {
		t.Fatalf("subset of disclosures should be valid: %v", err)
	}

	for _, bad := range []string{"unknown", "IDENTIFY_CREDITOR", "", "opt_out"} {
		p := shippedPack(t)
		p.Disclosures = []string{"identify_creditor", bad}
		if err := Validate(p); err == nil {
			t.Fatalf("disclosure %q should be rejected", bad)
		}
	}
}

func TestValidateBannedPhrases(t *testing.T) {
	p := shippedPack(t)
	p.BannedPhrases = nil
	if err := Validate(p); err != nil {
		t.Fatalf("empty banned phrases should be allowed: %v", err)
	}

	for _, bad := range []string{"", "   ", "\t\n"} {
		p := shippedPack(t)
		p.BannedPhrases = []string{"arrest", bad}
		if err := Validate(p); err == nil {
			t.Fatalf("banned phrase %q should be rejected", bad)
		}
	}
}
