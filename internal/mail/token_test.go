package mail

import (
	"testing"
)

func TestReplyAddress(t *testing.T) {
	cases := []struct {
		token, domain, want string
	}{
		{"abc123", "mail.example.com", "cases+abc123@mail.example.com"},
		{"ABC123", "@mail.example.com", "cases+ABC123@mail.example.com"},
		{"abc", " example.com ", "cases+abc@example.com"},
		{"", "example.com", ""},
		{"abc", "", ""},
	}
	for _, tc := range cases {
		if got := ReplyAddress(tc.token, tc.domain); got != tc.want {
			t.Errorf("ReplyAddress(%q, %q) = %q, want %q", tc.token, tc.domain, got, tc.want)
		}
	}
}

func TestParseReplyToken(t *testing.T) {
	cases := []struct {
		addr, want string
	}{
		{"cases+abc123@mail.example.com", "abc123"},
		{"CASES+ABC123@MAIL.EXAMPLE.COM", "abc123"},
		{"Cases+AbC@mail.example.com", "abc"},
		{"Creditor <cases+tok42@mail.example.com>", "tok42"},
		{`"Creditor" <cases+tok42@mail.example.com>`, "tok42"},
		{"mailto:cases+tok42@mail.example.com", "tok42"},
		{"cases+@mail.example.com", ""},
		{"cases+@example.com", ""},
		{"other+abc@example.com", ""},
		{"abc@example.com", ""},
		{"not-an-address", ""},
		{"", ""},
		{"cases+abc", ""},
	}
	for _, tc := range cases {
		if got := ParseReplyToken(tc.addr); got != tc.want {
			t.Errorf("ParseReplyToken(%q) = %q, want %q", tc.addr, got, tc.want)
		}
	}
}

func TestReplyAddressRoundTrip(t *testing.T) {
	addr := ReplyAddress("Case_01", "billing.example.com")
	if got := ParseReplyToken(addr); got != "case_01" {
		t.Fatalf("ParseReplyToken(%q) = %q, want case_01", addr, got)
	}
}
