package legal

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseTemplateOK(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []Segment
	}{
		{"empty", "", nil},
		{"plain", "plain text", []Segment{{Text: "plain text"}}},
		{"single", "Hello {{name}}!", []Segment{{Text: "Hello "}, {Name: "name"}, {Text: "!"}}},
		{"dotted", "{{a.b.c}}", []Segment{{Name: "a.b.c"}}},
		{"trimmed", "{{ name }}", []Segment{{Name: "name"}}},
		{"trimmed tabs", "{{\tname\t}}", []Segment{{Name: "name"}}},
		{"adjacent", "{{a}}{{b}}", []Segment{{Name: "a"}, {Name: "b"}}},
		{"single braces literal", "a { b } c", []Segment{{Text: "a { b } c"}}},
		{"leading text", "x {{a}}", []Segment{{Text: "x "}, {Name: "a"}}},
		{"trailing text", "{{a}} y", []Segment{{Name: "a"}, {Text: " y"}}},
		{"underscore and digits", "{{amount_outstanding}} {{a.b2}}", []Segment{{Name: "amount_outstanding"}, {Text: " "}, {Name: "a.b2"}}},
		{"leading underscore", "{{_x}}", []Segment{{Name: "_x"}}},
		{"multiline", "one\n{{a}}\ntwo", []Segment{{Text: "one\n"}, {Name: "a"}, {Text: "\ntwo"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTemplate(tc.in)
			if err != nil {
				t.Fatalf("ParseTemplate(%q): %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseTemplate(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseTemplateErrors(t *testing.T) {
	cases := map[string]string{
		"unclosed":            "{{",
		"unclosed with name":  "hello {{name",
		"unclosed last":       "{{a}} {{b",
		"empty name":          "{{}}",
		"space name":          "{{ }}",
		"tab name":            "{{\t}}",
		"space inside":        "{{a b}}",
		"trim then operator":  "{{ a + b }}",
		"plus":                "{{a+b}}",
		"ternary":             "{{a?b:c}}",
		"semicolon":           "{{a;b}}",
		"pipe":                "{{a|b}}",
		"trailing dot":        "{{a.b.}}",
		"leading dot":         "{{.a}}",
		"double dot":          "{{a..b}}",
		"digit start":         "{{1a}}",
		"hyphen":              "{{a-b}}",
		"newline inside":      "{{a\nb}}",
		"stray close":         "}}",
		"stray close in text": "text }} more",
		"narration dbl brace": "{{a{{b}}",
		"triple open":         "{{{a}}",
		"non ascii":           "{{é}}",
		"colon":               "{{evidence:ev_1}}",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			segs, err := ParseTemplate(in)
			if err == nil {
				t.Fatalf("ParseTemplate(%q) = %#v, want error", in, segs)
			}
			var terr *TemplateError
			if !errors.As(err, &terr) {
				t.Fatalf("want *TemplateError, got %T: %v", err, err)
			}
			if err := ValidateTemplate(in); err == nil {
				t.Fatalf("ValidateTemplate(%q) should fail", in)
			}
		})
	}
}

func TestRender(t *testing.T) {
	segs, err := ParseTemplate("Dear {{debtor.name}}, invoice {{invoice.number}} shows {{amount_outstanding}} due {{due_date}}.")
	if err != nil {
		t.Fatal(err)
	}
	slots := map[string]string{
		"debtor.name":        "Acme Ltd",
		"invoice.number":     "INV-42",
		"amount_outstanding": "$1,250.00",
		"due_date":           "2027-01-15",
	}
	got, err := Render(segs, slots)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	want := "Dear Acme Ltd, invoice INV-42 shows $1,250.00 due 2027-01-15."
	if got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

func TestRenderUnresolvedSlot(t *testing.T) {
	segs, err := ParseTemplate("Hi {{creditor.name}}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(segs, nil); !errors.Is(err, ErrUnresolvedSlot) {
		t.Fatalf("want ErrUnresolvedSlot for nil slots, got %v", err)
	}
	if _, err := Render(segs, map[string]string{}); !errors.Is(err, ErrUnresolvedSlot) {
		t.Fatalf("want ErrUnresolvedSlot for missing slot, got %v", err)
	}
	if _, err := Render(segs, map[string]string{"creditor.name": ""}); !errors.Is(err, ErrUnresolvedSlot) {
		t.Fatalf("want ErrUnresolvedSlot for empty value, got %v", err)
	}
}

func TestRenderIgnoresExtraSlots(t *testing.T) {
	segs, err := ParseTemplate("{{a}}")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render(segs, map[string]string{"a": "x", "unused": "y"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got != "x" {
		t.Fatalf("got %q", got)
	}
}

func TestRenderTextOnlyAndEmpty(t *testing.T) {
	segs, err := ParseTemplate("no slots here")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Render(segs, nil)
	if err != nil || got != "no slots here" {
		t.Fatalf("Render = %q, %v", got, err)
	}

	segs, err = ParseTemplate("")
	if err != nil {
		t.Fatal(err)
	}
	got, err = Render(segs, nil)
	if err != nil || got != "" {
		t.Fatalf("empty render = %q, %v", got, err)
	}
}

func TestRenderString(t *testing.T) {
	got, err := RenderString("{{a}} and {{b.c}}", map[string]string{"a": "one", "b.c": "two"})
	if err != nil {
		t.Fatalf("RenderString: %v", err)
	}
	if got != "one and two" {
		t.Fatalf("got %q", got)
	}

	if _, err := RenderString("{{a}}", map[string]string{}); !errors.Is(err, ErrUnresolvedSlot) {
		t.Fatalf("want ErrUnresolvedSlot, got %v", err)
	}

	_, err = RenderString("{{a", nil)
	var terr *TemplateError
	if !errors.As(err, &terr) {
		t.Fatalf("want *TemplateError for malformed template, got %T: %v", err, err)
	}
}

func TestValidateTemplate(t *testing.T) {
	if err := ValidateTemplate("ok {{name}}"); err != nil {
		t.Fatalf("valid template rejected: %v", err)
	}
	if err := ValidateTemplate(""); err != nil {
		t.Fatalf("empty template should be syntactically valid: %v", err)
	}
	for _, bad := range []string{"{{", "{{}}", "{{a b}}", "{{a+b}}", "{{a..b}}", "x }}"} {
		var terr *TemplateError
		if err := ValidateTemplate(bad); !errors.As(err, &terr) {
			t.Fatalf("ValidateTemplate(%q) = %v, want *TemplateError", bad, err)
		}
	}
}

func TestPlaceholderNames(t *testing.T) {
	got := PlaceholderNames("{{a}} {{b.c}} {{a}} {{b.c}} {{d}}")
	want := []string{"a", "b.c", "d"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PlaceholderNames = %v, want %v", got, want)
	}
	if names := PlaceholderNames("no placeholders"); len(names) != 0 {
		t.Fatalf("want no names, got %v", names)
	}
	if names := PlaceholderNames("{{bad name}}"); names != nil {
		t.Fatalf("want nil for malformed template, got %v", names)
	}
}

// templateAllowlist is the documented US pack placeholder allowlist; see
// packs/us/README.md.
var templateAllowlist = map[string]bool{
	"creditor.name":      true,
	"creditor.address":   true,
	"debtor.name":        true,
	"debtor.address":     true,
	"invoice.number":     true,
	"invoice.date":       true,
	"amount_outstanding": true,
	"due_date":           true,
	"today":              true,
	"disclaimer":         true,
}

func TestShippedTemplates(t *testing.T) {
	pack := shippedPack(t)
	dir := filepath.Join("..", "..", "packs", "us", "templates")

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	present := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			present[e.Name()] = true
		}
	}

	// Every ladder template has a file in packs/us/templates.
	for _, step := range pack.EscalationLadder {
		rel, ok := strings.CutPrefix(step.Template, "us/")
		if !ok {
			t.Fatalf("ladder template %q is not under the us/ namespace", step.Template)
		}
		file := rel + ".md"
		if !present[file] {
			t.Fatalf("ladder step level %d references %q but %s is missing", step.Level, step.Template, filepath.Join("packs/us/templates", file))
		}
	}

	wantFiles := []string{"demand_letter.md", "pre_action.md", "small_claims_packet.md"}
	for _, name := range wantFiles {
		if !present[name] {
			t.Fatalf("missing shipped template %s", name)
		}
	}

	for _, name := range wantFiles {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			tmpl := string(raw)

			if err := ValidateTemplate(tmpl); err != nil {
				t.Fatalf("ValidateTemplate: %v", err)
			}
			segs, err := ParseTemplate(tmpl)
			if err != nil {
				t.Fatalf("ParseTemplate: %v", err)
			}
			names := PlaceholderNames(tmpl)
			if len(names) == 0 {
				t.Fatal("template has no placeholders")
			}
			for _, n := range names {
				if !templateAllowlist[n] {
					t.Fatalf("placeholder %q is not in the documented allowlist", n)
				}
			}

			// Ends with the disclaimer placeholder on its own line.
			lines := strings.Split(strings.TrimRight(tmpl, "\n"), "\n")
			last := lines[len(lines)-1]
			if last != "{{disclaimer}}" {
				t.Fatalf("last line = %q, want {{disclaimer}} on its own line", last)
			}

			// No banned phrase from the shipped pack appears in the template.
			lower := strings.ToLower(tmpl)
			for _, phrase := range pack.BannedPhrases {
				if strings.Contains(lower, strings.ToLower(phrase)) {
					t.Fatalf("template contains banned phrase %q", phrase)
				}
			}

			// No statute or case-law citations in the generic letter template.
			for _, forbidden := range []string{"§", "statute", "u.s.c", "usc ", "case law"} {
				if strings.Contains(lower, forbidden) {
					t.Fatalf("template contains forbidden legal citation marker %q", forbidden)
				}
			}

			// Renders to completion with a full slot map and no leftover braces.
			slots := map[string]string{
				"creditor.name":      "Example Creditor LLC",
				"creditor.address":   "1 Example Street, Example City",
				"debtor.name":        "Example Debtor",
				"debtor.address":     "2 Sample Road, Sample Town",
				"invoice.number":     "INV-1001",
				"invoice.date":       "2026-11-01",
				"amount_outstanding": "$1,200.00",
				"due_date":           "2026-12-01",
				"today":              "2027-01-05",
				"disclaimer":         "Not legal advice — review with an attorney before sending.",
			}
			out, err := Render(segs, slots)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if strings.Contains(out, "{{") || strings.Contains(out, "}}") {
				t.Fatalf("rendered output still contains braces:\n%s", out)
			}
			if !strings.HasSuffix(strings.TrimRight(out, "\n"), slots["disclaimer"]) {
				t.Fatalf("rendered output does not end with the disclaimer:\n%s", out)
			}
			if !strings.Contains(out, slots["creditor.name"]) || !strings.Contains(out, slots["amount_outstanding"]) {
				t.Fatalf("rendered output is missing slot values:\n%s", out)
			}
		})
	}
}
