package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/agent"
	"github.com/colorlesspilgrimage/aran/internal/discovery"
	"github.com/colorlesspilgrimage/aran/internal/docgen"
	"github.com/colorlesspilgrimage/aran/internal/engine"
	"github.com/colorlesspilgrimage/aran/internal/legal"
	"github.com/colorlesspilgrimage/aran/internal/mail"
	"github.com/colorlesspilgrimage/aran/internal/prompts"
	"github.com/colorlesspilgrimage/aran/internal/providers"
	"github.com/colorlesspilgrimage/aran/internal/secrets"
	"github.com/colorlesspilgrimage/aran/internal/server"
	"github.com/colorlesspilgrimage/aran/internal/store"
	"github.com/colorlesspilgrimage/aran/internal/types"
	"github.com/colorlesspilgrimage/aran/internal/webhook"
	"github.com/colorlesspilgrimage/aran/packs"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(os.Args[2:])
	case "worker":
		err = runWorker(os.Args[2:])
	case "migrate":
		err = runMigrate(os.Args[2:])
	case "admin":
		err = runAdmin(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "aran %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aran <serve|worker|migrate|admin> [flags]")
	fmt.Fprintln(os.Stderr, "  serve   [ -addr ADDR ] [ -control PATH ] [ -orgs DIR ] [ -master-key-file PATH ] [ -dev ] [ -public-url URL ] [ -base-url URL ] [ -worker ] [ -worker-interval DURATION ]")
	fmt.Fprintln(os.Stderr, "  worker  [ -control PATH ] [ -master-key-file PATH ] [ -interval DURATION ]")
	fmt.Fprintln(os.Stderr, "  migrate [ -control PATH ] [ -orgs DIR ] [ -master-key-file PATH ]")
	fmt.Fprintln(os.Stderr, "  admin   create-user | create-org | list-orgs | tick | master-key [flags]")
}

// --- master key handling ---

// loadOrCreateMasterKey resolves the master key from -master-key-file, then
// ARAN_MASTER_KEY, and otherwise loads or generates <control dir>/master.key
// with 0600 permissions. It never logs the key material.
func loadOrCreateMasterKey(controlPath, keyFile string) ([]byte, error) {
	if strings.TrimSpace(keyFile) != "" {
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, err
		}
		return secrets.ParseKey(string(b))
	}
	if strings.TrimSpace(os.Getenv("ARAN_MASTER_KEY")) != "" {
		return secrets.ParseKey(os.Getenv("ARAN_MASTER_KEY"))
	}
	dir := filepath.Dir(controlPath)
	if dir == "" {
		dir = "."
	}
	path := filepath.Join(dir, "master.key")
	if _, err := os.Stat(path); err == nil {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return secrets.ParseKey(string(b))
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	key, err := secrets.GenerateKey()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return nil, rerr
			}
			return secrets.ParseKey(string(b))
		}
		return nil, err
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "aran: generated master key at %s\n", path)
	return key, nil
}

// loadOrCreateSealer wraps loadOrCreateMasterKey in a Sealer.
func loadOrCreateSealer(controlPath, keyFile string) (*secrets.Sealer, error) {
	key, err := loadOrCreateMasterKey(controlPath, keyFile)
	if err != nil {
		return nil, err
	}
	return secrets.New(key)
}

// deriveApprovalSecret derives the approval-link HMAC key from the master key.
func deriveApprovalSecret(masterKey []byte) []byte {
	h := sha256.New()
	h.Write(masterKey)
	h.Write([]byte("approval-links"))
	return h.Sum(nil)
}

// --- logging ---

func newLogger() *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ARAN_LOG_LEVEL"))) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}

// slogLineWriter turns plain lines written by legacy server helpers into
// structured JSON log records.
type slogLineWriter struct{ logger *slog.Logger }

func (w slogLineWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			w.logger.Info(line)
		}
	}
	return len(p), nil
}

