export class ApiError extends Error {
  readonly code: string;
  readonly status: number;

  constructor(code: string, message: string, status: number) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
  }
}

export interface User {
  id: string;
  email: string;
  name: string;
}

export interface Org {
  id: string;
  name: string;
  role: 'owner' | 'approver' | 'viewer' | string;
}

export type CaseState =
  | 'open'
  | 'paid_on_time'
  | 'paid_late'
  | 'past_due'
  | 'contact_discovery'
  | 'in_contact'
  | 'negotiating'
  | 'ptp_active'
  | 'settlement_pending'
  | 'disputed'
  | 'escalated'
  | 'referred'
  | 'settled'
  | 'written_off'
  | 'void'
  | 'on_hold';

export const CASE_STATES: CaseState[] = [
  'open',
  'past_due',
  'contact_discovery',
  'in_contact',
  'negotiating',
  'ptp_active',
  'settlement_pending',
  'disputed',
  'escalated',
  'referred',
  'on_hold',
  'settled',
  'paid_on_time',
  'paid_late',
  'written_off',
  'void',
];

export type Autonomy = 'draft_only' | 'approve_sensitive' | 'autonomous_within_mandate' | string;

export interface CaseRow {
  id: string;
  state: CaseState;
  invoice_id: string;
  debtor_id: string;
  rung: number;
  autonomy: Autonomy;
  next_action_at: string | null;
  opened_at: string;
  close_reason?: string;
  closed_at?: string | null;
}

export interface Invoice {
  id?: string;
  number: string;
  amount_cents: number;
  currency: string;
  due_date: string;
  status: string;
  paid_cents: number;
  issue_date?: string;
  debtor_id?: string;
  description?: string;
}

export interface Transition {
  id: string;
  from_state: CaseState;
  to_state: CaseState;
  event: string;
  actor: string;
  reason: string;
  at: string;
}

export interface Debtor {
  id: string;
  name: string;
  kind: 'business' | 'consumer' | string;
  legal_name?: string;
}

export interface VerifyResponse {
  user: User;
}

export interface MeResponse {
  user: User;
  orgs: Org[];
}

export interface CaseListResponse {
  cases: CaseRow[];
}

export interface CaseMessage {
  id: string;
  direction: 'inbound' | 'outbound' | string;
  subject: string;
  body_text: string;
  status: string;
  at: string;
  contact_id?: string;
}

export interface Contact {
  id: string;
  debtor_id: string;
  kind: string;
  value: string;
  role: string;
  source: string;
  verification: string;
  confidence: number;
  is_primary: boolean;
}

export interface Payment {
  id: string;
  invoice_id: string;
  amount_cents: number;
  paid_at: string;
  method: string;
  reference: string;
}

export interface Approval {
  id: string;
  case_id: string;
  kind: string;
  state: string;
  recommendation: string;
  payload: unknown;
  created_at: string;
}

export interface Ptp {
  id: string;
  amount_cents: number;
  due_date: string;
  state: string;
}

export interface Settlement {
  id: string;
  state: string;
  kind?: string;
  total_cents?: number;
  written_off_cents?: number;
}

export interface Dispute {
  id: string;
  state: string;
  reason?: string;
  claimed_cents?: number;
}

export interface LegalDoc {
  id: string;
  kind?: string;
  pack_id?: string;
  template_id?: string;
}

export interface CaseDetailResponse {
  case: CaseRow;
  invoice: Invoice;
  transitions: Transition[];
  messages: CaseMessage[];
  contacts: Contact[];
  payments: Payment[];
  approvals: Approval[];
  ptps: Ptp[];
  settlements: Settlement[];
  disputes: Dispute[];
  legal_docs: LegalDoc[];
}

export interface RecordPaymentRequest {
  amount_cents: number;
  paid_at: string;
  method: string;
  reference: string;
}

export interface RecordPaymentResponse {
  payment: Payment;
  invoice: Invoice;
  case: CaseRow;
  transition: Transition | null;
}

export interface SendMessageRequest {
  subject: string;
  body: string;
  contact_id?: string;
}

export interface SendMessageResponse {
  message: CaseMessage;
}

