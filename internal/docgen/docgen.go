// Package docgen renders legal documents and evidence bundles for a case from
// the jurisdiction pack's templates, and computes limitation deadlines.
package docgen

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/packs"

	"github.com/colorlesspilgrimage/aran/internal/audit"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
)

// ErrNotImplemented is returned by the contract stubs until docgen lands.
var ErrNotImplemented = errors.New("docgen: not implemented")

// notOnFile is the visible marker used for slots that cannot be filled from
// stored data. It is deliberately obvious so a reviewer spots the gap before
// the document is sent.
const notOnFile = "[not on file]"

// disclaimerText is appended to every rendered legal document.
const disclaimerText = "Not legal advice — review with an attorney before sending."

type Config struct {
	Repo    store.FullOrg
	Pack    *legal.Pack
	PackDir string // directory holding pack.yaml and templates/, e.g. "packs/us"
	OutDir  string // root directory for rendered documents and bundles
	Now     func() time.Time
}

type Generator struct{ cfg Config }

func New(cfg Config) *Generator { return &Generator{cfg: cfg} }

func (g *Generator) now() time.Time {
	if g.cfg.Now != nil {
		return g.cfg.Now().UTC()
	}
	return time.Now().UTC()
}

// Generate renders the pack document of the given kind (demand_letter |
// pre_action | small_claims_packet) for the case, writes it under OutDir, and
// records a legal_doc row. It does not send anything.
func (g *Generator) Generate(ctx context.Context, caseID types.ID, kind string, approvalID types.ID, actor string) (types.LegalDoc, error) {
	if !knownKind(kind) {
		return types.LegalDoc{}, fmt.Errorf("docgen: unknown document kind %q", kind)
	}
	if g.cfg.Repo == nil {
		return types.LegalDoc{}, errors.New("docgen: no repository configured")
	}

	c, err := g.cfg.Repo.GetCase(ctx, caseID)
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: load case: %w", err)
	}
	inv, err := g.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: load invoice: %w", err)
	}
	debtorID := c.DebtorID
	if debtorID == "" {
		debtorID = inv.DebtorID
	}
	debtor, err := g.cfg.Repo.GetDebtor(ctx, debtorID)
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: load debtor: %w", err)
	}
	contacts, err := g.cfg.Repo.ListContacts(ctx, debtor.ID)
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: load contacts: %w", err)
	}

	tmplPath := filepath.Join(g.cfg.PackDir, "templates", kind+".md")
	raw, err := os.ReadFile(tmplPath)
	if err != nil {
		// Fall back to the pack templates embedded in the binary so a deployed
		// aran does not need a packs/ directory beside it.
		if emb, eerr := packs.Read(filepath.Base(g.cfg.PackDir), "templates/"+kind+".md"); eerr == nil {
			raw, err = emb, nil
		}
	}
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: read template %s: %w", tmplPath, err)
	}

	now := g.now()
	slots := g.buildSlots(ctx, inv, debtor, contacts, now)
	rendered, err := legal.RenderString(string(raw), slots)
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: render %s: %w", kind, err)
	}

	outDir := filepath.Join(g.cfg.OutDir, string(caseID))
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: create output directory: %w", err)
	}
	name := kind + "_" + strconv.FormatInt(now.Unix(), 10) + ".md"
	outPath := filepath.Join(outDir, name)
	absPath, err := filepath.Abs(outPath)
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: resolve rendered path: %w", err)
	}
	if err := os.WriteFile(absPath, []byte(rendered), 0o644); err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: write rendered document: %w", err)
	}
	sum := sha256.Sum256([]byte(rendered))

	packID := ""
	if g.cfg.Pack != nil {
		packID = g.cfg.Pack.ID
	}
	doc, err := g.cfg.Repo.CreateLegalDoc(ctx, types.LegalDoc{
		ID:           types.NewID("doc"),
		CaseID:       caseID,
		PackID:       packID,
		Kind:         kind,
		TemplateID:   kind,
		RenderedPath: absPath,
		SHA256:       hex.EncodeToString(sum[:]),
		ApprovalID:   approvalID,
		CreatedAt:    now,
	})
	if err != nil {
		return types.LegalDoc{}, fmt.Errorf("docgen: record legal doc: %w", err)
	}
	return doc, nil
}