// orgMailSender resolves the org's configured mailbox per send. The server
// attaches the org id to the send context, so one Transport works for all orgs.
type orgMailSender struct {
	ctrl   *store.Control
	sealer *secrets.Sealer
	dev    bool
	logger *slog.Logger
	fake   *mail.FakeMail
}

func (s *orgMailSender) Name() string { return "org" }

func (s *orgMailSender) Send(ctx context.Context, m mail.Outbound) (mail.Sent, error) {
	orgID, ok := server.OrgIDFromContext(ctx)
	if !ok || orgID == "" {
		return mail.Sent{}, errors.New("aran: mail send without org context")
	}
	ce, ok := store.ControlExtOf(s.ctrl)
	if !ok {
		return mail.Sent{}, errors.New("aran: mail configuration unavailable")
	}
	mc, err := ce.GetMailConfig(ctx, orgID)
	if err != nil {
		// In dev mode an org without a mailbox still "sends" to an in-memory
		// fake so the approval-email and notification flows can be exercised
		// locally. The message is logged so the links are reachable.
		if s.dev && errors.Is(err, store.ErrNotFound) {
			if s.fake == nil {
				s.fake = mail.NewFakeMail()
			}
			if s.logger != nil {
				s.logger.Info("dev mail", "to", m.To, "subject", m.Subject, "body", m.Body)
			}
			return s.fake.Send(ctx, m)
		}
		return mail.Sent{}, fmt.Errorf("aran: org mail config: %w", err)
	}
	var secret []byte
	if len(mc.Secret) > 0 {
		if s.sealer == nil {
			return mail.Sent{}, errors.New("aran: sealer unavailable for mail secret")
		}
		pt, err := s.sealer.Open(string(orgID), mc.Secret)
		if err != nil {
			return mail.Sent{}, fmt.Errorf("aran: open mail secret: %w", err)
		}
		secret = pt
	}
	mcfg := mail.Config{Kind: mc.Kind, Address: mc.Address}
	if len(secret) > 0 {
		mcfg.Secret = json.RawMessage(secret)
	}
	tr, err := mail.NewTransport(mcfg)
	if err != nil {
		return mail.Sent{}, err
	}
	return tr.Send(ctx, m)
}

func defaultBaseURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		addr = strings.TrimSpace(addr)
		if strings.HasPrefix(addr, ":") {
			return "http://127.0.0.1" + addr
		}
		if addr == "" {
			return "http://127.0.0.1:8080"
		}
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// --- org repo / service wiring ---

// fullOrg combines the core OrgRepo with the extended OrgExt surface. It is
// built from two embedded interfaces so it compiles even before a store
// implementation exposes OrgExt.
type fullOrg struct {
	store.OrgRepo
	store.OrgExt
}

// multiEngine implements server.Engine, server.Agent and server.Docgen for all
// orgs by opening the org's services on demand. The org id travels in the
// request context.
type multiEngine struct {
	ctrl       *store.Control
	pack       *legal.Pack
	sealer     *secrets.Sealer
	controlDir string
	packDir    string
}

var (
	_ server.Engine = (*multiEngine)(nil)
	_ server.Agent  = (*multiEngine)(nil)
	_ server.Docgen = (*multiEngine)(nil)
)

func findPackDir() string {
	for _, p := range []string{"packs/us", "../packs/us", "../../packs/us"} {
		if _, err := os.Stat(filepath.Join(p, "pack.yaml")); err == nil {
			return p
		}
	}
	return "packs/us"
}

