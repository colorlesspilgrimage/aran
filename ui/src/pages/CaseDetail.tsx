import { useCallback, useEffect, useRef, useState } from 'react';
import { api, errorMessage } from '../api';
import type { CaseDetailResponse } from '../api';
import {
  engineReportSummary,
  formatDate,
  formatDatePart,
  formatLabel,
  formatMoney,
  formatTimePart,
} from '../format';
import type { StateTone } from '../format';
import StateBadge from '../components/StateBadge';
import Badge from '../components/Badge';
import ThreadPanel from '../components/ThreadPanel';
import PaymentsPanel from '../components/PaymentsPanel';
import ApprovalsPanel from '../components/ApprovalsPanel';
import ContactsPanel from '../components/ContactsPanel';
import AgentPanel from '../components/AgentPanel';
import MandatePanel from '../components/MandatePanel';
import NegotiationPanel from '../components/NegotiationPanel';
import DisputesPanel from '../components/DisputesPanel';
import DocumentsPanel from '../components/DocumentsPanel';

interface CaseDetailProps {
  orgId: string;
  caseId: string;
  onBack: () => void;
}

function ptpTone(state: string): StateTone {
  switch (state) {
    case 'kept':
      return 'good';
    case 'broken':
      return 'serious';
    case 'open':
      return 'attention';
    default:
      return 'neutral';
  }
}

