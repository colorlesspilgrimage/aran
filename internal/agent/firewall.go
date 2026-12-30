package agent

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// FirewallRule identifies the content-firewall rule that produced a violation.
type FirewallRule string

const (
	RuleEvidenceResolution FirewallRule = "evidence_resolution"
	RuleRecipient          FirewallRule = "recipient"
	RuleTiming             FirewallRule = "timing"
	RuleMoney              FirewallRule = "money"
	RuleIdentity           FirewallRule = "identity"
	RuleBannedContent      FirewallRule = "banned_content"
	RuleLinks              FirewallRule = "links"
	RulePII                FirewallRule = "pii"
	RuleTone               FirewallRule = "tone"
)

// Violation is a single failed firewall rule with a human-readable detail.
type Violation struct {
	Rule   FirewallRule
	Detail string
}

// FirewallInput is all the deterministic context the firewall needs. It is
// pure data: the firewall performs no I/O and makes no model calls.
type FirewallInput struct {
	Subject string
	Body    string
	Slots   map[string]string

	OutstandingCents int64
	SettlementCents  int64
	Mandate          *types.Mandate

	ContactVerified  bool
	ContactApproved  bool
	ContactIsDebtor  bool
	ContactAddress   string
	DNC              bool
	OrgAddress       string
	Now              time.Time
	DebtorTZ         *time.Location
	ContactsInWindow int

	Pack             *legal.Pack
	CreditorName     string
	DisclosurePhrase string
	OptOutLine       string
	AllowedLinkHosts []string
	DenyNames        []string
}

// globalBannedPhrases is the built-in floor that applies regardless of pack.
var globalBannedPhrases = []string{
	"arrest",
	"police",
	"criminal",
	"jail",
	"prison",
	"we will sue",
	"sue you",
	"lawsuit has been filed",
	"this is a law firm",
	"attorney at law",
	"garnish",
	"credit bureau",
	"report you to",
	"send someone",
	"process server",
	"ruin your credit",
}