func knownKind(kind string) bool {
	switch kind {
	case "demand_letter", "pre_action", "small_claims_packet":
		return true
	}
	return false
}

func (g *Generator) buildSlots(ctx context.Context, inv types.Invoice, debtor types.Debtor, contacts []types.DebtorContact, now time.Time) map[string]string {
	creditorName := firstSetting(ctx, g.cfg.Repo, "org_name", "creditor_name")
	if creditorName == "" {
		creditorName = notOnFile
	}
	creditorAddr := firstSetting(ctx, g.cfg.Repo, "creditor_address", "org_address")
	if creditorAddr == "" {
		creditorAddr = notOnFile
	}

	debtorName := strings.TrimSpace(debtor.Name)
	if debtorName == "" {
		debtorName = strings.TrimSpace(debtor.LegalName)
	}
	if debtorName == "" {
		debtorName = notOnFile
	}

	debtorAddr := addressFromContacts(contacts)
	if debtorAddr == "" {
		debtorAddr = notOnFile
	}

	invNumber := strings.TrimSpace(inv.Number)
	if invNumber == "" {
		invNumber = string(inv.ID)
	}
	if invNumber == "" {
		invNumber = notOnFile
	}
	invDate := notOnFile
	if inv.IssueDate.Valid() {
		invDate = string(inv.IssueDate)
	}
	dueDate := notOnFile
	if inv.DueDate.Valid() {
		dueDate = string(inv.DueDate)
	}

	return map[string]string{
		"today":              string(types.DateOf(now)),
		"creditor.name":      creditorName,
		"creditor.address":   creditorAddr,
		"debtor.name":        debtorName,
		"debtor.address":     debtorAddr,
		"invoice.number":     invNumber,
		"invoice.date":       invDate,
		"amount_outstanding": formatMoney(inv.OutstandingCents()),
		"due_date":           dueDate,
		"disclaimer":         disclaimerText,
	}
}

