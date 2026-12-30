# aran HTTP API Reference

Base URL: your deployment origin, e.g. `https://aran.example.com`. All API
routes live under `/api`; the SPA is served at `/ui/`.

Responses are JSON (`application/json; charset=utf-8`) except CSV/ZIP exports,
legal-doc downloads, and the HTML approval-action page.

## Authentication

Two mechanisms are accepted on every protected route:

1. **Session cookie** — created by `POST /api/auth/verify` as `aran_session`
   (`HttpOnly`, `SameSite=Lax`, `Secure` unless `-dev`; 30 day TTL). The OTP
   flow is:
   - `POST /api/auth/request-code` with `{"email":"..."}` → `204` (always,
     so user existence is not disclosed). In `-dev` mode the code is written
     to the server log (`aran dev: login code for <email>: <code>`).
   - `POST /api/auth/verify` with `{"email":"...","code":"123456"}` → `200`,
     sets the cookie.
2. **API token** — an `Authorization` header using the `Bearer` scheme with
   the raw token value. Create a token as an **owner**:

   ```http
   POST /api/orgs/{org}/tokens
   Content-Type: application/json

   {"name": "ci-integration"}
   ```

   `201 Created`:

   ```json
   {"id": "tok_...", "name": "ci-integration", "token": "<raw token, shown once>"}
   ```

   Only the SHA-256 hash is stored. The raw token is never returned again.
   The token is bound to the org it was issued for: using it against another
   org returns `404 not_found`. Within its org it acts as the issuing user, so
   role checks use that user's current membership (`owner` > `approver` >
   `viewer`).

Public (unauthenticated) endpoints: `POST /api/auth/request-code`,
`POST /api/auth/verify`, `POST /api/auth/logout`, `GET /api/health` (P5),
`GET /api/approvals/act?...` (P5, signed token), and
`POST /api/webhooks/stripe/{org}` (P5, Stripe signature).

## Roles and tenancy

| Role | Rank | Can |
|---|---|---|
| `viewer` | 1 | Read org data |
| `approver` | 2 | Everything a viewer can + writes, money actions, approvals, configuration |
| `owner` | 3 | Everything + members/invites and API tokens |

- Every `/api/orgs/{org}/...` route requires authentication plus membership
  in `{org}` with at least the listed role.
- Non-members, unknown orgs, and cross-org resource lookups return `404
  not_found` (org existence is not disclosed). Insufficient role returns `403
  forbidden`.
- A `403`/`404` on an org route never reveals whether the org exists.

## Error envelope

All JSON errors use:

```json
{"error": {"code": "invalid_name", "message": "name is required"}}
```

Common codes:

| HTTP | `error.code` | Meaning |
|---|---|---|
| 400 | `invalid_json` | Body is not valid JSON |
| 400 | `invalid_*` (e.g. `invalid_name`, `invalid_email`, `invalid_amount`, `invalid_kind`, `invalid_state`, `invalid_role`) | Validation failure; message explains |
| 401 | `unauthenticated` | Missing/invalid session or bearer token (`invalid_code` on verify failure) |
| 403 | `forbidden` | Authenticated but role too low |
| 404 | `not_found` | Route or resource missing, or not visible to this user/token |
| 409 | `no_transition`, `terminal_state`, `approval_required`, `already_decided`, `invite_accepted`, `invalid_state`, `no_mandate` | State conflict |
| 410 | `invite_expired` | Invite past expiry |
| 413 | `body_too_large` | JSON body > 1 MiB or CSV > 4 MiB |
| 415 | `unsupported_media_type` | CSV import Content-Type not `text/csv` or `text/plain` |
| 500 | `internal` | Unexpected server error |
| 501 | `not_implemented` | Code path stub |
| 503 | `engine_unavailable`, `unavailable` | Engine, agent, docgen, secrets or control config not wired |

Unknown `/api/*` routes return `404 not_found`.

