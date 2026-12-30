-- per-org database: ledger, cases, agent, discovery, legal, audit, costs, jobs.
-- Table names avoid SQL keywords ("case" is reserved in SQLite, hence case_file).

CREATE TABLE schema_migrations (
  version    INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE playbook (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  version    INTEGER NOT NULL DEFAULT 1,
  is_default INTEGER NOT NULL DEFAULT 0,
  body       TEXT NOT NULL DEFAULT '{}',        -- JSON playbook
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE debtor (
  id         TEXT PRIMARY KEY,
  kind       TEXT NOT NULL CHECK (kind IN ('business','consumer')),
  name       TEXT NOT NULL,
  legal_name TEXT NOT NULL DEFAULT '',
  risk_score INTEGER NOT NULL DEFAULT 0,
  notes      TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE debtor_contact (
  id           TEXT PRIMARY KEY,
  debtor_id    TEXT NOT NULL REFERENCES debtor(id),
  kind         TEXT NOT NULL CHECK (kind IN ('email','phone','address','social','postal')),
  value        TEXT NOT NULL,
  role         TEXT NOT NULL DEFAULT '',
  source       TEXT NOT NULL DEFAULT 'manual',
  verification TEXT NOT NULL DEFAULT 'unchecked'
               CHECK (verification IN ('unchecked','valid','catch_all','risky','unknown','invalid','live')),
  confidence   REAL NOT NULL DEFAULT 0,
  verified_at  TEXT,
  is_primary   INTEGER NOT NULL DEFAULT 0,
  created_at   TEXT NOT NULL,
  UNIQUE (debtor_id, kind, value)
);

CREATE TABLE debtor_link (
  id                TEXT PRIMARY KEY,
  debtor_id         TEXT NOT NULL REFERENCES debtor(id),
  related_debtor_id TEXT NOT NULL REFERENCES debtor(id),
  relation          TEXT NOT NULL CHECK (relation IN ('officer','owner','parent','subsidiary','guarantor')),
  source            TEXT NOT NULL DEFAULT '',
  created_at        TEXT NOT NULL
);

CREATE TABLE invoice (
  id                TEXT PRIMARY KEY,
  number            TEXT NOT NULL,
  debtor_id         TEXT NOT NULL REFERENCES debtor(id),
  amount_cents      INTEGER NOT NULL CHECK (amount_cents >= 0),
  currency          TEXT NOT NULL DEFAULT 'USD',
  issue_date        TEXT NOT NULL,              -- YYYY-MM-DD
  due_date          TEXT NOT NULL,              -- YYYY-MM-DD
  terms_days        INTEGER NOT NULL DEFAULT 0,
  description       TEXT NOT NULL DEFAULT '',
  status            TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','paid','void')),
  paid_cents        INTEGER NOT NULL DEFAULT 0,
  written_off_cents INTEGER NOT NULL DEFAULT 0,
  source            TEXT NOT NULL DEFAULT 'manual',
  external_ref      TEXT NOT NULL DEFAULT '',
  created_at        TEXT NOT NULL
);
CREATE UNIQUE INDEX invoice_external_ref ON invoice(external_ref) WHERE external_ref <> '';
CREATE INDEX invoice_debtor ON invoice(debtor_id);
CREATE INDEX invoice_due ON invoice(due_date);

CREATE TABLE invoice_evidence (
  id         TEXT PRIMARY KEY,
  invoice_id TEXT NOT NULL REFERENCES invoice(id),
  kind       TEXT NOT NULL,                     -- contract | po | invoice_pdf | delivery | timesheet | other
  file_path  TEXT NOT NULL,
  sha256     TEXT NOT NULL,
  note       TEXT NOT NULL DEFAULT '',
  added_at   TEXT NOT NULL
);

CREATE TABLE payment (
  id          TEXT PRIMARY KEY,
  invoice_id  TEXT NOT NULL REFERENCES invoice(id),
  amount_cents INTEGER NOT NULL,
  paid_at     TEXT NOT NULL,
  method      TEXT NOT NULL DEFAULT '',
  reference   TEXT NOT NULL DEFAULT '',
  source      TEXT NOT NULL DEFAULT 'manual',
  matched_by  TEXT NOT NULL DEFAULT 'manual',
  created_at  TEXT NOT NULL
);

CREATE TABLE payment_allocation (
  payment_id   TEXT NOT NULL REFERENCES payment(id),
  invoice_id   TEXT NOT NULL REFERENCES invoice(id),
  amount_cents INTEGER NOT NULL,
  PRIMARY KEY (payment_id, invoice_id)
);

CREATE TABLE case_file (
  id              TEXT PRIMARY KEY,
  invoice_id      TEXT NOT NULL UNIQUE REFERENCES invoice(id),
  debtor_id       TEXT NOT NULL REFERENCES debtor(id),
  state           TEXT NOT NULL,
  rung            INTEGER NOT NULL DEFAULT 0,
  autonomy        TEXT NOT NULL DEFAULT 'approve_sensitive'
                  CHECK (autonomy IN ('draft_only','approve_sensitive','autonomous_within_mandate')),
  next_action_at  TEXT,
  next_action_kind TEXT NOT NULL DEFAULT '',
  hold_reason     TEXT NOT NULL DEFAULT '',
  prev_state      TEXT NOT NULL DEFAULT '',
  escalation_level INTEGER NOT NULL DEFAULT 0,
  opened_at       TEXT NOT NULL,
  closed_at       TEXT,
  close_reason    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX case_file_state ON case_file(state);
CREATE INDEX case_file_next ON case_file(next_action_at);

CREATE TABLE case_transition (
  id           TEXT PRIMARY KEY,
  case_id      TEXT NOT NULL REFERENCES case_file(id),
  from_state   TEXT NOT NULL,
  to_state     TEXT NOT NULL,
  event        TEXT NOT NULL,
  actor        TEXT NOT NULL,                   -- system | agent | human:<user id>
  reason       TEXT NOT NULL DEFAULT '',
  evidence_ids TEXT NOT NULL DEFAULT '[]',
  at           TEXT NOT NULL
);
CREATE INDEX case_transition_case ON case_transition(case_id, at);

CREATE TABLE mandate (
  id                  TEXT PRIMARY KEY,
  case_id             TEXT NOT NULL REFERENCES case_file(id),
  version             INTEGER NOT NULL,
  floor_cents         INTEGER NOT NULL,
  currency            TEXT NOT NULL DEFAULT 'USD',
  max_installments    INTEGER NOT NULL DEFAULT 1,
  max_term_days       INTEGER NOT NULL DEFAULT 0,
  max_discount_bps    INTEGER NOT NULL DEFAULT 0,
  allow_late_fee_waiver INTEGER NOT NULL DEFAULT 0,
  expires_at          TEXT,
  created_by          TEXT NOT NULL,
  created_at          TEXT NOT NULL,
  UNIQUE (case_id, version)
);

CREATE TABLE approval (
  id              TEXT PRIMARY KEY,
  case_id         TEXT NOT NULL REFERENCES case_file(id),
  kind            TEXT NOT NULL,
  requested_by_run TEXT NOT NULL DEFAULT '',
  payload         TEXT NOT NULL DEFAULT '{}',
  recommendation  TEXT NOT NULL DEFAULT '',
  evidence_ids    TEXT NOT NULL DEFAULT '[]',
  mandate_version INTEGER,
  state           TEXT NOT NULL DEFAULT 'pending'
                  CHECK (state IN ('pending','approved','edited','refused','expired')),
  decided_by      TEXT,
  decided_at      TEXT,
  decision_note   TEXT NOT NULL DEFAULT '',
  idempotency_key TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL
);
CREATE INDEX approval_case ON approval(case_id, state);

CREATE TABLE message (
  id                TEXT PRIMARY KEY,
  case_id           TEXT NOT NULL REFERENCES case_file(id),
  direction         TEXT NOT NULL CHECK (direction IN ('outbound','inbound')),
  channel           TEXT NOT NULL DEFAULT 'email',
  contact_id        TEXT REFERENCES debtor_contact(id),
  thread_id         TEXT NOT NULL DEFAULT '',
  message_id_header TEXT NOT NULL DEFAULT '',
  in_reply_to       TEXT NOT NULL DEFAULT '',
  subject           TEXT NOT NULL DEFAULT '',
  body_text         TEXT NOT NULL DEFAULT '',
  body_html         TEXT NOT NULL DEFAULT '',
  status            TEXT NOT NULL DEFAULT 'draft',
  prompt_version    TEXT NOT NULL DEFAULT '',
  model_id          TEXT NOT NULL DEFAULT '',
  template_id       TEXT NOT NULL DEFAULT '',
  evidence_ids      TEXT NOT NULL DEFAULT '[]',
  mandate_version   INTEGER,
  approval_id       TEXT,
  cost_micro        INTEGER NOT NULL DEFAULT 0,
  at                TEXT NOT NULL
);
CREATE INDEX message_case ON message(case_id, at);
CREATE INDEX message_header ON message(message_id_header);

CREATE TABLE inbound_class (
  id         TEXT PRIMARY KEY,
  message_id TEXT NOT NULL REFERENCES message(id),
  intent     TEXT NOT NULL,
  fields     TEXT NOT NULL DEFAULT '{}',
  confidence REAL NOT NULL DEFAULT 0,
  model_id   TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE ptp (
  id                TEXT PRIMARY KEY,
  case_id           TEXT NOT NULL REFERENCES case_file(id),
  amount_cents      INTEGER NOT NULL,
  due_date          TEXT NOT NULL,
  source_message_id TEXT,
  state             TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','kept','broken','cancelled')),
  created_at        TEXT NOT NULL
);

CREATE TABLE settlement (
  id                TEXT PRIMARY KEY,
  case_id           TEXT NOT NULL REFERENCES case_file(id),
  version           INTEGER NOT NULL DEFAULT 1,
  kind              TEXT NOT NULL CHECK (kind IN ('lump','installments')),
  total_cents       INTEGER NOT NULL,
  written_off_cents INTEGER NOT NULL DEFAULT 0,
  terms             TEXT NOT NULL DEFAULT '{}',
  state             TEXT NOT NULL DEFAULT 'proposed'
                    CHECK (state IN ('proposed','agreed','active','completed','voided')),
  agreement_doc_id  TEXT,
  agreed_at         TEXT,
  mandate_version   INTEGER,
  created_at        TEXT NOT NULL
);

CREATE TABLE installment (
  id            TEXT PRIMARY KEY,
  settlement_id TEXT NOT NULL REFERENCES settlement(id),
  seq           INTEGER NOT NULL,
  amount_cents  INTEGER NOT NULL,
  due_date      TEXT NOT NULL,
  state         TEXT NOT NULL DEFAULT 'due' CHECK (state IN ('due','paid','missed')),
  payment_id    TEXT,
  UNIQUE (settlement_id, seq)
);

CREATE TABLE dispute (
  id            TEXT PRIMARY KEY,
  case_id       TEXT NOT NULL REFERENCES case_file(id),
  reason        TEXT NOT NULL,
  claimed_cents INTEGER NOT NULL DEFAULT 0,
  state         TEXT NOT NULL DEFAULT 'open'
                CHECK (state IN ('open','answered','resolved_creditor','conceded','escalated')),
  opened_at     TEXT NOT NULL,
  closed_at     TEXT
);

CREATE TABLE escalation (
  id      TEXT PRIMARY KEY,
  case_id TEXT NOT NULL REFERENCES case_file(id),
  level   INTEGER NOT NULL,
  pack_id TEXT NOT NULL DEFAULT '',
  doc_id  TEXT,
  state   TEXT NOT NULL DEFAULT 'pending',
  at      TEXT NOT NULL
);

CREATE TABLE legal_doc (
  id            TEXT PRIMARY KEY,
  case_id       TEXT NOT NULL REFERENCES case_file(id),
  pack_id       TEXT NOT NULL,
  kind          TEXT NOT NULL,
  template_id   TEXT NOT NULL,
  rendered_path TEXT NOT NULL,
  sha256        TEXT NOT NULL,
  approval_id   TEXT,
  created_at    TEXT NOT NULL
);

CREATE TABLE evidence_bundle (
  id         TEXT PRIMARY KEY,
  case_id    TEXT NOT NULL REFERENCES case_file(id),
  path       TEXT NOT NULL,
  sha256     TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE agent_run (
  id          TEXT PRIMARY KEY,
  case_id     TEXT NOT NULL REFERENCES case_file(id),
  trigger     TEXT NOT NULL,
  started_at  TEXT NOT NULL,
  finished_at TEXT,
  outcome     TEXT NOT NULL DEFAULT '',
  model_calls INTEGER NOT NULL DEFAULT 0,
  cost_micro  INTEGER NOT NULL DEFAULT 0,
  error       TEXT NOT NULL DEFAULT ''
);

CREATE TABLE llm_call (
  id            TEXT PRIMARY KEY,
  run_id        TEXT,
  case_id       TEXT,
  task          TEXT NOT NULL,
  provider      TEXT NOT NULL,
  model         TEXT NOT NULL,
  prompt_version TEXT NOT NULL DEFAULT '',
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cost_micro    INTEGER NOT NULL DEFAULT 0,
  latency_ms    INTEGER NOT NULL DEFAULT 0,
  at            TEXT NOT NULL
);

CREATE TABLE lookup_call (
  id         TEXT PRIMARY KEY,
  case_id    TEXT,
  tool_id    TEXT NOT NULL,
  input_hash TEXT NOT NULL,
  params     TEXT NOT NULL DEFAULT '{}',
  cost_micro INTEGER NOT NULL DEFAULT 0,
  call_id    TEXT NOT NULL DEFAULT '',
  outcome    TEXT NOT NULL DEFAULT '',
  verdict    TEXT NOT NULL DEFAULT '',
  at         TEXT NOT NULL
);

CREATE TABLE lookup_cache (
  input_hash TEXT PRIMARY KEY,
  result     TEXT NOT NULL,
  verdict    TEXT NOT NULL DEFAULT '',
  at         TEXT NOT NULL
);

CREATE TABLE budget (
  scope       TEXT NOT NULL CHECK (scope IN ('case','org','period')),
  ref         TEXT NOT NULL,
  limit_micro INTEGER NOT NULL,
  spent_micro INTEGER NOT NULL DEFAULT 0,
  resets_at   TEXT,
  PRIMARY KEY (scope, ref)
);

CREATE TABLE dnc_entry (
  id         TEXT PRIMARY KEY,
  scope      TEXT NOT NULL CHECK (scope IN ('email','phone','person','domain')),
  value_norm TEXT NOT NULL,
  reason     TEXT NOT NULL,
  case_id    TEXT,
  created_at TEXT NOT NULL,
  UNIQUE (scope, value_norm)
);

CREATE TABLE firewall_block (
  id         TEXT PRIMARY KEY,
  message_id TEXT,
  rule       TEXT NOT NULL,
  detail     TEXT NOT NULL DEFAULT '',
  at         TEXT NOT NULL
);

CREATE TABLE audit_event (
  seq       INTEGER PRIMARY KEY AUTOINCREMENT,
  id        TEXT NOT NULL UNIQUE,
  at        TEXT NOT NULL,
  actor     TEXT NOT NULL,
  kind      TEXT NOT NULL,
  case_id   TEXT NOT NULL DEFAULT '',
  payload   TEXT NOT NULL DEFAULT '{}',
  prev_hash TEXT NOT NULL,
  hash      TEXT NOT NULL
);

CREATE TABLE job (
  id              TEXT PRIMARY KEY,
  kind            TEXT NOT NULL,
  case_id         TEXT NOT NULL DEFAULT '',
  run_at          TEXT NOT NULL,
  state           TEXT NOT NULL DEFAULT 'queued'
                  CHECK (state IN ('queued','running','done','failed','dead')),
  attempts        INTEGER NOT NULL DEFAULT 0,
  idempotency_key TEXT NOT NULL DEFAULT '',
  payload         TEXT NOT NULL DEFAULT '{}',
  last_error      TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX job_idem ON job(idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX job_due ON job(state, run_at);

CREATE TABLE webhook_out (
  id         TEXT PRIMARY KEY,
  event      TEXT NOT NULL,
  payload    TEXT NOT NULL,
  url        TEXT NOT NULL,
  state      TEXT NOT NULL DEFAULT 'pending',
  attempts   INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE outbox (
  id              TEXT PRIMARY KEY,
  message_id      TEXT NOT NULL REFERENCES message(id),
  idempotency_key TEXT NOT NULL UNIQUE,
  state           TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','sent','failed','blocked')),
  created_at      TEXT NOT NULL,
  sent_at         TEXT
);
