package legal

import (
	"errors"
	"fmt"
	"strings"
)

// ErrUnresolvedSlot reports a placeholder with no value in the slot map.
var ErrUnresolvedSlot = errors.New("legal: unresolved placeholder")

// TemplateError describes a syntax error in a placeholder-only template.
type TemplateError struct {
	Offset int    // byte offset in the template where the problem was found
	Msg    string // human-readable reason
}

func (e *TemplateError) Error() string {
	return fmt.Sprintf("legal: template at byte %d: %s", e.Offset, e.Msg)
}

// Segment is one piece of a parsed template: either literal Text or a
// placeholder reference by Name. Exactly one of the two fields is set.
type Segment struct {
	Text string // literal text, when Name is empty
	Name string // dotted placeholder name, when non-empty
}

// placeholder syntax:
//
//	{{name}} or {{ name }} where name is one or more identifiers joined by
//	dots: [A-Za-z_][A-Za-z0-9_]* ( "." ... ). Spaces and tabs are trimmed
//	around the name; anything else inside the braces (operators, extra
//	spaces, newlines, empty names, nested braces) is a syntax error.
const (
	openDelim  = "{{"
	closeDelim = "}}"
)

// ParseTemplate splits s into literal and placeholder segments. It rejects
// unclosed braces, stray closing braces, empty names, and any character
// outside the dotted-identifier grammar inside a placeholder.
func ParseTemplate(s string) ([]Segment, error) {
	var segs []Segment
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			segs = append(segs, Segment{Text: lit.String()})
			lit.Reset()
		}
	}

	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], openDelim) {
			rel := strings.Index(s[i+len(openDelim):], closeDelim)
			if rel < 0 {
				return nil, &TemplateError{Offset: i, Msg: "unclosed placeholder (missing " + closeDelim + ")"}
			}
			raw := s[i+len(openDelim) : i+len(openDelim)+rel]
			name := strings.Trim(raw, " \t")
			if err := validatePlaceholderName(name); err != nil {
				return nil, &TemplateError{Offset: i, Msg: err.Error()}
			}
			flush()
			segs = append(segs, Segment{Name: name})
			i += len(openDelim) + rel + len(closeDelim)
			continue
		}
		if strings.HasPrefix(s[i:], closeDelim) {
			return nil, &TemplateError{Offset: i, Msg: "unexpected closing braces " + closeDelim}
		}
		lit.WriteByte(s[i])
		i++
	}
	flush()
	return segs, nil
}

// Render fills segs from slots. Every placeholder must resolve to a non-empty
// value; a missing key or an empty value fails the render. Extra slots are
// ignored.
func Render(segs []Segment, slots map[string]string) (string, error) {
	var b strings.Builder
	for i, seg := range segs {
		if seg.Name == "" {
			b.WriteString(seg.Text)
			continue
		}
		v, ok := slots[seg.Name]
		if !ok || v == "" {
			return "", fmt.Errorf("%w: %q (segment %d)", ErrUnresolvedSlot, seg.Name, i)
		}
		b.WriteString(v)
	}
	return b.String(), nil
}

// RenderString parses tmpl and renders it against slots.
func RenderString(tmpl string, slots map[string]string) (string, error) {
	segs, err := ParseTemplate(tmpl)
	if err != nil {
		return "", err
	}
	return Render(segs, slots)
}

// ValidateTemplate reports whether s is a syntactically valid placeholder-only
// template.
func ValidateTemplate(s string) error {
	_, err := ParseTemplate(s)
	return err
}

// PlaceholderNames returns the placeholder names used in tmpl, unique and in
// order of first appearance. It returns nil if tmpl does not parse.
func PlaceholderNames(tmpl string) []string {
	segs, err := ParseTemplate(tmpl)
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var names []string
	for _, seg := range segs {
		if seg.Name == "" || seen[seg.Name] {
			continue
		}
		seen[seg.Name] = true
		names = append(names, seg.Name)
	}
	return names
}

// validatePlaceholderName enforces the dotted-identifier grammar.
func validatePlaceholderName(name string) error {
	if name == "" {
		return errors.New("empty placeholder name")
	}
	for _, part := range strings.Split(name, ".") {
		if part == "" {
			return fmt.Errorf("invalid placeholder name %q: empty dotted component", name)
		}
		if !isIdentStart(part[0]) {
			return fmt.Errorf("invalid placeholder name %q: must start with a letter or underscore", name)
		}
		for i := 1; i < len(part); i++ {
			if !isIdentPart(part[i]) {
				return fmt.Errorf("invalid placeholder name %q: only letters, digits, underscores and dots are allowed", name)
			}
		}
	}
	return nil
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
