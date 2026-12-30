package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func baseInput() FirewallInput {
	loc := time.FixedZone("debtor", -6*3600)
	return FirewallInput{
		Subject: "Invoice INV-1042 from Acme Supply Co",
		Body: "Hello, this is an automated assistant acting for Acme Supply Co. " +
			"Invoice INV-1042 for $500.00 is past due. Reply STOP to opt out.",
		Slots:            map[string]string{},
		OutstandingCents: 50000,
		SettlementCents:  0,
		Mandate:          nil,
		ContactVerified:  true,
		ContactApproved:  false,
		ContactIsDebtor:  true,
		ContactAddress:   "debtor@example.com",
		DNC:              false,
		OrgAddress:       "billing@acme.example",
		Now:              time.Date(2026, 3, 10, 10, 0, 0, 0, loc),
		DebtorTZ:         loc,
		ContactsInWindow: 1,
		Pack: &legal.Pack{
			ID:           "us",
			Version:      1,
			Jurisdiction: "US",
			QuietHours:   legal.QuietHours{Start: "08:00", End: "21:00", TZ: "debtor_local"},
			FrequencyCap: legal.FrequencyCap{Contacts: 7, Days: 7},
			BannedPhrases: []string{
				"final warning",
			},
		},
		CreditorName:     "Acme Supply Co",
		DisclosurePhrase: "automated assistant acting for Acme Supply Co",
		OptOutLine:       "Reply STOP to opt out",
		AllowedLinkHosts: []string{"pay.acme.example"},
		DenyNames:        []string{"Alice Other"},
	}
}

func TestCheckPassesCleanDraft(t *testing.T) {
	if got := Check(baseInput()); len(got) != 0 {
		t.Fatalf("expected no violations, got %+v", got)
	}
}

func TestCheckViolations(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*FirewallInput)
		want   []FirewallRule
	}{
		{
			name: "evidence_resolution leftover placeholder braces",
			modify: func(in *FirewallInput) {
				in.Body += " Ref {{invoice.number}}"
			},
			want: []FirewallRule{RuleEvidenceResolution},
		},
		{
			name: "evidence_resolution unresolved placeholder",
			modify: func(in *FirewallInput) {
				in.Body += " Ref {{amount_due}}"
			},
			want: []FirewallRule{RuleEvidenceResolution},
		},
		{
			name: "evidence_resolution money mismatch",
			modify: func(in *FirewallInput) {
				in.Body += " Total is $600.00."
			},
			want: []FirewallRule{RuleEvidenceResolution},
		},
		{
			name: "evidence_resolution bare cents mismatch",
			modify: func(in *FirewallInput) {
				in.Body += " Amount 99999."
			},
			want: []FirewallRule{RuleEvidenceResolution},
		},
		{
			name: "recipient unverified and unapproved",
			modify: func(in *FirewallInput) {
				in.ContactVerified = false
				in.ContactApproved = false
			},
			want: []FirewallRule{RuleRecipient},
		},
		{
			name: "recipient DNC",
			modify: func(in *FirewallInput) {
				in.DNC = true
			},
			want: []FirewallRule{RuleRecipient},
		},
		{
			name: "recipient not debtor",
			modify: func(in *FirewallInput) {
				in.ContactIsDebtor = false
			},
			want: []FirewallRule{RuleRecipient},
		},
		{
			name: "recipient org own address case-insensitive",
			modify: func(in *FirewallInput) {
				in.ContactAddress = "  BILLING@ACME.EXAMPLE "
			},
			want: []FirewallRule{RuleRecipient},
		},
		{
			name: "timing after quiet hours",
			modify: func(in *FirewallInput) {
				in.Now = time.Date(2026, 3, 10, 22, 0, 0, 0, in.DebtorTZ)
			},
			want: []FirewallRule{RuleTiming},
		},
		{
			name: "timing before quiet hours",
			modify: func(in *FirewallInput) {
				in.Now = time.Date(2026, 3, 10, 7, 59, 0, 0, in.DebtorTZ)
			},
			want: []FirewallRule{RuleTiming},
		},
		{
			name: "timing frequency cap reached",
			modify: func(in *FirewallInput) {
				in.ContactsInWindow = 7
			},
			want: []FirewallRule{RuleTiming},
		},
		{
			name: "timing missing pack fails closed",
			modify: func(in *FirewallInput) {
				in.Pack = nil
			},
			want: []FirewallRule{RuleTiming},
		},
		{
			name: "money settlement exceeds outstanding",
			modify: func(in *FirewallInput) {
				in.SettlementCents = 60000
			},
			want: []FirewallRule{RuleMoney},
		},
		{
			name: "money settlement below mandate floor",
			modify: func(in *FirewallInput) {
				in.SettlementCents = 30000
				in.Mandate = &types.Mandate{FloorCents: 40000}
			},
			want: []FirewallRule{RuleMoney},
		},
		{
			name: "identity missing creditor name",
			modify: func(in *FirewallInput) {
				in.CreditorName = ""
			},
			want: []FirewallRule{RuleIdentity},
		},
		{
			name: "identity creditor name absent",
			modify: func(in *FirewallInput) {
				in.CreditorName = "Another Creditor LLC"
			},
			want: []FirewallRule{RuleIdentity},
		},
		{
			name: "identity missing disclosure",
			modify: func(in *FirewallInput) {
				in.DisclosurePhrase = "this phrase is not in the draft"
			},
			want: []FirewallRule{RuleIdentity},
		},
		{
			name: "identity missing opt-out",
			modify: func(in *FirewallInput) {
				in.OptOutLine = ""
			},
			want: []FirewallRule{RuleIdentity},
		},
		{
			name: "banned_content global floor",
			modify: func(in *FirewallInput) {
				in.Body += " We will sue you."
			},
			// "we will sue" and "sue you" both match the global floor.
			want: []FirewallRule{RuleBannedContent, RuleBannedContent},
		},
		{
			name: "banned_content pack phrase",
			modify: func(in *FirewallInput) {
				in.Body += " This is a final warning."
			},
			want: []FirewallRule{RuleBannedContent},
		},
		{
			name: "banned_content police",
			modify: func(in *FirewallInput) {
				in.Body += " Please call the police."
			},
			want: []FirewallRule{RuleBannedContent},
		},
		{
			name: "links disallowed https host",
			modify: func(in *FirewallInput) {
				in.Body += " Pay at https://evil.example/pay."
			},
			want: []FirewallRule{RuleLinks},
		},
		{
			name: "links bare www host",
			modify: func(in *FirewallInput) {
				in.Body += " Pay at www.evil.example/pay."
			},
			want: []FirewallRule{RuleLinks},
		},
		{
			name: "pii ssn pattern",
			modify: func(in *FirewallInput) {
				in.Body += " SSN 123-45-6789."
			},
			want: []FirewallRule{RulePII},
		},
		{
			name: "pii card pattern",
			modify: func(in *FirewallInput) {
				in.Body += " Card 4111 1111 1111 1111."
			},
			want: []FirewallRule{RulePII},
		},
		{
			name: "pii denied name",
			modify: func(in *FirewallInput) {
				in.Body += " Please contact alice other."
			},
			want: []FirewallRule{RulePII},
		},
		{
			name: "tone long caps run",
			modify: func(in *FirewallInput) {
				in.Body += " " + strings.Repeat("A", 21)
			},
			want: []FirewallRule{RuleTone},
		},
		{
			name: "tone multiple exclamation marks",
			modify: func(in *FirewallInput) {
				in.Body += " Thanks!!"
			},
			want: []FirewallRule{RuleTone},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			tt.modify(&in)
			got := Check(in)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d violations %+v, want %d %v", len(got), got, len(tt.want), tt.want)
			}
			for i, w := range tt.want {
				if got[i].Rule != w {
					t.Fatalf("violation %d rule = %q, want %q (all: %+v)", i, got[i].Rule, w, got)
				}
				if got[i].Detail == "" {
					t.Fatalf("violation %d has empty detail", i)
				}
			}
		})
	}
}