Request body size limit is 1 MiB for JSON (`http.MaxBytesReader`), 4 MiB for
CSV import. Pagination query params: `limit`/`offset` (endpoint defaults and
caps noted below). IDs are opaque prefixed strings (`org_`, `usr_`, `case_`,
`inv_`, `deb_`, `con_`, `pay_`, `appr_`, `mnd_`, `set_`, `dsp_`, `doc_`,
`bun_`, `dnc_`, `tok_`, ...). Money is integer cents (`*_cents`). Dates are
`YYYY-MM-DD`; instants are RFC3339 UTC.

---

## Auth & current user

| Method & path | Role | Request | Response |
|---|---|---|---|
| `POST /api/auth/request-code` | public | `{"email":"user@example.com"}` | `204` no body; logs code only in `-dev` |
| `POST /api/auth/verify` | public | `{"email":"...","code":"123456"}` | `200 {"user":{"id","email","name"}}` + `Set-Cookie: aran_session=...`; `401 invalid_code` |
| `POST /api/auth/logout` | public | — | `204`, clears cookie session if present |
| `GET /api/me` | authenticated | — | `200 {"user":{"id","email","name"},"orgs":[{"id","name","role"}]}`; `401` |

## Orgs, invites, API tokens

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `POST /api/orgs` | any authenticated user | `{"name":"Acme"}` | `201 {"org":{"id","name","created_at"}}`; creates owner membership and migrates org DB; `400 invalid_name` |
| `POST /api/orgs/{org}/invites` | owner | `{"email":"...","role":"owner\|approver\|viewer"}` | `201 {"invite":{"id","email","role","expires_at"}}`; in `-dev` also `"token"`; `400 invalid_email\|invalid_role` |
| `POST /api/invites/{token}/accept` | authenticated | — | `200 {"membership":{...}}`; `404 not_found`; `409 invite_accepted`; `410 invite_expired` |
| `GET /invite/{token}` | public | — | `302` to `/ui/?invite={token}`; the SPA shows the accept screen after sign-in. Invite emails in non-dev mode link here and are sent through the org's configured mail sender (`503 mail_unavailable` when no mailbox is configured, `502 mail_send_failed` on transport error). |
| `POST /api/orgs/{org}/tokens` | owner | `{"name":"ci"}` | `201 {"id","name","token"}` (raw token shown once); `400 invalid_name` |

## Cases

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases` | viewer | `?state=<state>&limit=100&offset=0` | `200 {"cases":[...]}` |
| `GET /api/orgs/{org}/cases/{id}` | viewer | — | `200 {"case","invoice","transitions","messages","contacts","payments","approvals","ptps","settlements","disputes","legal_docs"}` |
| `POST /api/orgs/{org}/cases/{id}/transitions` | approver | `{"event":"...","reason":"...","paid_cents":0,"paid_at":"YYYY-MM-DD\|RFC3339"}` | `200 {"case","transition"}`; `400 invalid_event\|invalid_paid_at`; `409 no_transition\|terminal_state\|approval_required` |
| `POST /api/orgs/{org}/cases/{id}/run` | approver | — | `200 {"report":{...}}` (one engine pass for the case); `503 engine_unavailable` |
| `GET /api/orgs/{org}/cases/{id}/timeline` | viewer | — | `200 {"items":[{"kind":"transition\|message","at","id","transition?","message?"}]}` sorted by time |

## Debtors and contacts

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/debtors` | viewer | `?limit=100&offset=0` (limit capped 1000) | `200 {"debtors":[...]}` |
| `POST /api/orgs/{org}/debtors` | approver | `{"kind":"business\|consumer","name":"...","legal_name":"..."}` | `201 {"debtor":{...}}`; `400 invalid_name\|invalid_kind` |
| `GET /api/orgs/{org}/debtors/{id}/contacts` | viewer | — | `200 {"contacts":[...]}` |
| `POST /api/orgs/{org}/debtors/{id}/contacts` | approver | `{"kind":"email\|phone\|address\|social\|postal","value":"...","role":"...","is_primary":false}` | `201 {"contact":{...}}`; `400 invalid_kind\|invalid_value`; `404` debtor missing |

