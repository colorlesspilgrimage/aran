package mail

import "testing"

func TestMatchInbound(t *testing.T) {
	contacts := []string{"Debtor@Example.com", "other@example.net"}

	t.Run("reply token in To", func(t *testing.T) {
		in := Inbound{To: "Creditor <cases+AbC123@mail.example.com>", From: "x@y.com"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchReplyToken {
			t.Fatalf("got %q, want reply_token", got)
		}
	})

	t.Run("reply token among multiple To addresses", func(t *testing.T) {
		in := Inbound{To: "someone@else.com, cases+abc123@mail.example.com"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchReplyToken {
			t.Fatalf("got %q, want reply_token", got)
		}
	})

	t.Run("reply token for different case is not a match", func(t *testing.T) {
		in := Inbound{To: "cases+zzz999@mail.example.com"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchNone {
			t.Fatalf("got %q, want none", got)
		}
	})

	t.Run("in-reply-to", func(t *testing.T) {
		in := Inbound{To: "billing@example.com", InReplyTo: "<orig@example.com>"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchInReplyTo {
			t.Fatalf("got %q, want in_reply_to", got)
		}
	})

	t.Run("references", func(t *testing.T) {
		in := Inbound{References: []string{"<a@example.com>"}}
		if got := MatchInbound(in, "abc123", contacts); got != MatchInReplyTo {
			t.Fatalf("got %q, want in_reply_to", got)
		}
	})

	t.Run("empty references do not match", func(t *testing.T) {
		in := Inbound{References: []string{" ", ""}}
		if got := MatchInbound(in, "abc123", contacts); got != MatchNone {
			t.Fatalf("got %q, want none", got)
		}
	})

	t.Run("sender", func(t *testing.T) {
		in := Inbound{From: "Debtor Person <debtor@example.com>"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchSender {
			t.Fatalf("got %q, want sender", got)
		}
	})

	t.Run("sender bare case-insensitive", func(t *testing.T) {
		in := Inbound{From: "DEBTOR@EXAMPLE.COM"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchSender {
			t.Fatalf("got %q, want sender", got)
		}
	})

	t.Run("subject token", func(t *testing.T) {
		in := Inbound{From: "stranger@example.org", Subject: "Re: Invoice [aran:ABC123] question"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchSubjectToken {
			t.Fatalf("got %q, want subject_token", got)
		}
	})

	t.Run("subject token wrong case token", func(t *testing.T) {
		in := Inbound{From: "stranger@example.org", Subject: "[aran:zzz999]"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchNone {
			t.Fatalf("got %q, want none", got)
		}
	})

	t.Run("subject token without case token does not match", func(t *testing.T) {
		in := Inbound{From: "stranger@example.org", Subject: "[aran:abc123]"}
		if got := MatchInbound(in, "", contacts); got != MatchNone {
			t.Fatalf("got %q, want none", got)
		}
	})

	t.Run("priority reply token over in-reply-to over sender over subject", func(t *testing.T) {
		in := Inbound{
			To:         "cases+abc123@mail.example.com",
			InReplyTo:  "<x@y.com>",
			References: []string{"<a@b.com>"},
			From:       "debtor@example.com",
			Subject:    "[aran:abc123]",
		}
		if got := MatchInbound(in, "abc123", contacts); got != MatchReplyToken {
			t.Fatalf("got %q, want reply_token", got)
		}
		in.To = "billing@example.com"
		if got := MatchInbound(in, "abc123", contacts); got != MatchInReplyTo {
			t.Fatalf("got %q, want in_reply_to", got)
		}
		in.InReplyTo = ""
		in.References = nil
		if got := MatchInbound(in, "abc123", contacts); got != MatchSender {
			t.Fatalf("got %q, want sender", got)
		}
	})

	t.Run("nothing matches", func(t *testing.T) {
		in := Inbound{From: "stranger@example.org", To: "billing@example.com", Subject: "Hello"}
		if got := MatchInbound(in, "abc123", contacts); got != MatchNone {
			t.Fatalf("got %q, want none", got)
		}
	})
}
