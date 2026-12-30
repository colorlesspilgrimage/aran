# aran

Accounts-receivable software that closes the loop on an invoice: it tracks invoices, marks on-time payments good, and when one goes late runs a bounded AI agent that finds the liable party, makes contact, negotiates within a creditor-authorised mandate, and lays out the legal path when talking has failed.

- Product synopsis + feature list: [`docs/00-product-synopsis.md`](docs/00-product-synopsis.md)
- Implementation plan: [`docs/01-implementation-plan.md`](docs/01-implementation-plan.md)

Stack: Go 1.27 (`net/http`, `database/sql` + `modernc.org/sqlite`), React 19 + TypeScript + Vite. One binary `aran` (serve / migrate / admin) and `aranctl`.

## Layout

```
cmd/aran/            serve | migrate | admin
cmd/aranctl/         operator + org CLI
internal/types/      ids, money, dates, enums, row structs
internal/store/      control DB, per-org DB, migrations, org handle, repos
internal/domain/     FSM, policy, mandate, playbook
internal/audit/      hash-chained audit log
internal/agent/      runner, action schema, tools, router, firewall, quarantine
internal/providers/  LLM gateways (OpenAI/Anthropic/compat, Codex/Claude OAuth)
internal/discovery/  Treg client, pipeline, scoring, ledger
internal/mail/       Gmail/Graph/SMTP send, inbound parse, threading
internal/legal/      jurisdiction packs, doc templates, bundle export
internal/server/     HTTP API, auth, static UI, worker
ui/                  React 19 + TS + Vite
packs/us/            US jurisdiction pack + templates
migrations/control/  embedded SQL
migrations/org/      embedded SQL
tests/               golden scenarios, fakes
```

## Build

```
go build ./...
go test ./...
```

Status: P0 (foundations and tenancy). Nothing sends real messages.
