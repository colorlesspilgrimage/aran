package agent

import (
	"embed"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/format"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

//go:embed templates/reminder_*.md
var reminderTemplates embed.FS

// templateText returns the body template for id, falling back to reminder_1
// when the id is unknown (same convention as the engine's rung sender).
func templateText(id string) (text string, resolved string) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "reminder_1"
	}
	data, err := reminderTemplates.ReadFile("templates/" + id + ".md")
	if err == nil && len(data) > 0 {
		return string(data), id
	}
	data, err = reminderTemplates.ReadFile("templates/reminder_1.md")
	if err != nil {
		return "", "reminder_1"
	}
	return string(data), "reminder_1"
}

func knownTemplateID(id string) (string, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", false
	}
	data, err := reminderTemplates.ReadFile("templates/" + id + ".md")
	if err != nil || len(data) == 0 {
		return "", false
	}
	return string(data), true
}

func renderTemplate(tmpl string, slots map[string]string) (string, error) {
	return RenderString(tmpl, slots)
}

func (rc *runCtx) templateSlots() map[string]string {
	creditorName := rc.creditorName()
	creditorAddr := strings.TrimSpace(rc.r.cfg.FromAddress)
	if creditorAddr == "" {
		creditorAddr = creditorName
	}
	return map[string]string{
		"creditor.name":      creditorName,
		"creditor.address":   creditorAddr,
		"debtor.name":        rc.debtorName(),
		"invoice.number":     rc.invoiceNumber(),
		"amount_outstanding": format.Cents(rc.inv.OutstandingCents()),
		"due_date":           string(rc.inv.DueDate),
		"today":              string(types.DateOf(rc.now)),
		"disclaimer":         "This message is not legal advice.",
	}
}

// disclosurePhrase is the identity disclosure the firewall requires in every
// outbound message. The creditor name is checked separately, so the shortest
// phrase shared by the bundled templates and planner drafts is used here.
func disclosurePhrase(creditorName string) string {
	return "automated assistant"
}

const optOutLine = "stop"

func primaryEmailContact(contacts []types.DebtorContact) (types.DebtorContact, bool) {
	var first *types.DebtorContact
	for i := range contacts {
		c := contacts[i]
		if c.Kind != types.ContactEmail || strings.TrimSpace(c.Value) == "" {
			continue
		}
		if c.IsPrimary {
			return c, true
		}
		if first == nil {
			cc := c
			first = &cc
		}
	}
	if first != nil {
		return *first, true
	}
	return types.DebtorContact{}, false
}

func (rc *runCtx) latestOutboundHeader() string {
	header := ""
	var latest time.Time
	for _, m := range rc.messages {
		if m.Direction != "outbound" || strings.TrimSpace(m.MessageIDHeader) == "" {
			continue
		}
		if header == "" || m.At.After(latest) {
			header = m.MessageIDHeader
			latest = m.At
		}
	}
	return header
}

func newestInboundID(messages []types.Message) types.ID {
	var id types.ID
	var latest time.Time
	for _, m := range messages {
		if m.Direction != "inbound" {
			continue
		}
		if id == "" || m.At.After(latest) {
			id = m.ID
			latest = m.At
		}
	}
	return id
}

func reasonOr(reason, fallback string) string {
	if strings.TrimSpace(reason) != "" {
		return strings.TrimSpace(reason)
	}
	return fallback
}

func evidenceIDs(ids []types.ID) []types.ID {
	if ids == nil {
		return []types.ID{}
	}
	return ids
}