func loadUSPack() *legal.Pack {
	for _, p := range []string{"packs/us/pack.yaml", "../packs/us/pack.yaml", "../../packs/us/pack.yaml"} {
		if pk, err := legal.LoadFile(p); err == nil {
			return pk
		}
	}
	if raw, err := packs.Read("us", "pack.yaml"); err == nil {
		if pk, err := legal.Load(raw); err == nil {
			return pk
		}
	}
	return &legal.Pack{
		ID:           "us",
		Version:      1,
		Jurisdiction: "US",
		Reviewed:     false,
		QuietHours:   legal.QuietHours{Start: "08:00", End: "21:00", TZ: "debtor_local"},
		FrequencyCap: legal.FrequencyCap{Contacts: 7, Days: 7},
		EscalationLadder: []legal.LadderStep{
			{Level: 1, Kind: "demand_letter", Template: "us/demand_letter", WaitDays: 10},
		},
	}
}

func (m *multiEngine) controlExt() store.ControlExt {
	if m == nil || m.ctrl == nil {
		return nil
	}
	e, _ := store.ControlExtOf(m.ctrl)
	return e
}

func (m *multiEngine) outDir() string {
	if m.controlDir == "" {
		return "out"
	}
	return filepath.Join(m.controlDir, "out")
}

func (m *multiEngine) packDirOr() string {
	if strings.TrimSpace(m.packDir) != "" {
		return m.packDir
	}
	return findPackDir()
}

func (m *multiEngine) orgNameFromControl(ctx context.Context, orgID types.ID) string {
	if m.ctrl == nil {
		return string(orgID)
	}
	orgs, err := m.ctrl.ListOrgs(ctx)
	if err != nil {
		return string(orgID)
	}
	for _, o := range orgs {
		if o.ID == orgID && strings.TrimSpace(o.Name) != "" {
			return o.Name
		}
	}
	return string(orgID)
}

func isNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "no such")
}

func gatewayConfig(c store.ProviderConfig, secret []byte) providers.Config {
	pc := providers.Config{Kind: c.Kind, BaseURL: c.BaseURL, Model: c.Model}
	if len(secret) > 0 {
		if c.Kind == providers.KindCodexOAuth || c.Kind == providers.KindClaudeOAuth {
			pc.AccessToken = string(secret)
		} else {
			pc.APIKey = string(secret)
		}
	}
	return pc
}

type agentEngineAdapter struct{ rt *agent.Runtime }

func (a agentEngineAdapter) Run(ctx context.Context, caseID types.ID, trigger string) error {
	res, err := a.rt.Run(ctx, caseID, agent.Trigger(trigger))
	if err != nil {
		return err
	}
	if res.Outcome == "error" {
		if strings.TrimSpace(res.Detail) != "" {
			return errors.New(res.Detail)
		}
		return errors.New("agent run failed")
	}
	return nil
}

type discoveryAdapter struct{ r *discovery.Runner }

func (a discoveryAdapter) Discover(ctx context.Context, caseID types.ID) error {
	_, err := a.r.Discover(ctx, caseID)
	return err
}