func firstSetting(ctx context.Context, repo store.FullOrg, keys ...string) string {
	if repo == nil {
		return ""
	}
	for _, key := range keys {
		v, err := repo.GetSetting(ctx, key)
		if err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func addressFromContacts(contacts []types.DebtorContact) string {
	var first string
	for _, c := range contacts {
		if c.Kind != types.ContactAddress && c.Kind != types.ContactPostal {
			continue
		}
		v := strings.TrimSpace(c.Value)
		if v == "" {
			continue
		}
		if c.IsPrimary {
			return v
		}
		if first == "" {
			first = v
		}
	}
	return first
}

// formatMoney renders cents as a dollar amount with thousands separators,
// e.g. 123456 -> "$1,234.56".
func formatMoney(cents int64) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	whole := cents / 100
	frac := cents % 100
	ws := strconv.FormatInt(whole, 10)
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

type bundleCaseRecord struct {
	Case    types.Case    `json:"case"`
	Invoice types.Invoice `json:"invoice"`
	Debtor  types.Debtor  `json:"debtor"`
}

type zipEntry struct {
	name string
	data []byte
}

// Bundle zips the case record (invoice, evidence, transitions, messages,
// approvals, documents, audit trail) into OutDir and records an evidence_bundle.
func (g *Generator) Bundle(ctx context.Context, caseID types.ID) (types.EvidenceBundle, error) {
	if g.cfg.Repo == nil {
		return types.EvidenceBundle{}, errors.New("docgen: no repository configured")
	}
	c, err := g.cfg.Repo.GetCase(ctx, caseID)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load case: %w", err)
	}
	inv, err := g.cfg.Repo.GetInvoice(ctx, c.InvoiceID)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load invoice: %w", err)
	}
	debtorID := c.DebtorID
	if debtorID == "" {
		debtorID = inv.DebtorID
	}
	debtor, err := g.cfg.Repo.GetDebtor(ctx, debtorID)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load debtor: %w", err)
	}
	transitions, err := g.cfg.Repo.ListTransitions(ctx, caseID)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load transitions: %w", err)
	}
	messages, err := g.cfg.Repo.ListMessages(ctx, caseID, 1_000_000)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load messages: %w", err)
	}
	approvals, err := g.cfg.Repo.ListApprovals(ctx, types.ApprovalFilter{CaseID: caseID, Limit: 1_000_000})
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load approvals: %w", err)
	}
	docs, err := g.cfg.Repo.ListLegalDocs(ctx, caseID)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: load legal docs: %w", err)
	}
	if transitions == nil {
		transitions = []types.CaseTransition{}
	}
	if messages == nil {
		messages = []types.Message{}
	}
	if approvals == nil {
		approvals = []types.Approval{}
	}
	if docs == nil {
		docs = []types.LegalDoc{}
	}

	var entries []zipEntry
	addJSON := func(name string, v any) error {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		entries = append(entries, zipEntry{name: name, data: append(b, '\n')})
		return nil
	}
	if err := addJSON("case.json", bundleCaseRecord{Case: c, Invoice: inv, Debtor: debtor}); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: marshal case.json: %w", err)
	}
	if err := addJSON("transitions.json", transitions); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: marshal transitions.json: %w", err)
	}
	if err := addJSON("messages.json", messages); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: marshal messages.json: %w", err)
	}
	if err := addJSON("approvals.json", approvals); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: marshal approvals.json: %w", err)
	}
	if err := addJSON("legal_docs.json", docs); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: marshal legal_docs.json: %w", err)
	}
	if auditEvents, aerr := g.cfg.Repo.ListAudit(ctx, 0, 0); aerr == nil {
		if auditEvents == nil {
			auditEvents = []audit.Event{}
		}
		if err := addJSON("audit.json", auditEvents); err != nil {
			return types.EvidenceBundle{}, fmt.Errorf("docgen: marshal audit.json: %w", err)
		}
	}

	// Copies of every legal_doc rendered file that exists, sorted by name for
	// deterministic entry order.
	docNames := make([]string, 0, len(docs))
	docData := make(map[string][]byte, len(docs))
	for _, d := range docs {
		if strings.TrimSpace(d.RenderedPath) == "" {
			continue
		}
		raw, err := os.ReadFile(d.RenderedPath)
		if err != nil {
			continue
		}
		name := "legal_docs/" + filepath.Base(d.RenderedPath)
		if _, dup := docData[name]; dup {
			continue
		}
		docData[name] = raw
		docNames = append(docNames, name)
	}
	sort.Strings(docNames)
	for _, name := range docNames {
		entries = append(entries, zipEntry{name: name, data: docData[name]})
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			return types.EvidenceBundle{}, fmt.Errorf("docgen: add zip entry %s: %w", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			return types.EvidenceBundle{}, fmt.Errorf("docgen: write zip entry %s: %w", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: close zip: %w", err)
	}

	now := g.now()
	outDir := filepath.Join(g.cfg.OutDir, string(caseID))
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: create output directory: %w", err)
	}
	outPath := filepath.Join(outDir, "bundle_"+strconv.FormatInt(now.Unix(), 10)+".zip")
	absPath, err := filepath.Abs(outPath)
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: resolve bundle path: %w", err)
	}
	if err := os.WriteFile(absPath, buf.Bytes(), 0o644); err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: write bundle: %w", err)
	}
	sum := sha256.Sum256(buf.Bytes())

	bun, err := g.cfg.Repo.CreateBundle(ctx, types.EvidenceBundle{
		ID:        types.NewID("bun"),
		CaseID:    caseID,
		Path:      absPath,
		SHA256:    hex.EncodeToString(sum[:]),
		CreatedAt: now,
	})
	if err != nil {
		return types.EvidenceBundle{}, fmt.Errorf("docgen: record evidence bundle: %w", err)
	}
	return bun, nil
}

