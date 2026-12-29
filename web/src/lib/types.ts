export type DefaultSplitType = 'equal' | 'exact' | 'percentage';
export type SplitType = DefaultSplitType | 'itemized';
export type SplitScope = 'all_group' | 'selected_members';
export type AllocationStatus = 'pending' | 'finalized';
export type ExtraChargeMode = 'proportional' | 'equal';
export type MemberAccessScope = 'group' | 'expense_only';
export type ResolveUnallocatedStrategy = 'none' | 'assign_to_member' | 'split_equally';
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
  created_at: string;
}

export interface AuthSessionResponse {
  user: User;
  csrf_token?: string;
}

export interface GroupMember {
  id: string;
  group_id: string;
  user_id: string | null;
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
  allocation_status?: AllocationStatus;
  subtotal_minor?: number;
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  extra_charge_mode?: ExtraChargeMode;
  item_count?: number;
  unallocated_item_count?: number;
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
  default_currency: string;
  member_count: number;
  unclaimed_members: GroupMember[];
  backfill_eligible_expense_count: number;
  already_member?: boolean;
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
}

export interface UpdateProfilePayload {
  name?: string;
  payment_method?: PaymentMethod;
  payment_handle?: string;
}

export interface CreateGroupPayload {
  name: string;
  default_currency: string;
  available_currencies?: string[];
  default_split_type?: DefaultSplitType;
  simplify_debts?: boolean;
  initial_members?: string[];
}

export interface UpdateGroupPayload {
  name?: string;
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

/* Itemized Expenses, Receipt Scanning & Collaborative Claiming */

export interface ReceiptDiscrepancy {
  code: string;
  severity: 'error' | 'warning' | string;
  field?: string;
  message: string;
  details?: Record<string, unknown>;
}

export interface ValidatedReceiptItem {
  description: string;
  quantity_milli: number;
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

export interface ItemAllocationResponse {
  id: string;
  item_id: string;
  quantity_milli: number;
  amount_minor: number;
  member_ids: string[];
  member_names: string[];
}

export interface ExpenseItemResponse {
  id: string;
  position: number;
  description: string;
  quantity_milli: number;
  unit_price_minor?: number | null;
  amount_minor: number;
  allocated_quantity_milli: number;
  remaining_quantity_milli: number;
  allocated_amount_minor: number;
  unallocated_amount_minor: number;
  allocations: ItemAllocationResponse[];
}

export interface ItemizedMemberShareResponse {
  member_id: string;
  member_name: string;
  subtotal_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  total_minor: number;
}

export interface ItemizedProgressResponse {
  total_items: number;
  unallocated_items: number;
  allocated_subtotal_minor: number;
  unallocated_subtotal_minor: number;
  unallocated_total_minor: number;
  is_complete: boolean;
}

export interface ItemizedDetailResponse {
  expense: Expense;
  allocation_status: AllocationStatus;
  extra_charge_mode: ExtraChargeMode;
  subtotal_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
  total_minor: number;
  items: ExpenseItemResponse[];
  member_shares: ItemizedMemberShareResponse[];
  progress: ItemizedProgressResponse;
  receipt_id?: string | null;
  receipt_image_url?: string;
  active_share_link_count: number;
}

export interface ExpenseShareLink {
  id: string;
  token: string;
  share_url: string;
  created_by: string;
  expires_at?: string | null;
  revoked_at?: string | null;
  created_at: string;
  active: boolean;
}

export interface ShareLinksListResponse {
  expense_id: string;
  share_links: ExpenseShareLink[];
}

export interface ClaimShareLinkInfo {
  id: string;
  expires_at?: string | null;
}

export interface ClaimParticipant {
  id: string;
  display_name: string;
  is_claimed: boolean;
  is_payer: boolean;
}

export interface ClaimUnclaimedMember {
  id: string;
  display_name: string;
}

export interface ClaimPayerPayment {
  payment_method: PaymentMethod;
  payment_handle: string;
}

export interface ClaimExpenseSummary {
  id: string;
  title: string;
  expense_date: string;
  paid_currency: string;
  settle_currency: string;
  settle_amount_minor: number;
  paid_by_member_id: string;
  paid_by_name: string;
  allocation_status: AllocationStatus;
  extra_charge_mode: ExtraChargeMode;
  subtotal_minor: number;
  tax_minor: number;
  tip_minor: number;
  fee_minor: number;
  discount_minor: number;
}

export interface ClaimViewResponse {
  share_link: ClaimShareLinkInfo;
  group_name: string;
  group_id?: string;
  expense: ClaimExpenseSummary;
  payer_payment?: ClaimPayerPayment | null;
  receipt_image_url?: string;
  items: ExpenseItemResponse[];
  member_shares: ItemizedMemberShareResponse[];
  progress: ItemizedProgressResponse;
  participants: ClaimParticipant[];
  unclaimed_members: ClaimUnclaimedMember[];
  authenticated: boolean;
  current_member_id?: string;
  is_full_group_member: boolean;
  can_finalize: boolean;
}

export interface ClaimIdentifyResponse {
  member: GroupMember;
  is_full_group_member: boolean;
}

export interface CreateReceiptFirstResponse {
  group: Group;
  created_group: boolean;
  expense: Expense;
  itemization: ItemizedDetailResponse;
  share_link?: ExpenseShareLink | null;
}

/* Itemized & Claim Request Payloads */

export interface ItemAllocationInput {
  quantity_milli: number;
  member_ids: string[];
}

export interface CreateItemPayload {
  description: string;
  quantity_milli: number;
  unit_price_minor?: number | null;
  amount_minor: number;
  allocations?: ItemAllocationInput[];
}

export interface UpdateItemPayload {
  description?: string;
  quantity_milli?: number;
  unit_price_minor?: number | null;
  clear_unit_price?: boolean;
  amount_minor?: number;
  position?: number;
}

export interface CreateReceiptFirstPayload {
  group_id?: string;
  group_name?: string;
  initial_members?: string[];
  title: string;
  expense_date?: string;
  currency?: string;
  paid_currency?: string;
  settle_currency?: string;
  paid_by_member_id?: string;
  receipt_id?: string | null;
  extra_charge_mode?: ExtraChargeMode;
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  items: CreateItemPayload[];
  finalize?: boolean;
  create_share_link?: boolean;
  share_link_expires_in_hours?: number | null;
}

export interface UpdateItemizationPayload {
  tax_minor?: number;
  tip_minor?: number;
  fee_minor?: number;
  discount_minor?: number;
  extra_charge_mode?: ExtraChargeMode;
  items?: CreateItemPayload[];
  receipt_id?: string | null;
}

export interface CreateAllocationPayload {
  quantity_milli: number;
  member_ids: string[];
}

export interface UpdateAllocationPayload {
  quantity_milli?: number;
  member_ids?: string[];
}

export interface FinalizeItemizedPayload {
  resolve_unallocated?: ResolveUnallocatedStrategy;
  fallback_member_id?: string;
  fallback_member_ids?: string[];
}

export interface ClaimIdentifyPayload {
  claim_member_id?: string;
  display_name?: string;
  payment_method?: PaymentMethod;
  payment_handle?: string;
}

export interface ClaimAllocationPayload {
  action?: 'toggle_self' | '';
  item_id: string;
  quantity_milli?: number;
  member_ids?: string[];
}

export interface ClaimUpdateAllocationPayload {
  action?: 'join' | 'leave' | '';
  quantity_milli?: number;
  member_ids?: string[];
}
