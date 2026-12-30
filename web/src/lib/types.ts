export type DefaultSplitType = 'equal' | 'exact' | 'percentage';
export type SplitType = DefaultSplitType | 'itemized';
export type SplitScope = 'all_group' | 'selected_members';
export type MemberAccessScope = 'group' | 'expense_only';
export type MemberRole = 'owner' | 'member';
export type SettlementMode = 'expense_split' | 'balance_total' | 'partial';
export type FxSource = 'manual' | 'auto' | null;
export type PaymentMethod = '' | 'etransfer' | 'venmo' | 'zelle' | 'cashapp' | 'cash';

export interface Money {
  amount_minor: number;
  currency: string;
  formatted?: string;
}

export interface User {
  id: string;
  name: string;
  email: string;
  payment_method: PaymentMethod;
  payment_handle: string;
  /** ISO 4217 code that prefills groups this user creates. */
  default_currency: string;
  created_at: string;
}

export interface AuthSessionResponse {
  user: User;
  csrf_token?: string;
}

export interface AuthProvidersResponse {
  google: boolean;
  password: boolean;
}

export interface GroupMember {
  id: string;
  group_id: string;
  user_id: string | null;
  /** Only sent by shared-expense responses, which omit `user_id` for viewers without access. */
  is_claimed?: boolean;
  display_name: string;
  role: MemberRole;
  access_scope?: MemberAccessScope;
  payment_method: PaymentMethod;
  payment_handle: string;
  joined_at: string;
  claimed_at: string | null;
}

export interface Group {
  id: string;
  name: string;
  emoji?: string;
  default_currency: string;
  available_currencies: string[];
  default_split_type: DefaultSplitType;
  simplify_debts: boolean;
  invite_token?: string;
  created_by: string;
  created_at: string;
  members?: GroupMember[];
  total_spend_by_currency?: Record<string, number>;
}

export interface ExpenseSplit {
  expense_id: string;
  member_id: string;
  share_minor: number;
  input_value_minor?: number | null;
  settled_minor: number;
  settled_at?: string | null;
  member_name?: string;
}

export interface Expense {
  id: string;
  group_id: string;
  title: string;
  paid_currency: string;
  paid_amount_minor: number;
  settle_currency: string;
  settle_amount_minor: number;
  fx_rate_micros?: number | null;
  fx_source?: FxSource;
  paid_by_member_id: string;
  split_type: SplitType;
  split_scope: SplitScope;
  subtotal_minor?: number;
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  item_count?: number;
  unclaimed_minor?: number;
  has_share_token?: boolean;
  receipt_id?: string | null;
  expense_date: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  deleted_at?: string | null;
  splits: ExpenseSplit[];
}

export interface SettlementSplitAllocation {
  settlement_id: string;
  expense_id: string;
  member_id: string;
  amount_minor: number;
}

export interface Settlement {
  id: string;
  group_id: string;
  from_member_id: string;
  to_member_id: string;
  currency: string;
  amount_minor: number;
  mode: SettlementMode;
  payment_method: Exclude<PaymentMethod, ''>;
  note?: string | null;
  created_by: string;
  created_at: string;
  voided_at?: string | null;
  allocations?: SettlementSplitAllocation[];
}

export type AuditAction =
  | 'created'
  | 'updated'
  | 'bulk_updated'
  | 'deleted'
  | 'restored'
  | 'backfilled'
  | 'split_settled'
  | 'settlement_voided';

export interface AuditStringDiff {
  from: string;
  to: string;
}

export interface AuditNumberDiff {
  from: number | null;
  to: number | null;
}

export interface AuditMoneyDiff {
  from_minor: number;
  from_currency: string;
  to_minor: number;
  to_currency: string;
}

export interface AuditMemberDiff {
  from_member_id: string;
  from_member_name: string;
  to_member_id: string;
  to_member_name: string;
}

export interface AuditSplitDiff {
  member_id: string;
  member_name: string;
  from_share_minor: number | null;
  to_share_minor: number | null;
  from_input_value?: number | null;
  to_input_value?: number | null;
}