// LimitationDeadline returns the date after which the claim is time-barred
// under the pack's rules for the debtor's state, if the pack knows the state.
func (g *Generator) LimitationDeadline(inv types.Invoice, debtor types.Debtor) (time.Time, bool) {
	if g == nil || g.cfg.Pack == nil {
		return time.Time{}, false
	}
	state := g.debtorState(debtor)
	if state == "" {
		return time.Time{}, false
	}
	rules, ok := g.cfg.Pack.States[state]
	if !ok {
		return time.Time{}, false
	}
	years := rules.LimitationYears.Written
	if years <= 0 {
		years = rules.LimitationYears.AccountStated
	}
	if years <= 0 {
		years = rules.LimitationYears.Oral
	}
	if years <= 0 {
		return time.Time{}, false
	}

	base := inv.IssueDate.Time()
	if !inv.IssueDate.Valid() {
		if inv.CreatedAt.IsZero() {
			return time.Time{}, false
		}
		base = types.DateOf(inv.CreatedAt).Time()
	}
	end := base.AddDate(years, 0, 0)
	deadline := time.Date(end.Year(), end.Month(), end.Day(), 23, 59, 59, 0, time.UTC)
	return deadline, true
}

// debtorState resolves the debtor's two-letter state code from the state
// carried in an address/postal contact. Types.Debtor has no state column, so a
// US address contact is the authoritative source on file.
func (g *Generator) debtorState(debtor types.Debtor) string {
	if g.cfg.Repo == nil || debtor.ID == "" {
		return ""
	}
	contacts, err := g.cfg.Repo.ListContacts(context.Background(), debtor.ID)
	if err != nil {
		return ""
	}
	// Prefer a primary address contact, then any other address/postal contact.
	var fallback string
	for _, c := range contacts {
		if c.Kind != types.ContactAddress && c.Kind != types.ContactPostal {
			continue
		}
		state := stateFromAddress(c.Value)
		if state == "" {
			continue
		}
		if c.IsPrimary {
			return state
		}
		if fallback == "" {
			fallback = state
		}
	}
	return fallback
}

// stateFromAddress extracts a trailing US state code from an address string,
// e.g. "500 Congress Ave, Austin, TX 78701" -> "TX".
func stateFromAddress(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, ",")
	last := strings.TrimSpace(parts[len(parts)-1])
	toks := strings.Fields(last)
	for i := len(toks) - 1; i >= 0; i-- {
		tok := strings.Trim(toks[i], ".")
		if isZip(tok) {
			continue
		}
		if len(tok) == 2 && isLetters(tok) {
			return strings.ToUpper(tok)
		}
		// The final comma-separated component had no state token; try the
		// previous component ("..., TX, 78701").
		if len(parts) > 1 {
			prev := strings.TrimSpace(parts[len(parts)-2])
			ptoks := strings.Fields(prev)
			if len(ptoks) > 0 {
				t := strings.Trim(ptoks[len(ptoks)-1], ".")
				if len(t) == 2 && isLetters(t) {
					return strings.ToUpper(t)
				}
			}
		}
		break
	}
	return ""
}

func isZip(s string) bool {
	if len(s) == 5 {
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	}
	if len(s) == 10 && s[5] == '-' {
		return isZip(s[:5]) && isZip(s[6:])
	}
	return false
}

func isLetters(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z') && !(c >= 'a' && c <= 'z') {
			return false
		}
	}
	return true
}

// Kinds lists the document kinds a pack provides.
func (g *Generator) Kinds() []string {
	return []string{"demand_letter", "pre_action", "small_claims_packet"}
}