func (m *multiEngine) openServices(ctx context.Context, orgID types.ID) (*engine.Engine, *agent.Runtime, *docgen.Generator, func(), error) {
	org, err := m.ctrl.OpenOrg(ctx, orgID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	cleanup := func() { _ = org.Close() }
	repo := &fullOrg{OrgRepo: org}
	if ext, ok := store.AsExt(org); ok {
		repo.OrgExt = ext
	}
	setting := func(key string) string {
		if repo.OrgExt == nil {
			return ""
		}
		v, err := repo.GetSetting(ctx, key)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	orgName := setting("org_name")
	if orgName == "" {
		orgName = m.orgNameFromControl(ctx, orgID)
	}
	fromAddress := setting("org_address")
	if fromAddress == "" {
		fromAddress = "billing@aran.local"
	}
	replyDomain := setting("reply_domain")
	if replyDomain == "" {
		replyDomain = "aran.local"
	}

	ce := m.controlExt()

	var transport mail.Transport
	var source mail.Source
	if ce != nil {
		mc, err := ce.GetMailConfig(ctx, orgID)
		if err == nil {
			var secret []byte
			if len(mc.Secret) > 0 && m.sealer != nil {
				pt, err := m.sealer.Open(string(orgID), mc.Secret)
				if err != nil {
					cleanup()
					return nil, nil, nil, nil, fmt.Errorf("open mail secret: %w", err)
				}
				secret = pt
			}
			mcfg := mail.Config{Kind: mc.Kind, Address: mc.Address}
			if len(secret) > 0 {
				mcfg.Secret = json.RawMessage(secret)
			}
			t, err := mail.NewTransport(mcfg)
			if err != nil {
				cleanup()
				return nil, nil, nil, nil, fmt.Errorf("mail transport: %w", err)
			}
			transport = t
			if s, err := mail.NewSource(mcfg); err == nil {
				source = s
			}
		} else if !isNotFoundErr(err) {
			cleanup()
			return nil, nil, nil, nil, fmt.Errorf("mail config: %w", err)
		}
	}
	if transport == nil {
		fake := mail.NewFakeMail()
		transport = fake
		source = fake
	}

	var gw providers.Gateway
	if ce != nil {
		if list, err := ce.ListProviderConfigs(ctx, orgID); err == nil {
			for _, c := range list {
				if !c.Enabled {
					continue
				}
				var secret []byte
				if len(c.Secret) > 0 && m.sealer != nil {
					pt, err := m.sealer.Open(string(orgID), c.Secret)
					if err != nil {
						continue
					}
					secret = pt
				}
				g, err := providers.New(gatewayConfig(c, secret))
				if err != nil {
					continue
				}
				gw = g
				break
			}
		}
	}

	pr, _ := prompts.Load()

	var discRunner *discovery.Runner
	if ce != nil {
		if tc, err := ce.GetTregConfig(ctx, orgID); err == nil {
			token := ""
			if len(tc.Secret) > 0 && m.sealer != nil {
				if pt, err := m.sealer.Open(string(orgID), tc.Secret); err == nil {
					token = string(pt)
				}
			}
			dcfg := discovery.Config{Token: token}
			if tc.Mode == "end_user" {
				dcfg.EndUser = token
			}
			if prov, err := discovery.NewTreg(dcfg); err == nil {
				discRunner = discovery.NewRunner(discovery.RunnerConfig{
					Repo:     repo,
					Provider: prov,
					Now:      time.Now,
				})
			}
		}
	}

	outDir := m.outDir()
	var agentDisc agent.DiscoveryRunner
	if discRunner != nil {
		agentDisc = discoveryAdapter{r: discRunner}
	}
	rt, err := agent.New(agent.Config{
		Repo:        repo,
		Gateway:     gw,
		Pack:        m.pack,
		Prompts:     pr,
		Mail:        transport,
		Discovery:   agentDisc,
		Now:         time.Now,
		OrgName:     orgName,
		FromAddress: fromAddress,
		ReplyDomain: replyDomain,
		OutDir:      outDir,
	})
	if err != nil {
		cleanup()
		return nil, nil, nil, nil, err
	}

	var webhooks *webhook.Dispatcher
	if repo.OrgExt != nil {
		webhooks = webhook.New(repo, nil, time.Now)
	}
	engCfg := engine.Config{
		Repo:         repo,
		Mail:         transport,
		Inbound:      source,
		Pack:         m.pack,
		Now:          time.Now,
		FromAddress:  fromAddress,
		ReplyDomain:  replyDomain,
		OrgName:      orgName,
		DailySendCap: 25,
		Agent:        agentEngineAdapter{rt: rt},
		OutDir:       outDir,
		Webhooks:     webhooks,
	}
	if discRunner != nil {
		engCfg.Discovery = discoveryAdapter{r: discRunner}
	}
	eng := engine.New(engCfg)
	gen := docgen.New(docgen.Config{
		Repo:    repo,
		Pack:    m.pack,
		PackDir: m.packDirOr(),
		OutDir:  outDir,
		Now:     time.Now,
	})
	return eng, rt, gen, cleanup, nil
}

func (m *multiEngine) openGenerator(ctx context.Context, orgID types.ID) (*docgen.Generator, func(), error) {
	org, err := m.ctrl.OpenOrg(ctx, orgID)
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = org.Close() }
	repo := &fullOrg{OrgRepo: org}
	if ext, ok := store.AsExt(org); ok {
		repo.OrgExt = ext
	}
	gen := docgen.New(docgen.Config{
		Repo:    repo,
		Pack:    m.pack,
		PackDir: m.packDirOr(),
		OutDir:  m.outDir(),
		Now:     time.Now,
	})
	return gen, cleanup, nil
}

func (m *multiEngine) openEngine(ctx context.Context, orgID types.ID) (*engine.Engine, func(), error) {
	eng, _, _, cleanup, err := m.openServices(ctx, orgID)
	if err != nil {
		return nil, nil, err
	}
	return eng, cleanup, nil
}

func (m *multiEngine) engineForCtx(ctx context.Context) (*engine.Engine, func(), error) {
	orgID, ok := server.OrgIDFromContext(ctx)
	if !ok || orgID == "" {
		return nil, nil, errors.New("aran: engine call without org context")
	}
	return m.openEngine(ctx, orgID)
}

func (m *multiEngine) Tick(ctx context.Context) (engine.Report, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.Report{}, err
	}
	defer cleanup()
	return eng.Tick(ctx)
}

