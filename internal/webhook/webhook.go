// Package webhook delivers queued outbound webhooks to org-configured URLs.
// Payloads are signed with HMAC-SHA256 over "<unix-timestamp>.<body>" using the
// org's "webhook_secret" setting when one is configured.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/netguard"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

const (
	// DefaultTimeout is used when New is given a nil *http.Client.
	DefaultTimeout = 10 * time.Second
	// DefaultMaxAttempts is the delivery attempt limit before a webhook is
	// marked dead.
	DefaultMaxAttempts = 5
	// SecretSetting is the org setting holding the HMAC signing secret.
	SecretSetting = "webhook_secret"

	// HeaderSignature carries "sha256=<hex>" when a secret is configured.
	HeaderSignature = "X-Aran-Signature"
	// HeaderTimestamp carries the unix timestamp that was signed.
	HeaderTimestamp = "X-Aran-Timestamp"
)

// Dispatcher posts pending webhooks and records their delivery state.
type Dispatcher struct {
	Repo        store.FullOrg
	Client      *http.Client
	Now         func() time.Time
	MaxAttempts int
}

// New builds a Dispatcher. A nil client gets a 10s timeout and MaxAttempts
// defaults to 5.
func New(repo store.FullOrg, client *http.Client, now func() time.Time) *Dispatcher {
	if client == nil {
		client = netguard.NewHTTPClient(false, DefaultTimeout)
	}
	if now == nil {
		now = time.Now
	}
	return &Dispatcher{
		Repo:        repo,
		Client:      client,
		Now:         now,
		MaxAttempts: DefaultMaxAttempts,
	}
}

func (d *Dispatcher) now() time.Time {
	if d != nil && d.Now != nil {
		if t := d.Now(); !t.IsZero() {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}

func (d *Dispatcher) client() *http.Client {
	if d != nil && d.Client != nil {
		return d.Client
	}
	return netguard.NewHTTPClient(false, DefaultTimeout)
}

func (d *Dispatcher) maxAttempts() int {
	if d != nil && d.MaxAttempts > 0 {
		return d.MaxAttempts
	}
	return DefaultMaxAttempts
}

// Sign returns the lowercase hex HMAC-SHA256 of "<ts>.<body>" using secret.
func Sign(secret string, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify reports whether sig matches the signature for secret, ts and body.
// It accepts both the bare hex digest and the "sha256=<hex>" header form.
func Verify(secret string, ts int64, body []byte, sig string) bool {
	sig = strings.TrimSpace(sig)
	sig = strings.TrimPrefix(sig, "sha256=")
	want := Sign(secret, ts, body)
	return hmac.Equal([]byte(strings.ToLower(sig)), []byte(want))
}

// Dispatch posts up to limit pending webhooks. A 2xx response marks the row
// delivered; any other outcome marks it failed, or dead once it reaches
// MaxAttempts. One failed delivery never aborts the rest of the batch.
func (d *Dispatcher) Dispatch(ctx context.Context, limit int) (delivered int, failed int, err error) {
	if d == nil || d.Repo == nil {
		return 0, 0, nil
	}
	rows, lerr := d.Repo.ListPendingWebhooks(ctx, limit)
	if lerr != nil {
		return 0, 0, fmt.Errorf("webhook: list pending: %w", lerr)
	}

	secret := ""
	if len(rows) > 0 {
		if s, serr := d.Repo.GetSetting(ctx, SecretSetting); serr == nil {
			secret = s
		}
	}

	var errs []error
	for _, w := range rows {
		if w.State == "dead" || w.State == "delivered" {
			continue
		}
		attempts := w.Attempts + 1
		body := []byte(w.Payload)

		ok, derr := d.post(ctx, w, body, secret)
		if ok {
			delivered++
			if merr := d.Repo.MarkWebhook(ctx, w.ID, "delivered", attempts); merr != nil {
				errs = append(errs, fmt.Errorf("webhook: mark %s delivered: %w", w.ID, merr))
			}
			continue
		}
		failed++
		state := "failed"
		if attempts >= d.maxAttempts() {
			state = "dead"
		}
		if derr != nil {
			errs = append(errs, fmt.Errorf("webhook: deliver %s: %w", w.ID, derr))
		}
		if merr := d.Repo.MarkWebhook(ctx, w.ID, state, attempts); merr != nil {
			errs = append(errs, fmt.Errorf("webhook: mark %s %s: %w", w.ID, state, merr))
		}
	}
	return delivered, failed, errors.Join(errs...)
}

func (d *Dispatcher) post(ctx context.Context, w types.WebhookOut, body []byte, secret string) (bool, error) {
	target, err := netguard.ParseURL(w.URL)
	if err != nil {
		return false, fmt.Errorf("webhook: refusing target url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "aran-webhook/1")
	if secret != "" {
		ts := d.now().Unix()
		req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
		req.Header.Set(HeaderSignature, "sha256="+Sign(secret, ts, body))
	}
	resp, err := d.client().Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, nil
	}
	return false, fmt.Errorf("status %d", resp.StatusCode)
}