export interface AuditSplitSnapshot {
  member_id: string;
  member_name: string;
  share_minor: number;
  input_value?: number | null;
}

export interface ExpenseAuditChanges {
  // created
  title?: string | AuditStringDiff;
  expense_date?: string | AuditStringDiff;
  paid_amount_minor?: number;
  paid_currency?: string;
  settle_amount_minor?: number;
  settle_currency?: string;
  paid_by_member_id?: string;
  paid_by_member_name?: string;
  split_type?: string | AuditStringDiff;
  split_scope?: string | AuditStringDiff;
  split_type_current?: string;
  participant_count?: number;
  splits?: AuditSplitSnapshot[] | AuditSplitDiff[];
  // updated / bulk_updated / FX
  is_fx?: boolean;
  fx_source?: string | AuditStringDiff;
  fx_rate_micros?: number | AuditNumberDiff;
  paid_amount?: AuditMoneyDiff;
  settle_amount?: AuditMoneyDiff;
  paid_by?: AuditMemberDiff;
  // deleted
  bulk?: boolean;
  // backfilled
  added_member_id?: string;
  added_member_name?: string;
  source?: 'invite_join' | 'placeholder_add' | string;
  // split_settled / settlement_voided
  settlement_id?: string;
  settlement_mode?: 'expense_split' | 'balance_total' | 'partial' | string;
  from_member_id?: string;
  from_member_name?: string;
  to_member_id?: string;
  to_member_name?: string;
  amount_minor?: number;
  settlement_total_minor?: number;
  currency?: string;
  payment_method?: string;
  note?: string;
  split_settled_before_minor?: number;
  split_settled_after_minor?: number;
  split_share_minor?: number;
  is_fully_settled?: boolean;
}

export interface ExpenseAuditEvent {
  seq: number;
  id: string;
  group_id: string;
  expense_id: string;
  actor_user_id: string | null;
  actor_member_id: string | null;
  actor_name: string;
  auth_method: 'session' | 'bearer' | string;
  action: AuditAction;
  changes: ExpenseAuditChanges;
  created_at: string;
}

export interface ExpenseHistoryResponse {
  expense_id: string;
  group_id: string;
  events: ExpenseAuditEvent[];
  total: number;
  limit: number;
  offset: number;
  has_more: boolean;
  next_before_seq: number | null;
}

export interface MemberBalance {
  member_id: string;
  display_name: string;
  currency: string;
  net_minor: number;
  formatted?: string;
}

export type UnifiedTransferMode = 'simplified' | 'direct';

export interface SuggestedTransfer {
  from_member_id: string;
  from_name?: string;
  to_member_id: string;
  to_name?: string;
  to_payment_method?: PaymentMethod;
  to_payment_handle?: string;
  currency: string;
  amount_minor: number;
  formatted?: string;
  mode?: UnifiedTransferMode;
}

export interface UnsettledSplitItem {
  expense_id: string;
  title: string;
  expense_date: string;
  currency: string;
  from_member_id: string;
  from_name: string;
  to_member_id: string;
  to_name: string;
  to_payment_method?: PaymentMethod;
  to_payment_handle?: string;
  share_minor: number;
  settled_minor: number;
  remaining_minor: number;
  formatted?: string;
}

export interface CurrencyBalances {
  currency: string;
  total_spend_minor: number;
  total_spend_formatted?: string;
  member_balances: MemberBalance[];
  transfers?: SuggestedTransfer[];
  simplified_transfers: SuggestedTransfer[];
  pairwise_transfers?: SuggestedTransfer[];
  direct_transfers?: SuggestedTransfer[];
  unsettled_splits?: UnsettledSplitItem[];
}

export interface UnifiedCurrencyNet {
  currency: string;
  net_minor: number;
  formatted: string;
  converted_minor?: number | null;
  converted_formatted?: string;
  rate_used?: string;
  rate_date?: string;
  is_estimated: boolean;
}