export default function CaseDetail({ orgId, caseId, onBack }: CaseDetailProps) {
  const [data, setData] = useState<CaseDetailResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const loadedRef = useRef(false);

  const [running, setRunning] = useState(false);
  const [runError, setRunError] = useState<string | null>(null);
  const [runStatus, setRunStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    if (loadedRef.current) {
      setRefreshing(true);
    } else {
      setLoading(true);
    }
    setError(null);
    api
      .getCase(orgId, caseId)
      .then((res) => {
        if (cancelled) return;
        setData(res);
        loadedRef.current = true;
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) {
          loadedRef.current = true;
          setLoading(false);
          setRefreshing(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [orgId, caseId, reloadKey]);

  const reload = useCallback(() => {
    setReloadKey((key) => key + 1);
  }, []);

  async function handleRunNow() {
    setRunning(true);
    setRunError(null);
    setRunStatus(null);
    try {
      const res = await api.runCase(orgId, caseId);
      setRunStatus(engineReportSummary(res.report, 'Run'));
      reload();
    } catch (err) {
      setRunError(errorMessage(err));
    } finally {
      setRunning(false);
    }
  }

  const messages = data?.messages ?? [];
  const contacts = data?.contacts ?? [];
  const payments = data?.payments ?? [];
  const approvals = data?.approvals ?? [];
  const ptps = data?.ptps ?? [];
  const settlements = data?.settlements ?? [];
  const disputes = data?.disputes ?? [];
  const agentRuns = data?.agent_runs ?? [];
  const llmCalls = data?.llm_calls ?? [];
  const hasRecords = ptps.length > 0;

  const outstanding = data
    ? Math.max(0, data.invoice.amount_cents - data.invoice.paid_cents)
    : 0;
  const currency = data?.invoice.currency || 'USD';

  return (
    <div className="page">
      <button type="button" className="back-link" onClick={onBack}>
        Back to cases
      </button>

      <div className="page-head">
        <div>
          <div className="title-row">
            <h1 className="page-title">
              {data ? `Invoice ${data.invoice.number}` : `Case ${caseId}`}
            </h1>
            {data && <StateBadge state={data.case.state} />}
          </div>
          <p className="page-sub">
            {data
              ? `Opened ${formatDate(data.case.opened_at)}${refreshing ? ' · Refreshing…' : ''}`
              : `Case ${caseId}`}
          </p>
        </div>
        {data && (
          <button
            type="button"
            className="btn btn-secondary"
            onClick={handleRunNow}
            disabled={running}
          >
            {running ? 'Running…' : 'Run agent now'}
          </button>
        )}
      </div>

      {runError && (
        <div className="alert" role="alert">
          <p>{runError}</p>
        </div>
      )}
      {runStatus && (
        <p className="form-status form-status-panel" role="status">
          {runStatus}
        </p>
      )}

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading case…
          </span>
          <div aria-hidden="true">
            <div className="skeleton skeleton-title" />
            <div className="panel panel-pad">
              <div className="skeleton skeleton-block" />
              <div className="skeleton skeleton-block" />
            </div>
          </div>
        </div>
      )}

      {!loading && error && (
        <div className="alert" role="alert">
          <p>{error}</p>
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => setReloadKey((key) => key + 1)}
          >
            Try again
          </button>
        </div>
      )}

      {!loading && !error && data && (
        <>
          <section className="panel detail-hero" aria-label="Invoice summary">
            <div className="money-block">
              <span className="field-label">Outstanding</span>
              <span className="money-figure">
                {formatMoney(outstanding, currency)}
              </span>
            </div>
            <dl className="figure-list">
              <div>
                <dt>Invoice total</dt>
                <dd className="num">{formatMoney(data.invoice.amount_cents, currency)}</dd>
              </div>
              <div>
                <dt>Paid</dt>
                <dd className="num">{formatMoney(data.invoice.paid_cents, currency)}</dd>
              </div>
              <div>
                <dt>Due date</dt>
                <dd>{formatDate(data.invoice.due_date)}</dd>
              </div>
              <div>
                <dt>Invoice status</dt>
                <dd>{formatLabel(data.invoice.status)}</dd>
              </div>
            </dl>
          </section>

          <div className="detail-grid">
            <div className="stack">
              <ThreadPanel
                orgId={orgId}
                caseId={caseId}
                messages={messages}
                contacts={contacts}
                onChanged={reload}
              />

              <PaymentsPanel
                orgId={orgId}
                caseId={caseId}
                invoice={data.invoice}
                payments={payments}
                onChanged={reload}
              />

              <AgentPanel
                orgId={orgId}
                caseId={caseId}
                autonomy={data.case.autonomy}
                runs={agentRuns}
                llmCalls={llmCalls}
                onChanged={reload}
              />

              <MandatePanel
                orgId={orgId}
                caseId={caseId}
                currency={currency}
                onChanged={reload}
              />

              <NegotiationPanel
                orgId={orgId}
                caseId={caseId}
                currency={currency}
                settlements={settlements}
                onChanged={reload}
              />

              <DisputesPanel
                orgId={orgId}
                caseId={caseId}
                currency={currency}
                disputes={disputes}
                onChanged={reload}
              />

              <DocumentsPanel orgId={orgId} caseId={caseId} onChanged={reload} />

              <section className="panel panel-pad" aria-labelledby="timeline-heading">
                <h2 className="panel-title" id="timeline-heading">
                  Timeline
                </h2>
                {data.transitions.length === 0 ? (
                  <p className="empty-inline">
                    No transitions recorded yet. The case is still in its first state.
                  </p>
                ) : (
                  <ol className="timeline">
                    {data.transitions.map((t) => (
                      <li className="timeline-item" key={t.id}>
                        <div className="timeline-time">
                          <span className="timeline-date">{formatDatePart(t.at)}</span>
                          <span className="timeline-clock">{formatTimePart(t.at)}</span>
                        </div>
                        <div>
                          <p className="timeline-change">
                            {t.from_state ? formatLabel(t.from_state) : 'New case'}{' '}
                            <span className="timeline-arrow">→</span>{' '}
                            <strong>{formatLabel(t.to_state)}</strong>
                          </p>
                          <p className="timeline-meta">
                            <span className="tag">{formatLabel(t.event)}</span>
                            <span>by {t.actor}</span>
                          </p>
                          {t.reason && <p className="timeline-reason">{t.reason}</p>}
                        </div>
                      </li>
                    ))}
                  </ol>
                )}
              </section>
            </div>

            <aside className="stack">
              <ApprovalsPanel
                orgId={orgId}
                approvals={approvals}
                currency={currency}
                onChanged={reload}
              />

              <ContactsPanel
                orgId={orgId}
                debtorId={data.case.debtor_id}
                contacts={contacts}
                onChanged={reload}
              />

              <section className="panel panel-pad" aria-labelledby="case-heading">
                <h2 className="panel-title" id="case-heading">
                  Case details
                </h2>
                <dl className="facts">
                  <div>
                    <dt>Next action due</dt>
                    <dd>
                      {data.case.next_action_at
                        ? formatDate(data.case.next_action_at)
                        : 'None scheduled'}
                    </dd>
                  </div>
                  <div>
                    <dt>Rung</dt>
                    <dd className="num">{data.case.rung}</dd>
                  </div>
                  <div>
                    <dt>Autonomy</dt>
                    <dd>{formatLabel(data.case.autonomy)}</dd>
                  </div>
                  <div>
                    <dt>Debtor</dt>
                    <dd className="mono">{data.case.debtor_id}</dd>
                  </div>
                  <div>
                    <dt>Case ID</dt>
                    <dd className="mono">{data.case.id}</dd>
                  </div>
                </dl>
              </section>

              {hasRecords && (
                <section className="panel panel-pad" aria-labelledby="records-heading">
                  <h2 className="panel-title" id="records-heading">
                    Promises and records
                  </h2>
                  <h3 className="sub-heading">Promises to pay</h3>
                  <ul className="record-list">
                    {ptps.map((p) => (
                      <li key={p.id} className="record-item record-item-compact">
                        <div className="record-head">
                          <span className="record-title num">
                            {formatMoney(p.amount_cents, currency)}
                          </span>
                          <Badge tone={ptpTone(p.state)}>{formatLabel(p.state)}</Badge>
                        </div>
                        <p className="record-meta">Due {formatDate(p.due_date)}</p>
                      </li>
                    ))}
                  </ul>
                </section>
              )}
            </aside>
          </div>
        </>
      )}
    </div>
  );
}
