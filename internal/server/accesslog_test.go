package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessLogOmitsQueryString(t *testing.T) {
	var buf bytes.Buffer
	s := &Server{logger: slog.New(slog.NewJSONHandler(&buf, nil))}
	h := s.withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/approvals/act?token=supersecrettoken", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	line := buf.String()
	if !strings.Contains(line, `"path":"/api/approvals/act"`) {
		t.Errorf("log line missing path: %s", line)
	}
	if strings.Contains(line, "supersecrettoken") || strings.Contains(line, "token=") {
		t.Errorf("log line leaked query string: %s", line)
	}
	if !strings.Contains(line, `"status":204`) {
		t.Errorf("log line missing status: %s", line)
	}
	if !strings.Contains(line, `"method":"GET"`) {
		t.Errorf("log line missing method: %s", line)
	}
}

func TestAccessLogPassesThroughResponses(t *testing.T) {
	s := &Server{}
	h := s.withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusTeapot || rec.Body.String() != "hello" {
		t.Fatalf("passthrough broken: code %d body %q", rec.Code, rec.Body.String())
	}
}
