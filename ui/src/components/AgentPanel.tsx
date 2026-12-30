import { useEffect, useMemo, useState } from 'react';
import { api, errorMessage } from '../api';
import type { AgentRun, AgentRunResult, LLMCall } from '../api';
import {
  agentOutcomeLabel,
  agentOutcomeTone,
  autonomyLabel,
  formatDatePart,
  formatLabel,
  formatMicro,
  formatTimePart,
  llmTaskLabel,
} from '../format';
import Badge from './Badge';

interface AgentPanelProps {
  orgId: string;
  caseId: string;
  autonomy: string;
  runs: AgentRun[];
  llmCalls: LLMCall[];
  onChanged: () => void;
}

const AUTONOMIES = ['draft_only', 'approve_sensitive', 'autonomous_within_mandate'];

interface TaskGroup {
  task: string;
  calls: LLMCall[];
  inputTokens: number;
  outputTokens: number;
  costMicro: number;
}

export default function AgentPanel({
  orgId,
  caseId,
  autonomy,
  runs,
  llmCalls,
  onChanged,
}: AgentPanelProps) {
  const [selectedAutonomy, setSelectedAutonomy] = useState(autonomy);
  const [autonomyBusy, setAutonomyBusy] = useState(false);
  const [running, setRunning] = useState(false);
  const [lastResult, setLastResult] = useState<AgentRunResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  useEffect(() => {
    setSelectedAutonomy(autonomy);
  }, [autonomy]);

  const orderedRuns = useMemo(
    () =>
      [...runs].sort((a, b) =>
        a.started_at < b.started_at ? 1 : a.started_at > b.started_at ? -1 : 0,
      ),
    [runs],
  );

  const groups = useMemo(() => {
    const map = new Map<string, TaskGroup>();
    for (const call of llmCalls) {
      const task = call.task || 'unknown';
      let group = map.get(task);
      if (!group) {
        group = { task, calls: [], inputTokens: 0, outputTokens: 0, costMicro: 0 };
        map.set(task, group);
      }
      group.calls.push(call);
      group.inputTokens += call.input_tokens ?? 0;
      group.outputTokens += call.output_tokens ?? 0;
      group.costMicro += call.cost_micro ?? 0;
    }
    return [...map.values()];
  }, [llmCalls]);

  async function handleAutonomyChange(next: string) {
    const previous = selectedAutonomy;
    setSelectedAutonomy(next);
    setAutonomyBusy(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.setAutonomy(orgId, caseId, next);
      const saved = res.case?.autonomy || next;
      setSelectedAutonomy(saved);
      setStatus(`Autonomy set to ${autonomyLabel(saved)}.`);
      onChanged();
    } catch (err) {
      setSelectedAutonomy(previous);
      setError(errorMessage(err));
    } finally {
      setAutonomyBusy(false);
    }
  }

  async function handleRun() {
    setRunning(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.runAgent(orgId, caseId);
      const result = res.result;
      setLastResult(result);
      const detail = result.detail ? ` ${result.detail}` : '';
      setStatus(
        `Agent run finished: ${agentOutcomeLabel(result.outcome)} · ${result.model_calls} model ${
          result.model_calls === 1 ? 'call' : 'calls'
        } · ${formatMicro(result.cost_micro)}.${detail}`,
      );
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setRunning(false);
    }
  }

  const lastRun = lastResult ?? orderedRuns[0] ?? null;

  return (
    <section className="panel panel-pad" aria-labelledby="agent-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="agent-heading">
          Agent
        </h2>
        <button
          type="button"
          className="btn btn-secondary"
          onClick={handleRun}
          disabled={running}
        >
          {running ? 'Running agent…' : 'Run agent'}
        </button>
      </div>

      {error && (
        <div className="alert" role="alert">
          <p>{error}</p>
        </div>
      )}
      {status && (
        <p className="form-status" role="status">
          {status}
        </p>
      )}

      <div className="field">
        <label htmlFor="agent-autonomy">Autonomy for this case</label>
        <select
          id="agent-autonomy"
          name="autonomy"
          value={selectedAutonomy}
          onChange={(e) => handleAutonomyChange(e.target.value)}
          disabled={autonomyBusy}
          aria-describedby="agent-autonomy-hint"
        >
          {AUTONOMIES.map((a) => (
            <option key={a} value={a}>
              {autonomyLabel(a)}
            </option>
          ))}
        </select>
        <p className="hint" id="agent-autonomy-hint">
          What the agent may do on this case without asking for a decision.
        </p>
      </div>

      <h3 className="sub-heading">Last run</h3>
      {lastRun ? (
        <dl className="figure-list agent-figures">
          <div>
            <dt>Outcome</dt>
            <dd>
              <Badge tone={agentOutcomeTone(lastRun.outcome)}>
                {agentOutcomeLabel(lastRun.outcome)}
              </Badge>
            </dd>
          </div>
          <div>
            <dt>Cost</dt>
            <dd className="num">{formatMicro(lastRun.cost_micro)}</dd>
          </div>
          <div>
            <dt>Model calls</dt>
            <dd className="num">{lastRun.model_calls}</dd>
          </div>
        </dl>
      ) : (
        <p className="empty-inline">
          No agent runs yet. Run the agent to see what it decides on this case.
        </p>
      )}

      {orderedRuns.length > 0 && (
        <>
          <h3 className="sub-heading">Runs</h3>
          <ul className="record-list">
            {orderedRuns.map((run) => (
              <li key={run.id} className="record-item record-item-compact">
                <div className="record-head">
                  <span className="record-title">{formatLabel(run.trigger || 'manual')}</span>
                  <Badge tone={agentOutcomeTone(run.outcome)}>
                    {agentOutcomeLabel(run.outcome)}
                  </Badge>
                </div>
                <p className="record-meta">
                  <span>
                    {formatDatePart(run.started_at)} {formatTimePart(run.started_at)}
                  </span>
                  <span>
                    {run.model_calls} {run.model_calls === 1 ? 'call' : 'calls'}
                  </span>
                  <span className="num">{formatMicro(run.cost_micro)}</span>
                </p>
                {run.error && (
                  <p className="record-body approval-error" role="note">
                    {run.error}
                  </p>
                )}
              </li>
            ))}
          </ul>
        </>
      )}

      {groups.length > 0 && (
        <>
          <h3 className="sub-heading">Model calls</h3>
          <div className="task-list">
            {groups.map((group) => (
              <details key={group.task} className="task-details">
                <summary className="task-summary">
                  <span className="task-name">{llmTaskLabel(group.task)}</span>
                  <span className="task-meta num">
                    {group.calls.length} {group.calls.length === 1 ? 'call' : 'calls'} ·{' '}
                    {group.inputTokens + group.outputTokens} tokens ·{' '}
                    {formatMicro(group.costMicro)}
                  </span>
                </summary>
                <ul className="record-list task-calls">
                  {group.calls.map((call) => (
                    <li key={call.id} className="record-item record-item-compact">
                      <p className="record-meta">
                        <span className="tag">{call.prompt_version || 'no prompt version'}</span>
                        <span className="num">
                          {call.input_tokens ?? 0} in / {call.output_tokens ?? 0} out tokens
                        </span>
                        <span className="num">{formatMicro(call.cost_micro ?? 0)}</span>
                      </p>
                      {(call.provider || call.model) && (
                        <p className="record-meta">
                          {[call.provider, call.model].filter(Boolean).join(' · ')}
                        </p>
                      )}
                    </li>
                  ))}
                </ul>
              </details>
            ))}
          </div>
        </>
      )}
    </section>
  );
}