export interface Metrics {
  invoices_total: number;
  invoices_open: number;
  invoices_paid_on_time: number;
  invoices_paid_late: number;
  invoices_settled: number;
  invoices_written_off: number;
  outstanding_cents: number;
  overdue_cents: number;
  recovered_cents: number;
  written_off_cents: number;
  paid_on_time_pct: number;
  avg_days_to_pay: number;
  messages_sent: number;
  replies_received: number;
  ptps_open: number;
  ptps_kept: number;
  ptps_broken: number;
  approvals_pending: number;
  firewall_blocks: number;
  llm_cost_micro: number;
  lookup_cost_micro: number;
  discovery_lookups: number;
}

export interface AgingBucket {
  label: string;
  min_days: number;
  max_days: number;
  count: number;
  total_cents: number;
}

export interface MetricsResponse {
  metrics: Metrics;
  aging: AgingBucket[];
}

export interface EngineReport {
  jobs?: number;
  overdue?: number;
  reminders?: number;
  escalated?: number;
  sent?: number;
  inbound?: number;
  payments?: number;
  errors?: string[];
}

export interface RunResponse {
  report: EngineReport;
}

export interface ImportReport {
  rows: number;
  created: number;
  skipped: number;
  errors?: string[];
}

export interface ImportResponse {
  report: ImportReport;
}

export interface AddContactRequest {
  kind: string;
  value: string;
  role: string;
  source?: string;
  is_primary?: boolean;
}

export interface ContactListResponse {
  contacts: Contact[];
}

export interface AddContactResponse {
  contact: Contact;
}

export interface PlaybookRung {
  level: number;
  after_days: number;
  template: string;
  channel: string;
}

export interface PlaybookThresholds {
  escalate_over_cents: number;
  escalate_after_days: number;
  write_off_after_days: number;
  quiet_days_after_ptp: number;
}

export interface Playbook {
  name: string;
  jurisdiction: string;
  tone: string;
  ladder: PlaybookRung[];
  thresholds: PlaybookThresholds;
  default_autonomy: Autonomy;
  daily_send_cap: number;
  discovery_enabled: boolean;
  offer_settlement: boolean;
  invite_settlement: boolean;
  [key: string]: unknown;
}

export interface PlaybookResponse {
  playbook: Playbook;
  pack_reviewed?: boolean;
}

export type Settings = Record<string, string>;

export interface SettingsResponse {
  settings: Settings;
}

export interface ApprovalListResponse {
  approvals: Approval[];
}

export interface DecideApprovalRequest {
  state: string;
  note: string;
}

export interface DecideApprovalResponse {
  approval: Approval;
}

export interface DebtorListResponse {
  debtors: Debtor[];
}

export interface CreateDebtorRequest {
  kind: string;
  name: string;
  legal_name: string;
}

export interface CreateDebtorResponse {
  debtor: Debtor;
}

export interface CreateInvoiceRequest {
  number: string;
  debtor_id: string;
  amount_cents: number;
  currency: string;
  issue_date: string;
  due_date: string;
  description: string;
}

export interface CreateInvoiceResponse {
  invoice: Invoice;
  case: CaseRow;
}

async function readError(res: Response): Promise<ApiError> {
  let code = `http_${res.status}`;
  let message = res.statusText || 'Request failed';
  try {
    const data: unknown = await res.json();
    if (data && typeof data === 'object') {
      const outer = data as Record<string, unknown>;
      const inner = outer.error;
      const env = inner && typeof inner === 'object' ? (inner as Record<string, unknown>) : outer;
      if (typeof env.code === 'string' && env.code.length > 0) code = env.code;
      if (typeof env.message === 'string' && env.message.length > 0) message = env.message;
    }
  } catch {
    // Non-JSON error body: keep the status-based fallback.
  }
  return new ApiError(code, message, res.status);
}

