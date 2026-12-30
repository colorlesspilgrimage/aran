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
  invoice_number?: string;
  debtor_name?: string;
  amount_cents?: number;
  outstanding_cents?: number;
  currency?: string;
  due_date?: string;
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
  version?: number;
  state: string;
  kind?: string;
  total_cents?: number;
  written_off_cents?: number;
  terms?: unknown;
  installments?: SettlementInstallment[];
  created_at?: string;
}

export interface Dispute {
  id: string;
  state: string;
  reason?: string;
  claimed_cents?: number;
  opened_at?: string;
  closed_at?: string | null;
}

export interface LegalDoc {
  id: string;
  kind?: string;
  pack_id?: string;
  template_id?: string;
  sha256?: string;
  approval_id?: string;
  created_at?: string;
}

export interface AgentRun {
  id: string;
  trigger: string;
  started_at: string;
  finished_at?: string | null;
  outcome: string;
  model_calls: number;
  cost_micro: number;
  error?: string;
}

export interface LLMCall {
  id: string;
  run_id?: string;
  task: string;
  provider?: string;
  model?: string;
  prompt_version?: string;
  input_tokens?: number;
  output_tokens?: number;
  cost_micro?: number;
  latency_ms?: number;
  at?: string;
}

export interface Mandate {
  id?: string;
  case_id?: string;
  version: number;
  floor_cents: number;
  max_installments: number;
  max_term_days: number;
  max_discount_bps: number;
  allow_late_fee_waiver: boolean;
  expires_at?: string | null;
  created_by?: string;
  created_at?: string;
}

export interface MandateResponse {
  mandate: Mandate | null;
  history: Mandate[];
}

export interface MandateRequest {
  floor_cents: number;
  max_installments: number;
  max_term_days: number;
  max_discount_bps: number;
  allow_late_fee_waiver: boolean;
  expires_at: string;
}

export interface SettlementInstallment {
  id?: string;
  seq?: number;
  amount_cents: number;
  due_date: string;
  state?: string;
}

export interface SettlementTermInstallment {
  amount_cents: number;
  due_date: string;
}

export interface SettlementCheck {
  allowed: boolean;
  reasons: string[];
  floor_cents: number;
  written_off_cents: number;
  needs_approval: boolean;
}

export interface SettlementProposalRequest {
  kind: 'lump' | 'installments';
  total_cents: number;
  installments: SettlementTermInstallment[];
  late_fee_waived: boolean;
  note: string;
}

export interface SettlementProposalResponse {
  settlement: Settlement;
  check: SettlementCheck;
  approval_id?: string;
}

export interface SettlementAcceptResponse {
  settlement: Settlement;
  installments: SettlementInstallment[];
}

export interface SettlementResponse {
  settlement: Settlement;
}

export interface DisputeResponse {
  dispute: Dispute;
  disputes?: Dispute[];
}

export interface LegalDocListResponse {
  legal_docs: LegalDoc[];
}

export interface LegalDocResponse {
  legal_doc: LegalDoc;
}

export interface EvidenceBundle {
  id: string;
  path?: string;
  sha256: string;
  created_at?: string;
}

export interface EvidenceBundleResponse {
  bundle: EvidenceBundle;
}

export interface LimitationResponse {
  known: boolean;
  deadline?: string | null;
}

export interface AgentRunResult {
  outcome: string;
  case_state: string;
  cost_micro: number;
  model_calls: number;
  detail: string;
}

export interface AgentRunResponse {
  result: AgentRunResult;
}

export interface AutonomyResponse {
  case: CaseRow;
}

export interface ProviderRow {
  provider: string;
  kind: string;
  base_url: string;
  model: string;
  enabled: boolean;
  tos_ack_version?: number;
  has_secret: boolean;
  updated_at?: string;
}

export interface ProviderListResponse {
  providers: ProviderRow[];
}

export interface ProviderResponse {
  provider: ProviderRow;
}

export interface ProviderNoticeResponse {
  subscription_oauth_warning: string;
}