func (m *multiEngine) ProcessCase(ctx context.Context, caseID types.ID, actor string) (engine.Report, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.Report{}, err
	}
	defer cleanup()
	return eng.ProcessCase(ctx, caseID, actor)
}

func (m *multiEngine) RecordPayment(ctx context.Context, in engine.PaymentInput) (engine.PaymentResult, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.PaymentResult{}, err
	}
	defer cleanup()
	return eng.RecordPayment(ctx, in)
}

func (m *multiEngine) ImportInvoicesCSV(ctx context.Context, r io.Reader, actor string) (engine.ImportReport, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.ImportReport{}, err
	}
	defer cleanup()
	return eng.ImportInvoicesCSV(ctx, r, actor)
}

func (m *multiEngine) ImportPaymentsCSV(ctx context.Context, r io.Reader, actor string) (engine.PaymentImportReport, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return engine.PaymentImportReport{}, err
	}
	defer cleanup()
	return eng.ImportPaymentsCSV(ctx, r, actor)
}

func (m *multiEngine) Metrics(ctx context.Context) (types.Metrics, []types.AgingBucket, error) {
	eng, cleanup, err := m.engineForCtx(ctx)
	if err != nil {
		return types.Metrics{}, nil, err
	}
	defer cleanup()
	return eng.Metrics(ctx)
}

// Run implements server.Agent: it runs the org's agent runtime now.
func (m *multiEngine) Run(ctx context.Context, caseID types.ID, trigger agent.Trigger) (agent.RunResult, error) {
	orgID, ok := server.OrgIDFromContext(ctx)
	if !ok || orgID == "" {
		return agent.RunResult{}, errors.New("aran: agent call without org context")
	}
	_, rt, _, cleanup, err := m.openServices(ctx, orgID)
	if err != nil {
		return agent.RunResult{}, err
	}
	defer cleanup()
	return rt.Run(ctx, caseID, trigger)
}

// Generate implements server.Docgen.
func (m *multiEngine) Generate(ctx context.Context, caseID types.ID, kind string, approvalID types.ID, actor string) (types.LegalDoc, error) {
	orgID, ok := server.OrgIDFromContext(ctx)
	if !ok || orgID == "" {
		return types.LegalDoc{}, errors.New("aran: docgen call without org context")
	}
	gen, cleanup, err := m.openGenerator(ctx, orgID)
	if err != nil {
		return types.LegalDoc{}, err
	}
	defer cleanup()
	return gen.Generate(ctx, caseID, kind, approvalID, actor)
}