async function request<T>(
  method: string,
  path: string,
  body?: unknown,
  contentType = 'application/json',
): Promise<T> {
  const init: RequestInit = {
    method,
    credentials: 'include',
  };
  if (body !== undefined) {
    init.headers = { 'Content-Type': contentType };
    init.body = contentType === 'application/json' ? JSON.stringify(body) : (body as string);
  }
  const res = await fetch(path, init);
  if (!res.ok) {
    throw await readError(res);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

function orgPath(orgId: string, suffix: string): string {
  return `/api/orgs/${encodeURIComponent(orgId)}${suffix}`;
}

export const api = {
  requestCode(email: string): Promise<void> {
    return request<void>('POST', '/api/auth/request-code', { email });
  },

  verify(email: string, code: string): Promise<VerifyResponse> {
    return request<VerifyResponse>('POST', '/api/auth/verify', { email, code });
  },

  logout(): Promise<void> {
    return request<void>('POST', '/api/auth/logout');
  },

  me(): Promise<MeResponse> {
    return request<MeResponse>('GET', '/api/me');
  },

  listCases(orgId: string, state?: string): Promise<CaseListResponse> {
    const query = state ? `?state=${encodeURIComponent(state)}` : '';
    return request<CaseListResponse>('GET', orgPath(orgId, `/cases${query}`));
  },

  getCase(orgId: string, caseId: string): Promise<CaseDetailResponse> {
    return request<CaseDetailResponse>('GET', orgPath(orgId, `/cases/${encodeURIComponent(caseId)}`));
  },

  recordPayment(
    orgId: string,
    caseId: string,
    body: RecordPaymentRequest,
  ): Promise<RecordPaymentResponse> {
    return request<RecordPaymentResponse>(
      'POST',
      orgPath(orgId, `/cases/${encodeURIComponent(caseId)}/payments`),
      body,
    );
  },

  sendMessage(orgId: string, caseId: string, body: SendMessageRequest): Promise<SendMessageResponse> {
    return request<SendMessageResponse>(
      'POST',
      orgPath(orgId, `/cases/${encodeURIComponent(caseId)}/messages`),
      body,
    );
  },

  runCase(orgId: string, caseId: string): Promise<RunResponse> {
    return request<RunResponse>(
      'POST',
      orgPath(orgId, `/cases/${encodeURIComponent(caseId)}/run`),
    );
  },

  getMetrics(orgId: string): Promise<MetricsResponse> {
    return request<MetricsResponse>('GET', orgPath(orgId, '/metrics'));
  },

  engineTick(orgId: string): Promise<RunResponse> {
    return request<RunResponse>('POST', orgPath(orgId, '/engine/tick'));
  },

  importInvoices(orgId: string, csv: string): Promise<ImportResponse> {
    return request<ImportResponse>('POST', orgPath(orgId, '/import/invoices'), csv, 'text/csv');
  },

  listContacts(orgId: string, debtorId: string): Promise<ContactListResponse> {
    return request<ContactListResponse>(
      'GET',
      orgPath(orgId, `/debtors/${encodeURIComponent(debtorId)}/contacts`),
    );
  },

  addContact(orgId: string, debtorId: string, body: AddContactRequest): Promise<AddContactResponse> {
    return request<AddContactResponse>(
      'POST',
      orgPath(orgId, `/debtors/${encodeURIComponent(debtorId)}/contacts`),
      body,
    );
  },

  getPlaybook(orgId: string): Promise<PlaybookResponse> {
    return request<PlaybookResponse>('GET', orgPath(orgId, '/playbook'));
  },

  savePlaybook(orgId: string, body: Playbook): Promise<PlaybookResponse> {
    return request<PlaybookResponse>('PUT', orgPath(orgId, '/playbook'), body);
  },

  getSettings(orgId: string): Promise<SettingsResponse> {
    return request<SettingsResponse>('GET', orgPath(orgId, '/settings'));
  },

  saveSettings(orgId: string, body: Settings): Promise<SettingsResponse> {
    return request<SettingsResponse>('PUT', orgPath(orgId, '/settings'), body);
  },

  listApprovals(orgId: string, state?: string): Promise<ApprovalListResponse> {
    const query = state ? `?state=${encodeURIComponent(state)}` : '';
    return request<ApprovalListResponse>('GET', orgPath(orgId, `/approvals${query}`));
  },

  decideApproval(
    orgId: string,
    approvalId: string,
    body: DecideApprovalRequest,
  ): Promise<DecideApprovalResponse> {
    return request<DecideApprovalResponse>(
      'POST',
      orgPath(orgId, `/approvals/${encodeURIComponent(approvalId)}/decide`),
      body,
    );
  },

  listDebtors(orgId: string): Promise<DebtorListResponse> {
    return request<DebtorListResponse>('GET', orgPath(orgId, '/debtors'));
  },

  createDebtor(orgId: string, body: CreateDebtorRequest): Promise<CreateDebtorResponse> {
    return request<CreateDebtorResponse>('POST', orgPath(orgId, '/debtors'), body);
  },

  createInvoice(orgId: string, body: CreateInvoiceRequest): Promise<CreateInvoiceResponse> {
    return request<CreateInvoiceResponse>('POST', orgPath(orgId, '/invoices'), body);
  },
};

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    return err.message;
  }
  if (err instanceof Error) {
    return err.message;
  }
  return 'Something went wrong. Try again.';
}
