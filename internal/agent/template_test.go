package agent

import (
	"strings"
	"testing"
)

func TestParseAndRenderNestedKeys(t *testing.T) {
	tmpl := "Hi {{creditor.name}}, invoice {{invoice.number}} is due {{invoice.due_date}}."
	segs, err := ParseTemplate(tmpl)
	if err != nil {
		t.Fatalf("ParseTemplate: %v", err)
	}
	if len(segs) != 7 {
		t.Fatalf("got %d segments, want 7: %+v", len(segs), segs)
	}
	wantSlots := []string{"creditor.name", "invoice.number", "invoice.due_date"}
	var gotSlots []string
	for _, s := range segs {
		if s.IsSlot {
			gotSlots = append(gotSlots, s.Name)
		}
	}
	if strings.Join(gotSlots, ",") != strings.Join(wantSlots, ",") {
		t.Fatalf("slots = %v, want %v", gotSlots, wantSlots)
	}
	slots := map[string]string{
		"creditor.name":    "Acme Supply Co",
		"invoice.number":   "INV-1042",
		"invoice.due_date": "2026-03-15",
	}
	got, err := Render(segs, slots)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	want := "Hi Acme Supply Co, invoice INV-1042 is due 2026-03-15."
	if got != want {
		t.Fatalf("Render = %q, want %q", got, want)
	}
}

func TestRenderUnresolvedSlotFails(t *testing.T) {
	segs, err := ParseTemplate("Hello {{creditor.name}}")
	if err != nil {
		t.Fatalf("ParseTemplate: %v", err)
	}
	if _, err := Render(segs, map[string]string{}); err == nil {
		t.Fatal("Render with missing slot succeeded, want error")
	}
	if _, err := Render(segs, nil); err == nil {
		t.Fatal("Render with nil slots succeeded, want error")
	}
	if _, err := RenderString("Hello {{creditor}}", map[string]string{"creditor.name": "x"}); err == nil {
		t.Fatal("RenderString with missing slot succeeded, want error")
	}
	// A present but empty value resolves.
	got, err := RenderString("Hi {{name}}", map[string]string{"name": ""})
	if err != nil || got != "Hi " {
		t.Fatalf("RenderString empty value = %q, %v; want %q, nil", got, err, "Hi ")
	}
}

func TestRenderStringSuccess(t *testing.T) {
	got, err := RenderString("{{a.b.c}} owes {{amount}}", map[string]string{
		"a.b.c":  "Debtor",
		"amount": "$500.00",
	})
	if err != nil {
		t.Fatalf("RenderString: %v", err)
	}
	if got != "Debtor owes $500.00" {
		t.Fatalf("RenderString = %q", got)
	}
}

func TestMalformedTemplates(t *testing.T) {
	bad := []string{
		"{{",
		"Hello {{",
		"{{}}",
		"{{ }}",
		"{{ a }}",
		"{{a + b}}",
		"{{a b}}",
		"{{a..b}}",
		"{{.a}}",
		"{{a.}}",
		"{{a!}}",
		"{{a/b}}",
		"{{a=b}}",
		"{{a{{b}}",
	}
	for _, tmpl := range bad {
		t.Run(tmpl, func(t *testing.T) {
			if _, err := ParseTemplate(tmpl); err == nil {
				t.Errorf("ParseTemplate(%q) succeeded, want error", tmpl)
			}
			if err := ValidateTemplate(tmpl); err == nil {
				t.Errorf("ValidateTemplate(%q) succeeded, want error", tmpl)
			}
			if _, err := RenderString(tmpl, map[string]string{}); err == nil {
				t.Errorf("RenderString(%q) succeeded, want error", tmpl)
			}
		})
	}
}

func TestLiteralBraces(t *testing.T) {
	const tmpl = "Use {braces} literally, not { like a slot }."
	segs, err := ParseTemplate(tmpl)
	if err != nil {
		t.Fatalf("ParseTemplate: %v", err)
	}
	if len(segs) != 1 || segs[0].IsSlot || segs[0].Literal != tmpl {
		t.Fatalf("segments = %+v, want one literal", segs)
	}
	got, err := RenderString(tmpl, nil)
	if err != nil || got != tmpl {
		t.Fatalf("RenderString = %q, %v; want %q, nil", got, err, tmpl)
	}

	mixed := "A {not} {{name}} B"
	got, err = RenderString(mixed, map[string]string{"name": "value"})
	if err != nil {
		t.Fatalf("RenderString mixed: %v", err)
	}
	if got != "A {not} value B" {
		t.Fatalf("RenderString mixed = %q", got)
	}
}

func TestValidateTemplateValid(t *testing.T) {
	for _, tmpl := range []string{"", "plain text", "Hi {{name}}", "{{a.b.c}}", "{{evidence:42}}"} {
		if err := ValidateTemplate(tmpl); err != nil {
			t.Errorf("ValidateTemplate(%q) = %v, want nil", tmpl, err)
		}
	}
}

func TestParseTemplateEmpty(t *testing.T) {
	segs, err := ParseTemplate("")
	if err != nil {
		t.Fatalf("ParseTemplate(\"\") = %v", err)
	}
	if len(segs) != 0 {
		t.Fatalf("segments = %+v, want none", segs)
	}
	got, err := Render(segs, nil)
	if err != nil || got != "" {
		t.Fatalf("Render empty = %q, %v", got, err)
	}
}
