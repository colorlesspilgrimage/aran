package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

func (e *Engine) deliverOutbox(ctx context.Context, now time.Time, caseFilter types.ID, rep *Report) {
	if e.cfg.Repo == nil {
		return
	}
	// Per-org kill switch: when "sending_paused" is true nothing leaves the
	// outbox. Messages stay queued and are sent once the org resumes.
	if v, err := e.cfg.Repo.GetSetting(ctx, "sending_paused"); err == nil && strings.EqualFold(strings.TrimSpace(v), "true") {
		rep.SendingPaused = true
		return
	}
	items, err := e.cfg.Repo.ListPendingOutbox(ctx, 200)
	if err != nil {
		rep.addErr(fmt.Sprintf("list outbox: %v", err))
		return
	}
	for _, it := range items {
		if it.IdempotencyKey != "" && e.wasSent(it.IdempotencyKey) {
			if err := e.cfg.Repo.MarkOutbox(ctx, it.ID, "sent", now); err != nil {
				rep.addErr(fmt.Sprintf("mark outbox %s: %v", it.ID, err))
			}
			continue
		}
		msg, err := e.cfg.Repo.GetMessage(ctx, it.MessageID)
		if err != nil {
			rep.addErr(fmt.Sprintf("load message %s: %v", it.MessageID, err))
			_ = e.cfg.Repo.MarkOutbox(ctx, it.ID, "failed", now)
			continue
		}
		if caseFilter != "" && msg.CaseID != caseFilter {
			continue
		}
		if msg.Status == "sent" {
			if err := e.cfg.Repo.MarkOutbox(ctx, it.ID, "sent", now); err != nil {
				rep.addErr(fmt.Sprintf("mark outbox %s: %v", it.ID, err))
			}
			e.markSent(it.IdempotencyKey)
			continue
		}
		contact, err := e.cfg.Repo.GetContact(ctx, msg.ContactID)
		if err != nil {
			rep.addErr(fmt.Sprintf("load contact %s: %v", msg.ContactID, err))
			_ = e.cfg.Repo.UpdateMessageStatus(ctx, msg.ID, "failed")
			_ = e.cfg.Repo.MarkOutbox(ctx, it.ID, "failed", now)
			continue
		}
		// A do-not-contact entry is permanent: never send anything to the
		// address again, regardless of which channel queued it.
		if strings.EqualFold(string(contact.Kind), string(types.ContactEmail)) {
			if dnc, derr := e.cfg.Repo.IsDNC(ctx, "email", strings.ToLower(strings.TrimSpace(contact.Value))); derr == nil && dnc {
				_ = e.cfg.Repo.UpdateMessageStatus(ctx, msg.ID, "blocked")
				_ = e.cfg.Repo.MarkOutbox(ctx, it.ID, "blocked", now)
				_ = e.cfg.Repo.RecordFirewallBlock(ctx, types.FirewallBlock{
					ID:        types.NewID("blk"),
					MessageID: msg.ID,
					Rule:      "recipient",
					Detail:    "contact is on the do-not-contact register",
					At:        now,
				})
				continue
			}
		}
		if e.cfg.Mail == nil {
			rep.addErr(fmt.Sprintf("send message %s: no mail transport configured", msg.ID))
			_ = e.cfg.Repo.UpdateMessageStatus(ctx, msg.ID, "failed")
			_ = e.cfg.Repo.MarkOutbox(ctx, it.ID, "failed", now)
			continue
		}
		headers := map[string]string{}
		if e.cfg.FromAddress != "" {
			headers["From"] = e.cfg.FromAddress
		}
		if msg.MessageIDHeader != "" {
			headers["Message-ID"] = msg.MessageIDHeader
		}
		if msg.InReplyTo != "" {
			headers["In-Reply-To"] = msg.InReplyTo
		}
		replyTo := mail.ReplyAddress(string(msg.CaseID), e.cfg.ReplyDomain)
		_, sendErr := e.cfg.Mail.Send(ctx, mail.Outbound{
			To:      strings.TrimSpace(contact.Value),
			Subject: msg.Subject,
			Body:    msg.BodyText,
			ReplyTo: replyTo,
			Headers: headers,
		})
		if sendErr != nil {
			rep.addErr(fmt.Sprintf("send message %s: %v", msg.ID, sendErr))
			_ = e.cfg.Repo.UpdateMessageStatus(ctx, msg.ID, "failed")
			_ = e.cfg.Repo.MarkOutbox(ctx, it.ID, "failed", now)
			continue
		}
		if err := e.cfg.Repo.UpdateMessageStatus(ctx, msg.ID, "sent"); err != nil {
			rep.addErr(fmt.Sprintf("mark message %s sent: %v", msg.ID, err))
		}
		if err := e.cfg.Repo.MarkOutbox(ctx, it.ID, "sent", now); err != nil {
			rep.addErr(fmt.Sprintf("mark outbox %s sent: %v", it.ID, err))
		}
		e.markSent(it.IdempotencyKey)
		rep.Sent++
	}
}

func (e *Engine) wasSent(key string) bool {
	if key == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sentKeys == nil {
		return false
	}
	return e.sentKeys[key]
}

func (e *Engine) markSent(key string) {
	if key == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sentKeys == nil {
		e.sentKeys = map[string]bool{}
	}
	e.sentKeys[key] = true
}
