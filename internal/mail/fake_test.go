package mail

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestFakeMailTransport(t *testing.T) {
	f := NewFakeMail()
	if f.Name() != "fake" {
		t.Fatalf("Name = %q", f.Name())
	}
	ctx := context.Background()
	if _, err := f.Send(ctx, Outbound{}); err == nil {
		t.Fatal("expected error for empty To")
	}
	sent, err := f.Send(ctx, Outbound{To: "dana@example.com", Subject: "Reminder", Body: "Pay please", ReplyTo: "cases+tok@creditor.com"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if sent.MessageID == "" || !strings.HasPrefix(sent.MessageID, "<") {
		t.Fatalf("MessageID = %q", sent.MessageID)
	}
	sent2, err := f.Send(ctx, Outbound{To: "other@example.com", Subject: "Second", Body: "b"})
	if err != nil {
		t.Fatalf("Send 2: %v", err)
	}
	if sent.MessageID == sent2.MessageID {
		t.Fatalf("duplicate MessageIDs %q", sent.MessageID)
	}

	recorded := f.Sent()
	if len(recorded) != 2 {
		t.Fatalf("Sent() len = %d, want 2", len(recorded))
	}
	if recorded[0].To != "dana@example.com" || recorded[0].Subject != "Reminder" || recorded[0].Body != "Pay please" || recorded[0].ReplyTo != "cases+tok@creditor.com" {
		t.Errorf("recorded[0] = %+v", recorded[0])
	}
	if recorded[0].MessageID != sent.MessageID {
		t.Errorf("recorded MessageID = %q, want %q", recorded[0].MessageID, sent.MessageID)
	}
	if recorded[0].SentAt.IsZero() {
		t.Error("SentAt is zero")
	}

	// Mutating the returned slice must not affect the fake.
	recorded[0].To = "mutated@example.com"
	if f.Sent()[0].To != "dana@example.com" {
		t.Error("Sent() did not return a copy")
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Send(canceled, Outbound{To: "dana@example.com"}); err == nil {
		t.Error("expected error on canceled context")
	}
}

func TestFakeMailSource(t *testing.T) {
	f := NewFakeMail()
	ctx := context.Background()

	now := time.Now().UTC()
	f.Inject(Inbound{From: "dana@example.com", To: "cases+tok@creditor.com", Subject: "Re", Body: "I paid", MessageID: "<in1@example.com>", ReceivedAt: now.Add(-2 * time.Hour)})
	f.Inject(Inbound{From: "old@example.com", Subject: "Old", ReceivedAt: now.Add(-48 * time.Hour)})
	f.Inject(Inbound{From: "dana@example.com", Subject: "No time set"})

	// since filters out the 48h-old message but keeps the one with zero time.
	got, err := f.Fetch(ctx, now.Add(-3*time.Hour))
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Fetch len = %d, want 2", len(got))
	}
	if got[0].MessageID != "<in1@example.com>" || got[0].Body != "I paid" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Subject != "No time set" || got[1].ReceivedAt.IsZero() || got[1].MessageID == "" {
		t.Errorf("auto-filled message = %+v", got[1])
	}

	// Fetch returns and clears.
	again, err := f.Fetch(ctx, now.Add(-3*time.Hour))
	if err != nil {
		t.Fatalf("Fetch again: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second Fetch len = %d, want 0", len(again))
	}
	// The filtered-out old message was also cleared.
	all, _ := f.Fetch(ctx, time.Time{})
	if len(all) != 0 {
		t.Fatalf("queue not cleared: %+v", all)
	}

	f.Inject(Inbound{Subject: "one"})
	f.Reset()
	if len(f.Sent()) != 0 {
		t.Error("Reset did not clear Sent")
	}
	empty, _ := f.Fetch(ctx, time.Time{})
	if len(empty) != 0 {
		t.Error("Reset did not clear queue")
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Fetch(canceled, time.Time{}); err == nil {
		t.Error("expected error on canceled context")
	}
}
