-- Inbound mail that could not be matched to a case. Never dropped: the org
-- queue keeps the raw message until a human reviews or deletes it.

CREATE TABLE unmatched_inbound (
  id          TEXT PRIMARY KEY,
  from_addr   TEXT NOT NULL,
  to_addr     TEXT NOT NULL,
  subject     TEXT NOT NULL,
  body_text   TEXT NOT NULL,
  message_id  TEXT NOT NULL DEFAULT '',
  in_reply_to TEXT NOT NULL DEFAULT '',
  received_at TEXT NOT NULL,
  reason      TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL
);
CREATE INDEX unmatched_inbound_created ON unmatched_inbound(created_at);