// Bundle implements server.Docgen.
func (m *multiEngine) Bundle(ctx context.Context, caseID types.ID) (types.EvidenceBundle, error) {
	orgID, ok := server.OrgIDFromContext(ctx)
	if !ok || orgID == "" {
		return types.EvidenceBundle{}, errors.New("aran: docgen call without org context")
	}
	gen, cleanup, err := m.openGenerator(ctx, orgID)
	if err != nil {
		return types.EvidenceBundle{}, err
	}
	defer cleanup()
	return gen.Bundle(ctx, caseID)
}

// LimitationDeadline implements server.Docgen.
func (m *multiEngine) LimitationDeadline(inv types.Invoice, debtor types.Debtor) (time.Time, bool) {
	gen := docgen.New(docgen.Config{
		Pack:    m.pack,
		PackDir: m.packDirOr(),
		OutDir:  m.outDir(),
	})
	return gen.LimitationDeadline(inv, debtor)
}

// --- commands ---

func runServe(args []string) error {
	logger := newLogger()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	control := fs.String("control", "control.sqlite", "control database path")
	orgs := fs.String("orgs", "orgs", "directory holding per-org databases")
	masterKeyFile := fs.String("master-key-file", "", "path to master key file (or ARAN_MASTER_KEY)")
	dev := fs.Bool("dev", false, "development mode (log login codes, no Secure cookies)")
	publicURL := fs.String("public-url", "", "external base URL")
	baseURL := fs.String("base-url", "", "public origin used in emailed links (default http://127.0.0.1:<port>)")
	worker := fs.Bool("worker", false, "run the engine tick loop in a background goroutine")
	interval := fs.Duration("interval", 30*time.Second, "deprecated alias for -worker-interval")
	workerInterval := fs.Duration("worker-interval", 30*time.Second, "worker tick interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	tickInterval := *workerInterval
	if setFlags["interval"] && !setFlags["worker-interval"] {
		tickInterval = *interval
	}
	if tickInterval <= 0 {
		tickInterval = 30 * time.Second
	}
	ctx := context.Background()
	engCtrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer engCtrl.Close()
	masterKey, err := loadOrCreateMasterKey(*control, *masterKeyFile)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	sealer, err := secrets.New(masterKey)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	me := &multiEngine{
		ctrl:       engCtrl,
		pack:       loadUSPack(),
		sealer:     sealer,
		controlDir: filepath.Dir(*control),
		packDir:    findPackDir(),
	}
	pubBase := strings.TrimSpace(*baseURL)
	if pubBase == "" {
		if pub := strings.TrimSpace(*publicURL); pub != "" {
			pubBase = pub
		} else {
			pubBase = defaultBaseURL(*addr)
		}
	}
	cfg := server.Config{
		ControlPath:    *control,
		OrgsDir:        *orgs,
		DevMode:        *dev,
		PublicURL:      *publicURL,
		Engine:         me,
		Agent:          me,
		Docgen:         me,
		Sealer:         sealer,
		OutDir:         me.outDir(),
		ApprovalSecret: deriveApprovalSecret(masterKey),
		BaseURL:        pubBase,
		Mail:           &orgMailSender{ctrl: engCtrl, sealer: sealer, dev: *dev, logger: logger},
		Logger:         logger,
		LogWriter:      slogLineWriter{logger: logger},
	}
	if ce, ok := store.ControlExtOf(engCtrl); ok {
		cfg.ControlExt = ce
	}
	h, err := server.New(cfg)
	if err != nil {
		return err
	}
	if *worker {
		go runWorkerLoop(ctx, engCtrl, me, tickInterval, logger)
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}
	logger.Info("aran listening", "addr", *addr, "base_url", pubBase)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runWorker(args []string) error {
	logger := newLogger()
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	masterKeyFile := fs.String("master-key-file", "", "path to master key file (or ARAN_MASTER_KEY)")
	interval := fs.Duration("interval", 30*time.Second, "tick interval")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	sealer, err := loadOrCreateSealer(*control, *masterKeyFile)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	me := &multiEngine{
		ctrl:       ctrl,
		pack:       loadUSPack(),
		sealer:     sealer,
		controlDir: filepath.Dir(*control),
		packDir:    findPackDir(),
	}
	logger.Info("aran worker started", "interval", interval.String())
	runWorkerLoop(ctx, ctrl, me, *interval, logger)
	return nil
}

func runWorkerLoop(ctx context.Context, lister orgLister, me *multiEngine, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if logger == nil {
		logger = newLogger()
	}
	tickOnce := func() {
		orgs, err := lister.ListOrgs(ctx)
		if err != nil {
			logger.Error("worker list orgs failed", "error", err)
			return
		}
		for _, o := range orgs {
			eng, cleanup, err := me.openEngine(ctx, o.ID)
			if err != nil {
				logger.Error("worker open org failed", "org", o.ID, "error", err)
				continue
			}
			rep, err := eng.Tick(ctx)
			cleanup()
			if err != nil {
				logger.Error("worker tick org failed", "org", o.ID, "error", err)
				continue
			}
			logger.Info("worker ticked org",
				"org", o.ID,
				"jobs", rep.Jobs,
				"overdue", rep.Overdue,
				"reminders", rep.Reminders,
				"escalated", rep.Escalated,
				"sent", rep.Sent,
				"inbound", rep.Inbound,
				"payments", rep.Payments,
				"errors", len(rep.Errors),
			)
		}
	}
	tickOnce()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tickOnce()
		}
	}
}