## Invoices and CSV import

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/invoices` | viewer | `?limit=100&offset=0` (limit capped 1000) | `200 {"invoices":[...]}` |
| `POST /api/orgs/{org}/invoices` | approver | `{"number":"INV-1","debtor_id":"deb_...","amount_cents":125000,"currency":"USD","issue_date":"YYYY-MM-DD","due_date":"YYYY-MM-DD","description":"..."}` | `201 {"invoice","case"}` (creates case in `open`); `400 invalid_number\|invalid_debtor\|invalid_amount\|invalid_issue_date\|invalid_due_date`; `404 debtor_not_found` |
| `GET /api/orgs/{org}/invoices/{id}` | viewer | — | `200 {"invoice":{...}}` |
| `POST /api/orgs/{org}/import/invoices` | approver | CSV body, `Content-Type: text/csv` or `text/plain` | `200 {"report":{"rows","created","skipped","errors?"}}`; `415 unsupported_media_type`; `413 body_too_large` (>4 MiB) |
| `POST /api/orgs/{org}/import/payments` | approver | CSV body (`date,amount,reference,invoice_number`; amount in dollars or `c:<cents>`) | `200 {"report":{"rows","recorded","skipped","errors?"}}`; unmatched rows are skipped and reported |
| `POST /api/orgs/{org}/import/stripe` | approver | none; uses the org's `stripe_secret_key` setting | Lists open Stripe invoices and imports them as invoices/cases; `200 {"report":{...},"invoices":N}`; `400 stripe_not_configured`; `503 engine_unavailable` |

CSV columns: required `number`, `debtor_name`, `amount`, `due_date`;
optional `debtor_kind` (`business` default, `consumer`), `debtor_email`,
`debtor_address`, `debtor_state`, `issue_date`, `description`, `external_ref`.
Amount accepts `1234.56` or cents prefixed `c:` (`c:123456`). Each row creates
missing debtors/contacts, an invoice, an `open` case, and a `case.opened` job.
Duplicate `number` within the upload is skipped.

## Payments

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `POST /api/orgs/{org}/cases/{id}/payments` | approver | `{"amount_cents":125050,"paid_at":"YYYY-MM-DD\|RFC3339","method":"bank","reference":"..."}` | `201 {"payment","invoice","case","transition"}`; `400 invalid_amount\|invalid_paid_at`; `503 engine_unavailable` |

`paid_at` defaults to now. Full payment closes the case (`paid_on_time` if
paid on/before due date, otherwise `paid_late`). Partial payments keep the
case open with reduced balance.

## Messages

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases/{id}/messages` | viewer | `?limit=200` | `200 {"messages":[...]}` |
| `POST /api/orgs/{org}/cases/{id}/messages` | approver | `{"subject":"...","body":"...","contact_id":"ct_..."}` | `201 {"message"}` (queued outbound message + outbox row + audit `message.manual`); `400 invalid_body` |

