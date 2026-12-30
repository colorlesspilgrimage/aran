package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// --- Agent runs ---

const agentRunCols = `id, case_id, trigger, started_at, finished_at, outcome, model_calls, cost_micro, error`

func scanAgentRun(sc rowScanner) (types.AgentRun, error) {
	var r types.AgentRun
	var id, caseID, trigger, started, outcome, errMsg string
	var finished sql.NullString
	if err := sc.Scan(&id, &caseID, &trigger, &started, &finished, &outcome,
		&r.ModelCalls, &r.CostMicro, &errMsg); err != nil {
		return types.AgentRun{}, err
	}
	startedAt, err := parseTime(started)
	if err != nil {
		return types.AgentRun{}, err
	}
	finishedAt, err := parseTimePtr(finished)
	if err != nil {
		return types.AgentRun{}, err
	}
	r.ID = types.ID(id)
	r.CaseID = types.ID(caseID)
	r.Trigger = trigger
	r.StartedAt = startedAt
	r.FinishedAt = finishedAt
	r.Outcome = outcome
	r.Error = errMsg
	return r, nil
}

func (o *Org) CreateAgentRun(ctx context.Context, r types.AgentRun) (types.AgentRun, error) {
	if err := o.ready(); err != nil {
		return types.AgentRun{}, err
	}
	if r.ID == "" {
		r.ID = types.NewID("run")
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = o.Now()
	}
	r.StartedAt = r.StartedAt.UTC()
	r.FinishedAt = utcTimePtr(r.FinishedAt)
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO agent_run (`+agentRunCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(r.ID), string(r.CaseID), r.Trigger, fmtTime(r.StartedAt), fmtTimePtr(r.FinishedAt),
		r.Outcome, r.ModelCalls, r.CostMicro, r.Error); err != nil {
		if isUniqueConstraint(err) {
			return types.AgentRun{}, duplicate("agent run "+r.ID.String(), err)
		}
		return types.AgentRun{}, fmt.Errorf("store: create agent run: %w", err)
	}
	return r, nil
}

func (o *Org) FinishAgentRun(ctx context.Context, id types.ID, outcome string, modelCalls int, costMicro int64, errMsg string, at time.Time) error {
	if err := o.ready(); err != nil {
		return err
	}
	if at.IsZero() {
		at = o.Now()
	}
	res, err := o.db.ExecContext(ctx, `
		UPDATE agent_run SET finished_at = ?, outcome = ?, model_calls = ?, cost_micro = ?, error = ?
		WHERE id = ?`,
		fmtTime(at.UTC()), outcome, modelCalls, costMicro, errMsg, string(id))
	if err != nil {
		return fmt.Errorf("store: finish agent run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound("agent run " + id.String())
	}
	return nil
}

func (o *Org) ListAgentRuns(ctx context.Context, caseID types.ID, limit int) ([]types.AgentRun, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+agentRunCols+` FROM agent_run WHERE case_id = ?
		 ORDER BY started_at DESC, rowid DESC LIMIT ?`, string(caseID), limit)
	if err != nil {
		return nil, fmt.Errorf("store: list agent runs: %w", err)
	}
	defer rows.Close()
	out := []types.AgentRun{}
	for rows.Next() {
		r, err := scanAgentRun(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan agent run: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- LLM calls ---

const llmCallCols = `id, run_id, case_id, task, provider, model, prompt_version, input_tokens, output_tokens, cost_micro, latency_ms, at`

func scanLLMCall(sc rowScanner) (types.LLMCall, error) {
	var c types.LLMCall
	var id, task, provider, model, promptVersion, at string
	var runID, caseID sql.NullString
	if err := sc.Scan(&id, &runID, &caseID, &task, &provider, &model, &promptVersion,
		&c.InputTokens, &c.OutputTokens, &c.CostMicro, &c.LatencyMS, &at); err != nil {
		return types.LLMCall{}, err
	}
	atTime, err := parseTime(at)
	if err != nil {
		return types.LLMCall{}, err
	}
	c.ID = types.ID(id)
	if runID.Valid {
		c.RunID = types.ID(runID.String)
	}
	if caseID.Valid {
		c.CaseID = types.ID(caseID.String)
	}
	c.Task = task
	c.Provider = provider
	c.Model = model
	c.PromptVersion = promptVersion
	c.At = atTime
	return c, nil
}

func (o *Org) RecordLLMCall(ctx context.Context, c types.LLMCall) (types.LLMCall, error) {
	if err := o.ready(); err != nil {
		return types.LLMCall{}, err
	}
	if c.ID == "" {
		c.ID = types.NewID("llm")
	}
	if c.At.IsZero() {
		c.At = o.Now()
	}
	c.At = c.At.UTC()
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO llm_call (`+llmCallCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(c.ID), nullableID(c.RunID), nullableID(c.CaseID), c.Task, c.Provider, c.Model,
		c.PromptVersion, c.InputTokens, c.OutputTokens, c.CostMicro, c.LatencyMS, fmtTime(c.At)); err != nil {
		if isUniqueConstraint(err) {
			return types.LLMCall{}, duplicate("llm call "+c.ID.String(), err)
		}
		return types.LLMCall{}, fmt.Errorf("store: record llm call: %w", err)
	}
	return c, nil
}