type orgLister interface {
	ListOrgs(ctx context.Context) ([]types.Org, error)
}

func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	orgs := fs.String("orgs", "orgs", "directory holding per-org databases")
	masterKeyFile := fs.String("master-key-file", "", "path to master key file (or ARAN_MASTER_KEY)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	if _, err := loadOrCreateSealer(*control, *masterKeyFile); err != nil {
		return fmt.Errorf("master key: %w", err)
	}

	ids, err := orgIDs(ctx, ctrl, *orgs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		org, err := ctrl.OpenOrg(ctx, id)
		if err != nil {
			return fmt.Errorf("open org %s: %w", id, err)
		}
		if err := org.Migrate(ctx); err != nil {
			_ = org.Close()
			return fmt.Errorf("migrate org %s: %w", id, err)
		}
		if err := org.Close(); err != nil {
			return fmt.Errorf("close org %s: %w", id, err)
		}
	}
	fmt.Printf("migrated control and %d org database(s)\n", len(ids))
	return nil
}

func orgIDs(ctx context.Context, ctrl *store.Control, orgsDir string) ([]types.ID, error) {
	if l, ok := any(ctrl).(orgLister); ok {
		orgs, err := l.ListOrgs(ctx)
		if err != nil {
			return nil, err
		}
		ids := make([]types.ID, 0, len(orgs))
		for _, o := range orgs {
			ids = append(ids, o.ID)
		}
		return ids, nil
	}
	if orgsDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(orgsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	ids := make([]types.ID, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sqlite") {
			continue
		}
		ids = append(ids, types.ID(strings.TrimSuffix(e.Name(), ".sqlite")))
	}
	return ids, nil
}

func runAdmin(args []string) error {
	if len(args) < 1 {
		usage()
		return errors.New("admin requires a subcommand: create-user, create-org, list-orgs, tick, master-key")
	}
	switch args[0] {
	case "create-user":
		return adminCreateUser(args[1:])
	case "create-org":
		return adminCreateOrg(args[1:])
	case "list-orgs":
		return adminListOrgs(args[1:])
	case "tick":
		return adminTick(args[1:])
	case "master-key":
		return adminMasterKey(args[1:])
	default:
		usage()
		return fmt.Errorf("unknown admin subcommand %q", args[0])
	}
}