## Playbook and settings

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/playbook` | viewer | — | `200 {"playbook":{...},"pack_reviewed":bool}` (defaults to pack default when none saved) |
| `PUT /api/orgs/{org}/playbook` | approver | `{"playbook":{...}}` | `200 {"playbook"}`; `400 invalid_playbook` |
| `GET /api/orgs/{org}/settings` | viewer | — | `200 {"settings":{"key":"value"}}` |
| `PUT /api/orgs/{org}/settings` | approver | flat JSON object `{"org_name":"Acme", ...}` (string values) | `200 {"settings":{...}}`; `400 invalid_key` |

## Metrics, reports, exports (P5 additions marked)

| Method & path | Role | Response / errors |
|---|---|---|
| `GET /api/orgs/{org}/metrics` | viewer | `200 {"metrics":{...},"aging":[{"label","min_days","max_days","count","total_cents"}]}`; `503 engine_unavailable` |
| `GET /api/orgs/{org}/reports/summary` (P5) | viewer | `200` JSON report summary (metrics rollup + aging buckets, following the `/metrics` shape) |
| `GET /api/orgs/{org}/export/cases.csv` (P5) | viewer | `200 text/csv` attachment of the org's cases |
| `GET /api/orgs/{org}/export/invoices.csv` (P5) | viewer | `200 text/csv` attachment of invoices |
| `GET /api/orgs/{org}/export/payments.csv` (P5) | viewer | `200 text/csv` attachment of payments |
| `GET /api/orgs/{org}/export.zip` (P5) | viewer | `200 application/zip` archive of the org's export data |

`metrics` fields: `invoices_total`, `invoices_open`, `invoices_paid_on_time`,
`invoices_paid_late`, `invoices_settled`, `invoices_written_off`,
`outstanding_cents`, `overdue_cents`, `recovered_cents`,
`written_off_cents`, `paid_on_time_pct`, `avg_days_to_pay`,
`messages_sent`, `replies_received`, `ptps_open`, `ptps_kept`,
`ptps_broken`, `approvals_pending`, `firewall_blocks`, `llm_cost_micro`,
`lookup_cost_micro`, `discovery_lookups`.

## Approvals

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/approvals` | viewer | `?state=pending&limit=100&offset=0` | `200 {"approvals":[...]}` |
| `GET /api/orgs/{org}/approvals/{aid}` | viewer | — | `200 {"approval":{...}}` |
| `POST /api/orgs/{org}/approvals/{id}/decide` | approver | `{"state":"approved\|refused\|edited","note":"..."}` | `200 {"approval"}`; `400 invalid_state`; `409 already_decided` |
| `POST /api/orgs/{org}/approvals/{id}/notify` (P5) | approver | — | Sends the approval notification email with signed approve/refuse links; `200 {"approval":{...},"notified":true}`; `404 not_found`; `409` if not pending; `503` if mail/notify unavailable |
| `GET /api/approvals/act?token=...&decision=approve\|refuse` (P5) | public (signed token) | — | Applies the decision from the signed, expiring link and returns an HTML confirmation page; `400` invalid/missing token or decision; `410` expired token; `409` already decided |
| `POST /api/orgs/{org}/cases/{id}/payment-link` (P5) | approver | `{"success_url":"https://..."}` (optional) | Creates a Stripe payment link for the case's outstanding invoice; `200/201` JSON containing the link (`id`, `url`, `amount_cents`); `404`; `409` no open case/amount; `503` Stripe not configured |
| `POST /api/webhooks/stripe/{org}` (P5) | public, `Stripe-Signature` verified | Stripe event JSON (raw body) | Records the payment and applies the FSM when an event is `checkout.session.completed` / `payment_intent.succeeded`; `200 {"received":true}`; `400 bad_signature`/invalid payload; `404` unknown org |

Approval links carry the approval id, decision, expiry and an HMAC signature
using a secret derived from the deployment master key. Notifications are
plain-text emails composed from the approval and case reference.

## Mandates

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases/{id}/mandate` | viewer | — | `200 {"mandate":{...}\|null,"history":[...]}` |
| `PUT /api/orgs/{org}/cases/{id}/mandate` | approver | `{"floor_cents":0,"currency":"USD","max_installments":1,"max_term_days":0,"max_discount_bps":0,"allow_late_fee_waiver":false,"expires_at":"RFC3339\|YYYY-MM-DD"}` | `201 {"mandate"}`; `400 invalid_mandate\|invalid_expires_at` |

Mandate versions are immutable; the current one is the latest unexpired
version. `floor_cents` cannot exceed the invoice outstanding amount.

## Settlements

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases/{id}/settlements` | viewer | — | `200 {"settlements":[...]}` |
| `POST /api/orgs/{org}/cases/{id}/settlements` | approver | `{"kind":"lump\|installments","total_cents":0,"installments":[{"amount_cents":0,"due_date":"YYYY-MM-DD"}],"late_fee_waived":false,"note":"..."}` | `201 {"settlement","check", "approval_id"?}`; if outside the active mandate, creates a `pending` `settlement_outside_mandate` approval and includes `approval_id`; `409 no_mandate`; `400 invalid_due_date` |
| `POST /api/orgs/{org}/settlements/{sid}/accept` | approver | — | `200 {"settlement","installments"}`; `409 invalid_state` (not `proposed`) |
| `POST /api/orgs/{org}/settlements/{sid}/void` | approver | — | `200 {"settlement"}` (state `voided`) |

