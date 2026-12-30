package docgen

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

var testNow = time.Date(2026, 3, 10, 15, 30, 0, 0, time.UTC)

type docFixture struct {
	t        *testing.T
	ctx      context.Context
	repo     *store.Org
	gen      *Generator
	pack     *legal.Pack
	packDir  string
	outDir   string
	now      time.Time
	debtor   types.Debtor
	invoice  types.Invoice
	kase     types.Case
	approval types.Approval
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o644)
	})
	if err != nil {
		t.Fatalf("copyTree(%s): %v", src, err)
	}
}

// shippedPackCopy copies ../../packs/us into a fresh temp dir so tests never
// depend on the repository layout at runtime.
func shippedPackCopy(t *testing.T) (string, *legal.Pack) {
	t.Helper()
	src := filepath.Join("..", "..", "packs", "us")
	dir := filepath.Join(t.TempDir(), "us")
	copyTree(t, src, dir)
	p, err := legal.LoadFile(filepath.Join(dir, "pack.yaml"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	return dir, p
}

func newDocFixture(t *testing.T) *docFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	dbDir := t.TempDir()
	ctrl, err := store.OpenControl(ctx, filepath.Join(dbDir, "control.sqlite"))
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	clock := func() time.Time { return testNow }
	ctrl.SetClock(clock)
	u, err := ctrl.CreateUser(ctx, "owner@example.com", "Owner")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	org, err := ctrl.CreateOrg(ctx, "Acme", u.ID)
	if err != nil {
		t.Fatalf("CreateOrg: %v", err)
	}
	repo, err := ctrl.OpenOrg(ctx, org.ID)
	if err != nil {
		t.Fatalf("OpenOrg: %v", err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	repo.SetClock(clock)

	if err := repo.SetSetting(ctx, "org_name", "Acme Supply LLC"); err != nil {
		t.Fatalf("SetSetting org_name: %v", err)
	}
	if err := repo.SetSetting(ctx, "creditor_address", "100 Market St, Springfield, IL 62701"); err != nil {
		t.Fatalf("SetSetting creditor_address: %v", err)
	}

	debtor, err := repo.CreateDebtor(ctx, types.Debtor{
		Kind:      types.DebtorConsumer,
		Name:      "Dana Debtor",
		LegalName: "Dana Debtor",
	})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	if _, err := repo.CreateContact(ctx, types.DebtorContact{
		DebtorID:  debtor.ID,
		Kind:      types.ContactAddress,
		Value:     "500 Congress Ave, Austin, TX 78701",
		IsPrimary: true,
	}); err != nil {
		t.Fatalf("CreateContact address: %v", err)
	}
	if _, err := repo.CreateContact(ctx, types.DebtorContact{
		DebtorID:  debtor.ID,
		Kind:      types.ContactEmail,
		Value:     "dana@example.com",
		IsPrimary: true,
	}); err != nil {
		t.Fatalf("CreateContact email: %v", err)
	}

	inv, err := repo.CreateInvoice(ctx, types.Invoice{
		Number:      "INV-2026-0042",
		DebtorID:    debtor.ID,
		AmountCents: 123456,
		IssueDate:   "2026-01-15",
		DueDate:     "2026-02-14",
		Description: "Widgets",
	})
	if err != nil {
		t.Fatalf("CreateInvoice: %v", err)
	}
	kase, err := repo.CreateCase(ctx, types.Case{
		InvoiceID: inv.ID,
		DebtorID:  debtor.ID,
		State:     types.StateOpen,
	})
	if err != nil {
		t.Fatalf("CreateCase: %v", err)
	}
	approval, err := repo.CreateApproval(ctx, types.Approval{
		CaseID:         kase.ID,
		Kind:           "legal_doc_send",
		State:          "approved",
		Recommendation: "send demand letter",
		Payload:        json.RawMessage(`{"kind":"demand_letter"}`),
	})
	if err != nil {
		t.Fatalf("CreateApproval: %v", err)
	}

	packDir, pack := shippedPackCopy(t)
	outDir := t.TempDir()
	gen := New(Config{Repo: repo, Pack: pack, PackDir: packDir, OutDir: outDir, Now: clock})
	return &docFixture{
		t: t, ctx: ctx, repo: repo, gen: gen, pack: pack,
		packDir: packDir, outDir: outDir, now: testNow,
		debtor: debtor, invoice: inv, kase: kase, approval: approval,
	}
}

func TestGenerateAllKinds(t *testing.T) {
	f := newDocFixture(t)
	for i, kind := range f.gen.Kinds() {
		doc, err := f.gen.Generate(f.ctx, f.kase.ID, kind, f.approval.ID, "human:owner")
		if err != nil {
			t.Fatalf("Generate(%s): %v", kind, err)
		}
		if !strings.HasPrefix(string(doc.ID), "doc_") {
			t.Fatalf("kind %s: id = %q, want doc_ prefix", kind, doc.ID)
		}
		if doc.CaseID != f.kase.ID || doc.Kind != kind || doc.TemplateID != kind {
			t.Fatalf("kind %s: doc row = %+v", kind, doc)
		}
		if doc.PackID != f.pack.ID {
			t.Fatalf("kind %s: pack id = %q, want %q", kind, doc.PackID, f.pack.ID)
		}
		if doc.ApprovalID != f.approval.ID {
			t.Fatalf("kind %s: approval id = %q, want %q", kind, doc.ApprovalID, f.approval.ID)
		}
		if !doc.CreatedAt.Equal(f.now) {
			t.Fatalf("kind %s: created_at = %v, want %v", kind, doc.CreatedAt, f.now)
		}
		if !filepath.IsAbs(doc.RenderedPath) {
			t.Fatalf("kind %s: rendered path %q is not absolute", kind, doc.RenderedPath)
		}
		wantName := kind + "_" + itoa64(f.now.Unix()) + ".md"
		if filepath.Base(doc.RenderedPath) != wantName {
			t.Fatalf("kind %s: filename = %q, want %q", kind, filepath.Base(doc.RenderedPath), wantName)
		}
		if dir := filepath.Dir(doc.RenderedPath); dir != filepath.Join(mustAbs(t, f.outDir), string(f.kase.ID)) {
			t.Fatalf("kind %s: rendered dir = %q", kind, dir)
		}

		raw, err := os.ReadFile(doc.RenderedPath)
		if err != nil {
			t.Fatalf("kind %s: ReadFile: %v", kind, err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != doc.SHA256 {
			t.Fatalf("kind %s: sha256 = %q, file hashes to %q", kind, doc.SHA256, got)
		}
		text := string(raw)
		for _, want := range []string{"Dana Debtor", "$1,234.56", "Acme Supply LLC", "INV-2026-0042", "2026-01-15", "2026-02-14", "2026-03-10", disclaimerText} {
			if !strings.Contains(text, want) {
				t.Fatalf("kind %s: rendered text missing %q:\n%s", kind, want, text)
			}
		}
		if strings.Contains(text, "{{") || strings.Contains(text, "}}") {
			t.Fatalf("kind %s: rendered text still has placeholders:\n%s", kind, text)
		}

		docs, err := f.repo.ListLegalDocs(f.ctx, f.kase.ID)
		if err != nil {
			t.Fatalf("ListLegalDocs: %v", err)
		}
		if len(docs) != i+1 {
			t.Fatalf("kind %s: want %d legal docs, got %d", kind, i+1, len(docs))
		}
		found := false
		for _, row := range docs {
			if row.ID == doc.ID && row.SHA256 == doc.SHA256 && row.RenderedPath == doc.RenderedPath {
				found = true
			}
		}
		if !found {
			t.Fatalf("kind %s: generated row not recorded: %+v", kind, docs)
		}
	}
}

func TestGenerateUnknownKindErrors(t *testing.T) {
	f := newDocFixture(t)
	if _, err := f.gen.Generate(f.ctx, f.kase.ID, "lawsuit", "", "human:owner"); err == nil {
		t.Fatal("want error for unknown kind, got nil")
	}
}

func TestGenerateMissingTemplateErrors(t *testing.T) {
	// A pack directory that is not one of the bundled packs has no embedded
	// fallback, so a missing template is a hard error.
	packDir, pack := shippedPackCopy(t)
	foreign := filepath.Join(t.TempDir(), "zz")
	if err := os.Rename(packDir, foreign); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	packDir = foreign
	if err := os.Remove(filepath.Join(packDir, "templates", "pre_action.md")); err != nil {
		t.Fatalf("Remove template: %v", err)
	}
	f := newDocFixture(t)
	gen := New(Config{Repo: f.repo, Pack: pack, PackDir: packDir, OutDir: t.TempDir(), Now: func() time.Time { return testNow }})
	if _, err := gen.Generate(f.ctx, f.kase.ID, "pre_action", "", "human:owner"); err == nil {
		t.Fatal("want error for missing template, got nil")
	}
	docs, err := f.repo.ListLegalDocs(f.ctx, f.kase.ID)
	if err != nil {
		t.Fatalf("ListLegalDocs: %v", err)
	}
	if len(docs) != 0 {
		t.Fatalf("missing template recorded a legal doc: %+v", docs)
	}
}

func TestGenerateFallsBackToEmbeddedTemplate(t *testing.T) {
	packDir, pack := shippedPackCopy(t)
	if err := os.Remove(filepath.Join(packDir, "templates", "pre_action.md")); err != nil {
		t.Fatalf("Remove template: %v", err)
	}
	f := newDocFixture(t)
	gen := New(Config{Repo: f.repo, Pack: pack, PackDir: packDir, OutDir: t.TempDir(), Now: func() time.Time { return testNow }})
	doc, err := gen.Generate(f.ctx, f.kase.ID, "pre_action", "", "human:owner")
	if err != nil {
		t.Fatalf("Generate with embedded fallback: %v", err)
	}
	if doc.ID == "" || doc.SHA256 == "" {
		t.Fatalf("embedded fallback doc = %+v", doc)
	}
}

func TestGenerateUnresolvedPlaceholderErrors(t *testing.T) {
	f := newDocFixture(t)
	tmplPath := filepath.Join(f.packDir, "templates", "demand_letter.md")
	if err := os.WriteFile(tmplPath, []byte("Hello {{nobody.knows}}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	_, err := f.gen.Generate(f.ctx, f.kase.ID, "demand_letter", "", "human:owner")
	if err == nil {
		t.Fatal("want unresolved placeholder error, got nil")
	}
	if !errors.Is(err, legal.ErrUnresolvedSlot) {
		t.Fatalf("want ErrUnresolvedSlot, got %v", err)
	}
}

func TestGenerateMissingAddressUsesMarker(t *testing.T) {
	f := newDocFixture(t)
	debtor, err := f.repo.CreateDebtor(f.ctx, types.Debtor{Kind: types.DebtorBusiness, Name: "No Address LLC"})
	if err != nil {
		t.Fatalf("CreateDebtor: %v", err)
	}
	inv, err := f.repo.CreateInvoice(f.ctx, types.Invoice{
		Number: "INV-9", DebtorID: debtor.ID, AmountCents: 500, IssueDate: "2026-01-15", DueDate: "2026-02-14",
	})
	if err != nil {
		t.Fatalf("CreateInvoice: %v", err)
	}
	kase, err := f.repo.CreateCase(f.ctx, types.Case{InvoiceID: inv.ID, DebtorID: debtor.ID})
	if err != nil {
		t.Fatalf("CreateCase: %v", err)
	}
	doc, err := f.gen.Generate(f.ctx, kase.ID, "demand_letter", "", "human:owner")
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	raw, err := os.ReadFile(doc.RenderedPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), notOnFile) {
		t.Fatalf("rendered document missing %q marker:\n%s", notOnFile, raw)
	}
	if !strings.Contains(string(raw), "No Address LLC") || !strings.Contains(string(raw), "$5.00") {
		t.Fatalf("rendered document missing debtor or amount:\n%s", raw)
	}
}

func TestBundle(t *testing.T) {
	f := newDocFixture(t)
	if _, err := f.repo.RecordTransition(f.ctx, types.CaseTransition{
		CaseID: f.kase.ID,
		From:   types.StateOpen,
		To:     types.StatePastDue,
		Event:  types.EvDueDatePassed,
		Actor:  "system",
		Reason: "due date passed",
		At:     testNow,
	}); err != nil {
		t.Fatalf("RecordTransition: %v", err)
	}
	if _, err := f.repo.CreateMessage(f.ctx, types.Message{
		CaseID:    f.kase.ID,
		Direction: "outbound",
		Channel:   "email",
		Subject:   "Payment reminder",
		BodyText:  "Please pay invoice INV-2026-0042.",
		BodyHTML:  "<p>Please pay invoice INV-2026-0042.</p>",
		Status:    "sent",
		At:        testNow,
	}); err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	doc, err := f.gen.Generate(f.ctx, f.kase.ID, "demand_letter", f.approval.ID, "human:owner")
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	bun, err := f.gen.Bundle(f.ctx, f.kase.ID)
	if err != nil {
		t.Fatalf("Bundle: %v", err)
	}
	if !strings.HasPrefix(string(bun.ID), "bun_") {
		t.Fatalf("bundle id = %q, want bun_ prefix", bun.ID)
	}
	if bun.CaseID != f.kase.ID {
		t.Fatalf("bundle case = %q, want %q", bun.CaseID, f.kase.ID)
	}
	if !bun.CreatedAt.Equal(testNow) {
		t.Fatalf("bundle created_at = %v, want %v", bun.CreatedAt, testNow)
	}
	if !filepath.IsAbs(bun.Path) {
		t.Fatalf("bundle path %q is not absolute", bun.Path)
	}
	if got, want := filepath.Dir(bun.Path), filepath.Join(mustAbs(t, f.outDir), string(f.kase.ID)); got != want {
		t.Fatalf("bundle dir = %q, want %q", got, want)
	}
	if got, want := filepath.Base(bun.Path), "bundle_"+itoa64(testNow.Unix())+".zip"; got != want {
		t.Fatalf("bundle filename = %q, want %q", got, want)
	}
	raw, err := os.ReadFile(bun.Path)
	if err != nil {
		t.Fatalf("ReadFile(bundle): %v", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != bun.SHA256 {
		t.Fatalf("bundle sha256 = %q, file hashes to %q", bun.SHA256, got)
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	var names []string
	files := map[string][]byte{}
	for _, zf := range zr.File {
		names = append(names, zf.Name)
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open zip entry %s: %v", zf.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %s: %v", zf.Name, err)
		}
		files[zf.Name] = b
	}
	wantNames := []string{
		"case.json",
		"transitions.json",
		"messages.json",
		"approvals.json",
		"legal_docs.json",
		"audit.json",
		"legal_docs/" + filepath.Base(doc.RenderedPath),
	}
	if len(names) != len(wantNames) {
		t.Fatalf("zip entries = %v, want %v", names, wantNames)
	}
	for i, want := range wantNames {
		if names[i] != want {
			t.Fatalf("zip entry %d = %q, want %q (all: %v)", i, names[i], want, names)
		}
	}

	var caseRec bundleCaseRecord
	if err := json.Unmarshal(files["case.json"], &caseRec); err != nil {
		t.Fatalf("unmarshal case.json: %v", err)
	}
	if caseRec.Case.ID != f.kase.ID || caseRec.Invoice.Number != "INV-2026-0042" || caseRec.Debtor.Name != "Dana Debtor" {
		t.Fatalf("case.json = %+v", caseRec)
	}
	var transitions []types.CaseTransition
	if err := json.Unmarshal(files["transitions.json"], &transitions); err != nil {
		t.Fatalf("unmarshal transitions.json: %v", err)
	}
	if len(transitions) != 1 || transitions[0].To != types.StatePastDue {
		t.Fatalf("transitions.json = %+v", transitions)
	}
	var messages []types.Message
	if err := json.Unmarshal(files["messages.json"], &messages); err != nil {
		t.Fatalf("unmarshal messages.json: %v", err)
	}
	if len(messages) != 1 || !strings.Contains(messages[0].BodyText, "Please pay invoice") || messages[0].BodyHTML == "" {
		t.Fatalf("messages.json = %+v", messages)
	}
	var approvals []types.Approval
	if err := json.Unmarshal(files["approvals.json"], &approvals); err != nil {
		t.Fatalf("unmarshal approvals.json: %v", err)
	}
	if len(approvals) != 1 || approvals[0].ID != f.approval.ID {
		t.Fatalf("approvals.json = %+v", approvals)
	}
	var docs []types.LegalDoc
	if err := json.Unmarshal(files["legal_docs.json"], &docs); err != nil {
		t.Fatalf("unmarshal legal_docs.json: %v", err)
	}
	if len(docs) != 1 || docs[0].ID != doc.ID {
		t.Fatalf("legal_docs.json = %+v", docs)
	}
	var auditEvents []map[string]any
	if err := json.Unmarshal(files["audit.json"], &auditEvents); err != nil {
		t.Fatalf("unmarshal audit.json: %v", err)
	}
	if len(auditEvents) == 0 {
		t.Fatal("audit.json is empty")
	}
	docCopy, ok := files["legal_docs/"+filepath.Base(doc.RenderedPath)]
	if !ok {
		t.Fatal("rendered legal document copy missing from bundle")
	}
	renderedRaw, err := os.ReadFile(doc.RenderedPath)
	if err != nil {
		t.Fatalf("ReadFile(rendered): %v", err)
	}
	if !bytes.Equal(docCopy, renderedRaw) {
		t.Fatal("rendered legal document copy differs from source")
	}

	buns, err := f.repo.ListBundles(f.ctx, f.kase.ID)
	if err != nil {
		t.Fatalf("ListBundles: %v", err)
	}
	if len(buns) != 1 || buns[0].ID != bun.ID || buns[0].SHA256 != bun.SHA256 || buns[0].Path != bun.Path {
		t.Fatalf("ListBundles = %+v", buns)
	}
}

func TestLimitationDeadline(t *testing.T) {
	f := newDocFixture(t)
	f.gen.cfg.Pack = &legal.Pack{
		ID: "test",
		States: map[string]legal.StateRules{
			"TX": {LimitationYears: legal.LimitationYears{Written: 4, AccountStated: 3, Oral: 2}},
			"CA": {LimitationYears: legal.LimitationYears{AccountStated: 4, Oral: 2}},
			"NY": {LimitationYears: legal.LimitationYears{Oral: 3}},
			"ZZ": {LimitationYears: legal.LimitationYears{}},
		},
	}

	mkDebtor := func(name string, addr string) types.Debtor {
		d, err := f.repo.CreateDebtor(f.ctx, types.Debtor{Kind: types.DebtorConsumer, Name: name})
		if err != nil {
			t.Fatalf("CreateDebtor: %v", err)
		}
		if addr != "" {
			if _, err := f.repo.CreateContact(f.ctx, types.DebtorContact{
				DebtorID:  d.ID,
				Kind:      types.ContactAddress,
				Value:     addr,
				IsPrimary: true,
			}); err != nil {
				t.Fatalf("CreateContact: %v", err)
			}
		}
		return d
	}

	txDebtor := mkDebtor("TX Debtor", "500 Congress Ave, Austin, TX 78701")
	inv := types.Invoice{IssueDate: "2026-01-15", CreatedAt: time.Date(2025, 6, 30, 12, 0, 0, 0, time.UTC)}

	got, ok := f.gen.LimitationDeadline(inv, txDebtor)
	if !ok {
		t.Fatal("LimitationDeadline(TX) = false, want true")
	}
	want := time.Date(2030, 1, 15, 23, 59, 59, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("LimitationDeadline(TX) = %v, want %v", got, want)
	}
	if got.Location() != time.UTC {
		t.Fatalf("LimitationDeadline(TX) location = %v, want UTC", got.Location())
	}

	// account_stated fallback when written is unset
	caDebtor := mkDebtor("CA Debtor", "1 Main St, Los Angeles, CA 90001")
	got, ok = f.gen.LimitationDeadline(inv, caDebtor)
	if !ok {
		t.Fatal("LimitationDeadline(CA) = false, want true")
	}
	want = time.Date(2030, 1, 15, 23, 59, 59, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("LimitationDeadline(CA) = %v, want %v", got, want)
	}

	// oral fallback when written and account_stated are unset
	nyDebtor := mkDebtor("NY Debtor", "1 Main St, Albany, NY 12207")
	got, ok = f.gen.LimitationDeadline(inv, nyDebtor)
	if !ok {
		t.Fatal("LimitationDeadline(NY) = false, want true")
	}
	want = time.Date(2029, 1, 15, 23, 59, 59, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("LimitationDeadline(NY) = %v, want %v", got, want)
	}

	// state not in pack
	flDebtor := mkDebtor("FL Debtor", "1 Beach Rd, Miami, FL 33101")
	if got, ok := f.gen.LimitationDeadline(inv, flDebtor); ok {
		t.Fatalf("LimitationDeadline(FL) = %v, true; want false", got)
	}
	// state in pack but no limitation years
	zzDebtor := mkDebtor("ZZ Debtor", "1 Nowhere, ZZ 00000")
	if got, ok := f.gen.LimitationDeadline(inv, zzDebtor); ok {
		t.Fatalf("LimitationDeadline(ZZ) = %v, true; want false", got)
	}
	// no address / no state at all
	noAddr := mkDebtor("No Addr", "")
	if got, ok := f.gen.LimitationDeadline(inv, noAddr); ok {
		t.Fatalf("LimitationDeadline(no state) = %v, true; want false", got)
	}

	// invalid issue date falls back to created_at (UTC civil date)
	badInv := types.Invoice{IssueDate: "not-a-date", CreatedAt: time.Date(2025, 6, 30, 12, 0, 0, 0, time.UTC)}
	got, ok = f.gen.LimitationDeadline(badInv, txDebtor)
	if !ok {
		t.Fatal("LimitationDeadline(invalid issue date) = false, want true")
	}
	want = time.Date(2029, 6, 30, 23, 59, 59, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("LimitationDeadline(invalid issue date) = %v, want %v", got, want)
	}

	// invalid issue date and zero created_at -> false
	if got, ok := f.gen.LimitationDeadline(types.Invoice{IssueDate: "bad"}, txDebtor); ok {
		t.Fatalf("LimitationDeadline(no dates) = %v, true; want false", got)
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("filepath.Abs(%q): %v", p, err)
	}
	return a
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
