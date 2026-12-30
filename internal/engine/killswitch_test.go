package engine

import (
	"context"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/playbook"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// With sending_paused=true the tick must not deliver any queued message, and
// must say so in its report. Resuming lets the same queued message out.
func TestTickHonoursSendingPausedKillSwitch(t *testing.T) {
	now := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	due := types.Date("2026-02-08")
	e, f, fm := newTestEngine(t, now, playbook.Default(nil))
	c := seedCase(f, "case_1", "inv_1", "deb_1", "ct_1", types.StatePastDue, 0, 10000, due, "debtor@example.com")
	if f.settings == nil {
		f.settings = map[string]string{}
	}
	f.settings["sending_paused"] = "true"

	rep, err := e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if !rep.SendingPaused {
		t.Fatalf("report.SendingPaused = false, want true")
	}
	if rep.Sent != 0 || len(fm.Sent()) != 0 {
		t.Fatalf("sent = %d / fake mail %d, want 0 while paused", rep.Sent, len(fm.Sent()))
	}
	pending, err := f.ListPendingOutbox(context.Background(), 10)
	if err != nil {
		t.Fatalf("ListPendingOutbox: %v", err)
	}
	if len(pending) == 0 {
		t.Fatalf("outbox empty while paused; the reminder should still be queued")
	}
	// The case still advanced its rung, so resuming sends the queued message.
	if got := f.cases[c.ID]; got.Rung != 1 {
		t.Fatalf("rung = %d, want 1", got.Rung)
	}

	f.settings["sending_paused"] = "false"
	rep, err = e.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick resume: %v", err)
	}
	if rep.SendingPaused {
		t.Fatalf("report.SendingPaused = true after resume")
	}
	if len(fm.Sent()) == 0 {
		t.Fatalf("no mail sent after resume (errors: %v)", rep.Errors)
	}
}
