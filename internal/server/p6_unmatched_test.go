package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

func TestUnmatchedInboundEndpoints(t *testing.T) {
	f := newP1Fixture(t)
	ctx := context.Background()
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	first, err := f.repo.CreateUnmatchedInbound(ctx, types.UnmatchedInbound{
		FromAddr:   "stranger@example.com",
		ToAddr:     "billing@acme.test",
		Subject:    "Hello",
		BodyText:   "Who is this?",
		MessageID:  "<in-1@example.com>",
		ReceivedAt: now,
		Reason:     "no matching case",
		CreatedAt:  now,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.repo.CreateUnmatchedInbound(ctx, types.UnmatchedInbound{
		FromAddr:   "other@example.com",
		ToAddr:     "billing@acme.test",
		Subject:    "Question",
		BodyText:   "Another one",
		MessageID:  "<in-2@example.com>",
		ReceivedAt: now.Add(time.Minute),
		Reason:     "no matching case",
		CreatedAt:  now.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Viewer can list; newest first.
	viewer := f.env.seedUser("viewer@example.com")
	if err := f.env.fc.AddMembership(ctx, f.org.ID, viewer.ID, types.RoleViewer); err != nil {
		t.Fatal(err)
	}
	viewerCookie := f.env.login("viewer@example.com")
	rec := f.env.do(http.MethodGet, f.base+"/inbound/unmatched", nil, viewerCookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list unmatched = %d body %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	rows, ok := body["unmatched"].([]any)
	if !ok || len(rows) != 2 {
		t.Fatalf("unmatched = %v", body["unmatched"])
	}
	firstRow := rows[0].(map[string]any)
	if firstRow["id"] != string(second.ID) || firstRow["from_addr"] != "other@example.com" || firstRow["reason"] != "no matching case" {
		t.Fatalf("first unmatched = %v", firstRow)
	}

	// Viewer cannot delete.
	rec = f.env.do(http.MethodDelete, f.base+"/inbound/unmatched/"+string(second.ID), nil, viewerCookie, "")
	if code := wantError(t, rec, http.StatusForbidden); code != "forbidden" {
		t.Fatalf("viewer delete code = %q", code)
	}

	// Approver/owner deletes: 204, then absent is 404.
	rec = f.env.do(http.MethodDelete, f.base+"/inbound/unmatched/"+string(first.ID), nil, f.cookie, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete unmatched = %d body %s", rec.Code, rec.Body.String())
	}
	rec = f.env.do(http.MethodDelete, f.base+"/inbound/unmatched/"+string(first.ID), nil, f.cookie, "")
	if code := wantError(t, rec, http.StatusNotFound); code != "not_found" {
		t.Fatalf("delete missing code = %q", code)
	}

	rec = f.env.do(http.MethodGet, f.base+"/inbound/unmatched?limit=1", nil, f.cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list after delete = %d body %s", rec.Code, rec.Body.String())
	}
	body = decodeBody(t, rec)
	rows = body["unmatched"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != string(second.ID) {
		t.Fatalf("unmatched after delete = %v", rows)
	}
}
