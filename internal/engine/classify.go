package engine

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

var (
	reAmountDollar = regexp.MustCompile(`(?i)\$\s*([0-9][0-9,]*(?:\.[0-9]{1,2})?)`)
	reAmountSuffix = regexp.MustCompile(`(?i)\b([0-9][0-9,]*(?:\.[0-9]{1,2})?)\s*(?:dollars?|usd)\b`)
	reISODate      = regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2})\b`)
	reSlashDate    = regexp.MustCompile(`\b(\d{1,2})/(\d{1,2})/(\d{4})\b`)
	reMonthFirst   = regexp.MustCompile(`(?i)\b(January|February|March|April|May|June|July|August|September|October|November|December)\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})\b`)
	reDayFirst     = regexp.MustCompile(`(?i)\b(\d{1,2})\s+(January|February|March|April|May|June|July|August|September|October|November|December)\s+(\d{4})\b`)
	reAbbrMonth    = regexp.MustCompile(`(?i)\b(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\.?\s+(\d{1,2}),?\s+(\d{4})\b`)
	reStopWord     = regexp.MustCompile(`(?i)\bstop\b`)
	reAranSubject  = regexp.MustCompile(`(?i)\[aran:([a-z0-9_]+)\]`)
)

// ClassifyIntent applies deterministic heuristics to an inbound message and
// returns an intent from the plan's closed set, extracted fields, and a
// confidence score. No model call is made.
func ClassifyIntent(subject, body string) (string, map[string]any, float64) {
	fields := map[string]any{}
	subjectLower := strings.ToLower(subject)
	text := strings.ToLower(subject + "\n" + body)

	hasAny := func(phrases ...string) bool {
		for _, p := range phrases {
			if strings.Contains(text, p) {
				return true
			}
		}
		return false
	}

	switch {
	case hasAny("delivery status notification", "undeliverable", "mail delivery failed", "delivery has failed", "failure notice", "address not found", "returned mail", "could not be delivered"):
		return "bounce", fields, 0.9
	case hasAny("out of office", "out of the office", "automatic reply", "auto-reply", "auto reply", "autoreply", "on vacation", "away from the office", "i am currently away", "currently out of office"):
		return "auto_reply", fields, 0.9
	case reStopWord.MatchString(text) || hasAny("unsubscribe", "do not contact", "don't contact", "dont contact", "do not email", "don't email", "dont email", "remove me", "opt out", "opt-out", "take me off", "stop emailing", "stop contacting", "stop messaging"):
		return "opt_out", fields, 0.92
	case hasAny("wrong person", "not me", "wrong address", "no longer works", "does not belong to me", "doesn't belong to me", "i never ordered", "not my company", "who is this"):
		return "wrong_person", fields, 0.85
	case hasAny("attorney", "lawyer", "lawsuit", "sue you", "suing", "legal action", "legal advice", "small claims", "regulator", "attorney general", "cease and desist", "bankruptcy"):
		return "legal_mention", fields, 0.85
	case hasAny("fuck", "fucking", "shut up", "idiot", "stupid", "scam", "fraud", "harassment", "harassing", "piss off", "go to hell", "asshole", "never pay you", "we will never pay"):
		return "hostile", fields, 0.82
	case hasAny("dispute", "disputing", "incorrect", "wrong amount", "overcharged", "never delivered", "not delivered", "didn't deliver", "wasn't delivered", "never arrived", "did not arrive", "not arrived", "never received", "did not receive", "didn't receive", "not received", "do not owe", "don't owe", "dont owe", "not owe", "error on the invoice", "i disagree", "already paid"):
		return "dispute", fields, 0.78
	case hasAny("promise to pay", "i will pay", "i'll pay", "ill pay", "will pay", "going to pay", "gonna pay", "can pay", "will send payment", "i will send", "i'll send", "send payment", "make payment", "pay by", "pay on", "pay you"):
		parseMessageAmountDate(text, fields)
		conf := 0.8
		if _, ok := fields["amount_cents"]; ok {
			conf = 0.88
		}
		if _, ok := fields["due_date"]; ok {
			conf = 0.9
		}
		return "promise_to_pay", fields, conf
	case hasAny("partial payment", "partial", "part payment", "pay part", "pay half", "pay some", "a portion", "portion of"):
		parseMessageAmountDate(text, fields)
		return "part_payment", fields, 0.76
	case hasAny("payment plan", "installment", "instalment", "settlement", "payment arrangement", "arrange payment", "work out a plan", "monthly payments", "pay over time", "payment schedule", "propose"):
		parseMessageAmountDate(text, fields)
		return "proposal", fields, 0.72
	case strings.Contains(subjectLower, "?") || strings.Contains(text, "?") || hasAny("what is", "when is", "how do", "could you", "can you", "please explain", "send me", "question about"):
		return "question", fields, 0.55
	default:
		return "other", fields, 0.4
	}
}

func parseMessageAmountDate(text string, fields map[string]any) {
	if cents, ok := parseAmountFromText(text); ok {
		fields["amount_cents"] = cents
	}
	if d, ok := parseDateFromText(text); ok {
		fields["due_date"] = d
	}
}

func parseAmountFromText(text string) (int64, bool) {
	for _, re := range []*regexp.Regexp{reAmountDollar, reAmountSuffix} {
		m := re.FindStringSubmatch(text)
		if len(m) < 2 {
			continue
		}
		if cents, err := parseDollarString(m[1]); err == nil {
			return cents, true
		}
	}
	return 0, false
}

func parseDollarString(s string) (int64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0, strconv.ErrSyntax
	}
	parts := strings.SplitN(s, ".", 2)
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	var frac int64
	if len(parts) == 2 {
		f := parts[1]
		if len(f) > 2 {
			f = f[:2]
		}
		for len(f) < 2 {
			f += "0"
		}
		frac, err = strconv.ParseInt(f, 10, 64)
		if err != nil {
			return 0, err
		}
	}
	return whole*100 + frac, nil
}

func parseDateFromText(text string) (string, bool) {
	if m := reISODate.FindStringSubmatch(text); len(m) >= 2 {
		if d, err := types.ParseDate(m[1]); err == nil {
			return string(d), true
		}
	}
	if m := reSlashDate.FindStringSubmatch(text); len(m) >= 4 {
		if t, err := time.Parse("1/2/2006", m[1]+"/"+m[2]+"/"+m[3]); err == nil {
			return string(types.DateOf(t)), true
		}
	}
	if m := reMonthFirst.FindStringSubmatch(text); len(m) >= 4 {
		if t, err := time.Parse("January 2 2006", m[1]+" "+m[2]+" "+m[3]); err == nil {
			return string(types.DateOf(t)), true
		}
	}
	if m := reDayFirst.FindStringSubmatch(text); len(m) >= 4 {
		if t, err := time.Parse("2 January 2006", m[1]+" "+m[2]+" "+m[3]); err == nil {
			return string(types.DateOf(t)), true
		}
	}
	if m := reAbbrMonth.FindStringSubmatch(text); len(m) >= 4 {
		if t, err := time.Parse("Jan 2 2006", m[1]+" "+m[2]+" "+m[3]); err == nil {
			return string(types.DateOf(t)), true
		}
	}
	return "", false
}
