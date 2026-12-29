import type {
  APIErrorEnvelope,
  APIToken,
  AddMemberPayload,
  AddMemberResponse,
  AuthSessionResponse,
  BalanceSearchParams,
  BalanceSearchResponse,
  BulkDeleteExpensesPayload,
  BulkUpdateExpensesPayload,
  CreateAPITokenPayload,
  CreateAPITokenResponse,
  CreateExpensePayload,
  CreateGroupPayload,
  CreateSettlementPayload,
  Expense,
  Group,
  GroupBalancesResponse,
  GroupDigestResponse,
  GroupMember,
  InvitePreviewResponse,
  InviteResponse,
  JoinGroupPayload,
  JoinGroupResponse,
  ListExpensesParams,
  LoginPayload,
  RegisterPayload,
  Settlement,
  UpdateExpensePayload,
  UpdateGroupPayload,
  UpdateMemberPayload,
  UpdateProfilePayload,
} from '../types';

const API_BASE = '/api/v1';
const MUTATING_METHODS = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);

let csrfToken: string | null = null;

export function setCSRFToken(token: string | null | undefined): void {
  csrfToken = token ? token.trim() : null;
}

export function getCSRFToken(): string | null {
  return csrfToken;
}

export class APIError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details?: Record<string, unknown>;

  constructor(
    status: number,
    code: string,
    message: string,
    details?: Record<string, unknown>,
  ) {
    super(message);
    this.name = 'APIError';
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  body?: unknown;
  query?: Record<string, string | number | boolean | undefined | null>;
  idempotencyKey?: string;
  signal?: AbortSignal;
}

function buildUrl(
  path: string,
  query?: Record<string, string | number | boolean | undefined | null>,
): string {
  const fullPath = path.startsWith('/') ? `${API_BASE}${path}` : `${API_BASE}/${path}`;
  if (!query) return fullPath;

  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== null && value !== '') {
      params.set(key, String(value));
    }
  }
  const qs = params.toString();
  return qs ? `${fullPath}?${qs}` : fullPath;
}

function isAPIErrorEnvelope(val: unknown): val is APIErrorEnvelope {
  if (!val || typeof val !== 'object') return false;
  const record = val as Record<string, unknown>;
  if (!record.error || typeof record.error !== 'object') return false;
  const err = record.error as Record<string, unknown>;
  return typeof err.code === 'string' && typeof err.message === 'string';
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? 'GET';
  const headers: Record<string, string> = {
    Accept: 'application/json',
  };

  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }

  if (MUTATING_METHODS.has(method) && csrfToken) {
    headers['X-CSRF-Token'] = csrfToken;
  }

  if (options.idempotencyKey) {
    headers['Idempotency-Key'] = options.idempotencyKey;
  }

  const response = await fetch(buildUrl(path, options.query), {
    method,
    credentials: 'same-origin',
    headers,
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
    signal: options.signal,
  });

  const headerCsrf = response.headers.get('X-CSRF-Token');
  if (headerCsrf) {
    setCSRFToken(headerCsrf);
  }

  const contentType = response.headers.get('Content-Type') ?? '';
  const isJson = contentType.includes('application/json');

  let parsedBody: unknown = undefined;
  if (response.status !== 204) {
    if (isJson) {
      try {
        parsedBody = await response.json();
      } catch {
        parsedBody = undefined;
      }
    } else {
      const text = await response.text();
      parsedBody = text || undefined;
    }
  }

  if (!response.ok) {
    if (isAPIErrorEnvelope(parsedBody)) {
      throw new APIError(
        response.status,
        parsedBody.error.code,
        parsedBody.error.message,
        parsedBody.error.details,
      );
    }
    const fallbackMessage =
      typeof parsedBody === 'string' && parsedBody.trim()
        ? parsedBody.trim()
        : response.statusText || `Request failed (${response.status})`;
    throw new APIError(response.status, 'HTTP_ERROR', fallbackMessage);
  }

  return parsedBody as T;
}

function captureSessionCSRF(session: AuthSessionResponse): AuthSessionResponse {
  if (session?.csrf_token) {
    setCSRFToken(session.csrf_token);
  }
  return session;
}