## Disputes

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases/{id}/disputes` | viewer | — | `200 {"disputes":[...]}` |
| `POST /api/orgs/{org}/cases/{id}/disputes` | approver | `{"reason":"not_delivered\|wrong_amount\|already_paid\|quality\|never_ordered\|other","claimed_cents":0}` | `201 {"dispute"}`; `400 invalid_reason\|invalid_amount` |
| `POST /api/orgs/{org}/disputes/{did}/resolve` | approver | `{"outcome":"creditor\|conceded\|escalated","note":"..."}` | `200 {"dispute"}` (`resolved_creditor` / `conceded` / `escalated`); `400 invalid_outcome` |

## Legal documents, bundles, limitation

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases/{id}/legal-docs` | viewer | — | `200 {"legal_docs":[...]}` |
| `POST /api/orgs/{org}/cases/{id}/legal-docs` | approver | `{"kind":"demand_letter\|pre_action\|small_claims_packet\|other"}` | `201 {"legal_doc":{...},"approval_id"}`; creates a `pending` `legal_doc_send` approval; `400 invalid_kind`; `503 unavailable\|not_implemented` |
| `GET /api/orgs/{org}/legal-docs/{did}/download` | viewer | — | `200 text/markdown; charset=utf-8` file bytes; `403 forbidden_path` (path outside `out/`); `404 not_found` |
| `POST /api/orgs/{org}/cases/{id}/bundle` | approver | — | `201 {"bundle":{...}}`; `503 unavailable\|not_implemented` |
| `GET /api/orgs/{org}/cases/{id}/limitation` | viewer | — | `200 {"known":bool,"deadline":"YYYY-MM-DD" (when known)}`; `503 unavailable` |

## Agent

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/cases/{id}/agent-runs` | viewer | `?limit=100` | `200 {"runs":[...],"llm_calls":[...]}` |
| `POST /api/orgs/{org}/cases/{id}/agent` | approver | — | Runs the agent once for the case (`TriggerManual`); `200 {"result":{...}}`; `503 unavailable\|not_implemented` |
| `PUT /api/orgs/{org}/cases/{id}/autonomy` | approver | `{"autonomy":"draft_only\|approve_sensitive\|autonomous_within_mandate"}` | `200 {"case"}`; `400 invalid_autonomy` |

## Provider configuration

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/providers` | viewer | — | `200 {"providers":[{"provider","kind","base_url","model","enabled","tos_ack_version","has_secret","updated_at"}]}` |
| `PUT /api/orgs/{org}/providers/{name}` | approver | `{"kind":"openai\|anthropic\|openai_compat\|codex_oauth\|claude_oauth","base_url":"","model":"","api_key":"...","enabled":true,"tos_ack":false}` | `200 {"provider":view}`; `400 invalid_kind\|tos_ack_required` (`tos_ack` must be true for OAuth kinds); `503 unavailable` |
| `DELETE /api/orgs/{org}/providers/{name}` | approver | — | `204` (idempotent, missing -> `204`) |
| `POST /api/orgs/{org}/providers/{name}/test` | approver | — | `200 {"ready":true}` or `200 {"ready":false,"error":"..."}`; `404 not_found` |
| `GET /api/orgs/{org}/providers/notice` | viewer | — | `200 {"subscription_oauth_warning":"..."}` |

Secrets are write-only (`api_key` in, never returned; `has_secret` reports
presence) and sealed with the master key bound to the org id.