export interface ProviderSaveRequest {
  kind: string;
  base_url: string;
  model: string;
  api_key?: string;
  enabled: boolean;
  tos_ack: boolean;
}

export interface ProviderTestResponse {
  ready: boolean;
  error?: string;
}

export interface MailConfig {
  kind: string;
  address: string;
  meta?: unknown;
  has_secret?: boolean;
}

export interface MailResponse {
  mail: MailConfig | null;
}

export interface MailSaveRequest {
  kind: string;
  address: string;
  secret?: string;
  meta?: unknown;
}

export interface MailTestResponse {
  ok: boolean;
  error?: string;
}

export interface TregConfig {
  mode: string;
  has_secret?: boolean;
}

export interface DiscoveryResponse {
  treg: TregConfig;
}

export interface DiscoverySaveRequest {
  mode: string;
  token?: string;
}

export interface DNCEntry {
  id: string;
  scope: string;
  value_norm: string;
  reason: string;
  case_id?: string | null;
  created_at?: string;
}

export interface DNCListResponse {
  entries: DNCEntry[];
}

export interface DNCResponse {
  entry: DNCEntry;
}

export interface UnmatchedInboundRow {
  id: string;
  from_addr: string;
  to_addr: string;
  subject: string;
  body_text: string;
  message_id: string;
  in_reply_to: string;
  received_at: string;
  reason: string;
  created_at: string;
}

export interface DNCCreateRequest {
  scope: string;
  value_norm: string;
  reason: string;
}

export interface CreateOrgRequest {
  name: string;
}

export interface CreateOrgResponse {
  org: Org;
  role: string;
}

export interface ReportSummaryResponse {
  metrics: Metrics;
  aging: AgingBucket[];
  range: { from: string; to: string };
}

export interface NotifyApprovalResponse {
  sent: boolean;
  to: string;
}

export interface PaymentLink {
  id: string;
  url: string;
  amount_cents: number;
}

export interface PaymentLinkRequest {
  amount_cents: number;
  success_url?: string;
}

