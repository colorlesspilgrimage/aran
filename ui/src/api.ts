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

export interface CaseDetailResponse {
  case: CaseRow;
  invoice: Invoice;
  transitions: Transition[];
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

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const init: RequestInit = {
    method,
    credentials: 'include',
  };
  if (body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = JSON.stringify(body);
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
    return `${err.message} (${err.code})`;
  }
  if (err instanceof Error) {
    return err.message;
  }
  return 'Something went wrong';
}