## Mail configuration

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/mail` | viewer | — | `200 {"mail":null}` or `{"mail":{"kind","address","meta","has_secret"}}` |
| `PUT /api/orgs/{org}/mail` | approver | `{"kind":"gmail\|smtp","address":"billing@example.com","secret":<any JSON>,"meta":<any JSON>}` | `200 {"mail":view}`; `400 invalid_kind\|invalid_address` (accepted kinds: `gmail`, `graph`, `smtp`). For `graph`, `secret` is `{"tenant_id","client_id","client_secret","refresh_token"}` for delegated auth (`/me/...`) or `{"tenant_id","client_id","client_secret"}` for application auth (`/users/{address}/...`), optional `base_url`/`token_url` for tests. For `smtp`, `secret` is `{"host","port","username","password","from","imap_host","imap_port","imap_username","imap_password","imap_tls"}`: SMTP sends outbound mail and the IMAP fields (host required, port default 993, `imap_tls` one of `tls` default / `starttls` / `none` for tests) let the poller read replies. |
| `DELETE /api/orgs/{org}/mail` | approver | — | `204` (idempotent) |
| `POST /api/orgs/{org}/mail/test` | approver | — | `200 {"ok":true}` or `200 {"ok":false,"error":"..."}`; `404 not_found` |

`secret` is sealed at rest and never returned (`has_secret` only).

## Discovery (Treg) configuration

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/discovery` | viewer | — | `200 {"treg":null}` or `{"treg":{"mode","has_secret"}}` |
| `PUT /api/orgs/{org}/discovery` | approver | `{"mode":"end_user\|own_token\|platform","token":"..."}` | `200 {"treg":{"mode","has_secret"}}`; `400 invalid_mode` |

## Do-not-contact list

| Method & path | Role | Request / query | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/dnc` | viewer | `?limit=200&offset=0` | `200 {"entries":[...]}` |
| `POST /api/orgs/{org}/dnc` | approver | `{"scope":"email\|phone\|person\|domain","value_norm":"...","reason":"opt_out\|treg_451\|human\|complaint"}` | `201 {"entry"}`; `400 invalid_scope\|invalid_value\|invalid_reason` |

## Health (P5)

| Method & path | Auth | Response |
|---|---|---|
| `GET /api/health` | public | `200` JSON liveness payload (e.g. `{"status":"ok"}`); used by the compose healthcheck |

---

## P5 route notes

The P5 routes above (`/api/health`, `/reports/summary`, `/export/*.csv`,
`/export.zip`, `/approvals/{id}/notify`, `/api/approvals/act`,
`/cases/{id}/payment-link`, `/api/webhooks/stripe/{org}`) are part of the
public API. Shapes follow the server's existing conventions: org-scoped routes
require viewer+ (or approver+ for mutations), errors use the envelope above,
and the webhook verifies `Stripe-Signature` against the org's webhook signing
secret before recording payments.

## Outbound webhooks

Set the org settings `webhook_url` and `webhook_secret` (via
`PUT /api/orgs/{org}/settings`). The engine then enqueues and delivers
webhooks on each case transition (`case.transition`) and each recorded payment
(`payment.recorded`), dispatched at the end of every tick. Each POST carries
`X-Aran-Signature: sha256=<hex HMAC-SHA256 of "<unix-ts>.<raw body>" with the
secret>` and `X-Aran-Timestamp: <unix-ts>`. Deliveries retry on failure and are
marked `dead` after 5 attempts; the tick report includes `webhooks_delivered`
and `webhooks_failed`.

Sample payload:

```json
{"actor":"human:usr_...","case_id":"case_...","event":"case.transition",
 "from":"past_due","invoice_number":"INV-800","reason":"payment recorded",
 "state":"paid_late","to":"paid_late","transition_event":"payment_full"}
```

## Inbound

| Method & path | Role | Request | Response / errors |
|---|---|---|---|
| `GET /api/orgs/{org}/inbound/unmatched` | viewer | `?limit=` (default 50) | `200 {"unmatched":[{"id","from_addr","to_addr","subject","body_text","message_id","in_reply_to","received_at","reason","created_at"}]}` newest first; replies that match no case are stored here by the poller and never dropped |
| `DELETE /api/orgs/{org}/inbound/unmatched/{id}` | approver | — | `204`; `404 not_found` |

## Sending kill switch

Org setting `sending_paused` (via `PUT /api/orgs/{org}/settings`,
`{"sending_paused":"true"}`) stops all outbound delivery: the engine tick
leaves messages queued, sends nothing, and reports `"sending_paused":true`.
Cases still advance and inbound/approvals still process; set it back to
`"false"` to deliver the queued mail. The UI exposes it under Settings →
Automation → Sending.
