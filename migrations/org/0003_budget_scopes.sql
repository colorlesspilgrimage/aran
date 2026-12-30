-- Allow the budget scopes used by the agent runtime ("run") and discovery
-- pipeline ("lookup_count") in addition to the original case/org/period scopes.

CREATE TABLE budget_new (
  scope       TEXT NOT NULL CHECK (scope IN ('case','org','period','run','lookup_count')),
  ref         TEXT NOT NULL,
  limit_micro INTEGER NOT NULL,
  spent_micro INTEGER NOT NULL DEFAULT 0,
  resets_at   TEXT,
  PRIMARY KEY (scope, ref)
);

INSERT INTO budget_new (scope, ref, limit_micro, spent_micro, resets_at)
SELECT scope, ref, limit_micro, spent_micro, resets_at FROM budget;

DROP TABLE budget;

ALTER TABLE budget_new RENAME TO budget;
