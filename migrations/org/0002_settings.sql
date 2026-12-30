-- org-level settings: key/value pairs (org name, address, reply domain, compliance ack, etc.)

CREATE TABLE org_setting (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