func (o *Org) ListLLMCalls(ctx context.Context, caseID types.ID, limit int) ([]types.LLMCall, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+llmCallCols+` FROM llm_call WHERE case_id = ?
		 ORDER BY at ASC, rowid ASC LIMIT ?`, string(caseID), limit)
	if err != nil {
		return nil, fmt.Errorf("store: list llm calls: %w", err)
	}
	defer rows.Close()
	out := []types.LLMCall{}
	for rows.Next() {
		c, err := scanLLMCall(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan llm call: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// --- Lookup calls and cache ---

const lookupCallCols = `id, case_id, tool_id, input_hash, params, cost_micro, call_id, outcome, verdict, at`

func scanLookupCall(sc rowScanner) (types.LookupCall, error) {
	var c types.LookupCall
	var id, toolID, inputHash, params, callID, outcome, verdict, at string
	var caseID sql.NullString
	if err := sc.Scan(&id, &caseID, &toolID, &inputHash, &params, &c.CostMicro,
		&callID, &outcome, &verdict, &at); err != nil {
		return types.LookupCall{}, err
	}
	atTime, err := parseTime(at)
	if err != nil {
		return types.LookupCall{}, err
	}
	c.ID = types.ID(id)
	if caseID.Valid {
		c.CaseID = types.ID(caseID.String)
	}
	c.ToolID = toolID
	c.InputHash = inputHash
	c.Params = params
	c.CallID = callID
	c.Outcome = outcome
	c.Verdict = verdict
	c.At = atTime
	return c, nil
}

func (o *Org) RecordLookupCall(ctx context.Context, c types.LookupCall) (types.LookupCall, error) {
	if err := o.ready(); err != nil {
		return types.LookupCall{}, err
	}
	if c.ID == "" {
		c.ID = types.NewID("lkp")
	}
	if c.At.IsZero() {
		c.At = o.Now()
	}
	c.At = c.At.UTC()
	if c.Params == "" {
		c.Params = "{}"
	}
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO lookup_call (`+lookupCallCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(c.ID), nullableID(c.CaseID), c.ToolID, c.InputHash, c.Params, c.CostMicro,
		c.CallID, c.Outcome, c.Verdict, fmtTime(c.At)); err != nil {
		if isUniqueConstraint(err) {
			return types.LookupCall{}, duplicate("lookup call "+c.ID.String(), err)
		}
		return types.LookupCall{}, fmt.Errorf("store: record lookup call: %w", err)
	}
	return c, nil
}

func (o *Org) ListLookupCalls(ctx context.Context, caseID types.ID) ([]types.LookupCall, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+lookupCallCols+` FROM lookup_call WHERE case_id = ? ORDER BY at ASC, rowid ASC`,
		string(caseID))
	if err != nil {
		return nil, fmt.Errorf("store: list lookup calls: %w", err)
	}
	defer rows.Close()
	out := []types.LookupCall{}
	for rows.Next() {
		c, err := scanLookupCall(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan lookup call: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (o *Org) GetLookupCache(ctx context.Context, inputHash string) (types.LookupCacheEntry, error) {
	if err := o.ready(); err != nil {
		return types.LookupCacheEntry{}, err
	}
	var e types.LookupCacheEntry
	var at string
	err := o.db.QueryRowContext(ctx,
		`SELECT input_hash, result, verdict, at FROM lookup_cache WHERE input_hash = ?`, inputHash).
		Scan(&e.InputHash, &e.Result, &e.Verdict, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return types.LookupCacheEntry{}, notFound("lookup cache " + inputHash)
	}
	if err != nil {
		return types.LookupCacheEntry{}, fmt.Errorf("store: get lookup cache: %w", err)
	}
	atTime, err := parseTime(at)
	if err != nil {
		return types.LookupCacheEntry{}, err
	}
	e.At = atTime
	return e, nil
}

func (o *Org) PutLookupCache(ctx context.Context, e types.LookupCacheEntry) error {
	if err := o.ready(); err != nil {
		return err
	}
	if e.At.IsZero() {
		e.At = o.Now()
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO lookup_cache (input_hash, result, verdict, at) VALUES (?, ?, ?, ?)
		ON CONFLICT(input_hash) DO UPDATE SET
			result = excluded.result, verdict = excluded.verdict, at = excluded.at`,
		e.InputHash, e.Result, e.Verdict, fmtTime(e.At.UTC()))
	if err != nil {
		return fmt.Errorf("store: put lookup cache: %w", err)
	}
	return nil
}

// --- Budgets ---

func scanBudget(sc rowScanner) (types.Budget, error) {
	var b types.Budget
	var resetsAt sql.NullString
	if err := sc.Scan(&b.Scope, &b.Ref, &b.LimitMicro, &b.SpentMicro, &resetsAt); err != nil {
		return types.Budget{}, err
	}
	t, err := parseTimePtr(resetsAt)
	if err != nil {
		return types.Budget{}, err
	}
	b.ResetsAt = t
	return b, nil
}

func (o *Org) GetBudget(ctx context.Context, scope, ref string) (types.Budget, error) {
	if err := o.ready(); err != nil {
		return types.Budget{}, err
	}
	b, err := scanBudget(o.db.QueryRowContext(ctx,
		`SELECT scope, ref, limit_micro, spent_micro, resets_at FROM budget WHERE scope = ? AND ref = ?`,
		scope, ref))
	if errors.Is(err, sql.ErrNoRows) {
		return types.Budget{}, notFound(fmt.Sprintf("budget %s/%s", scope, ref))
	}
	if err != nil {
		return types.Budget{}, fmt.Errorf("store: get budget: %w", err)
	}
	return b, nil
}

func (o *Org) SetBudget(ctx context.Context, b types.Budget) error {
	if err := o.ready(); err != nil {
		return err
	}
	b.ResetsAt = utcTimePtr(b.ResetsAt)
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO budget (scope, ref, limit_micro, spent_micro, resets_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(scope, ref) DO UPDATE SET
			limit_micro = excluded.limit_micro,
			spent_micro = excluded.spent_micro,
			resets_at = excluded.resets_at`,
		b.Scope, b.Ref, b.LimitMicro, b.SpentMicro, fmtTimePtr(b.ResetsAt))
	if err != nil {
		return fmt.Errorf("store: set budget: %w", err)
	}
	return nil
}

func (o *Org) AddBudgetSpend(ctx context.Context, scope, ref string, micro int64) error {
	if err := o.ready(); err != nil {
		return err
	}
	_, err := o.db.ExecContext(ctx, `
		INSERT INTO budget (scope, ref, limit_micro, spent_micro, resets_at) VALUES (?, ?, 0, ?, NULL)
		ON CONFLICT(scope, ref) DO UPDATE SET spent_micro = budget.spent_micro + excluded.spent_micro`,
		scope, ref, micro)
	if err != nil {
		return fmt.Errorf("store: add budget spend: %w", err)
	}
	return nil
}

// --- Safety: DNC and firewall ---

const dncCols = `id, scope, value_norm, reason, case_id, created_at`

func scanDNC(sc rowScanner) (types.DNCEntry, error) {
	var e types.DNCEntry
	var id, scope, valueNorm, reason, created string
	var caseID sql.NullString
	if err := sc.Scan(&id, &scope, &valueNorm, &reason, &caseID, &created); err != nil {
		return types.DNCEntry{}, err
	}
	createdAt, err := parseTime(created)
	if err != nil {
		return types.DNCEntry{}, err
	}
	e.ID = types.ID(id)
	e.Scope = scope
	e.ValueNorm = valueNorm
	e.Reason = reason
	if caseID.Valid {
		e.CaseID = types.ID(caseID.String)
	}
	e.CreatedAt = createdAt
	return e, nil
}

func (o *Org) AddDNC(ctx context.Context, e types.DNCEntry) (types.DNCEntry, error) {
	if err := o.ready(); err != nil {
		return types.DNCEntry{}, err
	}
	if e.ID == "" {
		e.ID = types.NewID("dnc")
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = o.Now()
	}
	e.CreatedAt = e.CreatedAt.UTC()

	tx, err := o.db.BeginTx(ctx, nil)
	if err != nil {
		return types.DNCEntry{}, fmt.Errorf("store: add dnc: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO dnc_entry (id, scope, value_norm, reason, case_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope, value_norm) DO UPDATE SET
			reason = CASE WHEN excluded.reason <> '' THEN excluded.reason ELSE dnc_entry.reason END,
			case_id = COALESCE(excluded.case_id, dnc_entry.case_id)`,
		string(e.ID), e.Scope, e.ValueNorm, e.Reason, nullableID(e.CaseID), fmtTime(e.CreatedAt)); err != nil {
		if isUniqueConstraint(err) {
			return types.DNCEntry{}, duplicate(fmt.Sprintf("dnc %s %q", e.Scope, e.ValueNorm), err)
		}
		return types.DNCEntry{}, fmt.Errorf("store: add dnc: %w", err)
	}
	stored, err := scanDNC(tx.QueryRowContext(ctx,
		`SELECT `+dncCols+` FROM dnc_entry WHERE scope = ? AND value_norm = ?`, e.Scope, e.ValueNorm))
	if err != nil {
		return types.DNCEntry{}, fmt.Errorf("store: read dnc after upsert: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return types.DNCEntry{}, fmt.Errorf("store: add dnc commit: %w", err)
	}
	return stored, nil
}

func (o *Org) IsDNC(ctx context.Context, scope, valueNorm string) (bool, error) {
	if err := o.ready(); err != nil {
		return false, err
	}
	var one int
	err := o.db.QueryRowContext(ctx,
		`SELECT 1 FROM dnc_entry WHERE scope = ? AND lower(value_norm) = lower(?) LIMIT 1`,
		scope, valueNorm).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: is dnc: %w", err)
	}
	return true, nil
}

func (o *Org) ListDNC(ctx context.Context, limit, offset int) ([]types.DNCEntry, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+dncCols+` FROM dnc_entry ORDER BY created_at DESC, rowid DESC LIMIT ? OFFSET ?`,
		limit, offset)
	if err != nil {
		return nil, fmt.Errorf("store: list dnc: %w", err)
	}
	defer rows.Close()
	out := []types.DNCEntry{}
	for rows.Next() {
		e, err := scanDNC(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan dnc: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

const firewallBlockCols = `id, message_id, rule, detail, at`

func scanFirewallBlock(sc rowScanner) (types.FirewallBlock, error) {
	var b types.FirewallBlock
	var id, rule, detail, at string
	var messageID sql.NullString
	if err := sc.Scan(&id, &messageID, &rule, &detail, &at); err != nil {
		return types.FirewallBlock{}, err
	}
	atTime, err := parseTime(at)
	if err != nil {
		return types.FirewallBlock{}, err
	}
	b.ID = types.ID(id)
	if messageID.Valid {
		b.MessageID = types.ID(messageID.String)
	}
	b.Rule = rule
	b.Detail = detail
	b.At = atTime
	return b, nil
}

func (o *Org) RecordFirewallBlock(ctx context.Context, b types.FirewallBlock) error {
	if err := o.ready(); err != nil {
		return err
	}
	if b.ID == "" {
		b.ID = types.NewID("blk")
	}
	if b.At.IsZero() {
		b.At = o.Now()
	}
	if _, err := o.db.ExecContext(ctx,
		`INSERT INTO firewall_block (`+firewallBlockCols+`) VALUES (?, ?, ?, ?, ?)`,
		string(b.ID), nullableID(b.MessageID), b.Rule, b.Detail, fmtTime(b.At.UTC())); err != nil {
		if isUniqueConstraint(err) {
			return duplicate("firewall block "+b.ID.String(), err)
		}
		return fmt.Errorf("store: record firewall block: %w", err)
	}
	return nil
}

func (o *Org) ListFirewallBlocks(ctx context.Context, limit int) ([]types.FirewallBlock, error) {
	if err := o.ready(); err != nil {
		return nil, err
	}
	limit = defaultLimit(limit)
	rows, err := o.db.QueryContext(ctx,
		`SELECT `+firewallBlockCols+` FROM firewall_block ORDER BY at DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list firewall blocks: %w", err)
	}
	defer rows.Close()
	out := []types.FirewallBlock{}
	for rows.Next() {
		b, err := scanFirewallBlock(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan firewall block: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
