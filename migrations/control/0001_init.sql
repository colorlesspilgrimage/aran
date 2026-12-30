-- control database: orgs, users, auth. Everything about a creditor's data lives in that org's own DB.

CREATE TABLE schema_migrations (
  version    INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE org (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE user (
  id         TEXT PRIMARY KEY,
  email      TEXT NOT NULL COLLATE NOCASE UNIQUE,
  name       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE membership (
  org_id     TEXT NOT NULL REFERENCES org(id),
  user_id    TEXT NOT NULL REFERENCES user(id),
  role       TEXT NOT NULL CHECK (role IN ('owner','approver','viewer')),
  created_at TEXT NOT NULL,
  PRIMARY KEY (org_id, user_id)
);

CREATE TABLE session (
  token_hash TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES user(id),
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE login_code (
  email      TEXT PRIMARY KEY COLLATE NOCASE,
  code_hash  TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  attempts   INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE invite (
  id          TEXT PRIMARY KEY,
  org_id      TEXT NOT NULL REFERENCES org(id),
  email       TEXT NOT NULL COLLATE NOCASE,
  role        TEXT NOT NULL CHECK (role IN ('owner','approver','viewer')),
  token_hash  TEXT NOT NULL UNIQUE,
  expires_at  TEXT NOT NULL,
  accepted_at TEXT,
  created_at  TEXT NOT NULL
);

CREATE TABLE api_token (
  id           TEXT PRIMARY KEY,
  org_id       TEXT NOT NULL REFERENCES org(id),
  user_id      TEXT NOT NULL REFERENCES user(id),
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  created_at   TEXT NOT NULL,
  last_used_at TEXT
);

-- Per-org provider config. Secrets are encrypted with the master key; this table never holds plaintext.
CREATE TABLE org_provider_config (
  org_id           TEXT NOT NULL REFERENCES org(id),
  provider         TEXT NOT NULL,               -- org-chosen name, e.g. "anthropic-main"
  kind             TEXT NOT NULL,               -- openai | anthropic | openai_compat | codex_oauth | claude_oauth
  base_url         TEXT NOT NULL DEFAULT '',
  model            TEXT NOT NULL DEFAULT '',
  secret_ciphertext BLOB,
  oauth_meta       TEXT NOT NULL DEFAULT '{}',
  tos_ack_version  INTEGER NOT NULL DEFAULT 0,
  enabled          INTEGER NOT NULL DEFAULT 0,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL,
  PRIMARY KEY (org_id, provider)
);

CREATE TABLE org_mail_config (
  org_id            TEXT PRIMARY KEY REFERENCES org(id),
  kind              TEXT NOT NULL,              -- gmail | graph | smtp
  address           TEXT NOT NULL,
  secret_ciphertext BLOB,
  meta              TEXT NOT NULL DEFAULT '{}',
  created_at        TEXT NOT NULL,
  updated_at        TEXT NOT NULL
);

CREATE TABLE org_treg_config (
  org_id            TEXT PRIMARY KEY REFERENCES org(id),
  mode              TEXT NOT NULL,              -- end_user | own_token | platform
  secret_ciphertext BLOB,
  created_at        TEXT NOT NULL,
  updated_at        TEXT NOT NULL
);