export interface PaymentLinkResponse {
  link: PaymentLink;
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
  agent_runs?: AgentRun[];
  llm_calls?: LLMCall[];
  mandate?: Mandate | null;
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

export interface PaymentImportReport {
  rows: number;
  recorded: number;
  skipped: number;
  errors?: string[];
}

export interface PaymentImportResponse {
  report: PaymentImportReport;
}

export interface StripeImportResponse {
  report: ImportReport;
  invoices: number;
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

async function requestText(path: string): Promise<string> {
  const res = await fetch(path, { method: 'GET', credentials: 'include' });
  if (!res.ok) {
    throw await readError(res);
  }
  return res.text();
}

function casePath(orgId: string, caseId: string, suffix: string): string {
  return orgPath(orgId, `/cases/${encodeURIComponent(caseId)}${suffix}`);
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

  acceptInvite(token: string): Promise<{ membership: { org_id: string; role: string } }> {
    return request<{ membership: { org_id: string; role: string } }>(
      'POST',
      `/api/invites/${encodeURIComponent(token)}/accept`,
    );
  },

  createOrg(body: CreateOrgRequest): Promise<CreateOrgResponse> {
    return request<CreateOrgResponse>('POST', '/api/orgs', body);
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

  getReportSummary(orgId: string, from: string, to: string): Promise<ReportSummaryResponse> {
    const query = `?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`;
    return request<ReportSummaryResponse>('GET', orgPath(orgId, `/reports/summary${query}`));
  },

  engineTick(orgId: string): Promise<RunResponse> {
    return request<RunResponse>('POST', orgPath(orgId, '/engine/tick'));
  },

  importInvoices(orgId: string, csv: string): Promise<ImportResponse> {
    return request<ImportResponse>('POST', orgPath(orgId, '/import/invoices'), csv, 'text/csv');
  },

  importPayments(orgId: string, csv: string): Promise<PaymentImportResponse> {
    return request<PaymentImportResponse>('POST', orgPath(orgId, '/import/payments'), csv, 'text/csv');
  },

  importStripe(orgId: string): Promise<StripeImportResponse> {
    return request<StripeImportResponse>('POST', orgPath(orgId, '/import/stripe'));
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

  notifyApproval(
    orgId: string,
    approvalId: string,
    to: string,
  ): Promise<NotifyApprovalResponse> {
    return request<NotifyApprovalResponse>(
      'POST',
      orgPath(orgId, `/approvals/${encodeURIComponent(approvalId)}/notify`),
      { to },
    );
  },

  createPaymentLink(
    orgId: string,
    caseId: string,
    body: PaymentLinkRequest,
  ): Promise<PaymentLinkResponse> {
    return request<PaymentLinkResponse>(
      'POST',
      orgPath(orgId, `/cases/${encodeURIComponent(caseId)}/payment-link`),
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

  getMandate(orgId: string, caseId: string): Promise<MandateResponse> {
    return request<MandateResponse>('GET', casePath(orgId, caseId, '/mandate'));
  },

  saveMandate(orgId: string, caseId: string, body: MandateRequest): Promise<{ mandate: Mandate }> {
    return request<{ mandate: Mandate }>('PUT', casePath(orgId, caseId, '/mandate'), body);
  },

  listSettlements(orgId: string, caseId: string): Promise<{ settlements: Settlement[] }> {
    return request<{ settlements: Settlement[] }>('GET', casePath(orgId, caseId, '/settlements'));
  },

  proposeSettlement(
    orgId: string,
    caseId: string,
    body: SettlementProposalRequest,
  ): Promise<SettlementProposalResponse> {
    return request<SettlementProposalResponse>('POST', casePath(orgId, caseId, '/settlements'), body);
  },

  acceptSettlement(
    orgId: string,
    caseId: string,
    settlementId: string,
  ): Promise<SettlementAcceptResponse> {
    return request<SettlementAcceptResponse>(
      'POST',
      casePath(orgId, caseId, `/settlements/${encodeURIComponent(settlementId)}/accept`),
      {},
    );
  },

  voidSettlement(orgId: string, caseId: string, settlementId: string): Promise<SettlementResponse> {
    return request<SettlementResponse>(
      'POST',
      casePath(orgId, caseId, `/settlements/${encodeURIComponent(settlementId)}/void`),
      {},
    );
  },

  listDisputes(orgId: string, caseId: string): Promise<{ disputes: Dispute[] }> {
    return request<{ disputes: Dispute[] }>('GET', casePath(orgId, caseId, '/disputes'));
  },

  openDispute(
    orgId: string,
    caseId: string,
    body: { reason: string; claimed_cents: number },
  ): Promise<DisputeResponse> {
    return request<DisputeResponse>('POST', casePath(orgId, caseId, '/disputes'), body);
  },

  resolveDispute(
    orgId: string,
    caseId: string,
    disputeId: string,
    body: { outcome: 'creditor' | 'conceded' | 'escalated'; note: string },
  ): Promise<DisputeResponse> {
    return request<DisputeResponse>(
      'POST',
      casePath(orgId, caseId, `/disputes/${encodeURIComponent(disputeId)}/resolve`),
      body,
    );
  },

  listLegalDocs(orgId: string, caseId: string): Promise<LegalDocListResponse> {
    return request<LegalDocListResponse>('GET', casePath(orgId, caseId, '/legal-docs'));
  },

  generateLegalDoc(
    orgId: string,
    caseId: string,
    body: { kind: 'demand_letter' | 'pre_action' | 'small_claims_packet' },
  ): Promise<LegalDocResponse> {
    return request<LegalDocResponse>('POST', casePath(orgId, caseId, '/legal-docs'), body);
  },

  downloadLegalDoc(orgId: string, caseId: string, docId: string): Promise<string> {
    return requestText(
      casePath(orgId, caseId, `/legal-docs/${encodeURIComponent(docId)}/download`),
    );
  },

  buildBundle(orgId: string, caseId: string): Promise<EvidenceBundleResponse> {
    return request<EvidenceBundleResponse>('POST', casePath(orgId, caseId, '/bundle'), {});
  },

  getLimitation(orgId: string, caseId: string): Promise<LimitationResponse> {
    return request<LimitationResponse>('GET', casePath(orgId, caseId, '/limitation'));
  },

  runAgent(orgId: string, caseId: string): Promise<AgentRunResponse> {
    return request<AgentRunResponse>('POST', casePath(orgId, caseId, '/agent'), {});
  },

  setAutonomy(orgId: string, caseId: string, autonomy: string): Promise<AutonomyResponse> {
    return request<AutonomyResponse>('PUT', casePath(orgId, caseId, '/autonomy'), { autonomy });
  },

  listProviders(orgId: string): Promise<ProviderListResponse> {
    return request<ProviderListResponse>('GET', orgPath(orgId, '/providers'));
  },

  saveProvider(
    orgId: string,
    providerName: string,
    body: ProviderSaveRequest,
  ): Promise<ProviderResponse> {
    return request<ProviderResponse>(
      'PUT',
      orgPath(orgId, `/providers/${encodeURIComponent(providerName)}`),
      body,
    );
  },

  deleteProvider(orgId: string, providerName: string): Promise<void> {
    return request<void>(
      'DELETE',
      orgPath(orgId, `/providers/${encodeURIComponent(providerName)}`),
    );
  },

  testProvider(orgId: string, providerName: string): Promise<ProviderTestResponse> {
    return request<ProviderTestResponse>(
      'POST',
      orgPath(orgId, `/providers/${encodeURIComponent(providerName)}/test`),
      {},
    );
  },

  getProviderNotice(orgId: string): Promise<ProviderNoticeResponse> {
    return request<ProviderNoticeResponse>('GET', orgPath(orgId, '/providers/notice'));
  },

  getMail(orgId: string): Promise<MailResponse> {
    return request<MailResponse>('GET', orgPath(orgId, '/mail'));
  },

  saveMail(orgId: string, body: MailSaveRequest): Promise<MailResponse> {
    return request<MailResponse>('PUT', orgPath(orgId, '/mail'), body);
  },

  deleteMail(orgId: string): Promise<void> {
    return request<void>('DELETE', orgPath(orgId, '/mail'));
  },

  testMail(orgId: string): Promise<MailTestResponse> {
    return request<MailTestResponse>('POST', orgPath(orgId, '/mail/test'), {});
  },

  getDiscovery(orgId: string): Promise<DiscoveryResponse> {
    return request<DiscoveryResponse>('GET', orgPath(orgId, '/discovery'));
  },

  saveDiscovery(orgId: string, body: DiscoverySaveRequest): Promise<DiscoveryResponse> {
    return request<DiscoveryResponse>('PUT', orgPath(orgId, '/discovery'), body);
  },

  listDnc(orgId: string): Promise<DNCListResponse> {
    return request<DNCListResponse>('GET', orgPath(orgId, '/dnc'));
  },

  listUnmatchedInbound(orgId: string): Promise<{ unmatched: UnmatchedInboundRow[] }> {
    return request<{ unmatched: UnmatchedInboundRow[] }>(
      'GET',
      orgPath(orgId, '/inbound/unmatched'),
    );
  },

  deleteUnmatchedInbound(orgId: string, id: string): Promise<void> {
    return request<void>(
      'DELETE',
      orgPath(orgId, `/inbound/unmatched/${encodeURIComponent(id)}`),
    );
  },

  addDnc(orgId: string, body: DNCCreateRequest): Promise<DNCResponse> {
    return request<DNCResponse>('POST', orgPath(orgId, '/dnc'), body);
  },
};

export function exportCasesCsvUrl(orgId: string): string {
  return orgPath(orgId, '/export/cases.csv');
}

export function exportInvoicesCsvUrl(orgId: string): string {
  return orgPath(orgId, '/export/invoices.csv');
}

export function exportPaymentsCsvUrl(orgId: string): string {
  return orgPath(orgId, '/export/payments.csv');
}

export function exportZipUrl(orgId: string): string {
  return orgPath(orgId, '/export.zip');
}

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    return err.message;
  }
  if (err instanceof Error) {
    return err.message;
  }
  return 'Something went wrong. Try again.';
}
