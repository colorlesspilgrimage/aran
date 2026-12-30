# Hosting & Operations

aran is a single Go service plus a static SPA bundle and SQLite files. This
guide covers container and single-binary deployments, TLS termination,
environment variables, data layout, upgrades, logging, backups, and the
security checklist.

Related docs: [`docs/BACKUP.md`](BACKUP.md) for backup/restore/export runbooks,
[`docs/API.md`](API.md) for the HTTP API.

---

## 1. Quickstart with Docker Compose

Prerequisites: Docker Engine + Compose v2.

```bash
git clone https://github.com/colorlesspilgrimage/aran.git
cd aran

# The container runs as uid/gid 10001. Create and own the data directory first.
mkdir -p data
sudo chown -R 10001:10001 data

# Optional: supply a master key explicitly. If unset, aran generates
# data/master.key (0600) on first start.
# export ARAN_MASTER_KEY="$(openssl rand -hex 32)"

docker compose up -d --build
docker compose logs -f aran
```

The `aran` service publishes `127.0.0.1:8080` only. It runs:

```
aran serve -addr 0.0.0.0:8080 -control /data/control.sqlite -worker
```

so the API, UI (`/ui/`), and the background engine tick loop run in one
container. The default image `CMD` is `aran serve -addr 0.0.0.0:8080 -control
/data/control.sqlite`; the compose file adds `-worker` for a self-contained
deployment. If you prefer a separate process, run `aran worker -control
/data/control.sqlite` in another container and drop `-worker` from the serve
command.

Check it is alive:

```bash
curl -s http://127.0.0.1:8080/api/health
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/api/me   # 401
```

`GET /api/health` is part of the P5 server surface (see `docs/API.md`). On
builds before that route is merged the compose healthcheck will report
unhealthy even though the service is running; check `/api/me` (expect 401) or
`/ui/` instead.

### Bootstrap a user and org

Until signup/onboarding is wired into the UI, create the first user and org
with the admin CLI. In containers, `docker compose exec` works without
publishing a shell port:

```bash
docker compose exec aran aran admin create-user \
  -control /data/control.sqlite -email you@example.com -name "Your Name"

docker compose exec aran aran admin create-org \
  -control /data/control.sqlite -name "Your Company" -owner-email you@example.com

docker compose exec aran aran admin list-orgs -control /data/control.sqlite
```

> **Login-code delivery limitation (current build).** Sign-in is email OTP.
> `POST /api/auth/request-code` only emits the code to stderr when `-dev` is
> set; transactional mail for login codes is not wired yet. For a local trial
> on `127.0.0.1` you can temporarily add `-dev` to the compose `command` and
> read the code from `docker compose logs aran`. Never publish a `-dev`
> deployment to the internet (see the security checklist). API tokens created
> via `POST /api/orgs/{org}/tokens` are the supported programmatic access path
> once you have a session.

---

## 2. Single-binary deployment

Build on a machine with Go 1.27 and Node 22:

```bash
cd ui && npm ci && npm run build && cd ..
go build -trimpath -o aran ./cmd/aran
go build -trimpath -o aranctl ./cmd/aranctl
```

Runtime layout (aran serves the SPA from `./ui/dist` relative to its working
directory; packs are embedded but templates on disk are used when present):

```
/opt/aran/
  aran
  aranctl
  ui/dist/            # built with `npm run build`
  packs/us/           # optional; embedded pack/templates are the fallback

/var/lib/aran/        # data directory (create with mode 0750, owner aran)
  control.sqlite
  orgs/<org_id>.sqlite
  out/<case_id>/...
  master.key          # generated 0600 if ARAN_MASTER_KEY is not set
```

Example systemd unit (`/etc/systemd/system/aran.service`):

```ini
[Unit]
Description=aran accounts-receivable service
After=network-online.target
Wants=network-online.target

[Service]
User=aran
Group=aran
WorkingDirectory=/opt/aran
ExecStart=/opt/aran/aran serve -addr 127.0.0.1:8080 \
  -control /var/lib/aran/control.sqlite \
  -worker \
  -public-url https://aran.example.com
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/aran

[Install]
WantedBy=multi-user.target
```

Add `Environment=ARAN_MASTER_KEY=...` (or `EnvironmentFile=/etc/aran/aran.env`)
if you inject the key from the environment instead of letting aran generate
`/var/lib/aran/master.key`; alternatively pass `-master-key-file PATH`.

