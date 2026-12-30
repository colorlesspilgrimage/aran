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
