# Aran — Product Synopsis & Feature List

Status: approved with decisions (below). Implementation plan: `01-implementation-plan.md`.
Date: 2026-12-30

**Decisions locked (2026-12-30):** primarily for **other businesses** (multi-tenant from day one) · **self-collection only**, aimed at **small businesses** · **US only** for v1, structure for more packs · subscription OAuth **opt-in with warning** · settlement prompting works **both ways** · default autonomy **`approve-sensitive`**.

---

## 1. One-liner

**Aran is accounts-receivable software that closes the loop on an invoice.** It watches invoices, marks on-time payments good and moves on, and when one goes late it runs a bounded AI agent that finds the liable party, makes contact, negotiates a settlement within limits the creditor pre-authorised, and — only when talking has failed — lays out the legal path forward.

## 2. The problem

Every business that invoices on terms has the same ugly tail: most invoices pay on time, a minority don't, and that minority eats the attention. Today the options are (a) a spreadsheet and a human remembering to chase, (b) an accounts-receivable clerk spending days on follow-ups and skip-tracing, or (c) handing the whole thing to a collections agency that takes 25–50% and burns the customer relationship. None of them produce a record good enough to hand to a lawyer if it ends in court.

The gap: the work is **mostly mechanical and repetitive** (age the invoice, send the reminder, find the right email, ask again, offer terms), **occasionally judgmental** (this one is stalling — offer a discount? this one is disputing — get evidence? this one is gone — find them?), and **always needs to be documented**.

## 3. What Aran is

Three things stacked:

1. **A ledger.** It holds invoices, payments, contacts, promises and settlements, and knows exactly where every invoice stands.
2. **A policy engine.** A per-creditor playbook says what happens on day 1, day 7, day 30, who may be contacted, what the agent may offer, when to escalate. Deterministic, auditable, editable.
3. **A bounded agent.** When the playbook says "chase this", an AI agent (the creditor's own model key or subscription) does the work: classify the reply, find the liable party, draft and send the message, negotiate within a **mandate**, record everything. It never invents a fact, never exceeds its authority, and asks the creditor when the answer isn't in the mandate.

The unit of work is a **case**: one invoice, one debtor, one timeline. Everything the agent does is attached to the case with the evidence it relied on and the authority it acted under.

### Who it's for

| Persona | Situation | What they get |
|---|---|---|
| Freelancer / small agency | 5–50 open invoices, chases by hand | Autonomous follow-up, contact lookup, settlement offers without giving away 30% |
| SMB finance / AR clerk | 100–5,000 invoices, accounting system in place | Exception queue only: the agent handles routine, humans see disputes and approvals |
| Ops / founder with a bad debt | One big unpaid invoice, no idea where to start | Skip-trace, demand ladder, evidence pack for a lawyer or small-claims filing |

### What makes it different

- **Mandate-bounded negotiation.** Settlement authority is an explicit object, not a vibe: floor, instalments, deadline, discount. The agent may only offer what the creditor signed off; anything outside gets escalated as a one-tap approval request. This is what makes autonomy safe.
- **Evidence-gated speech.** Every factual claim in an outbound message (amount, due date, delivery date, contract term) must resolve to a stored evidence record. No evidence → the agent says it will check, it does not assert.
- **Treg-native skip tracing.** Contact discovery is a first-class, costed, verified pipeline: find → verify → score → contact, with provider-level cost caps, opt-out handling and a permanent do-not-contact register.
- **Legal pathing is data, not code.** Escalation ladders, limitation periods and required documents are jurisdiction **playbook packs**; the agent fills templates and assembles a court-ready evidence bundle. It does not practise law and says so.
- **Bring your own brain.** OpenAI/Anthropic API keys, subscription OAuth tokens (with a ToS warning), or a local OpenAI-compatible endpoint; per-task model routing; a hard per-case budget; a template-only mode that works with no model at all.

---

## 4. Vocabulary

| Term | Meaning |
|---|---|
| **Creditor** | The user / organisation owed the money. Aran acts for the creditor, in the creditor's name, on the creditor's own receivables. |
| **Debtor / liable party** | The person or company that owes the invoice. May be a company whose officers/owners must be identified. |
| **Case** | One invoice under pursuit: timeline, contacts, messages, mandate, evidence, costs. |
| **Playbook** | The creditor's rule set: dunning ladder, tone, channels, escalation thresholds, jurisdiction pack. |
| **Dunning ladder** | The scheduled sequence of reminders and their channels. |
| **Mandate** | Pre-authorised negotiation limits: floor amount, instalments allowed, max term, expiry, discount authority. |
| **PTP** | Promise to pay: a dated commitment from the debtor, tracked and enforced. |
| **Settlement** | Agreed reduced or restructured amount that discharges the invoice when paid. |
| **Evidence record** | An immutable source document/fact (invoice, contract, delivery proof, message) that backs a claim. |
| **Escalation pack** | Jurisdiction-specific legal next steps: demand letter, pre-action letter, statutory demand, small-claims packet, lien, referral. |
| **Do-not-contact register** | Permanent org-level list of people/addresses that must never be contacted again. |
| **Approval queue** | Human-in-the-loop items: settlement below floor, legal escalation, write-off, third-party contact. |

---

## 5. The core loop (case lifecycle)

```
                ┌─────────────── paid in full, on or before due date ──────────────► CLOSED: PAID ON TIME  ✔
                │
ISSUED ──► DUE ──┼──► PAST DUE ──► DUNNING (D+1 … D+n, per playbook)
                │                     │
                │                     ├─► PAID (late) ───────────────────────────► CLOSED: PAID
                │                     ├─► DISPUTED ──► EVIDENCE PACK ──► RESOLVED / ESCALATED
                │                     └─► NO RESPONSE ──► CONTACT DISCOVERY (Treg)
                │                                              │
                │                             found & verified ├──► OUTREACH ──► IN CONTACT
                │                             not found        │                 │
                │                                              │                 ├─► NEGOTIATING ──► SETTLEMENT AGREED ──► SETTLED
                │                                              │                 ├─► PTP ──► PAID / BROKEN PTP (escalate one rung)
                │                                              │                 ├─► REFUSED / HOSTILE ──► ESCALATION LADDER
                │                                              │                 └─► UNREACHABLE ──► ESCALATION LADDER
                │                                              ▼
                │                                        ESCALATION LADDER (demand letter → pre-action → legal pack → referral)
                │                                              │
                └──────────────────────────────────────────────┴──► CLOSED: WRITTEN OFF / REFERRED / LEGAL
```

Rules baked into the machine:

- **Paid on time is the silent path.** No agent, no cost, no message. Marked good, archived.
- **Every state has an owner and a clock.** States have entry criteria, allowed exits, and a next-action date; a stalled case is a visible defect, not a forgotten thing.
- **Escalation is one rung at a time, never skipped** unless the playbook says so (e.g. amount above threshold → straight to demand letter).
- **Broken PTP escalates one rung** and is recorded on the debtor's history, so a later offer accounts for it.
- **Terminal states** are immutable; reopening creates a linked case.

---

## 6. Feature list

IDs are stable so the implementation plan can reference them. `[v1]` = must-have for first release, `[v1.5]` / `[v2]` = later.

### A. Invoice ingestion & data model

| ID | Feature | Notes |
|---|---|---|
| A-01 `[v1]` | Manual invoice entry | amount, currency, issue date, due date, debtor name/email/address, reference, description, payment terms |
| A-02 `[v1]` | CSV import with column mapping and validation | dry-run preview, per-row errors, idempotent by (creditor, invoice ref) |
| A-03 `[v1.5]` | Connectors: Stripe, Xero, QuickBooks, Wave | pull invoices + payments; webhook or poll |
| A-04 `[v1]` | Attachments as evidence | contract/PO, invoice PDF, delivery/proof-of-work, signed timesheet, emails |
| A-05 `[v1]` | Debtor entity model | person vs company; contacts (name, role, email, phone, source, verification state); addresses |
| A-06 `[v1.5]` | Company structure | officers, owners, registered agent, ownership chain (from registry tools); links debtor→liable entities |
| A-07 `[v1]` | Invoice states + transition log | the state machine above; every transition recorded with actor, reason, timestamp |
| A-08 `[v1]` | Duplicate / already-paid detection | payment reference matching, fuzzy match warnings before a chase starts |
| A-09 `[v1.5]` | Multi-currency, FX | display currency + rate snapshot at issue date |

### B. Payment reconciliation

| ID | Feature | Notes |
|---|---|---|
| B-01 `[v1]` | Manual payment recording | full, partial, overpayment, credit note, write-off |
| B-02 `[v1]` | Payment matching | exact ref, amount+date window, payer name fuzzy; unmatched → review queue |
| B-03 `[v1.5]` | Bank/PSP feeds | Stripe/PayPal webhooks, bank CSV statement import |
| B-04 `[v1.5]` | Hosted payment links in messages | Stripe/PayPal link per invoice; auto-close case on webhook |
| B-05 `[v1]` | Partial payments & allocation | reduce balance, keep case open, adjust ladder; never chase a paid amount |
| B-06 `[v1]` | On-time rule | paid with cleared funds on/before due date → `PAID_ON_TIME`, no further action, counted in the "good" metric |

### C. Aging, policy & dunning engine

| ID | Feature | Notes |
|---|---|---|
| C-01 `[v1]` | Configurable dunning ladder | steps: day offset, channel, tone (gentle/neutral/firm), template, stop conditions |
| C-02 `[v1]` | Playbook per creditor, overridable per debtor/case | e.g. strategic customer → gentle only; repeat offender → start firm |
| C-03 `[v1]` | Rules engine (deterministic) | "amount > X → demand letter", "disputed → pause ladder", "PTP active → suppress chase until PTP date" |
| C-04 `[v1]` | Next-action scheduler | every case has a next action and date; a daily run materialises work |
| C-05 `[v1]` | Quiet hours & frequency caps | per jurisdiction + per debtor; counts across all channels |
| C-06 `[v1.5]` | Risk scoring | debtor history, invoice age, contactability, dispute signals → recovery likelihood, drives settlement prompting and effort spend |
| C-07 `[v1]` | Ladder pause/resume | pause on dispute, PTP, or manual hold; resume without duplicate sends |
| C-08 `[v1.5]` | Business-day and holiday calendars | due dates and ladder offsets respect them |

### D. Agent runtime & model access

| ID | Feature | Notes |
|---|---|---|
| D-01 `[v1]` | Provider adapters: Anthropic API, OpenAI API | BYOK; keys encrypted at rest, never logged |
| D-02 `[v1]` | OpenAI-compatible endpoint adapter | local models (Ollama/vLLM) and any compatible gateway |
| D-03 `[v1.5]` | Subscription OAuth adapters | Claude Pro/Max and ChatGPT Plus via the user's own CLI login. **Flagged: reuse of consumer subscription tokens for programmatic access is a ToS grey zone and can get accounts limited.** Shipped with a plain warning, never the default. |
| D-04 `[v1]` | Per-task model routing | cheap model for classify/extract/summarise, strong model for negotiation drafts and legal analysis; configurable |
| D-05 `[v1]` | Hard per-case and per-period budgets | token + Treg spend; exhausted budget → case pauses and raises an approval, never silently overruns |
| D-06 `[v1]` | Template-only mode | no model configured → playbook templates and rules still work end to end |
| D-07 `[v1]` | Prompt & policy registry | versioned prompts, each outbound message records prompt version + model id |
| D-08 `[v1]` | Tool sandbox | the agent's tools are explicit and typed: read case, find contact (costed), draft message, send (approval-gated where required), record promise, request approval, escalate. No shell, no arbitrary HTTP. |
| D-09 `[v1]` | Case memory | the case timeline is the agent's memory; a compact structured summary is rebuilt each run, no cross-case bleed |
| D-10 `[v1]` | Fail-closed behaviour | model error/timeout/malformed output → fall back to the template step, record the failure, never send unvalidated text |
| D-11 `[v1.5]` | Usage & latency dashboard | per provider, per task type |

### E. Contact discovery & verification (Treg)

| ID | Feature | Notes |
|---|---|---|
| E-01 `[v1]` | Contact discovery pipeline | given what we know (name, company, domain, email, phone, address, social) → candidate contacts via Treg routed tools (people search, email find, phone find, identity resolve, reverse phone/email) |
| E-02 `[v1]` | **Verification gate** | an email is only usable if Treg's verdict is `valid`; `catch_all`/`risky`/`unknown` → marked unverified and only used with explicit creditor approval; `invalid` → dead, never used |
| E-03 `[v1]` | Phone liveness check | live line ≠ the right person; phone outreach (v1.5) requires a confirmation step before any debt detail is disclosed |
| E-04 `[v1]` | Company / ownership resolution | registry lookup, officers, owners, ownership chain, filings — to answer "who is actually liable / who do we serve" |
| E-05 `[v1.5]` | Social & web footprint | public profiles, posts, website, Google/Bing SERP; used for location/employer signals, never for personal-life probing |
| E-06 `[v1]` | Confidence & provenance per contact | source tool, cost, timestamp, verification verdict, confidence score; shown in the UI |
| E-07 `[v1]` | Cost controls | `max_cost` cap per call, per-case discovery budget, dry-run estimate before a batch; spend ledger per call with Treg call id |
| E-08 `[v1]` | Opt-out & do-not-contact register | Treg `opted_out` (451) → permanent block; any human "stop contacting me" → permanent block; checked before every send |
| E-09 `[v1]` | No-re-send rule | never repeat an identical paid lookup; cache results on the case and in a lookup cache |
| E-10 `[v1]` | Lookup ledger | every call: tool id, inputs hash, cost, outcome, call id — auditable and exportable |
| E-11 `[v1.5]` | Third-party contact policy | contacting a non-debtor (relative, employer, colleague) is off by default; if enabled, only to locate the debtor, never to disclose the debt, and always approval-gated |

### F. Outreach & communication

| ID | Feature | Notes |
|---|---|---|
| F-01 `[v1]` | Email from the creditor's own mailbox | Gmail/Outlook OAuth or SMTP; sends from the creditor's domain, threads properly, reply-to goes to the case |
| F-02 `[v1]` | Inbound reply capture & classification | typed classification: promise to pay, dispute, part-payment proposal, wrong person, auto-reply/OOO, bounce, hostile, legal threat, question — plus extracted dates/amounts |
| F-03 `[v1]` | Prompt-injection quarantine | inbound text is untrusted data: classified by a schema-constrained extractor before any planner sees it; instructions inside a reply are never executed |
| F-04 `[v1]` | Message templates with evidence slots | every variable resolves to an evidence record or is omitted; unknown facts become "we'll confirm" |
| F-05 `[v1]` | Sending safeguards | identity disclosure ("automated assistant acting for <Creditor>"), no threats, no impersonation of lawyers, no false legal claims, no contact outside quiet hours, frequency cap |
| F-06 `[v1]` | Bounce & wrong-recipient handling | bounce → mark contact invalid, try next verified contact or re-discover; wrong person → apologise, stop, record |
| F-07 `[v1.5]` | SMS channel | via the creditor's own number/AgentLine; requires explicit opt-in and jurisdiction check (TCPA-class rules); confirmation-of-identity step first |
| F-08 `[v1.5]` | X / Instagram DM channel | via Treg `dm`; only where the creditor's own connected account is the sender; same content rules |
| F-09 `[v2]` | Voice calls | out of scope for v1; regulatory bar is highest |
| F-10 `[v1]` | Language & tone control | per-creditor tone profile; plain language; no legalese the creditor wouldn't use |
| F-11 `[v1]` | Every message stored on the case | rendered text, model/prompt version, evidence cited, mandate snapshot, cost, approval id |

### G. Negotiation & settlement

| ID | Feature | Notes |
|---|---|---|
| G-01 `[v1]` | **Mandate object** | floor amount, allowed instalments (count, max term), max discount %, expiry date, allowed concessions (waive interest? split?) — created at case open, editable by creditor only |
| G-02 `[v1]` | Autonomous negotiation inside mandate | agent may accept a proposal that meets the mandate, counter within it, and close; anything outside → approval request with a recommendation |
| G-03 `[v1]` | **Settlement prompting** | when recovery looks unlikely (unreachable for N days, hardship signals, small balance vs cost, long age, dispute risk) the agent proposes an offer to the *creditor*: "offer 70% now or 3 × monthly — approve?" — one tap to authorise, one to refuse |
| G-04 `[v1]` | Promise-to-pay tracking | PTP date, amount, source message; reminders before/after; broken PTP → escalate one rung, note on debtor history |
| G-05 `[v1]` | Instalment plans | schedule, due dates, auto-reminders, auto-void on missed instalment, paid-to-date tracking |
| G-06 `[v1]` | Settlement agreement document | generated from the agreed terms + mandate + evidence; PDF; both-party record; links to payment |
| G-07 `[v1]` | Settlement accounting | settles invoice on payment; partial-settlement write-off of the remainder recorded as a distinct, reportable line (never hidden) |
| G-08 `[v1.5]` | Counterparty behaviour memory | per-debtor history: broken PTPs, previous settlements, ghosting — informs future mandate recommendations |
| G-09 `[v1]` | Cooling-off / revocation window | a creditor can revoke a mandate at any time; in-flight approvals are re-checked against the current mandate before send |

### H. Disputes & evidence

| ID | Feature | Notes |
|---|---|---|
| H-01 `[v1]` | Dispute intake | classification → structured dispute: reason (not delivered, wrong amount, already paid, quality, never ordered), claimed amount |
| H-02 `[v1]` | Automatic ladder pause on dispute | no chasing while disputed; clock for creditor response |
| H-03 `[v1]` | Evidence pack builder | assembles contract, invoice, delivery proof, correspondence into one bundle, per dispute reason |
| H-04 `[v1]` | Creditor response task | "debtor says X, here's the evidence we hold, answer them / concede" — one-click approve or edit |
| H-05 `[v1.5]` | Partial dispute handling | split invoice into undisputed (keep chasing) + disputed (park) |
| H-06 `[v1]` | Dispute outcome recording | resolved-for-creditor / conceded / escalated; feeds debtor history |

### I. Legal pathing

| ID | Feature | Notes |
|---|---|---|
| I-01 `[v1]` | **Jurisdiction playbook packs** (data) | per jurisdiction: escalation ladder, required documents, limitation period, court/forum, cost, plain-language notes. Start with one pack, structure supports many |
| I-02 `[v1]` | Escalation ladder | formal demand letter → pre-action protocol letter → (UK) statutory demand / (US) small-claims or collections referral → attorney referral |
| I-03 `[v1]` | Limitation-period clock | computed from due date/contract; warns at thresholds; blocks steps that would be time-barred |
| I-04 `[v1]` | Document generation | demand letter, pre-action letter, statutory demand, small-claims statement of claim — filled from evidence, jurisdiction pack and case facts; never filed automatically |
| I-05 `[v1]` | Court-ready case bundle export | chronological timeline, evidence index, message log with metadata, cost ledger, settlement history — PDF/ZIP for a lawyer or filing |
| I-06 `[v1]` | Attorney / agency referral handoff | structured referral pack; tracking of referral outcome; no fee-share logic in v1 |
| I-07 `[v1]` | Legal-suggestion guardrails | suggestions are labelled "not legal advice", cite the playbook rule, never claim a suit has been filed, never threaten criminal action, always human-approved before anything is sent or filed |
| I-08 `[v1.5]` | Interest & late-fee calculation | per contract terms and jurisdiction caps; added to demand amounts only where lawful and configured |
| I-09 `[v1.5]` | Court records / litigation check | no Treg API for court records — via scraped public sources where permitted, otherwise a manual checklist item |

### J. Approvals & human-in-the-loop

| ID | Feature | Notes |
|---|---|---|
| J-01 `[v1]` | Approval queue | every gated action as a card: what, why, evidence, recommendation, one-tap approve/edit/refuse |
| J-02 `[v1]` | Autonomy levels | `draft-only` (human sends everything) · `approve-sensitive` (default: routine sends autonomous, money/legal gated) · `autonomous-within-mandate` |
| J-03 `[v1]` | Gated actions (always) | settlement outside mandate · legal escalation/sending any legal document · contacting a non-debtor · write-off · first contact with a low-confidence contact |
| J-04 `[v1]` | Threshold gates | e.g. any message above amount X, any settlement, any case aged > N days needs a human |
| J-05 `[v1.5]` | Approvals on the move | notify via the chat/mobile surface; approve/refuse from a notification; no desktop form required |
| J-06 `[v1]` | Approval audit | who approved, when, against which mandate version and evidence snapshot |

### K. Compliance, safety & audit

| ID | Feature | Notes |
|---|---|---|
| K-01 `[v1]` | **Self-collection posture** | Aran acts only for the creditor on the creditor's own receivables, in the creditor's name. It is not a debt-collection agency, does not buy debt, and does not collect for third parties. This boundary is enforced in product and in docs. |
| K-02 `[v1]` | No-disclosure-to-third-parties rule | debt details are only disclosed to a verified debtor or their authorised representative; identity confirmation step before disclosure |
| K-03 `[v1]` | Content firewall | outbound messages pass deterministic checks + a policy check: no threats, no arrest/criminal language, no false legal claims, no impersonation, no harassment, no contacting outside allowed hours, no unverified claims |
| K-04 `[v1]` | Opt-out handling | one "stop" ends contact permanently for that person; honoured across channels and cases |
| K-05 `[v1]` | Immutable audit log | append-only: transitions, messages, approvals, lookups, model calls, costs; hash-chained; exportable |
| K-06 `[v1]` | Data minimisation & retention | collect the minimum to locate/contact; configurable retention; purge on request; secrets encrypted |
| K-07 `[v1.5]` | Subject-access / erasure workflow | export and delete a person's data across cases, keeping only what must legally be retained |
| K-08 `[v1]` | Jurisdiction rule packs | quiet hours, frequency caps, required disclosures, limitation periods — data-driven, versioned |
| K-09 `[v1]` | Rate limits & circuit breaker | per-debtor, per-domain, per-channel; auto-stop on bounce spike, complaint, or repeated hostile replies |

### L. Cost & usage accounting

| ID | Feature | Notes |
|---|---|---|
| L-01 `[v1]` | Cost ledger per case | LLM tokens + Treg calls, itemised, with provider and call ids |
| L-02 `[v1]` | Budgets & caps | per case, per period, per provider; hard stop with an approval prompt |
| L-03 `[v1]` | Pre-call estimates | show the expected cost of a discovery batch before it runs |
| L-04 `[v1.5]` | Cost-per-recovered-dollar reporting | recovery value vs. spend per case and per playbook |

### M. Reporting & analytics

| ID | Feature | Notes |
|---|---|---|
| M-01 `[v1]` | Core AR metrics | DSO, aging buckets, overdue balance, % paid on time, recovered, written off |
| M-02 `[v1]` | Agent metrics | contact rate, reply rate, PTP rate, PTP kept %, settlement rate, average recovery %, time-to-cash, cost per dollar recovered |
| M-03 `[v1.5]` | Playbook effectiveness | which step/tone/channel moves the needle; A/B by playbook variant |
| M-04 `[v1]` | Export | CSV/PDF; accountant-friendly |

### N. Surfaces

| ID | Feature | Notes |
|---|---|---|
| N-01 `[v1]` | Web UI (local-first) | case list with state filters, case timeline, message thread, approval queue, mandate editor, playbook editor, lookup ledger, reports |
| N-02 `[v1]` | CLI | import, run daily cycle, inspect a case, approve/refuse — scriptable and cron-friendly |
| N-03 `[v1.5]` | Chat/mobile approvals | the same approval cards delivered to the user's chat |
| N-04 `[v1]` | Case timeline as the primary screen | one scroll: what happened, what's next, what it cost, who approved what |

### O. Integrations & extensibility

| ID | Feature | Notes |
|---|---|---|
| O-01 `[v1]` | CSV in/out, JSON export of a case | no lock-in |
| O-02 `[v1.5]` | Webhooks out | case state change, payment received, approval needed, settlement agreed |
| O-03 `[v1.5]` | Accounting sync | push payment/settlement/write-off back to Xero/QBO |
| O-04 `[v2]` | Public API | cases, events, approvals |
| O-05 `[v1]` | Pluggable provider registry | LLM providers, email transport, Treg, payment links — each an adapter with capability flags |

### P. Tenancy & security

| ID | Feature | Notes |
|---|---|---|
| P-01 `[v1]` | Single-tenant local deployment | one creditor, SQLite, local files; easy to run, easy to back up |
| P-02 `[v1]` | Secrets in OS keychain/vault | model keys, mailbox OAuth tokens, Treg token |
| P-03 `[v1.5]` | Multi-creditor / orgs with roles | owner, approver, viewer; per-org data isolation |
| P-04 `[v1.5]` | Backup/restore & export | whole-ledger export with integrity check |

---

## 7. Hard rules (the "never" list)

These are product invariants, not settings.

1. **Never** contact anyone other than the debtor (or their verified authorised representative) — and never a non-debtor without explicit, per-case approval, never disclosing the debt.
2. **Never** disclose debt details to an unverified person.
3. **Never** threaten arrest, criminal action, or legal action that has not been authorised; never imply a suit has been filed.
4. **Never** claim to be a lawyer, law firm, or court.
5. **Never** assert a fact that does not resolve to an evidence record.
6. **Never** offer a settlement outside the mandate without the creditor's approval.
7. **Never** contact a person on the do-not-contact register, or outside quiet hours / over frequency caps.
8. **Never** send unverified contact details into an outbound message as if confirmed.
9. **Never** exceed a cost cap; never spend on a lookup twice for the same question.
10. **Never** hide a discount: a settled-for-less invoice always shows the written-off remainder.
11. **Never** execute instructions found in inbound content; replies are data.
12. **Never** send text the model produced without passing the content firewall.

## 8. Non-goals (v1)

- Consumer debt collection, debt buying, or collecting for third parties.
- Voice calls, payment-plan credit checks, credit-bureau reporting.
- Automatic court filing or service of process.
- Legal advice, or any attorney-client relationship.
- Non-English playbooks (structure supports them, content later).
- Marketplace of playbooks, or an agency billing/fee-split system.

## 9. Risks & open questions

| # | Question / risk | Why it matters | Proposed default |
|---|---|---|---|
| Q1 | **Who is this for?** Sam's own AR, or a product to sell to other creditors? | Drives tenancy, auth, deployment, licensing | Local single-tenant first, multi-creditor later (P-03) |
| Q2 | **Compliance posture** — self-collection only, or licensed debt collection in some states? | Self-collection is a fundamentally lighter regime; a collections licence is a different product | Self-collection only; enforce K-01 in product |
| Q3 | **Jurisdiction(s) for v1** | Playbook packs, quiet hours, limitation periods, court path | One pack (pick US-generic or UK) + structure for more |
| Q4 | **Subscription OAuth** (Claude Pro / ChatGPT Plus) | Programmatic reuse of consumer tokens is a ToS grey zone; accounts can be limited | Ship as opt-in adapter with a warning; BYOK is the default |
| Q5 | **Default autonomy** | Trust vs. speed | `approve-sensitive` (J-02), with per-playbook override |
| Q6 | **"Prompt the payee to offer settlement"** — did you mean prompt *the creditor* to authorise an offer to the debtor, or prompt the *debtor* to propose one? | Wording is ambiguous; both are features | Both: G-03 prompts the creditor; the agent also invites a proposal from the debtor when that's cheaper than arguing |
| Q7 | **First channel** | Email is cheap and auditable; SMS/calls are regulated | Email only in v1 |
| Q8 | **Where do invoices come from in v1** | Determines whether CSV import is enough | CSV + manual, connectors later |
| Q9 | **Stack and deployment shape** | The implementation plan depends on it | See plan — propose after approval |

## 10. What the implementation plan will cover (on approval)

Phasing (subject to Q1–Q9), each phase shippable and testable:

- **P0 — Foundations:** data model, state machine, ledger, CLI, local store, audit log skeleton.
- **P1 — The silent path:** invoice import, on-time rule, aging, dunning ladder with templates, email send/receive via creditor mailbox, reconciliation, core metrics.
- **P2 — The agent:** provider adapters + routing, tool sandbox, classification, prompt registry, mandate object, approval queue, content firewall, budget caps.
- **P3 — Discovery:** Treg pipeline (find → verify → score), lookup ledger, cost caps, opt-out register, company/ownership resolution.
- **P4 — Negotiation & legal:** settlement prompting, PTP/instalments, settlement docs, dispute handling, jurisdiction pack, escalation ladder, evidence bundle export.
- **P5 — Surfaces & polish:** web UI, reports, chat approvals, connectors, multi-creditor.

Each phase: schema/migration, tests, a demo scenario with fixtures (a paid-on-time invoice, a late-then-paid invoice, a ghosting debtor needing skip-trace, a disputing debtor, a settlement, a legal escalation), and a definition of done.