Allow the service user to write only the data directory. SQLite writes
`-wal`/`-shm` files next to each database, and rendered documents go under
`out/`.

### CLI reference

`aran` commands and flags (from `cmd/aran/main.go`):

| Command | Flags | Purpose |
|---|---|---|
| `serve` | `-addr` (default `127.0.0.1:8080`), `-control` (`control.sqlite`), `-orgs` (`orgs`), `-master-key-file`, `-dev`, `-public-url`, `-worker`, `-interval` (`30s`) | HTTP API + UI; optional in-process worker loop |
| `worker` | `-control`, `-master-key-file`, `-interval` | Background tick loop over every org (SIGINT/SIGTERM aware) |
| `migrate` | `-control`, `-orgs`, `-master-key-file` | Apply control + per-org migrations |
| `admin create-user` | `-control`, `-email`, `-name` | Create a user |
| `admin create-org` | `-control`, `-orgs`, `-name`, `-owner-email` | Create an org and its owner membership (migrates the org DB) |
| `admin list-orgs` | `-control` | List orgs (`id<TAB>name`) |
| `admin tick` | `-control`, `-master-key-file`, `-org` | Run one engine tick for one org and print the JSON report |
| `admin master-key` | `-control` (directory, default `.`) | Ensure `master.key` exists and print its path |

`aranctl` currently has `audit verify -control PATH -org ORGID`; it prints
`OK` or exits non-zero with the broken sequence and reason.

> The `-orgs` flag is accepted for compatibility, but per-org databases are
> always opened under `<control dir>/orgs/` (derived from `-control`).

---

## 3. TLS and reverse proxy

Always terminate TLS at a reverse proxy in front of aran. In production the
session cookie is `Secure` (it is only non-Secure with `-dev`), so plain HTTP
clients cannot stay signed in, and bearer tokens/API traffic must not cross
the internet unencrypted.

### Caddy (bundled compose profile)

`deploy/Caddyfile` terminates TLS for `$ARAN_DOMAIN`, proxies to
`aran:8080`, sets forwarding headers and HSTS, and caps request bodies at
10MB. Start it with:

```bash
ARAN_DOMAIN=aran.example.com docker compose --profile tls up -d --build
```

Caddy obtains and renews certificates automatically. When `ARAN_DOMAIN=localhost`
Caddy uses its internal CA for local testing.

### nginx

`deploy/nginx.conf` is a starting point: HTTP→HTTPS redirect, TLS, 10MB
`client_max_body_size`, 120s proxy read/send timeouts, and the forwarding
headers `Host`, `X-Real-IP`, `X-Forwarded-For`, `X-Forwarded-Proto`,
`X-Forwarded-Host`.

Proxy requirements regardless of implementation:

- Forward the original `Host` and `X-Forwarded-Proto`/`-Host` so links and
  redirects use the public origin. Set `-public-url https://aran.example.com`
  when running behind a proxy so generated links (including approval links)
  use the public URL.
- Allow at least 10MB request bodies. The application itself limits JSON to
  1 MiB and CSV import to 4 MiB; the proxy cap prevents oversized uploads
  from reaching the app.
- Timeouts of 120s accommodate document/bundle generation and exports.
- Pass `/api/webhooks/stripe/{org}` through unmodified **including the raw
  request body** — Stripe signature verification depends on exact bytes.
- Bind aran to loopback or a private container network; do not expose port
  8080 publicly when using the proxy.

---

## 4. Environment variables

| Variable | Used by | Meaning |
|---|---|---|
| `ARAN_MASTER_KEY` | `serve`, `worker`, `migrate`, `admin tick` | 32-byte master key as 64 hex characters or base64 (32 bytes raw/std/url). Precedence: `-master-key-file` flag, then `ARAN_MASTER_KEY`, then `<control dir>/master.key` (loaded or generated with mode 0600). Encrypts per-org provider keys, mail secrets and Treg tokens (AES-256-GCM, org id bound as AAD). |
| `ARAN_LOG_LEVEL` | compose / future binaries | Reserved for log-level control. **Current binaries do not read it**; logs are plain text on stderr/stdout. Safe to set in compose as a placeholder. |
| `ARAN_BACKUP_DIR` | `scripts/backup.sh` | Default output directory for backup archives when `--out` is not given (default `./backups`). |
| `ARAN_DOMAIN` | compose `caddy` service | Public hostname used by `deploy/Caddyfile`. |
| `SMOKE_KEEP` | `scripts/smoke.sh` | Set to `1` to keep the temporary smoke-test directory. |