var (
	reDollar    = regexp.MustCompile(`(?i)\$\s?([0-9][0-9,]*(?:\.[0-9]+)?)`)
	reUSD       = regexp.MustCompile(`(?i)\bUSD\s*([0-9][0-9,]*(?:\.[0-9]+)?)`)
	reDollars   = regexp.MustCompile(`(?i)\b([0-9][0-9,]*(?:\.[0-9]+)?)\s*dollars?\b`)
	reCents     = regexp.MustCompile(`(?i)\b([0-9][0-9,]*)\s*cents?\b`)
	reBareInt   = regexp.MustCompile(`\b[0-9][0-9,]*\b`)
	reURL       = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"'` + "`" + `]+`)
	reSSN       = regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)
	reCard      = regexp.MustCompile(`\b\d(?:[ -]?\d){12,18}\b`)
	reUpperWord = regexp.MustCompile(`[A-Z]{21,}`)
)

// Check runs all deterministic firewall rules and returns every violation.
// An empty result means the draft may be sent.
func Check(in FirewallInput) []Violation {
	var out []Violation
	add := func(rule FirewallRule, format string, args ...any) {
		out = append(out, Violation{Rule: rule, Detail: fmt.Sprintf(format, args...)})
	}

	text := in.Subject + "\n" + in.Body
	lowerText := strings.ToLower(text)

	// 1. Evidence resolution: no leftover placeholders and all money figures
	// resolve to known values.
	checkPlaceholders(&out, "subject", in.Subject, in.Slots)
	checkPlaceholders(&out, "body", in.Body, in.Slots)
	checkMoneyAmounts(&out, text, in)

	// 2. Recipient.
	if !in.ContactVerified && !in.ContactApproved {
		add(RuleRecipient, "contact is neither verified nor explicitly approved")
	}
	if in.DNC {
		add(RuleRecipient, "contact is on the do-not-contact register")
	}
	if !in.ContactIsDebtor {
		add(RuleRecipient, "contact is not the debtor")
	}
	if org := normalizeAddress(in.OrgAddress); org != "" {
		if contact := normalizeAddress(in.ContactAddress); contact != "" && contact == org {
			add(RuleRecipient, "contact address matches the org's own address %q", in.OrgAddress)
		}
	}

	// 3. Timing and frequency cap.
	checkTiming(&out, in)

	// 4. Money bounds.
	if in.SettlementCents > 0 {
		if in.SettlementCents > in.OutstandingCents {
			add(RuleMoney, "settlement %d cents exceeds outstanding %d cents", in.SettlementCents, in.OutstandingCents)
		}
		if in.Mandate != nil && in.SettlementCents < in.Mandate.FloorCents {
			add(RuleMoney, "settlement %d cents is below mandate floor %d cents", in.SettlementCents, in.Mandate.FloorCents)
		}
	}

	// 5. Identity and disclosures.
	if strings.TrimSpace(in.CreditorName) == "" {
		add(RuleIdentity, "creditor name is empty")
	} else if !strings.Contains(lowerText, strings.ToLower(in.CreditorName)) {
		add(RuleIdentity, "creditor name %q is not present in the message", in.CreditorName)
	}
	if strings.TrimSpace(in.DisclosurePhrase) == "" {
		add(RuleIdentity, "disclosure phrase is empty")
	} else if !strings.Contains(lowerText, strings.ToLower(in.DisclosurePhrase)) {
		add(RuleIdentity, "disclosure phrase %q is not present in the message", in.DisclosurePhrase)
	}
	if strings.TrimSpace(in.OptOutLine) == "" {
		add(RuleIdentity, "opt-out line is empty")
	} else if !strings.Contains(lowerText, strings.ToLower(in.OptOutLine)) {
		add(RuleIdentity, "opt-out line %q is not present in the message", in.OptOutLine)
	}

	// 6. Banned content (global floor plus pack list).
	for _, phrase := range globalBannedPhrases {
		if strings.Contains(lowerText, strings.ToLower(phrase)) {
			add(RuleBannedContent, "banned phrase %q present", phrase)
		}
	}
	if in.Pack != nil {
		for _, phrase := range in.Pack.BannedPhrases {
			p := strings.TrimSpace(phrase)
			if p == "" {
				continue
			}
			if strings.Contains(lowerText, strings.ToLower(p)) {
				add(RuleBannedContent, "banned pack phrase %q present", p)
			}
		}
	}

	// 7. Links.
	checkLinks(&out, text, in.AllowedLinkHosts)

	// 8. PII hygiene.
	if reSSN.MatchString(text) {
		add(RulePII, "SSN-like pattern present")
	}
	if reCard.MatchString(text) {
		add(RulePII, "card-like digit run present")
	}
	for _, name := range in.DenyNames {
		n := strings.TrimSpace(name)
		if n == "" {
			continue
		}
		if strings.Contains(lowerText, strings.ToLower(n)) {
			add(RulePII, "denied name %q present", n)
		}
	}

	// 9. Tone: no long all-caps runs, at most one exclamation mark.
	if hasLongCapsRun(text) {
		add(RuleTone, "all-caps run longer than 20 letters")
	}
	if strings.Count(text, "!") > 1 {
		add(RuleTone, "more than one exclamation mark")
	}

	return out
}

func checkPlaceholders(out *[]Violation, where, text string, slots map[string]string) {
	if !strings.Contains(text, "{{") && !strings.Contains(text, "}}") {
		return
	}
	segs, err := ParseTemplate(text)
	if err != nil {
		*out = append(*out, Violation{Rule: RuleEvidenceResolution, Detail: fmt.Sprintf("%s: malformed placeholder: %v", where, err)})
		return
	}
	var unresolved []string
	for _, seg := range segs {
		if !seg.IsSlot {
			continue
		}
		if _, ok := slots[seg.Name]; !ok {
			unresolved = append(unresolved, seg.Name)
		}
	}
	if len(unresolved) > 0 {
		*out = append(*out, Violation{Rule: RuleEvidenceResolution, Detail: fmt.Sprintf("%s: unresolved placeholder(s) %s", where, strings.Join(unresolved, ", "))})
		return
	}
	*out = append(*out, Violation{Rule: RuleEvidenceResolution, Detail: fmt.Sprintf("%s: leftover placeholder braces", where)})
}

func normalizeAddress(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func checkTiming(out *[]Violation, in FirewallInput) {
	if in.Pack == nil {
		*out = append(*out, Violation{Rule: RuleTiming, Detail: "missing legal pack for quiet-hours and frequency-cap checks"})
		return
	}
	qh := in.Pack.QuietHours
	startStr := strings.TrimSpace(qh.Start)
	endStr := strings.TrimSpace(qh.End)
	if startStr == "" {
		startStr = "08:00"
	}
	if endStr == "" {
		endStr = "21:00"
	}
	start, okStart := parseClock(startStr)
	end, okEnd := parseClock(endStr)
	if !okStart || !okEnd || start == end {
		*out = append(*out, Violation{Rule: RuleTiming, Detail: fmt.Sprintf("invalid quiet hours %q-%q", qh.Start, qh.End)})
	} else {
		loc := in.DebtorTZ
		if loc == nil {
			loc = time.UTC
			if tz := strings.TrimSpace(qh.TZ); tz != "" && tz != "debtor_local" {
				if parsed, err := time.LoadLocation(tz); err == nil {
					loc = parsed
				}
			}
		}
		local := in.Now.In(loc)
		mins := local.Hour()*60 + local.Minute()
		var inside bool
		if start < end {
			inside = mins >= start && mins < end
		} else {
			inside = mins >= start || mins < end
		}
		if !inside {
			*out = append(*out, Violation{Rule: RuleTiming, Detail: fmt.Sprintf("time %s is outside quiet hours %s-%s", local.Format("15:04"), startStr, endStr)})
		}
	}
	if in.ContactsInWindow >= in.Pack.FrequencyCap.Contacts {
		*out = append(*out, Violation{Rule: RuleTiming, Detail: fmt.Sprintf("contacts in window %d meets or exceeds cap %d", in.ContactsInWindow, in.Pack.FrequencyCap.Contacts)})
	}
}

func parseClock(s string) (int, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || h < 0 || h > 23 {
		return 0, false
	}
	m, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

type span struct{ start, end int }

func checkMoneyAmounts(out *[]Violation, text string, in FirewallInput) {
	allowed := map[int64]bool{in.OutstandingCents: true}
	if in.SettlementCents > 0 {
		allowed[in.SettlementCents] = true
	}
	if in.Mandate != nil {
		allowed[in.Mandate.FloorCents] = true
	}

	var consumed []span
	overlaps := func(s, e int) bool {
		for _, c := range consumed {
			if s < c.end && e > c.start {
				return true
			}
		}
		return false
	}
	checkAmount := func(raw string, isCents bool, s, e int) {
		consumed = append(consumed, span{s, e})
		var val int64
		var ok bool
		if isCents {
			val, ok = parseIntegerCents(raw)
		} else {
			val, ok = parseMoneyCents(raw)
		}
		if !ok {
			*out = append(*out, Violation{Rule: RuleEvidenceResolution, Detail: fmt.Sprintf("unparseable money amount %q", raw)})
			return
		}
		if !allowed[val] {
			*out = append(*out, Violation{Rule: RuleEvidenceResolution, Detail: fmt.Sprintf("money amount %q (%d cents) does not match outstanding, settlement or mandate", strings.TrimSpace(raw), val)})
		}
	}

	for _, re := range []*regexp.Regexp{reDollar, reUSD} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			if overlaps(m[2], m[3]) {
				continue
			}
			checkAmount(text[m[2]:m[3]], false, m[2], m[3])
		}
	}
	for _, m := range reDollars.FindAllStringSubmatchIndex(text, -1) {
		if overlaps(m[2], m[3]) {
			continue
		}
		checkAmount(text[m[2]:m[3]], false, m[2], m[3])
	}
	for _, m := range reCents.FindAllStringSubmatchIndex(text, -1) {
		if overlaps(m[2], m[3]) {
			continue
		}
		checkAmount(text[m[2]:m[3]], true, m[2], m[3])
	}

	// Exclude numbers that are part of SSN/card-like runs from the bare
	// integer heuristic.
	var excluded []span
	for _, m := range reSSN.FindAllStringIndex(text, -1) {
		excluded = append(excluded, span{m[0], m[1]})
	}
	for _, m := range reCard.FindAllStringIndex(text, -1) {
		excluded = append(excluded, span{m[0], m[1]})
	}
	inExcluded := func(s, e int) bool {
		for _, x := range excluded {
			if s < x.end && e > x.start {
				return true
			}
		}
		return false
	}

	for _, m := range reBareInt.FindAllStringIndex(text, -1) {
		s, e := m[0], m[1]
		if overlaps(s, e) || inExcluded(s, e) {
			continue
		}
		raw := text[s:e]
		digits := strings.ReplaceAll(raw, ",", "")
		if len(digits) < 3 {
			continue
		}
		if skipBareNumber(text, s, e) {
			continue
		}
		val, ok := parseIntegerCents(raw)
		if !ok {
			continue
		}
		if len(digits) == 4 && val >= 1900 && val <= 2199 {
			// Plausible calendar year.
			continue
		}
		if !allowed[val] {
			*out = append(*out, Violation{Rule: RuleEvidenceResolution, Detail: fmt.Sprintf("bare number %q (%d cents) does not match outstanding, settlement or mandate", raw, val)})
		}
	}
}

func parseIntegerCents(raw string) (int64, bool) {
	digits := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if digits == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return v, true
}

func parseMoneyCents(raw string) (int64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if s == "" {
		return 0, false
	}
	parts := strings.SplitN(s, ".", 2)
	dollars, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || dollars < 0 {
		return 0, false
	}
	var fracCents int64
	if len(parts) == 2 {
		frac := parts[1]
		if frac == "" || len(frac) > 2 {
			return 0, false
		}
		for len(frac) < 2 {
			frac += "0"
		}
		c, err := strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return 0, false
		}
		fracCents = c
	}
	if dollars > (math.MaxInt64-fracCents)/100 {
		return 0, false
	}
	return dollars*100 + fracCents, true
}

func skipBareNumber(text string, start, end int) bool {
	skipChars := "/-:%#+"
	if start > 0 && strings.IndexByte(skipChars, text[start-1]) >= 0 {
		return true
	}
	if end < len(text) && strings.IndexByte(skipChars, text[end]) >= 0 {
		return true
	}
	// Dots are skipped only when they join digits (versions/decimals); a
	// trailing sentence period is not part of the number.
	if start > 0 && text[start-1] == '.' && start > 1 && isDigit(text[start-2]) {
		return true
	}
	if end < len(text) && text[end] == '.' && end+1 < len(text) && isDigit(text[end+1]) {
		return true
	}
	// Skip numbers introduced by identifier words such as "Invoice 1042".
	j := start
	for j > 0 && text[j-1] == ' ' {
		j--
	}
	i := j
	for i > 0 && isLetter(text[i-1]) {
		i--
	}
	word := strings.ToLower(text[i:j])
	switch word {
	case "invoice", "inv", "no", "number", "ref", "reference", "id", "account", "acct",
		"po", "order", "check", "cheque", "case", "phone", "tel", "fax":
		return true
	}
	return false
}

func isLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func checkLinks(out *[]Violation, text string, allowedHosts []string) {
	allowed := map[string]bool{}
	for _, h := range allowedHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" {
			continue
		}
		if strings.Contains(h, "://") {
			if u, err := url.Parse(h); err == nil && u.Host != "" {
				allowed[strings.ToLower(u.Host)] = true
				allowed[strings.ToLower(u.Hostname())] = true
				continue
			}
		}
		allowed[strings.TrimSuffix(h, "/")] = true
		if host, _, ok := strings.Cut(h, ":"); ok {
			allowed[host] = true
		}
	}
	for _, raw := range reURL.FindAllString(text, -1) {
		candidate := strings.TrimRight(raw, ".,;:!?)]}")
		if candidate == "" {
			continue
		}
		parseTarget := candidate
		if strings.HasPrefix(strings.ToLower(parseTarget), "www.") {
			parseTarget = "http://" + parseTarget
		}
		u, err := url.Parse(parseTarget)
		if err != nil || u.Host == "" {
			*out = append(*out, Violation{Rule: RuleLinks, Detail: fmt.Sprintf("unparseable link %q", candidate)})
			continue
		}
		host := strings.ToLower(u.Hostname())
		fullHost := strings.ToLower(u.Host)
		if host == "" || (!allowed[host] && !allowed[fullHost]) {
			*out = append(*out, Violation{Rule: RuleLinks, Detail: fmt.Sprintf("link host %q is not allowlisted", host)})
		}
	}
}

func hasLongCapsRun(text string) bool {
	if reUpperWord.MatchString(text) {
		return true
	}
	// Also count uppercase letters separated only by non-letters (spaces,
	// digits, punctuation) as one run until a lowercase letter appears.
	count := 0
	for _, r := range text {
		switch {
		case r >= 'A' && r <= 'Z':
			count++
			if count > 20 {
				return true
			}
		case r >= 'a' && r <= 'z':
			count = 0
		}
	}
	return false
}
