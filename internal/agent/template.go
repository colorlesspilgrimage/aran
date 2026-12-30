package agent

import (
	"errors"
	"fmt"
	"strings"
)

// Segment is one piece of a parsed template: either literal text or a
// placeholder reference. Templates support only literal text and placeholders;
// there is no logic, no operators and no control flow.
type Segment struct {
	// Literal is the literal text when IsSlot is false.
	Literal string
	// Name is the placeholder name (possibly dotted, e.g. "creditor.name")
	// when IsSlot is true.
	Name string
	// IsSlot reports whether this segment is a placeholder.
	IsSlot bool
}

const (
	tmplOpen  = "{{"
	tmplClose = "}}"
)

// ParseTemplate splits s into literal and placeholder segments using the
// "{{name}}" syntax. Names may be dotted (a.b.c). It rejects unclosed
// placeholders, empty names, whitespace inside placeholders and characters
// that look like operators. Single braces are treated as literal text.
func ParseTemplate(s string) ([]Segment, error) {
	var segs []Segment
	for len(s) > 0 {
		i := strings.Index(s, tmplOpen)
		if i < 0 {
			if s != "" {
				segs = append(segs, Segment{Literal: s})
			}
			break
		}
		if i > 0 {
			segs = append(segs, Segment{Literal: s[:i]})
		}
		rest := s[i+len(tmplOpen):]
		j := strings.Index(rest, tmplClose)
		if j < 0 {
			return nil, fmt.Errorf("template: unclosed placeholder starting at %q", shortSnippet(s[i:]))
		}
		name := rest[:j]
		if err := validateSlotName(name); err != nil {
			return nil, err
		}
		segs = append(segs, Segment{Name: name, IsSlot: true})
		s = rest[j+len(tmplClose):]
	}
	return segs, nil
}

func shortSnippet(s string) string {
	const max = 24
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func validateSlotName(name string) error {
	if name == "" {
		return errors.New("template: empty placeholder name")
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			return fmt.Errorf("template: placeholder %q contains whitespace", name)
		}
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == ':', c == '.':
			// allowed
		default:
			return fmt.Errorf("template: placeholder %q contains invalid character %q", name, c)
		}
	}
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return fmt.Errorf("template: placeholder %q has an empty name segment", name)
	}
	for _, part := range strings.Split(name, ".") {
		if part == "" {
			return fmt.Errorf("template: placeholder %q has an empty name segment", name)
		}
	}
	return nil
}

// Render renders parsed segments using slots. Every placeholder must resolve;
// a missing key (even in a map with nil or absent entries) fails the render.
func Render(segs []Segment, slots map[string]string) (string, error) {
	var b strings.Builder
	for _, seg := range segs {
		if !seg.IsSlot {
			b.WriteString(seg.Literal)
			continue
		}
		val, ok := slots[seg.Name]
		if !ok {
			return "", fmt.Errorf("template: unresolved placeholder %q", seg.Name)
		}
		b.WriteString(val)
	}
	return b.String(), nil
}

// ValidateTemplate reports whether s is a well-formed template.
func ValidateTemplate(s string) error {
	_, err := ParseTemplate(s)
	return err
}

// RenderString parses and renders tmpl in one step.
func RenderString(tmpl string, slots map[string]string) (string, error) {
	segs, err := ParseTemplate(tmpl)
	if err != nil {
		return "", err
	}
	return Render(segs, slots)
}
