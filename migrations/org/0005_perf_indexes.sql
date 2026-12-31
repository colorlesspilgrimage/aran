-- Hot-path indexes: per-invoice payments, pending approval/outbox/webhook
-- queues, per-case agent telemetry and case-scoped child tables.

CREATE INDEX IF NOT EXISTS payment_invoice ON payment(invoice_id);
CREATE INDEX IF NOT EXISTS approval_state ON approval(state);
CREATE INDEX IF NOT EXISTS outbox_state_created ON outbox(state, created_at);
CREATE INDEX IF NOT EXISTS webhook_out_state_created ON webhook_out(state, created_at);
CREATE INDEX IF NOT EXISTS llm_call_case ON llm_call(case_id, at);
CREATE INDEX IF NOT EXISTS lookup_call_case ON lookup_call(case_id, at);
CREATE INDEX IF NOT EXISTS agent_run_case ON agent_run(case_id, started_at);

CREATE INDEX IF NOT EXISTS case_file_state_opened ON case_file(state, opened_at);
CREATE INDEX IF NOT EXISTS ptp_case ON ptp(case_id, state);
CREATE INDEX IF NOT EXISTS dispute_case ON dispute(case_id);
CREATE INDEX IF NOT EXISTS settlement_case ON settlement(case_id);
CREATE INDEX IF NOT EXISTS escalation_case ON escalation(case_id);
CREATE INDEX IF NOT EXISTS legal_doc_case ON legal_doc(case_id);
CREATE INDEX IF NOT EXISTS evidence_bundle_case ON evidence_bundle(case_id);
CREATE INDEX IF NOT EXISTS invoice_evidence_invoice ON invoice_evidence(invoice_id);
CREATE INDEX IF NOT EXISTS debtor_contact_debtor ON debtor_contact(debtor_id);
CREATE INDEX IF NOT EXISTS debtor_link_debtor ON debtor_link(debtor_id);