func adminMasterKey(args []string) error {
	fs := flag.NewFlagSet("admin master-key", flag.ContinueOnError)
	controlDir := fs.String("control", ".", "control directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := strings.TrimSpace(*controlDir)
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "master.key")
	if _, err := os.Stat(path); err == nil {
		fmt.Println(path)
		return nil
	}
	key, err := secrets.GenerateKey()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			fmt.Println(path)
			return nil
		}
		return err
	}
	if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println(path)
	return nil
}

func adminCreateUser(args []string) error {
	fs := flag.NewFlagSet("admin create-user", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	email := fs.String("email", "", "user email")
	name := fs.String("name", "", "user display name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*email) == "" {
		return errors.New("-email is required")
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	u, err := ctrl.CreateUser(ctx, strings.TrimSpace(*email), strings.TrimSpace(*name))
	if err != nil {
		return err
	}
	fmt.Printf("%s\t%s\n", u.ID, u.Email)
	return nil
}

func adminCreateOrg(args []string) error {
	fs := flag.NewFlagSet("admin create-org", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	orgsDir := fs.String("orgs", "orgs", "directory holding per-org databases")
	name := fs.String("name", "", "org name")
	ownerEmail := fs.String("owner-email", "", "email of the user who owns the org")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return errors.New("-name is required")
	}
	if strings.TrimSpace(*ownerEmail) == "" {
		return errors.New("-owner-email is required")
	}
	_ = orgsDir // org DB location is owned by the store handle
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	owner, err := ctrl.UserByEmail(ctx, strings.TrimSpace(*ownerEmail))
	if err != nil {
		return fmt.Errorf("owner %s: %w (create with 'aran admin create-user' first)", *ownerEmail, err)
	}
	org, err := ctrl.CreateOrg(ctx, strings.TrimSpace(*name), owner.ID)
	if err != nil {
		return err
	}
	o, err := ctrl.OpenOrg(ctx, org.ID)
	if err != nil {
		return err
	}
	if err := o.Migrate(ctx); err != nil {
		_ = o.Close()
		return err
	}
	if err := o.Close(); err != nil {
		return err
	}
	fmt.Printf("%s\t%s\n", org.ID, org.Name)
	return nil
}

func adminListOrgs(args []string) error {
	fs := flag.NewFlagSet("admin list-orgs", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	l, ok := any(ctrl).(orgLister)
	if !ok {
		return errors.New("store does not expose ListOrgs; contract change needed")
	}
	orgs, err := l.ListOrgs(ctx)
	if err != nil {
		return err
	}
	for _, o := range orgs {
		fmt.Printf("%s\t%s\n", o.ID, o.Name)
	}
	return nil
}

func adminTick(args []string) error {
	fs := flag.NewFlagSet("admin tick", flag.ContinueOnError)
	control := fs.String("control", "control.sqlite", "control database path")
	masterKeyFile := fs.String("master-key-file", "", "path to master key file (or ARAN_MASTER_KEY)")
	orgID := fs.String("org", "", "org id to tick")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*orgID) == "" {
		return errors.New("-org is required")
	}
	ctx := context.Background()
	ctrl, err := store.OpenControl(ctx, *control)
	if err != nil {
		return err
	}
	defer ctrl.Close()
	sealer, err := loadOrCreateSealer(*control, *masterKeyFile)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	me := &multiEngine{
		ctrl:       ctrl,
		pack:       loadUSPack(),
		sealer:     sealer,
		controlDir: filepath.Dir(*control),
		packDir:    findPackDir(),
	}
	eng, cleanup, err := me.openEngine(ctx, types.ID(strings.TrimSpace(*orgID)))
	if err != nil {
		return err
	}
	defer cleanup()
	rep, err := eng.Tick(ctx)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
