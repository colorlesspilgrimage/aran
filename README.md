# aran

Accounts-receivable software that closes the loop on an invoice: it tracks invoices, marks on-time payments good, and when one goes late runs a bounded AI agent that finds the liable party, makes contact, negotiates within a creditor-authorised mandate, and lays out the legal path when talking has failed.

## Docs

- [`docs/00-product-synopsis.md`](docs/00-product-synopsis.md) — product synopsis + feature list
- [`docs/01-implementation-plan.md`](docs/01-implementation-plan.md) — implementation plan (architecture, phases, workflow)
- [`docs/HOSTING.md`](docs/HOSTING.md) — self-hosting quickstart, Docker Compose / single binary, TLS reverse proxy, env vars, data layout, upgrades, logging, security checklist
- [`docs/API.md`](docs/API.md) — HTTP API reference (session + API token auth, every org endpoint, errors, P5 exports/webhooks/approval links)
- [`docs/BACKUP.md`](docs/BACKUP.md) — backup, restore, and per-org export runbook

## Quickstart

The fastest way to run aran is Docker Compose:

```bash
mkdir -p data && sudo chown -R 10001:10001 data
docker compose up -d --build
```

This serves the API and UI at `http://127.0.0.1:8080` with data in `./data`.
For TLS, bootstrap users/orgs, single-binary/systemd deployments, backups and
production hardening see [`docs/HOSTING.md`](docs/HOSTING.md) and
[`docs/BACKUP.md`](docs/BACKUP.md).

## Architecture

```
cmd/aran/            serve | worker | migrate | admin
cmd/aranctl/         operator + org CLI (audit verify)
internal/types/      ids, money, dates, enums, row structs
internal/store/      control DB, per-org DB, migrations, org handle, repos
internal/domain/     FSM, policy, mandate, playbook
internal/audit/      hash-chained audit log
internal/agent/      runner, action schema, tools, router, firewall, quarantine
internal/providers/  LLM gateways (OpenAI/Anthropic/compat, Codex/Claude OAuth)
internal/discovery/  Treg client, pipeline, scoring, ledger
internal/mail/       Gmail/Graph/SMTP send, inbound parse, threading
internal/legal/      jurisdiction packs, doc templates, bundle export
internal/docgen/     document + evidence-bundle rendering
internal/notify/     signed approval links + notification email
internal/payments/   Stripe payment links + webhooks
internal/server/     HTTP API, auth, static UI, worker hooks
ui/                  React 19 + TS + Vite SPA (built to ui/dist, served at /ui/)
packs/us/            US jurisdiction pack + templates (also embedded in the binary)
migrations/control/  embedded SQL
migrations/org/      embedded SQL
scripts/             backup.sh, restore.sh, export-org.sh, smoke.sh
deploy/              Caddyfile and nginx.conf examples
docs/                product, implementation, hosting, API, backup docs
```

- **Data**: control DB (`control.sqlite`: users, orgs, memberships, sessions,
  invites, API tokens, encrypted provider/mail/Treg config) plus one SQLite
  database per org under `orgs/<org_id>.sqlite`; rendered legal documents and
  bundles under `out/<case_id>/`. Auth is session cookie (OTP) or
  `Authorization: Bearer <token>`.
- **Binary**: `aran` (`serve`, `worker`, `migrate`, `admin create-user |
  create-org | list-orgs | tick | master-key`) and `aranctl` (`audit verify`).
  Go 1.27 (`net/http`, `database/sql` + `modernc.org/sqlite`, no cgo), React 19
  + TypeScript + Vite.
- **Secrets**: `ARAN_MASTER_KEY` (64 hex or base64 32 bytes) or
  `<control dir>/master.key` (0600, auto-generated); seals org credentials at
  rest and derives approval-link signing keys.

## Build and test

```bash
make build      # bin/aran, bin/aranctl
make test       # go test ./...
make ui         # cd ui && npm ci && npm run build
make vet        # go vet ./...
make smoke      # end-to-end smoke test (builds binaries, temp data dir)
make docker     # build the container image
make backup CONTROL_DIR=./data
```

Or manually: `go build ./...`, `go test ./...`, `cd ui && npm run build`.

Status: P0–P4 merged; P5 (product surfaces and hosting) in progress. Nothing
sends real messages out of the box: mail defaults to the fake transport unless
an org configures a mailbox, and provider keys are optional (template-only
mode works without an LLM).