Secrets handling rules:

- The master key is never logged and is required to decrypt sealed org
  credentials. If `ARAN_MASTER_KEY` is set, the key file is not used and not
  generated; if it changes, previously sealed secrets become unreadable
  (`secrets: ciphertext is corrupt or the key is wrong`).
- Prefer `ARAN_MASTER_KEY` injected from your secret manager, or a
  `master.key` file with mode 0600 owned by the service user. Backups include
  the key file and therefore grant full access to sealed secrets.

---

## 5. Data layout

Everything persistent lives in the control directory (default `/data` in the
container, `<dir of -control>` for a binary):

```
<control dir>/
  control.sqlite        control DB: org, user, membership, session, login_code,
                        invite, api_token, org_provider_config, org_mail_config,
                        org_treg_config
  control.sqlite-wal    SQLite WAL journal (transient)
  control.sqlite-shm    SQLite shared-memory file (transient)
  master.key            32-byte master key, hex, mode 0600 (if not provided
                        via ARAN_MASTER_KEY / -master-key-file)
  orgs/
    <org_id>.sqlite     one tenant DB per org: debtors, contacts, invoices,
                        payments, cases, transitions, mandates, approvals,
                        messages, settlements, disputes, legal docs, audit
                        chain, jobs, outbox, budgets, DNC, firewall blocks
  out/
    <case_id>/          rendered legal documents and evidence-bundle ZIPs
```

Notes:

- Tenant isolation is physical: each org has its own SQLite file. `out/` is
  shared by cases across orgs and keyed by case id.
- SQLite WAL files are created alongside open databases. Do not copy a live
  database file by hand while aran is writing; use `scripts/backup.sh`, which
  uses `sqlite3 .backup` when available and otherwise copies the database plus
  its `-wal`/`-shm` files. Stop the service for a fully quiescent copy.
- Back up the whole directory (`control.sqlite`, `orgs/`, `out/`, `master.key`)
  as one unit; a control DB without the matching org DBs or master key is not a
  usable restore.
- File permissions: the data directory should be `0750` (or `0700`) owned by
  the service user; `master.key` is `0600`; backup/export archives are created
  `0600`.

---

## 6. Upgrades

1. **Back up first**: `./scripts/backup.sh ./data --out ./backups --keep N`
   (or the `/data` equivalent). Verify the archive is non-empty and contains
   `control.sqlite`, `orgs/`, and `master.key`.
2. **Build/pull** the new image or binaries: `docker compose build` (or
   `git fetch && checkout` and rebuild).
3. **Stop the service** (or quiesce writes): `docker compose stop aran`.
4. **Apply migrations**: migrations are embedded in the binary and run
   automatically when control/org DBs are opened (`serve`, `worker`,
   `migrate`, `admin`). Running explicitly makes failures visible before
   serving traffic:
   `docker compose run --rm aran migrate -control /data/control.sqlite`
   (binary: `./aran migrate -control /var/lib/aran/control.sqlite`).
5. **Start the new version**: `docker compose up -d aran` (and caddy if using
   the TLS profile). Check `GET /api/health` (when present), `/ui/`, and
   `docker compose logs aran`.
6. **Verify audit chains** after upgrade:
   `docker compose run --rm aran aranctl audit verify -control /data/control.sqlite -org <org_id>`
   (or `./aranctl audit verify ...`), expecting `OK`.

Rollback: migrations are forward-only (there are no down migrations). To roll
back a release, stop the service, restore the pre-upgrade backup with
`scripts/restore.sh` into the data directory, and start the previous image or
binary.

---

## 7. Logging

Builds write structured JSON logs to stdout using `log/slog`:

- `{"msg":"aran listening","addr":...,"base_url":...}` on serve start.
- `{"msg":"dev login code","email":...,"code":...}` **only when `-dev` is set**.
- Worker ticks and startup/fatal errors are logged with the same JSON handler.

