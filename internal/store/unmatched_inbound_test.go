package store

import (
	"errors"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestUnmatchedInboundCreateListDelete(t *testing.T) {
	ctx := testCtx(t)
	ctrl, _, clk := openTestControl(t)
	o, _, _ := newTestOrg(t, ctrl, clk)

	base := baseTime()
	first, err := o.CreateUnmatchedInbound(ctx, types.UnmatchedInbound{
		FromAddr:   "a@example.com",
		ToAddr:     "billing@example.test",
		Subject:    "First",
		BodyText:   "hello one",
		MessageID:  "<1@example.com>",
		InReplyTo:  "<0@example.com>",
		ReceivedAt: base,
		Reason:     "no matching case",
		CreatedAt:  base,
	})
	if err != nil {
		t.Fatalf("CreateUnmatchedInbound first: %v", err)
	}
	if first.ID == "" {
		t.Fatal("expected generated id")
	}
	second, err := o.CreateUnmatchedInbound(ctx, types.UnmatchedInbound{
		FromAddr:   "b@example.com",
		ToAddr:     "billing@example.test",
		Subject:    "Second",
		BodyText:   "hello two",
		MessageID:  "<2@example.com>",
		ReceivedAt: base.Add(time.Minute),
		Reason:     "no matching case",
		CreatedAt:  base.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateUnmatchedInbound second: %v", err)
	}

	list, err := o.ListUnmatchedInbound(ctx, 0)
	if err != nil {
		t.Fatalf("ListUnmatchedInbound: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("list len = %d, want 2", len(list))
	}
	if list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list order = [%s %s], want newest first [%s %s]", list[0].ID, list[1].ID, second.ID, first.ID)
	}
	if list[1].FromAddr != "a@example.com" || list[1].ToAddr != "billing@example.test" ||
		list[1].Subject != "First" || list[1].BodyText != "hello one" ||
		list[1].MessageID != "<1@example.com>" || list[1].InReplyTo != "<0@example.com>" ||
		list[1].Reason != "no matching case" || !list[1].ReceivedAt.Equal(base) || !list[1].CreatedAt.Equal(base) {
		t.Fatalf("first row = %+v", list[1])
	}

	limited, err := o.ListUnmatchedInbound(ctx, 1)
	if err != nil {
		t.Fatalf("ListUnmatchedInbound limit 1: %v", err)
	}
	if len(limited) != 1 || limited[0].ID != second.ID {
		t.Fatalf("limited = %+v, want only %s", limited, second.ID)
	}

	if err := o.DeleteUnmatchedInbound(ctx, string(first.ID)); err != nil {
		t.Fatalf("DeleteUnmatchedInbound: %v", err)
	}
	if err := o.DeleteUnmatchedInbound(ctx, string(first.ID)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
	remaining, err := o.ListUnmatchedInbound(ctx, 0)
	if err != nil {
		t.Fatalf("ListUnmatchedInbound after delete: %v", err)
	}
	if len(remaining) != 1 || remaining[0].ID != second.ID {
		t.Fatalf("remaining = %+v", remaining)
	}
}