export interface UnifiedOwesItem {
  to_member_id: string;
  to_display_name: string;
  to_payment_method?: PaymentMethod;
  to_payment_handle?: string;
  currency: string;
  amount_minor: number;
  formatted: string;
  converted_minor?: number | null;
  converted_formatted?: string;
  mode: UnifiedTransferMode;
}

export interface UnifiedOwedByItem {
  from_member_id: string;
  from_display_name: string;
  currency: string;
  amount_minor: number;
  formatted: string;
  converted_minor?: number | null;
  converted_formatted?: string;
  mode: UnifiedTransferMode;
}

export interface UnifiedMemberSummary {
  member_id: string;
  display_name: string;
  user_id?: string | null;
  is_claimed: boolean;
  payment_method?: PaymentMethod;
  payment_handle?: string;
  net_minor: number;
  formatted: string;
  has_nonzero_balance: boolean;
  currency_nets: UnifiedCurrencyNet[];
  owes: UnifiedOwesItem[];
  owed_by: UnifiedOwedByItem[];
}

export interface FXRateApplied {
  base_currency: string;
  quote_currency: string;
  rate_date: string;
  effective_date: string;
  rate: string;
  source: string;
  is_stale: boolean;
}

export interface FXStatus {
  all_converted: boolean;
  has_stale_rates: boolean;
  missing_currencies: string[];
  rates_applied: FXRateApplied[];
}

export interface UnifiedBalancesSummary {
  default_currency: string;
  members: UnifiedMemberSummary[];
  fx_status: FXStatus;
}

export interface GroupBalancesResponse {
  group_id: string;
  simplify_debts: boolean;
  currencies: CurrencyBalances[];
  unified_summary?: UnifiedBalancesSummary;
}

export interface BalanceSearchItem {
  group_id: string;
  group_name: string;
  currency: string;
  from_member_id: string;
  from_name: string;
  to_member_id: string;
  to_name: string;
  amount_minor: number;
  formatted?: string;
  unsettled_expenses?: Array<{
    expense_id: string;
    title: string;
    expense_date: string;
    unsettled_minor: number;
    formatted?: string;
  }>;
}

export interface BalanceSearchResponse {
  items: BalanceSearchItem[];
}

export interface GroupDigestResponse {
  group_id: string;
  group_name: string;
  generated_at: string;
  balances: GroupBalancesResponse;
  oldest_unsettled_expenses: Expense[];
  recent_expenses: Expense[];
}

export interface InviteResponse {
  group_id: string;
  invite_token: string;
  invite_url: string;
  backfill_eligible_expense_count?: number;
}

export interface InvitePreviewResponse {
  group_id: string;
  group_name: string;
  emoji?: string;
  default_currency: string;
  member_count: number;
  unclaimed_members: GroupMember[];
  backfill_eligible_expense_count: number;
  already_member?: boolean;
  existing_guest_member_id?: string | null;
}

export interface JoinGroupPayload {
  claim_member_id?: string;
  display_name?: string;
  payment_method?: PaymentMethod;
  payment_handle?: string;
  add_to_historical_equal_expenses?: boolean;
}

export interface JoinGroupResponse {
  group: Group;
  member: GroupMember;
  backfilled_expense_count?: number;
}

export interface APIToken {
  id: string;
  name: string;
  scopes: string[];
  last_used_at: string | null;
  created_at: string;
  revoked_at: string | null;
}

export interface CreateAPITokenResponse {
  token: APIToken;
  plaintext_token: string;
}

/* Request Payloads */

export interface LoginPayload {
  email: string;
  password: string;
}

export interface RegisterPayload {
  name: string;
  email: string;
  password: string;
  payment_method?: PaymentMethod;
  payment_handle?: string;
  default_currency?: string;
}

export interface UpdateProfilePayload {
  name?: string;
  payment_method?: PaymentMethod;
  payment_handle?: string;
  default_currency?: string;
}

