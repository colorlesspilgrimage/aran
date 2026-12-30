import type { EngineReport } from './api';

export type StateTone = 'good' | 'attention' | 'serious' | 'active' | 'neutral';

const STATE_TONES: Record<string, StateTone> = {
  paid_on_time: 'good',
  paid_late: 'good',
  past_due: 'attention',
  ptp_active: 'attention',
  disputed: 'attention',
  escalated: 'serious',
  referred: 'serious',
  contact_discovery: 'active',
  in_contact: 'active',
  negotiating: 'active',
  settlement_pending: 'active',
  open: 'neutral',
  on_hold: 'neutral',
  settled: 'neutral',
  written_off: 'neutral',
  void: 'neutral',
};

export function stateTone(state: string): StateTone {
  return STATE_TONES[state] ?? 'neutral';
}

export function formatMoney(cents: number, currency: string): string {
  const code = currency || 'USD';
  try {
    return new Intl.NumberFormat('en-US', {
      style: 'currency',
      currency: code,
    }).format(cents / 100);
  } catch {
    return `${(cents / 100).toFixed(2)} ${code}`;
  }
}

function parseDate(value: string): Date | null {
  const d = new Date(value);
  return Number.isNaN(d.getTime()) ? null : d;
}

export function formatDate(value: string | null | undefined): string {
  if (!value) return '—';
  const civil = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  let d: Date | null;
  if (civil) {
    d = new Date(Number(civil[1]), Number(civil[2]) - 1, Number(civil[3]));
  } else {
    d = parseDate(value);
  }
  if (!d || Number.isNaN(d.getTime())) return value;
  return d.toLocaleDateString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  });
}