export const api = {
  auth: {
    async me(): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/me');
      return captureSessionCSRF(res);
    },
    async login(payload: LoginPayload): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/login', {
        method: 'POST',
        body: payload,
      });
      return captureSessionCSRF(res);
    },
    async register(payload: RegisterPayload): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/register', {
        method: 'POST',
        body: payload,
      });
      return captureSessionCSRF(res);
    },
    async updateProfile(payload: UpdateProfilePayload): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/me', {
        method: 'PATCH',
        body: payload,
      });
      return captureSessionCSRF(res);
    },
    async logout(): Promise<void> {
      await request<void>('/auth/logout', { method: 'POST' });
      setCSRFToken(null);
    },
  },

  groups: {
    list(): Promise<{ groups: Group[] }> {
      return request<{ groups: Group[] }>('/groups');
    },
    get(groupId: string): Promise<Group> {
      return request<Group>(`/groups/${encodeURIComponent(groupId)}`);
    },
    create(payload: CreateGroupPayload, idempotencyKey?: string): Promise<Group> {
      return request<Group>('/groups', {
        method: 'POST',
        body: payload,
        idempotencyKey,
      });
    },
    update(groupId: string, payload: UpdateGroupPayload): Promise<Group> {
      return request<Group>(`/groups/${encodeURIComponent(groupId)}`, {
        method: 'PATCH',
        body: payload,
      });
    },
    delete(groupId: string): Promise<void> {
      return request<void>(`/groups/${encodeURIComponent(groupId)}`, {
        method: 'DELETE',
      });
    },
  },

  members: {
    list(groupId: string): Promise<{ members: GroupMember[] }> {
      return request<{ members: GroupMember[] }>(
        `/groups/${encodeURIComponent(groupId)}/members`,
      );
    },
    add(groupId: string, payload: AddMemberPayload): Promise<AddMemberResponse> {
      return request<AddMemberResponse>(
        `/groups/${encodeURIComponent(groupId)}/members`,
        {
          method: 'POST',
          body: payload,
        },
      );
    },
    update(
      groupId: string,
      memberId: string,
      payload: UpdateMemberPayload,
    ): Promise<GroupMember> {
      return request<GroupMember>(
        `/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(memberId)}`,
        {
          method: 'PATCH',
          body: payload,
        },
      );
    },
    remove(groupId: string, memberId: string): Promise<void> {
      return request<void>(
        `/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(memberId)}`,
        {
          method: 'DELETE',
        },
      );
    },
  },

  invites: {
    get(groupId: string): Promise<InviteResponse> {
      return request<InviteResponse>(
        `/groups/${encodeURIComponent(groupId)}/invites`,
      );
    },
    rotate(groupId: string, idempotencyKey?: string): Promise<InviteResponse> {
      return request<InviteResponse>(
        `/groups/${encodeURIComponent(groupId)}/invites/rotate`,
        {
          method: 'POST',
          idempotencyKey,
        },
      );
    },
  },

  join: {
    preview(token: string): Promise<InvitePreviewResponse> {
      return request<InvitePreviewResponse>(
        `/join/${encodeURIComponent(token)}`,
      );
    },
    join(token: string, payload: JoinGroupPayload): Promise<JoinGroupResponse> {
      return request<JoinGroupResponse>(`/join/${encodeURIComponent(token)}`, {
        method: 'POST',
        body: payload,
      });
    },
  },

  expenses: {
    list(groupId: string, params?: ListExpensesParams): Promise<{ expenses: Expense[] }> {
      return request<{ expenses: Expense[] }>(
        `/groups/${encodeURIComponent(groupId)}/expenses`,
        {
          query: params as Record<string, string | number | boolean | undefined>,
        },
      );
    },
    get(expenseId: string): Promise<Expense> {
      return request<Expense>(`/expenses/${encodeURIComponent(expenseId)}`);
    },
    create(
      groupId: string,
      payload: CreateExpensePayload,
      idempotencyKey?: string,
    ): Promise<Expense> {
      return request<Expense>(
        `/groups/${encodeURIComponent(groupId)}/expenses`,
        {
          method: 'POST',
          body: payload,
          idempotencyKey,
        },
      );
    },
    update(expenseId: string, payload: UpdateExpensePayload): Promise<Expense> {
      return request<Expense>(`/expenses/${encodeURIComponent(expenseId)}`, {
        method: 'PATCH',
        body: payload,
      });
    },
    delete(expenseId: string): Promise<void> {
      return request<void>(`/expenses/${encodeURIComponent(expenseId)}`, {
        method: 'DELETE',
      });
    },
    restore(expenseId: string): Promise<Expense> {
      return request<Expense>(`/expenses/${encodeURIComponent(expenseId)}/restore`, {
        method: 'POST',
      });
    },
    bulkUpdate(
      groupId: string,
      payload: BulkUpdateExpensesPayload,
    ): Promise<{ expenses: Expense[] }> {
      return request<{ expenses: Expense[] }>(
        `/groups/${encodeURIComponent(groupId)}/expenses/bulk`,
        {
          method: 'PATCH',
          body: payload,
        },
      );
    },
    bulkDelete(
      groupId: string,
      payload: BulkDeleteExpensesPayload,
    ): Promise<{ deleted_count: number }> {
      return request<{ deleted_count: number }>(
        `/groups/${encodeURIComponent(groupId)}/expenses/bulk`,
        {
          method: 'DELETE',
          body: payload,
        },
      );
    },
  },

  settlements: {
    list(groupId: string): Promise<{ settlements: Settlement[] }> {
      return request<{ settlements: Settlement[] }>(
        `/groups/${encodeURIComponent(groupId)}/settlements`,
      );
    },
    create(
      groupId: string,
      payload: CreateSettlementPayload,
      idempotencyKey?: string,
    ): Promise<Settlement> {
      return request<Settlement>(
        `/groups/${encodeURIComponent(groupId)}/settlements`,
        {
          method: 'POST',
          body: payload,
          idempotencyKey,
        },
      );
    },
    void(settlementId: string): Promise<Settlement> {
      return request<Settlement>(
        `/settlements/${encodeURIComponent(settlementId)}/void`,
        {
          method: 'POST',
        },
      );
    },
  },

  balances: {
    getGroup(groupId: string): Promise<GroupBalancesResponse> {
      return request<GroupBalancesResponse>(
        `/groups/${encodeURIComponent(groupId)}/balances`,
      );
    },
    search(params?: BalanceSearchParams): Promise<BalanceSearchResponse> {
      return request<BalanceSearchResponse>('/balances/search', {
        query: params as Record<string, string | number | boolean | undefined>,
      });
    },
    getDigest(groupId: string): Promise<GroupDigestResponse> {
      return request<GroupDigestResponse>(
        `/groups/${encodeURIComponent(groupId)}/digest`,
      );
    },
  },

  apiTokens: {
    list(): Promise<{ tokens: APIToken[] }> {
      return request<{ tokens: APIToken[] }>('/tokens');
    },
    create(payload: CreateAPITokenPayload): Promise<CreateAPITokenResponse> {
      return request<CreateAPITokenResponse>('/tokens', {
        method: 'POST',
        body: payload,
      });
    },
    revoke(tokenId: string): Promise<void> {
      return request<void>(`/tokens/${encodeURIComponent(tokenId)}`, {
        method: 'DELETE',
      });
    },
  },
};