export interface CreateGroupPayload {
  name: string;
  emoji?: string;
  default_currency: string;
  available_currencies?: string[];
  default_split_type?: DefaultSplitType;
  simplify_debts?: boolean;
  initial_members?: string[];
}

export interface UpdateGroupPayload {
  name?: string;
  emoji?: string;
  default_currency?: string;
  available_currencies?: string[];
  default_split_type?: DefaultSplitType;
  simplify_debts?: boolean;
}

export interface AddMemberPayload {
  display_name: string;
  payment_method?: PaymentMethod;
  payment_handle?: string;
  backfill_historical?: boolean;
}

export interface AddMemberResponse extends GroupMember {
  backfilled_expense_count?: number;
}

export interface UpdateMemberPayload {
  display_name?: string;
  role?: MemberRole;
  payment_method?: PaymentMethod;
  payment_handle?: string;
}

export interface ExpenseSplitInput {
  member_id: string;
  share_minor?: number;
  input_value_minor?: number;
}

export interface CreateExpensePayload {
  title: string;
  paid_currency: string;
  paid_amount_minor: number;
  settle_currency?: string;
  settle_amount_minor?: number;
  fx_rate_micros?: number | null;
  fx_source?: FxSource;
  paid_by_member_id: string;
  split_type: SplitType;
  split_scope?: SplitScope;
  expense_date?: string;
  splits: ExpenseSplitInput[];
}

export interface UpdateExpensePayload {
  title?: string;
  paid_currency?: string;
  paid_amount_minor?: number;
  settle_currency?: string;
  settle_amount_minor?: number;
  fx_rate_micros?: number | null;
  fx_source?: FxSource;
  paid_by_member_id?: string;
  split_type?: SplitType;
  split_scope?: SplitScope;
  expense_date?: string;
  splits?: ExpenseSplitInput[];
}

export interface BulkUpdateExpensesPayload {
  expense_ids: string[];
  paid_currency?: string;
  settle_currency?: string;
  paid_by_member_id?: string;
  split_type?: SplitType;
  split_scope?: SplitScope;
}

export interface BulkDeleteExpensesPayload {
  expense_ids: string[];
}

export interface CreateSettlementPayload {
  mode: SettlementMode;
  expense_id?: string;
  from_member_id: string;
  to_member_id?: string;
  currency?: string;
  amount_minor?: number;
  payment_method: Exclude<PaymentMethod, ''>;
  note?: string;
}

export interface CreateAPITokenPayload {
  name: string;
  scopes: string[];
}

export interface ListExpensesParams {
  member_id?: string;
  currency?: string;
  settled?: 'all' | 'settled' | 'unsettled';
  q?: string;
  from_date?: string;
  to_date?: string;
  limit?: number;
  offset?: number;
}

export interface BalanceSearchParams {
  member?: string;
  group?: string;
  status?: 'unsettled' | 'all';
  currency?: string;
}

export interface APIErrorEnvelope {
  error: {
    code: string;
    message: string;
    details?: Record<string, unknown>;
  };
}

/* Itemized Expenses, Receipt Scanning & Shared Links (v2) */

export interface ReceiptDiscrepancy {
  code: string;
  severity: 'error' | 'warning' | string;
  field?: string;
  message: string;
  details?: Record<string, unknown>;
}

/**
 * Receipt line item returned by POST /api/v1/receipts/scan.
 * `internal/receipt` emits fixed-point `quantity_milli` (1000 = 1 unit); itemized
 * expense items convert this to a discrete integer `quantity` (>= 1).
 */
export interface ValidatedReceiptItem {
  description: string;
  quantity?: number;
  quantity_milli?: number;
  unit_price_minor?: number | null;
  amount_minor: number;
}

export interface ValidatedReceiptExtraction {
  provider: string;
  merchant: string;
  description: string;
  expense_date: string;
  currency: string;
  items: ValidatedReceiptItem[];
  extracted_subtotal_minor?: number | null;
  computed_subtotal_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  extracted_total_minor?: number | null;
  computed_total_minor: number;
  confidence: 'high' | 'medium' | 'low' | string;
  notes: string;
  discrepancies: ReceiptDiscrepancy[];
}