export function formatDatePart(value: string): string {
  const d = parseDate(value);
  if (!d) return value;
  return d.toLocaleDateString('en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  });
}

export function formatTimePart(value: string): string {
  const d = parseDate(value);
  if (!d) return '';
  return d.toLocaleTimeString('en-US', {
    hour: 'numeric',
    minute: '2-digit',
  });
}

export function formatLabel(value: string): string {
  return value.replace(/_/g, ' ');
}

export function roleLabel(role: string): string {
  switch (role) {
    case 'owner':
      return 'Owner';
    case 'approver':
      return 'Approver';
    case 'viewer':
      return 'Viewer';
    default:
      return formatLabel(role);
  }
}

export function formatPct(value: number): string {
  if (!Number.isFinite(value)) return '—';
  return `${new Intl.NumberFormat('en-US', { maximumFractionDigits: 1 }).format(value)}%`;
}

export function todayDate(): string {
  const now = new Date();
  const month = String(now.getMonth() + 1).padStart(2, '0');
  const day = String(now.getDate()).padStart(2, '0');
  return `${now.getFullYear()}-${month}-${day}`;
}

export function dateDaysAgo(days: number): string {
  const d = new Date();
  d.setDate(d.getDate() - days);
  const month = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${d.getFullYear()}-${month}-${day}`;
}

export function directionLabel(direction: string): string {
  switch (direction) {
    case 'inbound':
      return 'From debtor';
    case 'outbound':
      return 'To debtor';
    default:
      return formatLabel(direction);
  }
}

export function messageStatusLabel(status: string): string {
  switch (status) {
    case 'draft':
      return 'Draft';
    case 'queued':
      return 'Queued';
    case 'sent':
      return 'Sent';
    case 'delivered':
      return 'Delivered';
    case 'bounced':
      return 'Bounced';
    case 'received':
      return 'Received';
    case 'blocked':
      return 'Blocked';
    default:
      return status ? formatLabel(status) : 'Unknown';
  }
}

export function verificationLabel(verification: string): string {
  switch (verification) {
    case 'valid':
      return 'Valid';
    case 'catch_all':
      return 'Catch-all';
    case 'risky':
      return 'Risky';
    case 'unknown':
      return 'Unknown';
    case 'invalid':
      return 'Invalid';
    case 'live':
      return 'Live';
    case 'unchecked':
      return 'Unchecked';
    default:
      return verification ? formatLabel(verification) : 'Unchecked';
  }
}

export function verificationTone(verification: string): StateTone {
  switch (verification) {
    case 'valid':
    case 'live':
      return 'good';
    case 'catch_all':
    case 'risky':
      return 'attention';
    case 'invalid':
      return 'serious';
    default:
      return 'neutral';
  }
}

export function approvalTone(state: string): StateTone {
  switch (state) {
    case 'approved':
      return 'good';
    case 'pending':
      return 'attention';
    case 'refused':
      return 'serious';
    default:
      return 'neutral';
  }
}

export function approvalStateLabel(state: string): string {
  switch (state) {
    case 'pending':
      return 'Pending';
    case 'approved':
      return 'Approved';
    case 'edited':
      return 'Edited';
    case 'refused':
      return 'Refused';
    case 'expired':
      return 'Expired';
    default:
      return state ? formatLabel(state) : 'Unknown';
  }
}

export function paymentMethodLabel(method: string): string {
  switch (method) {
    case 'bank_transfer':
      return 'Bank transfer';
    case 'card':
      return 'Card';
    case 'check':
      return 'Check';
    case 'cash':
      return 'Cash';
    case 'other':
      return 'Other';
    default:
      return method ? formatLabel(method) : 'Unknown';
  }
}

export function autonomyLabel(autonomy: string): string {
  switch (autonomy) {
    case 'draft_only':
      return 'Draft only';
    case 'approve_sensitive':
      return 'Approve sensitive';
    case 'autonomous_within_mandate':
      return 'Autonomous within mandate';
    default:
      return formatLabel(autonomy);
  }
}

export function toneLabel(tone: string): string {
  switch (tone) {
    case 'firm':
      return 'Firm';
    case 'neutral':
      return 'Neutral';
    case 'friendly':
      return 'Friendly';
    default:
      return tone ? formatLabel(tone) : 'Unknown';
  }
}

export function contactKindLabel(kind: string): string {
  switch (kind) {
    case 'email':
      return 'Email';
    case 'phone':
      return 'Phone';
    case 'address':
      return 'Address';
    case 'social':
      return 'Social';
    case 'postal':
      return 'Postal';
    default:
      return formatLabel(kind);
  }
}

export function engineReportSummary(report: EngineReport, subject = 'Pass'): string {
  const parts: string[] = [];
  if (report.overdue) {
    parts.push(`${report.overdue} marked overdue`);
  }
  if (report.reminders) {
    parts.push(`${report.reminders} ${report.reminders === 1 ? 'reminder' : 'reminders'}`);
  }
  if (report.escalated) {
    parts.push(`${report.escalated} escalated`);
  }
  if (report.sent) {
    parts.push(`${report.sent} ${report.sent === 1 ? 'message' : 'messages'} sent`);
  }
  if (report.inbound) {
    parts.push(`${report.inbound} ${report.inbound === 1 ? 'reply' : 'replies'} received`);
  }
  if (report.payments) {
    parts.push(`${report.payments} ${report.payments === 1 ? 'payment' : 'payments'} recorded`);
  }
  let text = parts.length === 0 ? `${subject} finished with nothing due.` : `${subject} finished: ${parts.join(', ')}.`;
  const errorCount = report.errors?.length ?? 0;
  if (errorCount > 0) {
    text += ` ${errorCount} ${errorCount === 1 ? 'error was' : 'errors were'} reported.`;
  }
  return text;
}

export function formatMicro(micro: number): string {
  if (!Number.isFinite(micro) || micro === 0) return '$0.00';
  const dollars = micro / 1_000_000;
  if (Math.abs(dollars) < 0.01) {
    return `$${dollars.toFixed(4)}`;
  }
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
    maximumFractionDigits: 4,
  }).format(dollars);
}

export function shortHash(value: string | null | undefined, length = 12): string {
  if (!value) return '—';
  return value.length > length ? value.slice(0, length) : value;
}

export function formatBps(bps: number): string {
  if (!Number.isFinite(bps)) return '—';
  return `${new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 }).format(bps / 100)}%`;
}

export function settlementTone(state: string): StateTone {
  switch (state) {
    case 'proposed':
      return 'attention';
    case 'agreed':
    case 'active':
      return 'active';
    case 'completed':
      return 'good';
    default:
      return 'neutral';
  }
}

export function settlementStateLabel(state: string): string {
  switch (state) {
    case 'proposed':
      return 'Proposed';
    case 'agreed':
      return 'Agreed';
    case 'active':
      return 'Active';
    case 'completed':
      return 'Completed';
    case 'voided':
      return 'Voided';
    default:
      return state ? formatLabel(state) : 'Unknown';
  }
}

export function settlementKindLabel(kind: string): string {
  switch (kind) {
    case 'lump':
      return 'Lump sum';
    case 'installments':
      return 'Instalments';
    default:
      return kind ? formatLabel(kind) : 'Settlement';
  }
}

export function disputeTone(state: string): StateTone {
  switch (state) {
    case 'open':
      return 'attention';
    case 'answered':
      return 'active';
    case 'resolved_creditor':
      return 'good';
    case 'escalated':
      return 'serious';
    default:
      return 'neutral';
  }
}

export function disputeStateLabel(state: string): string {
  switch (state) {
    case 'open':
      return 'Open';
    case 'answered':
      return 'Answered';
    case 'resolved_creditor':
      return 'Resolved for creditor';
    case 'conceded':
      return 'Conceded';
    case 'escalated':
      return 'Escalated';
    default:
      return state ? formatLabel(state) : 'Unknown';
  }
}

export function legalDocKindLabel(kind: string): string {
  switch (kind) {
    case 'demand_letter':
      return 'Demand letter';
    case 'pre_action':
      return 'Pre-action notice';
    case 'small_claims_packet':
      return 'Small claims packet';
    default:
      return kind ? formatLabel(kind) : 'Document';
  }
}

export function providerKindLabel(kind: string): string {
  switch (kind) {
    case 'openai':
      return 'OpenAI';
    case 'anthropic':
      return 'Anthropic';
    case 'openai_compat':
      return 'OpenAI-compatible';
    case 'codex_oauth':
      return 'Codex OAuth';
    case 'claude_oauth':
      return 'Claude OAuth';
    default:
      return kind ? formatLabel(kind) : 'Unknown';
  }
}

export function mailKindLabel(kind: string): string {
  switch (kind) {
    case 'gmail':
      return 'Gmail';
    case 'smtp':
      return 'SMTP';
    case 'graph':
      return 'Microsoft Graph';
    default:
      return kind ? formatLabel(kind) : 'Unknown';
  }
}

export function tregModeLabel(mode: string): string {
  switch (mode) {
    case 'end_user':
      return 'End user';
    case 'own_token':
      return 'Own token';
    case 'platform':
      return 'Platform';
    default:
      return mode ? formatLabel(mode) : 'Off';
  }
}

export function dncScopeLabel(scope: string): string {
  switch (scope) {
    case 'email':
      return 'Email';
    case 'phone':
      return 'Phone';
    case 'person':
      return 'Person';
    case 'domain':
      return 'Domain';
    default:
      return scope ? formatLabel(scope) : 'Unknown';
  }
}

export function dncReasonLabel(reason: string): string {
  switch (reason) {
    case 'opt_out':
      return 'Opted out';
    case 'treg_451':
      return 'Registry refusal';
    case 'human':
      return 'Added by staff';
    case 'complaint':
      return 'Complaint';
    default:
      return reason ? formatLabel(reason) : 'Unknown';
  }
}

export function agentOutcomeLabel(outcome: string): string {
  switch (outcome) {
    case 'completed':
    case 'acted':
      return 'Completed';
    case 'no_action':
      return 'No action';
    case 'awaiting_approval':
      return 'Awaiting approval';
    case 'skipped':
      return 'Skipped';
    case 'error':
    case 'failed':
      return 'Failed';
    default:
      return outcome ? formatLabel(outcome) : 'Finished';
  }
}

export function agentOutcomeTone(outcome: string): StateTone {
  switch (outcome) {
    case 'completed':
    case 'acted':
      return 'good';
    case 'awaiting_approval':
      return 'attention';
    case 'error':
    case 'failed':
      return 'serious';
    case 'skipped':
      return 'neutral';
    default:
      return 'active';
  }
}

export function llmTaskLabel(task: string): string {
  switch (task) {
    case 'classify_reply':
      return 'Classify reply';
    case 'extract':
      return 'Extract';
    case 'draft_message':
      return 'Draft message';
    case 'negotiate':
      return 'Negotiate';
    case 'legal_suggest':
      return 'Legal suggestion';
    case 'summarize_case':
      return 'Summarize case';
    default:
      return task ? formatLabel(task) : 'Unknown task';
  }
}
