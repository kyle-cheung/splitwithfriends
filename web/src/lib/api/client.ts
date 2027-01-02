import type {
  APIErrorEnvelope,
  APIToken,
  AddMemberPayload,
  AddMemberResponse,
  AuthProvidersResponse,
  AuthSessionResponse,
  BalanceSearchParams,
  BalanceSearchResponse,
  BulkDeleteExpensesPayload,
  BulkUpdateExpensesPayload,
  CreateAPITokenPayload,
  CreateAPITokenResponse,
  CreateExpensePayload,
  CreateGroupPayload,
  CreateItemizedExpenseInput,
  CreateReceiptFirstExpenseInput,
  CreateReceiptFirstResponse,
  CreateReceiptHandoffResponse,
  CreateSettlementPayload,
  Expense,
  ExpenseHistoryResponse,
  BatchClaimInput,
  ExpenseItemInput,
  ExpenseShareLinkResponse,
  Group,
  GroupBalancesResponse,
  GroupDigestResponse,
  GroupMember,
  GroupSnapshotResponse,
  InvitePreviewResponse,
  InviteResponse,
  ItemizedExpenseDetail,
  JoinGroupPayload,
  JoinGroupResponse,
  JoinSharedExpenseInput,
  ListExpensesParams,
  LoginPayload,
  PendingSignup,
  PublicScanHandoffStatus,
  ReceiptHandoffSnapshot,
  ReceiptScanResponse,
  ReceiptUploadResponse,
  RegisterPayload,
  SetItemClaimsInput,
  Settlement,
  SharedExpenseResponse,
  SignupResponse,
  UpdateExpenseItemInput,
  UpdateExpensePayload,
  UpdateGroupPayload,
  UpdateItemizedExpenseInput,
  UpdateMemberPayload,
  UpdateProfilePayload,
} from '../types';
import { clearPendingSignup, writePendingSignup } from '../pendingSignup';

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

  const isFormData =
    typeof FormData !== 'undefined' && options.body instanceof FormData;

  if (options.body !== undefined && !isFormData) {
    headers['Content-Type'] = 'application/json';
  }

  if (MUTATING_METHODS.has(method) && csrfToken) {
    headers['X-CSRF-Token'] = csrfToken;
  }

  if (options.idempotencyKey) {
    headers['Idempotency-Key'] = options.idempotencyKey;
  }

  const fetchBody: BodyInit | undefined =
    options.body === undefined
      ? undefined
      : isFormData
        ? (options.body as FormData)
        : JSON.stringify(options.body);

  const response = await fetch(buildUrl(path, options.query), {
    method,
    credentials: 'same-origin',
    headers,
    body: fetchBody,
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

export function isPendingSignup(res: SignupResponse): res is PendingSignup {
  return 'verification_id' in res;
}

/** Stored on arrival, not when the code step shows: the code is already in someone's inbox. */
function capturePending(pending: PendingSignup): PendingSignup {
  writePendingSignup(pending);
  return pending;
}

/** Every signed-in response passes through here, so this also drops a signup left waiting for its code. */
function captureSession(session: AuthSessionResponse): AuthSessionResponse {
  clearPendingSignup();
  if (session?.csrf_token) {
    setCSRFToken(session.csrf_token);
  }
  return session;
}

export const api = {
  auth: {
    async providers(): Promise<AuthProvidersResponse> {
      return request<AuthProvidersResponse>('/auth/providers');
    },
    async me(): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/me');
      return captureSession(res);
    },
    async login(payload: LoginPayload): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/login', {
        method: 'POST',
        body: payload,
      });
      return captureSession(res);
    },
    async register(payload: RegisterPayload): Promise<SignupResponse> {
      const res = await request<SignupResponse>('/auth/signup', {
        method: 'POST',
        body: payload,
      });
      return isPendingSignup(res) ? capturePending(res) : captureSession(res);
    },
    async verifySignup(verificationId: string, code: string): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/signup/verify', {
        method: 'POST',
        body: { verification_id: verificationId, code },
      });
      return captureSession(res);
    },
    async resendSignupCode(verificationId: string): Promise<PendingSignup> {
      const res = await request<PendingSignup>('/auth/signup/resend', {
        method: 'POST',
        body: { verification_id: verificationId },
      });
      return capturePending(res);
    },
    async updateProfile(payload: UpdateProfilePayload): Promise<AuthSessionResponse> {
      const res = await request<AuthSessionResponse>('/auth/me', {
        method: 'PATCH',
        body: payload,
      });
      return captureSession(res);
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
    snapshot(groupId: string): Promise<GroupSnapshotResponse> {
      return request<GroupSnapshotResponse>(`/groups/${encodeURIComponent(groupId)}/snapshot`);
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
    setArchived(groupId: string, archived: boolean): Promise<Group> {
      return request<Group>(`/groups/${encodeURIComponent(groupId)}/archive`, {
        method: 'PUT',
        body: { archived },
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
    setReceipt(
      expenseId: string,
      receiptId: string,
      expectedReceiptId?: string,
    ): Promise<Expense> {
      const body: Record<string, string> = { receipt_id: receiptId };
      if (expectedReceiptId !== undefined) {
        body.expected_receipt_id = expectedReceiptId;
      }
      return request<Expense>(`/expenses/${encodeURIComponent(expenseId)}/receipt`, {
        method: 'PUT',
        body,
      });
    },
    deleteReceipt(expenseId: string, expectedReceiptId?: string): Promise<Expense> {
      const suffix =
        expectedReceiptId !== undefined
          ? `?expected_receipt_id=${encodeURIComponent(expectedReceiptId)}`
          : '';
      return request<Expense>(`/expenses/${encodeURIComponent(expenseId)}/receipt${suffix}`, {
        method: 'DELETE',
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
    history(
      groupId: string,
      expenseId: string,
      params?: { limit?: number; offset?: number; before_seq?: number },
      signal?: AbortSignal,
    ): Promise<ExpenseHistoryResponse> {
      return request<ExpenseHistoryResponse>(
        `/groups/${encodeURIComponent(groupId)}/expenses/${encodeURIComponent(expenseId)}/history`,
        {
          query: params as Record<string, string | number | boolean | undefined>,
          signal,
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

  receipts: {
    upload(file: File, signal?: AbortSignal): Promise<ReceiptUploadResponse> {
      const formData = new FormData();
      formData.append('image', file);
      return request<ReceiptUploadResponse>('/receipts', {
        method: 'POST',
        body: formData,
        signal,
      });
    },
    extract(
      receiptId: string,
      opts?: { group_id?: string; currency?: string; signal?: AbortSignal },
    ): Promise<ReceiptScanResponse> {
      const body: Record<string, string> = {};
      if (opts?.group_id !== undefined) {
        body.group_id = opts.group_id;
      }
      if (opts?.currency !== undefined) {
        body.currency = opts.currency;
      }
      return request<ReceiptScanResponse>(
        `/receipts/${encodeURIComponent(receiptId)}/extract`,
        {
          method: 'POST',
          body,
          signal: opts?.signal,
        },
      );
    },
    scan(
      file: File,
      opts?: { group_id?: string; currency?: string; signal?: AbortSignal },
    ): Promise<ReceiptScanResponse> {
      const formData = new FormData();
      formData.append('image', file);
      if (opts?.group_id) {
        formData.append('group_id', opts.group_id);
      }
      if (opts?.currency) {
        formData.append('currency', opts.currency);
      }
      return request<ReceiptScanResponse>('/receipts/scan', {
        method: 'POST',
        body: formData,
        signal: opts?.signal,
      });
    },
    getImageUrl(receiptId: string): string {
      return `${API_BASE}/receipts/${encodeURIComponent(receiptId)}/image`;
    },
    createExpense(
      input: CreateReceiptFirstExpenseInput,
      idempotencyKey?: string,
    ): Promise<CreateReceiptFirstResponse> {
      return request<CreateReceiptFirstResponse>('/receipts/create-expense', {
        method: 'POST',
        body: input,
        idempotencyKey,
      });
    },
    handoff: {
      create(): Promise<CreateReceiptHandoffResponse> {
        return request<CreateReceiptHandoffResponse>('/receipt-handoffs', {
          method: 'POST',
        });
      },
      get(id: string, signal?: AbortSignal): Promise<ReceiptHandoffSnapshot> {
        return request<ReceiptHandoffSnapshot>(
          `/receipt-handoffs/${encodeURIComponent(id)}`,
          { signal },
        );
      },
      async fetchFile(id: string, signal?: AbortSignal): Promise<File> {
        const res = await fetch(
          `${API_BASE}/receipt-handoffs/${encodeURIComponent(id)}/image`,
          {
            method: 'GET',
            credentials: 'same-origin',
            signal,
          },
        );
        if (!res.ok) {
          let code = 'HTTP_ERROR';
          let message = `Request failed with status ${res.status}`;
          try {
            const data = (await res.json()) as { error?: { code?: string; message?: string } };
            if (data?.error?.code) code = data.error.code;
            if (data?.error?.message) message = data.error.message;
          } catch {
            // Non-JSON error body
          }
          throw new APIError(res.status, code, message);
        }
        const blob = await res.blob();
        const type = blob.type || res.headers.get('Content-Type') || 'image/jpeg';
        const ext = type === 'image/png' ? 'png' : type === 'image/webp' ? 'webp' : 'jpg';
        return new File([blob], `phone-receipt-${Date.now()}.${ext}`, { type });
      },
      cancel(id: string): Promise<void> {
        return request<void>(`/receipt-handoffs/${encodeURIComponent(id)}`, {
          method: 'DELETE',
        });
      },
      publicStatus(token: string, signal?: AbortSignal): Promise<PublicScanHandoffStatus> {
        return request<PublicScanHandoffStatus>(
          `/scan-handoff/${encodeURIComponent(token)}`,
          { signal },
        );
      },
      publicUpload(
        token: string,
        file: File,
        signal?: AbortSignal,
      ): Promise<{ status: string }> {
        const formData = new FormData();
        formData.append('image', file);
        return request<{ status: string }>(
          `/scan-handoff/${encodeURIComponent(token)}/upload`,
          {
            method: 'POST',
            body: formData,
            signal,
          },
        );
      },
    },
  },

  itemized: {
    create(
      groupId: string,
      input: CreateItemizedExpenseInput,
      idempotencyKey?: string,
    ): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/groups/${encodeURIComponent(groupId)}/expenses/itemized`,
        {
          method: 'POST',
          body: input,
          idempotencyKey,
        },
      );
    },
    get(expenseId: string): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/itemized`,
      );
    },
    update(
      expenseId: string,
      input: UpdateItemizedExpenseInput,
    ): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/itemized`,
        {
          method: 'PATCH',
          body: input,
        },
      );
    },
    addItem(
      expenseId: string,
      input: ExpenseItemInput & { position?: number },
      idempotencyKey?: string,
    ): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/items`,
        {
          method: 'POST',
          body: input,
          idempotencyKey,
        },
      );
    },
    updateItem(
      expenseId: string,
      itemId: string,
      input: UpdateExpenseItemInput,
    ): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/items/${encodeURIComponent(itemId)}`,
        {
          method: 'PATCH',
          body: input,
        },
      );
    },
    deleteItem(expenseId: string, itemId: string): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/items/${encodeURIComponent(itemId)}`,
        {
          method: 'DELETE',
        },
      );
    },
    batchClaims(expenseId: string, items: BatchClaimInput[]): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/claims`,
        { method: 'PUT', body: { items } },
      );
    },
    setClaims(
      expenseId: string,
      itemId: string,
      input: SetItemClaimsInput,
    ): Promise<ItemizedExpenseDetail> {
      return request<ItemizedExpenseDetail>(
        `/expenses/${encodeURIComponent(expenseId)}/items/${encodeURIComponent(itemId)}/claims`,
        {
          method: 'PUT',
          body: input,
        },
      );
    },
    getOrCreateShareLink(
      expenseId: string,
      opts?: { reset?: boolean },
    ): Promise<ExpenseShareLinkResponse> {
      const reset = Boolean(opts?.reset);
      return request<ExpenseShareLinkResponse>(
        `/expenses/${encodeURIComponent(expenseId)}/share-link`,
        {
          method: 'POST',
          query: reset ? { reset: '1' } : undefined,
          body: reset ? { reset: true } : {},
        },
      );
    },
  },

  shared: {
    get(token: string): Promise<SharedExpenseResponse> {
      return request<SharedExpenseResponse>(
        `/shared/${encodeURIComponent(token)}`,
      );
    },
    join(
      token: string,
      input: JoinSharedExpenseInput,
    ): Promise<SharedExpenseResponse> {
      return request<SharedExpenseResponse>(
        `/shared/${encodeURIComponent(token)}/join`,
        {
          method: 'POST',
          body: input,
        },
      );
    },
  },
};

/* Direct named exports for itemized, receipt, and shared-expense endpoints */

export function uploadReceipt(
  file: File,
  signal?: AbortSignal,
): Promise<ReceiptUploadResponse> {
  return api.receipts.upload(file, signal);
}

export function extractReceipt(
  receiptId: string,
  opts?: { group_id?: string; currency?: string; signal?: AbortSignal },
): Promise<ReceiptScanResponse> {
  return api.receipts.extract(receiptId, opts);
}

export function scanReceipt(
  file: File,
  opts?: { group_id?: string; currency?: string; signal?: AbortSignal },
): Promise<ReceiptScanResponse> {
  return api.receipts.scan(file, opts);
}

export function getReceiptImageUrl(receiptId: string): string {
  return api.receipts.getImageUrl(receiptId);
}

export function createReceiptFirstExpense(
  input: CreateReceiptFirstExpenseInput,
  idempotencyKey?: string,
): Promise<CreateReceiptFirstResponse> {
  return api.receipts.createExpense(input, idempotencyKey);
}

export function createItemizedExpense(
  groupId: string,
  input: CreateItemizedExpenseInput,
  idempotencyKey?: string,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.create(groupId, input, idempotencyKey);
}

export function getItemizedExpense(
  expenseId: string,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.get(expenseId);
}

export function updateItemizedExpense(
  expenseId: string,
  input: UpdateItemizedExpenseInput,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.update(expenseId, input);
}

export function addExpenseItem(
  expenseId: string,
  input: ExpenseItemInput,
  idempotencyKey?: string,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.addItem(expenseId, input, idempotencyKey);
}

export function updateExpenseItem(
  expenseId: string,
  itemId: string,
  input: UpdateExpenseItemInput,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.updateItem(expenseId, itemId, input);
}

export function deleteExpenseItem(
  expenseId: string,
  itemId: string,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.deleteItem(expenseId, itemId);
}

export function setItemClaims(
  expenseId: string,
  itemId: string,
  input: SetItemClaimsInput,
): Promise<ItemizedExpenseDetail> {
  return api.itemized.setClaims(expenseId, itemId, input);
}

export function getOrCreateExpenseShareLink(
  expenseId: string,
  opts?: { reset?: boolean },
): Promise<ExpenseShareLinkResponse> {
  return api.itemized.getOrCreateShareLink(expenseId, opts);
}

export function getSharedExpense(token: string): Promise<SharedExpenseResponse> {
  return api.shared.get(token);
}

/**
 * `currency` becomes the default currency if this Google sign-in creates a new account
 * (existing accounts keep theirs).
 */
export function getGoogleAuthStartUrl(nextPath?: string, currency?: string): string {
  const safeNext =
    nextPath && nextPath.startsWith('/') && !nextPath.startsWith('//')
      ? nextPath
      : '/';
  const params = new URLSearchParams();
  if (safeNext !== '/') params.set('next', safeNext);
  if (currency) params.set('currency', currency);
  const query = params.toString();
  return `${API_BASE}/auth/google/start${query ? `?${query}` : ''}`;
}

export function joinSharedExpense(
  token: string,
  input: JoinSharedExpenseInput,
): Promise<SharedExpenseResponse> {
  return api.shared.join(token, input);
}
