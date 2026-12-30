package types

import (
	"fmt"
	"time"
)

const DateLayout = "2006-01-02"

// Date is a civil date, "YYYY-MM-DD".
type Date string

func ParseDate(s string) (Date, error) {
	if _, err := time.Parse(DateLayout, s); err != nil {
		return "", fmt.Errorf("types: invalid date %q: %w", s, err)
	}
	return Date(s), nil
}

func (d Date) Valid() bool {
	_, err := time.Parse(DateLayout, string(d))
	return err == nil
}

// Time returns the date at 00:00 UTC. An invalid date yields the zero time.
func (d Date) Time() time.Time {
	t, err := time.Parse(DateLayout, string(d))
	if err != nil {
		return time.Time{}
	}
	return t
}

// DateOf returns the UTC civil date of t.
func DateOf(t time.Time) Date { return Date(t.UTC().Format(DateLayout)) }