export interface ReceiptScanResponse {
  receipt_id: string;
  image_url: string;
  provider: string;
  extraction: ValidatedReceiptExtraction;
  discrepancies: ReceiptDiscrepancy[];
}

export interface ExpenseItemClaim {
  item_id: string;
  unit_index: number;
  member_id: string;
}

export interface ExpenseItem {
  id: string;
  expense_id: string;
  position: number;
  description: string;
  quantity: number;
  unit_price_minor?: number | null;
  amount_minor: number;
  created_at: string;
  updated_at: string;
  claims?: ExpenseItemClaim[];
}

export interface ItemizedMemberBreakdown {
  member_id: string;
  item_subtotal_minor: number;
  extras_minor: number;
  total_minor: number;
  settle_minor: number;
}

export interface ItemizedSummary {
  items_subtotal_minor: number;
  unclaimed_minor: number;
  unclaimed_with_extras_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  extras_net_minor: number;
  total_minor: number;
  settle_total_minor: number;
  members: ItemizedMemberBreakdown[];
  splits: ExpenseSplit[];
}

export interface ItemizedExpenseDetail {
  expense: Expense;
  items: ExpenseItem[];
  members: GroupMember[];
  summary: ItemizedSummary;
  has_receipt: boolean;
  receipt_id?: string | null;
  viewer_member_id?: string | null;
  can_assign_others: boolean;
}

export interface SharedExpenseResponse extends ItemizedExpenseDetail {
  group_id: string;
  group_name: string;
  authenticated: boolean;
  is_group_member: boolean;
  claimable_member_ids?: string[];
  viewer_payable_minor?: number | null;
  viewer_net_settled?: boolean;
  can_access_receipt?: boolean;
}

export interface ExpenseShareLinkResponse {
  share_token: string;
  share_path: string;
  share_url?: string;
}

export interface CreateReceiptFirstResponse {
  group: Group;
  members?: GroupMember[];
  created_group?: boolean;
  detail: ItemizedExpenseDetail;
  share_token?: string;
  share_path?: string;
  share_url?: string;
}

/* Itemized & Shared Expense Request Payloads (v2) */

export interface ExpenseItemInput {
  description: string;
  quantity?: number;
  unit_price_minor?: number | null;
  amount_minor: number;
  unit_claimants?: Record<number, string[]>;
  member_ids?: string[];
}

export interface CreateItemizedExpenseInput {
  title: string;
  paid_currency?: string;
  settle_currency?: string;
  fx_rate_micros?: number | null;
  fx_source?: FxSource;
  paid_amount_minor?: number | null;
  settle_amount_minor?: number | null;
  paid_by_member_id: string;
  expense_date?: string;
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  items: ExpenseItemInput[];
  receipt_id?: string | null;
}

export interface UpdateItemizedExpenseInput {
  title?: string;
  expense_date?: string;
  paid_by_member_id?: string;
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  items?: ExpenseItemInput[];
  receipt_id?: string | null;
}

export interface UpdateExpenseItemInput {
  description?: string;
  quantity?: number;
  unit_price_minor?: number | null;
  clear_unit_price?: boolean;
  amount_minor?: number;
  position?: number;
}

export interface SetItemClaimsInput {
  unit_index?: number | null;
  member_id?: string;
  on?: boolean;
  member_ids?: string[];
  all?: boolean;
}

export interface CreateReceiptFirstExpenseInput {
  group_id?: string;
  group_name?: string;
  initial_members?: string[];
  initial_member_names?: string[];
  title: string;
  expense_date?: string;
  currency?: string;
  paid_currency?: string;
  settle_currency?: string;
  paid_by_member_id?: string;
  receipt_id?: string | null;
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  items: ExpenseItemInput[];
  create_share_token?: boolean;
}

export interface JoinSharedExpenseInput {
  member_id?: string;
  display_name?: string;
}
