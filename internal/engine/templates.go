package engine

import (
	"embed"
	"strings"
)

//go:embed templates/reminder_*.md
var reminderTemplates embed.FS

// templateText returns the body template for id, falling back to reminder_1
// when the id is unknown.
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