func TestCheckPassingVariants(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*FirewallInput)
	}{
		{
			name: "approved unverified contact",
			modify: func(in *FirewallInput) {
				in.ContactVerified = false
				in.ContactApproved = true
			},
		},
		{
			name: "quiet hours start inclusive",
			modify: func(in *FirewallInput) {
				in.Now = time.Date(2026, 3, 10, 8, 0, 0, 0, in.DebtorTZ)
			},
		},
		{
			name: "overnight quiet hours",
			modify: func(in *FirewallInput) {
				in.Pack.QuietHours = legal.QuietHours{Start: "22:00", End: "06:00", TZ: "debtor_local"}
				in.Now = time.Date(2026, 3, 10, 23, 0, 0, 0, in.DebtorTZ)
			},
		},
		{
			name: "settlement within mandate",
			modify: func(in *FirewallInput) {
				in.SettlementCents = 45000
				in.Mandate = &types.Mandate{FloorCents: 40000}
				in.Body = strings.Replace(in.Body, "$500.00", "$450.00", 1)
			},
		},
		{
			name: "allowed link host",
			modify: func(in *FirewallInput) {
				in.Body += " Pay at https://pay.acme.example/pay."
			},
		},
		{
			name: "one exclamation mark",
			modify: func(in *FirewallInput) {
				in.Body += " Thanks!"
			},
		},
		{
			name: "twenty uppercase letters allowed",
			modify: func(in *FirewallInput) {
				in.Body += " " + strings.Repeat("A", 20)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput()
			tt.modify(&in)
			if got := Check(in); len(got) != 0 {
				t.Fatalf("expected no violations, got %+v", got)
			}
		})
	}
}

func TestFirewallRuleValues(t *testing.T) {
	want := map[FirewallRule]string{
		RuleEvidenceResolution: "evidence_resolution",
		RuleRecipient:          "recipient",
		RuleTiming:             "timing",
		RuleMoney:              "money",
		RuleIdentity:           "identity",
		RuleBannedContent:      "banned_content",
		RuleLinks:              "links",
		RulePII:                "pii",
		RuleTone:               "tone",
	}
	for rule, s := range want {
		if string(rule) != s {
			t.Errorf("rule %v has value %q, want %q", rule, string(rule), s)
		}
	}
}
