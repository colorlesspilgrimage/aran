package webhook

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

type fakeRepo struct {
	store.FullOrg

	settings map[string]string
	order    []types.ID
	rows     map[types.ID]types.WebhookOut
	marked   []markCall
}

type markCall struct {
	id       types.ID
	state    string
	attempts int
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		settings: map[string]string{},
		rows:     map[types.ID]types.WebhookOut{},
	}
}

func (f *fakeRepo) add(w types.WebhookOut) {
	if w.State == "" {
		w.State = "pending"
	}
	f.rows[w.ID] = w
	f.order = append(f.order, w.ID)
}

func (f *fakeRepo) ListPendingWebhooks(ctx context.Context, limit int) ([]types.WebhookOut, error) {
	var out []types.WebhookOut
	for _, id := range f.order {
		w := f.rows[id]
		if w.State != "pending" {
			continue
		}
		out = append(out, w)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeRepo) MarkWebhook(ctx context.Context, id types.ID, state string, attempts int) error {
	w, ok := f.rows[id]
	if !ok {
		return errors.New("webhook not found")
	}
	w.State = state
	w.Attempts = attempts
	f.rows[id] = w
	f.marked = append(f.marked, markCall{id: id, state: state, attempts: attempts})
	return nil
}

func (f *fakeRepo) GetSetting(ctx context.Context, key string) (string, error) {
	v, ok := f.settings[key]
	if !ok {
		return "", store.ErrNotFound
	}
	return v, nil
}

func TestDispatchDeliversSignedPayloadVerbatim(t *testing.T) {
	secret := "whsec_test"
	payload := `{"event":"case.transition","case_id":"case_1","state":"past_due"}`
	fixedNow := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

	var gotBody, gotSig, gotTS, gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		gotSig = r.Header.Get(HeaderSignature)
		gotTS = r.Header.Get(HeaderTimestamp)
		gotCT = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	repo := newFakeRepo()
	repo.settings[SecretSetting] = secret
	repo.add(types.WebhookOut{
		ID:      "wh_1",
		Event:   "case.transition",
		Payload: payload,
		URL:     srv.URL,
		State:   "pending",
	})

	d := New(repo, srv.Client(), func() time.Time { return fixedNow })
	delivered, failed, err := d.Dispatch(context.Background(), 10)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if delivered != 1 || failed != 0 {
		t.Fatalf("delivered=%d failed=%d, want 1/0", delivered, failed)
	}
	if gotBody != payload {
		t.Fatalf("body = %q, want verbatim %q", gotBody, payload)
	}
	if gotCT != "application/json" {
		t.Fatalf("content-type = %q", gotCT)
	}
	if !strings.HasPrefix(gotSig, "sha256=") {
		t.Fatalf("signature = %q, want sha256= prefix", gotSig)
	}
	if gotTS != strconv.FormatInt(fixedNow.Unix(), 10) {
		t.Fatalf("timestamp = %q, want %d", gotTS, fixedNow.Unix())
	}
	if !Verify(secret, fixedNow.Unix(), []byte(payload), gotSig) {
		t.Fatalf("signature %q did not verify", gotSig)
	}
	if Verify("other", fixedNow.Unix(), []byte(payload), gotSig) {
		t.Fatal("signature verified with wrong secret")
	}
	w := repo.rows["wh_1"]
	if w.State != "delivered" || w.Attempts != 1 {
		t.Fatalf("row = %+v, want delivered attempts=1", w)
	}
}

func TestDispatch500MarksFailedAndIncrementsAttempts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	repo := newFakeRepo()
	repo.add(types.WebhookOut{ID: "wh_2", Event: "payment.recorded", Payload: `{"ok":false}`, URL: srv.URL})

	d := New(repo, srv.Client(), time.Now)
	delivered, failed, err := d.Dispatch(context.Background(), 10)
	if err == nil {
		t.Fatal("Dispatch error = nil, want delivery error")
	}
	if delivered != 0 || failed != 1 {
		t.Fatalf("delivered=%d failed=%d, want 0/1", delivered, failed)
	}
	w := repo.rows["wh_2"]
	if w.State != "failed" || w.Attempts != 1 {
		t.Fatalf("row = %+v, want failed attempts=1", w)
	}
	if len(repo.marked) != 1 || repo.marked[0].state != "failed" || repo.marked[0].attempts != 1 {
		t.Fatalf("marked = %+v", repo.marked)
	}
}

func TestDispatchFifthFailureMarksDead(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	repo := newFakeRepo()
	repo.add(types.WebhookOut{ID: "wh_dead", Event: "case.transition", Payload: `{}`, URL: srv.URL, Attempts: 4})
	d := New(repo, srv.Client(), time.Now)
	delivered, failed, _ := d.Dispatch(context.Background(), 10)
	if delivered != 0 || failed != 1 {
		t.Fatalf("delivered=%d failed=%d, want 0/1", delivered, failed)
	}
	w := repo.rows["wh_dead"]
	if w.State != "dead" || w.Attempts != 5 {
		t.Fatalf("row = %+v, want dead attempts=5", w)
	}
}

func TestDispatchContinuesAfterFailureAndSkipsDeadOrDelivered(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	repo := newFakeRepo()
	repo.add(types.WebhookOut{ID: "wh_bad", Payload: `{}`, URL: srv.URL + "/bad", State: "pending", Attempts: 1})
	repo.add(types.WebhookOut{ID: "wh_good", Payload: `{}`, URL: srv.URL + "/good", State: "pending"})
	repo.add(types.WebhookOut{ID: "wh_dead", Payload: `{}`, URL: srv.URL + "/dead", State: "dead"})
	repo.add(types.WebhookOut{ID: "wh_done", Payload: `{}`, URL: srv.URL + "/done", State: "delivered"})

	d := New(repo, srv.Client(), time.Now)
	delivered, failed, _ := d.Dispatch(context.Background(), 10)
	if delivered != 1 || failed != 1 {
		t.Fatalf("delivered=%d failed=%d, want 1/1", delivered, failed)
	}
	if hits != 2 {
		t.Fatalf("server hits = %d, want 2 (dead/delivered skipped)", hits)
	}
	if repo.rows["wh_bad"].State != "failed" || repo.rows["wh_bad"].Attempts != 2 {
		t.Fatalf("wh_bad = %+v", repo.rows["wh_bad"])
	}
	if repo.rows["wh_good"].State != "delivered" {
		t.Fatalf("wh_good = %+v", repo.rows["wh_good"])
	}
	if len(repo.marked) != 2 {
		t.Fatalf("marked = %+v", repo.marked)
	}
}