`ARAN_LOG_LEVEL` selects the level (`debug`, `info` default, `warn`, `error`).
Every request also emits one `{"msg":"http request","method":...,"path":...,
"status":...,"bytes":...,"duration_ms":...,"remote":...}` line. The query
string is deliberately omitted so approval links and invite tokens never reach
the logs; keep reverse-proxy access logs if you need full URLs. Collect
container logs with `docker compose logs`/your log driver, or systemd journal
for the binary. Never enable `-dev` in production: it prints login codes in
clear text. The master key and sealed secrets are never logged.

---

## 8. Health checks, monitoring, backups

- Liveness: `GET /api/health` (P5 route; returns JSON when present). Compose
  healthcheck uses `wget` against `http://127.0.0.1:8080/api/health`.
- Readiness proxy: `GET /api/me` returns `401` when the server is up and auth
  is enforced.
- Worker progress: structured tick summary lines go to stdout.
- Audit integrity: run `aranctl audit verify -control <control.sqlite> -org
  <org_id>` on a schedule and after restores.
- Smoke test: `scripts/smoke.sh` (or `make smoke`) builds both binaries,
  bootstraps a temp control dir, logs in via the dev OTP flow, imports a CSV,
  ticks, records a payment, checks health/metrics, and verifies the audit
  chain. Requires `go`, `curl`, `jq`, `tar`.
- Backups: see [`docs/BACKUP.md`](BACKUP.md). Minimum practice: scheduled
  `scripts/backup.sh` with `--keep`, offsite copy, and periodic restore drills.

---

## 9. Security checklist

- [ ] **Master key custody.** Store the 32-byte key in a secret manager
      (`ARAN_MASTER_KEY`) or a `0600` `master.key` owned by the service user.
      Never commit it, bake it into an image, or log it. Backups contain the
      key when it lives in the data dir — protect archives accordingly.
      Rotating the key requires re-sealing stored provider/mail/Treg secrets.
- [ ] **Never run `-dev` in production.** Dev mode logs OTP login codes to
      stderr and disables the `Secure` flag on the session cookie. Use dev
      mode only on loopback for local evaluation/tests.
- [ ] **Session cookies over TLS.** Cookies are `HttpOnly`, `SameSite=Lax`,
      and `Secure` outside dev mode; terminate TLS at the proxy and serve only
      HTTPS (HSTS enabled in the example configs). Set `-public-url` to the
      HTTPS origin.
- [ ] **Reverse proxy only.** Bind aran to `127.0.0.1` or a private Docker
      network; publish only the proxy's 80/443. Keep the 10MB body cap and
      forwarding headers.
- [ ] **API tokens.** Tokens are high-entropy bearer credentials stored
      hashed; the raw value is returned once at creation. Send them only over
      TLS in the `Authorization` header with the `Bearer` scheme; they are
      scoped to one org (other
      orgs return 404). Revoke by deleting the `api_token` row / rotating
      through an owner.
- [ ] **Stripe webhook secret.** Each org's Stripe webhook endpoint
      `/api/webhooks/stripe/{org}` verifies the `Stripe-Signature` header
      against the org's webhook signing secret; keep that secret out of logs
      and config in git, and reject unsigned/replayed requests. The endpoint
      is intentionally unauthenticated by session and must stay behind TLS.
- [ ] **Approval link secret.** Public action links
      (`GET /api/approvals/act?token=...&decision=approve|refuse`) are signed
      with HMAC using a secret derived from the deployment master key, with an
      expiry. Treat the master key as the root of trust for these links, keep
      link TTLs short, and never expose the links in logs.
- [ ] **Role least privilege.** `owner` manages members/tokens/config,
      `approver` performs money/approval/config writes, `viewer` reads.
      Cross-org and non-member access returns 404.
- [ ] **File permissions.** Data dir `0750`/`0700` owned by the service user;
      `master.key` `0600`; archives `0600`; restrict backups to trusted
      storage. Container runs as non-root uid/gid `10001`; `chown 10001:10001`
      the bind-mounted `./data`.
- [ ] **Secrets at rest.** Provider keys, mail credentials and Treg tokens in
      the control DB are sealed with AES-256-GCM bound to the org id and are
      write-only through the API (`has_secret` only).
- [ ] **Audit chain.** Verify with `aranctl audit verify` after upgrades and
      restores; audit events are hash-chained per org.
- [ ] **Patching & backups.** Rebuild images regularly for Go/Node/base-image
      fixes; keep backups offsite and test restores.
