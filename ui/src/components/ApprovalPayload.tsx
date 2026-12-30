import {
  formatBps,
  formatDate,
  formatLabel,
  formatMicro,
  formatMoney,
  formatPct,
  legalDocKindLabel,
  settlementKindLabel,
} from '../format';

interface ApprovalPayloadProps {
  payload: unknown;
  currency: string;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

const LABELS: Record<string, string> = {
  amount_cents: 'Amount',
  total_cents: 'Total',
  written_off_cents: 'Written off',
  floor_cents: 'Floor amount',
  claimed_cents: 'Claimed amount',
  threshold_cents: 'Threshold',
  max_amount_cents: 'Maximum amount',
  cost_micro: 'Cost',
  spent_micro: 'Spent',
  limit_micro: 'Limit',
  budget_micro: 'Budget',
  max_discount_bps: 'Max discount',
  reasons: 'Reasons',
  reason: 'Reason',
  subject: 'Subject',
  body: 'Body',
  body_text: 'Body',
  body_html: 'Body',
  doc_kind: 'Document kind',
  document_kind: 'Document kind',
  kind: 'Kind',
  template_id: 'Template',
  contact: 'Contact',
  to: 'To',
  confidence: 'Confidence',
  message: 'Message',
  note: 'Note',
  action: 'Action',
  request: 'Request',
  installments: 'Instalments',
  terms: 'Terms',
  outcome: 'Outcome',
  rule: 'Rule',
  detail: 'Detail',
  draft: 'Draft',
  draft_subject: 'Subject',
  draft_body: 'Body',
  channel: 'Channel',
  email: 'Email',
  value: 'Value',
  case_id: 'Case',
};

function fieldLabel(key: string): string {
  return LABELS[key] ?? formatLabel(key);
}

function tokenLabel(key: string, value: string): string {
  if (key === 'kind' || key === 'doc_kind' || key === 'document_kind') {
    if (
      value === 'demand_letter' ||
      value === 'pre_action' ||
      value === 'small_claims_packet'
    ) {
      return legalDocKindLabel(value);
    }
    if (value === 'lump' || value === 'installments') {
      return settlementKindLabel(value);
    }
  }
  return formatLabel(value);
}

function PayloadFields({ data, currency }: { data: Record<string, unknown>; currency: string }) {
  const entries = Object.entries(data).filter(
    ([, value]) => value !== null && value !== undefined && value !== '',
  );
  if (entries.length === 0) {
    return <p className="empty-inline">No further details.</p>;
  }
  return (
    <dl className="payload-list">
      {entries.map(([key, value]) => (
        <div className="payload-row" key={key}>
          <dt>{fieldLabel(key)}</dt>
          <dd>
            <PayloadValue fieldKey={key} value={value} currency={currency} />
          </dd>
        </div>
      ))}
    </dl>
  );
}

function PayloadValue({
  fieldKey,
  value,
  currency,
}: {
  fieldKey: string;
  value: unknown;
  currency: string;
}) {
  if (value === null || value === undefined) return null;

  if (typeof value === 'boolean') {
    return <>{value ? 'Yes' : 'No'}</>;
  }

  if (typeof value === 'number') {
    if (fieldKey.endsWith('_cents')) {
      return <span className="num">{formatMoney(value, currency)}</span>;
    }
    if (fieldKey.endsWith('_micro')) {
      return <span className="num">{formatMicro(value)}</span>;
    }
    if (fieldKey.endsWith('_bps')) {
      return <span className="num">{formatBps(value)}</span>;
    }
    if (fieldKey === 'confidence') {
      return <span className="num">{formatPct(value <= 1 ? Math.round(value * 100) : value)}</span>;
    }
    return <span className="num">{value}</span>;
  }

  if (typeof value === 'string') {
    if (fieldKey === 'body' || fieldKey === 'body_text' || fieldKey === 'body_html') {
      return <p className="payload-body">{value}</p>;
    }
    if (fieldKey === 'subject' || fieldKey === 'draft_subject') {
      return <span className="payload-subject">{value}</span>;
    }
    if (fieldKey === 'kind' || fieldKey === 'doc_kind' || fieldKey === 'document_kind') {
      return <>{tokenLabel(fieldKey, value)}</>;
    }
    if (fieldKey.endsWith('_date')) {
      return <>{formatDate(value)}</>;
    }
    return <>{value}</>;
  }

  if (Array.isArray(value)) {
    if (value.length === 0) return <span className="muted">None</span>;
    if (fieldKey === 'installments') {
      const rows = value.filter(isPlainObject);
      if (rows.length > 0) {
        return (
          <ul className="payload-list-plain">
            {rows.map((row, i) => {
              const amount = Number(row.amount_cents);
              const due = typeof row.due_date === 'string' ? row.due_date : '';
              return (
                <li key={`${due}-${i}`} className="num">
                  {Number.isFinite(amount) ? formatMoney(amount, currency) : '—'}
                  {due ? ` due ${formatDate(due)}` : ''}
                </li>
              );
            })}
          </ul>
        );
      }
    }
    return (
      <ul className="payload-list-plain">
        {value.map((item, i) => (
          <li key={i}>
            {typeof item === 'string' || typeof item === 'number' || typeof item === 'boolean' ? (
              String(item)
            ) : (
              <code className="mono">{JSON.stringify(item)}</code>
            )}
          </li>
        ))}
      </ul>
    );
  }

  if (isPlainObject(value)) {
    return (
      <div className="payload-nested">
        <PayloadFields data={value} currency={currency} />
      </div>
    );
  }

  return <code className="mono">{String(value)}</code>;
}

export default function ApprovalPayload({ payload, currency }: ApprovalPayloadProps) {
  if (payload === null || payload === undefined || payload === '') {
    return <p className="empty-inline">No details attached.</p>;
  }
  let data: unknown = payload;
  if (typeof payload === 'string') {
    try {
      data = JSON.parse(payload);
    } catch {
      return <p className="record-body">{payload}</p>;
    }
  }
  if (!isPlainObject(data)) {
    return (
      <p className="record-body">
        <code className="mono">{JSON.stringify(data)}</code>
      </p>
    );
  }
  return <PayloadFields data={data} currency={currency} />;
}
