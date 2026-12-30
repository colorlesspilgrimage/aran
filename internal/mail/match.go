package mail

import "strings"

// MatchKind names how an inbound message was matched to a case.
type MatchKind string

const (
	MatchNone         MatchKind = "none"
	MatchReplyToken   MatchKind = "reply_token"
	MatchInReplyTo    MatchKind = "in_reply_to"
	MatchSender       MatchKind = "sender"
	MatchSubjectToken MatchKind = "subject_token"
)

// MatchInbound matches an inbound message to a case by, in order:
//
//  1. reply token in the To address (cases+<caseToken>@...),
//  2. non-empty In-Reply-To or References header,
//  3. sender address present in contactEmails,
//  4. subject containing "[aran:<caseToken>]".
//
// It is pure: no I/O, no clock.
func MatchInbound(in Inbound, caseToken string, contactEmails []string) MatchKind {
	token := strings.ToLower(strings.TrimSpace(caseToken))
	if token != "" {
		for _, addr := range splitAddressList(in.To) {
			if ParseReplyToken(addr) == token {
				return MatchReplyToken
			}
		}
	}

	if strings.TrimSpace(in.InReplyTo) != "" {
		return MatchInReplyTo
	}
	for _, ref := range in.References {
		if strings.TrimSpace(ref) != "" {
			return MatchInReplyTo
		}
	}

	from := extractAddress(in.From)
	if from != "" {
		for _, c := range contactEmails {
			if extractAddress(c) == from {
				return MatchSender
			}
		}
	}

	if token != "" {
		needle := "[aran:" + token + "]"
		if strings.Contains(strings.ToLower(in.Subject), needle) {
			return MatchSubjectToken
		}
	}
	return MatchNone
}
