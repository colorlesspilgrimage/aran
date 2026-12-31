// Package format contains small formatting helpers shared by the engine and
// the agent runtime so reminder output stays identical in both places.
package format

import (
	"fmt"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Cents renders an integer cent amount as "$1,234.56" (or "-$1,234.56").
func Cents(cents int64) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	whole := cents / 100
	frac := cents % 100
	ws := fmt.Sprintf("%d", whole)
	if len(ws) > 3 {
		var parts []string
		for len(ws) > 3 {
			parts = append([]string{ws[len(ws)-3:]}, parts...)
			ws = ws[:len(ws)-3]
		}
		parts = append([]string{ws}, parts...)
		ws = strings.Join(parts, ",")
	}
	sign := "$"
	if neg {
		sign = "-$"
	}
	return fmt.Sprintf("%s%s.%02d", sign, ws, frac)
}

// DaysPastDue returns the whole days from due to now, floored at zero.
func DaysPastDue(due types.Date, now time.Time) int {
	if !due.Valid() {
		return 0
	}
	d := int(types.DateOf(now).Time().Sub(due.Time()).Hours() / 24)
	if d < 0 {
		return 0
	}
	return d
}

// NextStepTime returns rungDay when it is still in the future, otherwise one
// day after now.
func NextStepTime(rungDay, now time.Time) time.Time {
	if rungDay.After(now) {
		return rungDay
	}
	return now.Add(24 * time.Hour)
}

// ReminderSubject builds the subject line for a reminder template.
func ReminderSubject(templateID string, inv types.Invoice) string {
	num := inv.Number
	if num == "" {
		num = string(inv.ID)
	}
	switch templateID {
	case "reminder_2":
		return "Second reminder: invoice " + num
	case "reminder_3":
		return "Final reminder: invoice " + num
	default:
		return "Payment reminder: invoice " + num
	}
}
