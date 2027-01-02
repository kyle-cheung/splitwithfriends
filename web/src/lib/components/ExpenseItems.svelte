<script lang="ts">
  import { tick } from 'svelte';
  import ClaimSaveBar from './ClaimSaveBar.svelte';
  import Icon from './Icon.svelte';
  import ItemRoundsGrid, { type RoundsMember } from './ItemRoundsGrid.svelte';
  import ReceiptLightbox from './ReceiptLightbox.svelte';
  import ReceiptSlot from './ReceiptSlot.svelte';
  import { APIError, api } from '../api/client';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
    amountPlaceholder,
  } from '../currency';
  import {
    areAllMembersOnAllUnits,
    areAllMembersOnUnit,
    compileItemized,
    formatReceiptQuantity,
    getLastClaimedUnit,
    getMemberUnitCount,
    getNextWalkUnit,
    getSingleExcludedMember,
    getUnitAmounts,
    getUnitClaimants,
    MAX_ITEM_QUANTITY,
  } from '../itemized';
  import {
    buildMemberBadgeMap,
    FALLBACK_MEMBER_BADGE,
    type MemberBadge,
  } from '../memberBadges';
  import { usesHistory } from '../overlays/popover';
  import { useOverlay } from '../overlays/stack.svelte';
  import { mobileViewport } from '../overlays/viewport';
  import type { EditState } from '../editState';
  import { remainingShareMinor } from '../payments';
  import { inertWhileClosing, reveal } from '../reveal';
  import type {
    BatchClaimInput,
    ExpenseItem,
    ExpenseItemClaim,
    ExpenseItemInput,
    ExpenseSplit,
    GroupMember,
    ItemizedExpenseDetail,
    ItemizedMemberBreakdown,
    ItemizedSummary,
    UpdateExpenseItemInput,
  } from '../types';
  import { focusInView } from '../focusInView';
  import { canShare, shareLink } from '../share';
  import { shareWidth } from '../shareWidth';
  import { appState } from '../stores/app.svelte';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;

  function firstName(name: string): string {
    const trimmed = name.trim();
    if (!trimmed) return '?';
    return trimmed.split(/\s+/)[0];
  }

  const MONTHS_SHORT = [
    'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
    'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec',
  ];

  function formatExpenseDate(isoDate: string): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})/.exec((isoDate || '').trim());
    if (!m) return isoDate || '';
    const year = Number(m[1]);
    const month = Number(m[2]);
    const day = Number(m[3]);
    if (month < 1 || month > 12 || day < 1 || day > 31) return isoDate;
    const nowYear = new Date().getFullYear();
    const base = `${MONTHS_SHORT[month - 1]} ${day}`;
    return year !== nowYear ? `${base}, ${year}` : base;
  }

  interface PickerState {
    itemId: string;
    unitIndex: number | null;
    anchorEl: HTMLElement;
  }

  interface ScopeAvatarEntry {
    member: GroupMember;
    initials: string;
    style: string;
    state: 'on' | 'part' | 'off';
    count: number;
    scopeQty: number;
    title: string;
  }

  interface SharedStripEntry {
    member: GroupMember;
    initials: string;
    style: string;
    count: number;
    isViewer: boolean;
  }

  interface ScopeViewModel {
    scopeQty: number;
    label: string;
    allOn: boolean;
    pickerOpen: boolean;
    singleExcluded: {
      member: GroupMember;
      initials: string;
      firstName: string;
      style: string;
    } | null;
    allMemberEntries: ScopeAvatarEntry[];
    shownClaimedEntries: ScopeAvatarEntry[];
    extraClaimedCount: number;
    claimedCount: number;
  }

  interface ItemRowViewModel {
    item: ExpenseItem;
    qty: number;
    qtyLabel: string;
    isMulti: boolean;
    isExpanded: boolean;
    unclaimedUnits: number;
    isEditing: boolean;
    formattedAmount: string;
    subtext: string;
    /** One unit's price, with ≈ when the total doesn't divide evenly. Multi-quantity items only. */
    unitLabel: string;
    scope: ScopeViewModel;
    selfState: 'on' | 'part' | 'off';
  }

  interface PersonRowViewModel {
    member: GroupMember;
    initials: string;
    style: string;
    isYou: boolean;
    formattedShare: string;
    isZero: boolean;
    subtext: string;
    payState: 'payer' | 'paid' | 'payable' | 'none';
    remainingMinor: number;
  }

  interface PickerRowViewModel {
    member: GroupMember;
    initials: string;
    style: string;
    state: 'on' | 'part' | 'off';
    count: number;
    scopeQty: number;
  }

  type ClaimEdit = { unitIndex: number | null } & (
    | { memberId: string; on: boolean }
    | { memberIds: string[]; all?: boolean }
  );

  interface Props {
    detail: ItemizedExpenseDetail;
    currentMemberId?: string | null;
    canAssignOthers: boolean;
    canSelfClaim?: boolean;
    variant?: 'inspector' | 'sheet';
    hideHeader?: boolean;
    /**
     * On a link page's receipt slip: calm rows (circles only once someone can claim), quiet tax and breakdown, and
     * no save bar: the page shows Save and Discard itself through `saveClaims()` and `discardClaims()`.
     */
    paper?: boolean;
    onToggleClaim?: (
      itemId: string,
      memberId: string,
      on: boolean,
      unitIndex?: number | null,
    ) => Promise<void>;
    onSetClaims?: (
      itemId: string,
      memberIds: string[],
      unitIndex?: number | null,
      opts?: { all?: boolean },
    ) => Promise<void>;
    onBatchSaveClaims?: (items: BatchClaimInput[]) => Promise<boolean>;
    onAddItem?: (input: ExpenseItemInput) => Promise<void>;
    onUpdateItem?: (itemId: string, input: UpdateExpenseItemInput) => Promise<void>;
    onDeleteItem?: (itemId: string) => Promise<void>;
    onUpdateCharges?: (input: {
      tax_minor: number;
      tip_minor: number;
      fee_minor: number;
      discount_minor: number;
    }) => Promise<void>;
    onCopyLink?: () => Promise<boolean>;
    onResetLink?: () => Promise<boolean | void>;
    /** Returns the share link; enables the native Share button. */
    onGetShareLink?: () => Promise<string>;
    onAddPerson?: (displayName: string) => Promise<void>;
    onDeleteExpense?: () => Promise<void>;
    onSettleMember?: (memberId: string, amountMinor: number) => void;
    onNeedIdentity?: () => void;
    canEditReceipt?: boolean;
    receiptBusy?: boolean;
    onReceiptSlotClick?: () => void;
  }

  let {
    detail,
    currentMemberId = null,
    canAssignOthers,
    canSelfClaim = false,
    variant = 'inspector',
    hideHeader = false,
    paper = false,
    onToggleClaim,
    onSetClaims,
    onBatchSaveClaims,
    onAddItem,
    onUpdateItem,
    onDeleteItem,
    onUpdateCharges,
    onCopyLink,
    onResetLink,
    onGetShareLink,
    onAddPerson,
    onDeleteExpense,
    onSettleMember,
    onNeedIdentity,
    canEditReceipt = false,
    receiptBusy = false,
    onReceiptSlotClick,
  }: Props = $props();

  // Derived currencies & summary helpers
  let paidCurrency = $derived(
    detail.expense.paid_currency || detail.expense.settle_currency || 'USD',
  );
  let settleCurrency = $derived(
    detail.expense.settle_currency || paidCurrency,
  );
  let isForeignFx = $derived(
    paidCurrency.trim().toUpperCase() !== settleCurrency.trim().toUpperCase(),
  );
  let paidCurrencyInfo = $derived(getCurrencyInfo(paidCurrency));
  let currencySymbol = $derived(paidCurrencyInfo.symbol.trim());
  let moneyPlaceholder = $derived(amountPlaceholder(paidCurrencyInfo.code));
  let moneyInputMode = $derived<'numeric' | 'decimal'>(
    paidCurrencyInfo.decimals === 0 ? 'numeric' : 'decimal',
  );

  let members = $derived(detail.members ?? []);
  let allMemberIds = $derived(members.map((m) => m.id));
  let memberById = $derived(new Map(members.map((m) => [m.id, m])));
  let badgeMap = $derived(buildMemberBadgeMap(members));
  let payer = $derived(memberById.get(detail.expense.paid_by_member_id) ?? null);
  let stagedClaims = $state.raw(new Map<string, ClaimEdit[]>());
  let savingClaims = $state(false);

  // Both the inspector and shared receipts can have unsaved assignments.
  $effect(() => {
    if (!stagedClaims.size) return;
    const warnBeforeLeaving = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = true;
    };
    window.addEventListener('beforeunload', warnBeforeLeaving);
    return () => window.removeEventListener('beforeunload', warnBeforeLeaving);
  });

  let claimPreview = $derived(
    detail.items.map((item) => {
      const edits = stagedClaims.get(item.id);
      return edits ? applyClaimEdits(item, edits) : { item, changed: false };
    }),
  );
  let displayedSummary = $derived(
    stagedClaims.size > 0
      ? compileItemized({
          expense_id: detail.expense.id,
          paid_by_member_id: detail.expense.paid_by_member_id,
          items: claimPreview.map(({ item }) => item),
          tax_minor: detail.summary.tax_minor,
          tip_minor: detail.summary.tip_minor,
          fee_minor: detail.summary.fee_minor,
          discount_minor: detail.summary.discount_minor,
          settle_amount_minor: detail.summary.settle_total_minor,
        })
      : detail.summary,
  );

  function getMemberBadge(memberId: string | undefined | null): MemberBadge {
    if (!memberId) return FALLBACK_MEMBER_BADGE;
    return badgeMap.get(memberId) ?? FALLBACK_MEMBER_BADGE;
  }

  let breakdownByMember = $derived.by(() => {
    const map = new Map<string, ItemizedMemberBreakdown>();
    for (const row of displayedSummary.members ?? []) {
      map.set(row.member_id, row);
    }
    return map;
  });

  let splitByMember = $derived.by(() => {
    const map = new Map<string, ExpenseSplit>();
    for (const sp of detail.expense.splits ?? []) {
      map.set(sp.member_id, sp);
    }
    if (stagedClaims.size > 0) {
      return new Map(displayedSummary.splits.map((sp) => [
        sp.member_id,
        { ...sp, paid_minor: map.get(sp.member_id)?.paid_minor ?? 0 },
      ]));
    }
    for (const sp of displayedSummary.splits ?? []) {
      if (!map.has(sp.member_id)) {
        map.set(sp.member_id, sp);
      }
    }
    return map;
  });

  /** Opening a bill link joins its group, so the share controls say so. */
  let shareGroupName = $derived(appState.activeGroup?.name ?? '');

  let showOverflowMenu = $derived(
    canAssignOthers && Boolean(onResetLink || onAddPerson || onDeleteExpense),
  );

  // Local UI state
  let copiedLink = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let menuOpen = $state(false);
  let menuEl = $state<HTMLDivElement | null>(null);
  let menuTriggerEl = $state<HTMLButtonElement | null>(null);
  let addingPerson = $state(false);
  let newPersonName = $state('');
  let newPersonInputEl = $state<HTMLInputElement | null>(null);
  let submittingPerson = $state(false);
  let resettingLink = $state(false);
  let confirmDeleteExpense = $state(false);
  let deletingExpense = $state(false);

  let expandedItemIds = $state<Record<string, boolean>>({});
  let picker = $state<PickerState | null>(null);
  let pickerEl = $state<HTMLDivElement | null>(null);
  let pickerStyle = $state('');
  let pickerPlacedAbove = $state(false);

  // Inline add-person on an item strip (small groups) and inside the person picker.
  let inlineAddItemId = $state<string | null>(null);
  let inlineAddName = $state('');
  let inlineAddEl = $state<HTMLInputElement | null>(null);
  let pickerAddOpen = $state(false);
  let pickerAddName = $state('');
  let pickerAddEl = $state<HTMLInputElement | null>(null);

  // Breakdown hover cross-highlighting (desktop fine pointer only).
  let hoveredMemberId = $state<string | null>(null);

  // Add-person drafts living inside expanded rounds grids, per item.
  let gridAddStates = $state<Record<string, 'clean' | 'dirty' | 'saving'>>({});
  // Stable per-item callbacks: the grid's draft effect re-runs when callback identity
  // changes, so an inline arrow would loop (assign -> render -> new arrow -> effect).
  const gridAddHandlers = new Map<
    string,
    (state: 'clean' | 'dirty' | 'saving') => void
  >();
  function gridAddHandler(
    itemId: string,
  ): (state: 'clean' | 'dirty' | 'saving') => void {
    const existing = gridAddHandlers.get(itemId);
    if (existing) return existing;
    const handler = (state: 'clean' | 'dirty' | 'saving') => {
      if (gridAddStates[itemId] !== state) {
        gridAddStates = { ...gridAddStates, [itemId]: state };
      }
    };
    gridAddHandlers.set(itemId, handler);
    return handler;
  }

  let addingItem = $state(false);
  let addDesc = $state('');
  let addQty = $state('1');
  let addAmount = $state('');
  let addDescEl = $state<HTMLInputElement | null>(null);
  let submittingAddItem = $state(false);

  let confirmingRemoval = $state<string | null>(null);
  let editingItemId = $state<string | null>(null);
  let editDesc = $state('');
  let editQty = $state('1');
  let editAmount = $state('');
  let editDescEl = $state<HTMLInputElement | null>(null);
  let submittingEditItem = $state(false);

  let extrasOpen = $state(false);
  let draftTax = $state('');
  let draftTip = $state('');
  let draftFee = $state('');
  let draftDiscount = $state('');
  let savingCharges = $state(false);
  let taxInputEl = $state<HTMLInputElement | null>(null);

  let receiptLightboxOpen = $state(false);
  const menuOverlay = useOverlay(() => ({
    open: menuOpen && showOverflowMenu,
    onClose: closeMenu,
    back: usesHistory(rootEl),
    dirty: mobileViewport.current && addingPerson && newPersonName.trim() !== '',
    busy: submittingPerson || resettingLink || deletingExpense,
  }));
  // The picker is portaled, so ask the component root whether it may touch browser history (the landing phone may not).
  useOverlay(() => ({
    open: picker !== null && pickerTarget !== null,
    onClose: () => (picker = null),
    back: usesHistory(rootEl),
  }));
  let peopleOpen = $state(false);
  let isNarrowViewport = $state(
    typeof window !== 'undefined' ? window.innerWidth < 640 : false,
  );

  export function openReceipt(): void {
    if (detail.has_receipt && detail.receipt_id) {
      receiptLightboxOpen = true;
    }
  }

  /** Whether an item or the charges are half-edited here, or on their way to the server. */
  export function editState(): EditState {
    const gridStates = Object.values(gridAddStates);
    if (
      submittingAddItem ||
      submittingEditItem ||
      submittingPerson ||
      savingCharges ||
      savingClaims ||
      gridStates.includes('saving')
    ) {
      return 'saving';
    }
    const adding = addingItem && (addDesc.trim() !== '' || addAmount.trim() !== '' || addQty.trim() !== '1');
    const chargesChanged = extrasOpen && canAssignOthers && Boolean(onUpdateCharges) && chargesDirty;
    const inlineAddDirty =
      (inlineAddItemId !== null && inlineAddName.trim() !== '') ||
      (pickerAddOpen && pickerAddName.trim() !== '');
    return adding || chargesChanged || inlineAddDirty || gridStates.includes('dirty') || itemEditDirty || claimCount() > 0
      ? 'dirty'
      : 'clean';
  }

  /** The summary with unsaved claims applied, so a page can show someone's share before they save. */
  export function previewSummary(): ItemizedSummary {
    return displayedSummary;
  }

  export function claimCount(): number {
    return stagedClaims.size;
  }

  function hasStagedClaims(itemId: string): boolean {
    return stagedClaims.has(itemId);
  }

  export function discardClaims(): void {
    if (savingClaims) return;
    stagedClaims = new Map();
    errorNotice = null;
  }

  export async function saveClaims(): Promise<void> {
    if (!onBatchSaveClaims || !claimCount() || editState() === 'saving' || pendingCount > 0) return;
    for (const [itemId, edits] of stagedClaims) {
      const item = detail.items.find((item) => item.id === itemId);
      if (!item || edits.some(({ unitIndex }) => unitIndex !== null && unitIndex > item.quantity)) {
        errorNotice = { message: 'An item changed while you were assigning it. Discard your changes and try again.' };
        return;
      }
    }

    const updates = claimPreview.flatMap(({ item, changed }) => {
      if (!changed) return [];
      return (stagedClaims.get(item.id) ?? []).map<BatchClaimInput>((edit) => {
        const scope = { item_id: item.id, unit_index: edit.unitIndex };
        if ('memberId' in edit) return { ...scope, member_id: edit.memberId, on: edit.on };
        if (edit.all) return { ...scope, all: true };
        return { ...scope, member_ids: edit.memberIds };
      });
    });
    if (updates.length === 0) {
      discardClaims();
      return;
    }

    const draft = stagedClaims;
    savingClaims = true;
    try {
      const saved = await runMutation(() => onBatchSaveClaims(updates), 'Could not save item claims.');
      if (saved && stagedClaims === draft) stagedClaims = new Map();
    } finally {
      savingClaims = false;
    }
  }

  let rootEl = $state<HTMLDivElement | null>(null);
  let pendingCount = $state(0);
  let errorNotice = $state<{ message: string; code?: string } | null>(null);
  let lastExpenseId = $state('');

  $effect(() => {
    const handleViewportResize = () => {
      isNarrowViewport = window.innerWidth < 640;
    };
    handleViewportResize();
    window.addEventListener('resize', handleViewportResize, { passive: true });
    return () => window.removeEventListener('resize', handleViewportResize);
  });

  // Switching expense closes what was open at once: only a tap opens or closes with motion.
  let skipMotion = $state(false);

  // Reset transient UI when switching to a different expense
  $effect(() => {
    const id = detail.expense.id;
    if (id !== lastExpenseId) {
      lastExpenseId = id;
      skipMotion = true;
      requestAnimationFrame(() => {
        skipMotion = false;
      });
      stagedClaims = new Map();
      picker = null;
      pickerAddOpen = false;
      pickerAddName = '';
      inlineAddItemId = null;
      inlineAddName = '';
      gridAddStates = {};
      gridAddHandlers.clear();
      hoveredMemberId = null;
      menuOpen = false;
      addingPerson = false;
      confirmDeleteExpense = false;
      addingItem = false;
      editingItemId = null;
      confirmingRemoval = null;
      extrasOpen = false;
      peopleOpen = false;
      expandedItemIds = {};
      errorNotice = null;
      receiptLightboxOpen = false;
    }
  });

  // Close picker if target item was removed
  $effect(() => {
    if (picker && !detail.items.some((i) => i.id === picker?.itemId)) {
      picker = null;
    }
  });

  // The picker's inline add-person lives inside the picker; it dies with it.
  $effect(() => {
    if (!picker && pickerAddOpen) {
      pickerAddOpen = false;
      pickerAddName = '';
    }
  });

  // Growing past five swaps the strip to the picker, which has no inline tail.
  $effect(() => {
    if (inlineAddItemId !== null && members.length > 5) {
      inlineAddItemId = null;
      inlineAddName = '';
    }
  });

  // A refreshed detail can delete an item or shrink its quantity under staged edits.
  // Drop ops for gone items and out-of-range units, and prune items whose remaining
  // edits now net to zero, so stale claims never block unrelated items on Save.
  $effect(() => {
    if (savingClaims || stagedClaims.size === 0) return;
    const next = new Map<string, ClaimEdit[]>();
    let changed = false;
    for (const [itemId, edits] of stagedClaims) {
      const item = detail.items.find((candidate) => candidate.id === itemId);
      if (!item) {
        changed = true;
        continue;
      }
      const qty = normalizeQty(item);
      const kept = edits.filter(
        (edit) => edit.unitIndex === null || edit.unitIndex <= qty,
      );
      if (kept.length !== edits.length) changed = true;
      if (kept.length === 0) continue;
      if (!applyClaimEdits(item, kept).changed) {
        changed = true;
        continue;
      }
      next.set(itemId, kept);
    }
    if (changed) stagedClaims = next;
  });

  // Cleanup timers on destroy
  $effect(() => {
    return () => {
      if (copyTimer) clearTimeout(copyTimer);
    };
  });

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function showError(err: unknown, fallback = 'Could not save change.'): void {
    if (err instanceof APIError) {
      errorNotice = {
        code: err.code !== 'HTTP_ERROR' ? err.code : undefined,
        message: err.message || fallback,
      };
      return;
    }
    if (err instanceof Error && err.message) {
      errorNotice = { message: err.message };
      return;
    }
    errorNotice = { message: fallback };
  }

  async function runMutation<T>(
    fn: () => Promise<T>,
    fallbackError = 'Could not update expense.',
  ): Promise<T | undefined> {
    errorNotice = null;
    pendingCount += 1;
    try {
      return await fn();
    } catch (err) {
      showError(err, fallbackError);
      return undefined;
    } finally {
      pendingCount = Math.max(0, pendingCount - 1);
    }
  }

  // Picker positioning
  function updatePickerPosition(): void {
    if (!picker) return;
    if (isNarrowViewport) {
      pickerStyle = '';
      pickerPlacedAbove = false;
      return;
    }
    if (!picker.anchorEl.isConnected) return;
    const rect = picker.anchorEl.getBoundingClientRect();
    const margin = 8;
    const gap = 6;
    const width = pickerEl?.offsetWidth ?? 252;
    const height = pickerEl?.offsetHeight ?? 280;

    const spaceBelow = window.innerHeight - rect.bottom - margin - gap;
    const spaceAbove = rect.top - margin - gap;
    const flip = spaceBelow < height && spaceAbove > spaceBelow;
    pickerPlacedAbove = flip;

    let left = rect.left;
    if (left + width > window.innerWidth - margin) {
      left = Math.max(margin, rect.right - width);
    }
    left = Math.max(margin, Math.min(left, window.innerWidth - width - margin));

    const maxH = Math.max(160, Math.min(320, flip ? spaceAbove : spaceBelow));
    if (flip) {
      const bottom = window.innerHeight - rect.top + gap;
      pickerStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;max-height:${Math.round(maxH)}px;`;
    } else {
      const top = rect.bottom + gap;
      pickerStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;max-height:${Math.round(maxH)}px;`;
    }
  }

  $effect(() => {
    if (!picker) return;
    tick().then(() => updatePickerPosition());

    const handleReposition = () => updatePickerPosition();
    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (pickerEl?.contains(target)) return;
      if (picker?.anchorEl.contains(target)) return;
      picker = null;
    };

    window.addEventListener('resize', handleReposition);
    window.addEventListener('scroll', handleReposition, true);
    window.addEventListener('pointerdown', handlePointerDown, true);
    return () => {
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
      window.removeEventListener('pointerdown', handlePointerDown, true);
    };
  });

  // Overflow menu outside click. As a sheet it has a backdrop, which asks before dropping a typed name.
  $effect(() => {
    if (!menuOpen || isNarrowViewport) return;
    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (menuEl?.contains(target)) return;
      if (menuTriggerEl?.contains(target)) return;
      closeMenu();
    };
    window.addEventListener('pointerdown', handlePointerDown, true);
    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
    };
  });

  $effect(() => {
    if (!confirmingRemoval) return;
    const cancelOutside = (e: Event) => {
      if (!(e.target instanceof Element && e.target.closest('.ei-confirming'))) {
        confirmingRemoval = null;
      }
    };
    window.addEventListener('pointerdown', cancelOutside, true);
    window.addEventListener('focusin', cancelOutside, true);
    return () => {
      window.removeEventListener('pointerdown', cancelOutside, true);
      window.removeEventListener('focusin', cancelOutside, true);
    };
  });

  // Capture-phase Escape isolation
  let hasEscapeLayer = $derived(
    confirmingRemoval !== null ||
      inlineAddItemId !== null ||
      pickerAddOpen ||
      picker !== null ||
      menuOpen ||
      addingItem ||
      editingItemId !== null,
  );

  $effect(() => {
    if (!hasEscapeLayer) return;
    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      // Leave it to whatever is on top, or to the expense's edit form while that hides these items.
      if (document.querySelector('.modal-backdrop, [data-sheet-blocking], [data-lightbox-open="true"]') || !rootEl?.offsetParent) return;
      e.preventDefault();
      e.stopPropagation();
      e.stopImmediatePropagation();
      if (confirmingRemoval !== null) {
        confirmingRemoval = null;
      } else if (inlineAddItemId !== null) {
        cancelInlineAdd();
      } else if (pickerAddOpen) {
        cancelPickerAdd();
      } else if (picker) {
        picker = null;
      } else if (menuOpen) {
        closeMenu();
      } else if (addingItem) {
        cancelAddItem();
      } else if (editingItemId !== null) {
        cancelEditItem();
      }
    };
    window.addEventListener('keydown', handleKeydown, true);
    return () => {
      window.removeEventListener('keydown', handleKeydown, true);
    };
  });

  function closeMenu(): void {
    menuOpen = false;
    addingPerson = false;
    newPersonName = '';
    confirmDeleteExpense = false;
  }

  async function handleCopyLinkClick(): Promise<void> {
    if (!onCopyLink) return;
    const ok = await runMutation(
      () => onCopyLink(),
      'Could not copy share link.',
    );
    if (ok === true) {
      copiedLink = true;
      if (copyTimer) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedLink = false;
        copyTimer = null;
      }, 1800);
    }
  }

  const sharingAvailable = canShare();
  let preparingShare = $state(false);
  // Set when the fetch outlived the tap: the next tap shares without waiting.
  let readyShare = $state<{ expenseId: string; url: string } | null>(null);
  let shareReady = $derived(readyShare?.expenseId === detail.expense.id);
  /** Goes up when the link is reset, so a share begun before that can't bring the dead link back. */
  let shareLinkVersion = 0;

  async function handleShareClick(): Promise<void> {
    if (!onGetShareLink || preparingShare || resettingLink) return;
    const expenseId = detail.expense.id;
    const version = shareLinkVersion;
    const outdated = () => version !== shareLinkVersion || expenseId !== detail.expense.id;
    const held = readyShare?.expenseId === expenseId ? readyShare.url : null;
    let url = held;
    if (!url) {
      preparingShare = true;
      url = (await runMutation(onGetShareLink, 'Could not create share link.')) ?? null;
      preparingShare = false;
      if (!url || outdated()) return;
    }

    const result = await shareLink(url, detail.expense.title);
    if (outdated()) return;
    const retry = result === 'gesture-expired' && !held;
    readyShare = retry ? { expenseId, url } : null;
    if (result === 'failed' || (result === 'gesture-expired' && held)) {
      showError(null, 'Could not open sharing. Use Copy link instead.');
    }
  }

  async function handleResetLinkClick(): Promise<void> {
    if (!onResetLink || resettingLink || preparingShare) return;
    resettingLink = true;
    shareLinkVersion += 1;
    readyShare = null;
    try {
      const ok = await runMutation(async () => {
        await onResetLink();
        return true;
      }, 'Could not reset share link.');
      if (ok) {
        closeMenu();
      }
    } finally {
      resettingLink = false;
    }
  }

  async function openAddPerson(): Promise<void> {
    addingPerson = true;
    newPersonName = '';
    await tick();
    focusInView(newPersonInputEl);
  }

  async function handleAddPersonSubmit(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onAddPerson || submittingPerson) return;
    const trimmed = newPersonName.trim();
    if (!trimmed) {
      focusInView(newPersonInputEl);
      return;
    }
    submittingPerson = true;
    try {
      const ok = await runMutation(async () => {
        await onAddPerson(trimmed);
        return true;
      }, 'Could not add person.');
      if (ok) {
        closeMenu();
      }
    } finally {
      submittingPerson = false;
    }
  }

  async function handleDeleteExpenseClick(): Promise<void> {
    if (!onDeleteExpense || deletingExpense || claimCount() > 0) return;
    if (!confirmDeleteExpense) {
      confirmDeleteExpense = true;
      return;
    }
    deletingExpense = true;
    // The menu would cover the question asked about a paid expense.
    closeMenu();
    try {
      await runMutation(() => onDeleteExpense(), 'Could not delete expense.');
    } finally {
      deletingExpense = false;
    }
  }

  // Item claim helpers
  function normalizeQty(item: ExpenseItem): number {
    return Number.isFinite(item.quantity) && item.quantity >= 1
      ? Math.trunc(item.quantity)
      : 1;
  }

  function applyClaimEdits(
    item: ExpenseItem,
    edits: ClaimEdit[],
  ): { item: ExpenseItem; changed: boolean } {
    const qty = normalizeQty(item);
    const before = getUnitClaimants(item);
    const after = new Map(before);

    for (const edit of edits) {
      const end = Math.min(edit.unitIndex ?? qty, qty);
      const replacement = 'memberIds' in edit
        ? [...(edit.all ? allMemberIds : edit.memberIds)].sort()
        : null;
      for (let unit = edit.unitIndex ?? 1; unit <= end; unit++) {
        if ('memberId' in edit) {
          const claimants = new Set(after.get(unit));
          if (edit.on) claimants.add(edit.memberId);
          else claimants.delete(edit.memberId);
          after.set(unit, [...claimants].sort());
        } else if (replacement) {
          after.set(unit, replacement);
        }
      }
    }

    const claims: ExpenseItemClaim[] = [];
    let changed = false;
    for (let unit = 1; unit <= qty; unit++) {
      const previous = before.get(unit) ?? [];
      const next = after.get(unit) ?? [];
      for (const member_id of next) {
        claims.push({ item_id: item.id, unit_index: unit, member_id });
      }
      changed ||= previous.length !== next.length || previous.some((id, index) => id !== next[index]);
    }
    return { item: changed ? { ...item, claims } : item, changed };
  }

  function compactStagedEdits(
    item: ExpenseItem,
    prevEdits: ClaimEdit[],
    edit: ClaimEdit,
  ): ClaimEdit[] {
    if (!('memberId' in edit) || edit.unitIndex == null) {
      return [...prevEdits, edit];
    }
    const targetUnit = edit.unitIndex;
    const targetMember = edit.memberId;

    // Find the last barrier edit that affects this unit as a whole or this member across all units.
    let barrier = -1;
    for (let i = prevEdits.length - 1; i >= 0; i--) {
      const e = prevEdits[i];
      if (
        ('memberIds' in e && (e.unitIndex == null || e.unitIndex === targetUnit)) ||
        ('memberId' in e && e.memberId === targetMember && e.unitIndex == null)
      ) {
        barrier = i;
        break;
      }
    }

    const head = prevEdits.slice(0, barrier + 1);
    const tail = prevEdits
      .slice(barrier + 1)
      .filter((e) => !('memberId' in e && e.memberId === targetMember && e.unitIndex === targetUnit));

    const baselineItem = head.length > 0 ? applyClaimEdits(item, head).item : item;
    const baselineOn = (getUnitClaimants(baselineItem).get(targetUnit) ?? []).includes(targetMember);

    if (baselineOn === edit.on) {
      return [...head, ...tail];
    }
    return [...head, ...tail, edit];
  }

  function stageClaim(itemId: string, edit: ClaimEdit): void {
    if (savingClaims) return;
    const item = detail.items.find((item) => item.id === itemId);
    if (!item) return;
    const edits = compactStagedEdits(item, stagedClaims.get(itemId) ?? [], edit);
    const next = new Map(stagedClaims);
    if (edits.length > 0 && applyClaimEdits(item, edits).changed) next.set(itemId, edits);
    else next.delete(itemId);
    stagedClaims = next;
    errorNotice = null;
  }

  function getScopeCounts(item: ExpenseItem, unitIndex: number | null): {
    scopeQty: number;
    countByMember: Map<string, number>;
    allOn: boolean;
  } {
    const qty = normalizeQty(item);
    const countByMember = new Map<string, number>();

    if (unitIndex !== null) {
      const unitClaimants = new Set(getUnitClaimants(item).get(unitIndex) ?? []);
      let fullCount = 0;
      for (const m of members) {
        const has = unitClaimants.has(m.id) ? 1 : 0;
        countByMember.set(m.id, has);
        fullCount += has;
      }
      return {
        scopeQty: 1,
        countByMember,
        allOn: members.length > 0 && fullCount === members.length,
      };
    }

    for (const m of members) {
      countByMember.set(m.id, getMemberUnitCount(item, m.id));
    }
    return {
      scopeQty: qty,
      countByMember,
      allOn: areAllMembersOnAllUnits(item, allMemberIds),
    };
  }

  function buildScopeViewModel(
    item: ExpenseItem,
    unitIndex: number | null,
  ): ScopeViewModel {
    const { scopeQty, countByMember, allOn } = getScopeCounts(item, unitIndex);
    const label =
      unitIndex !== null ? `${item.description} #${unitIndex}` : item.description;
    const pickerOpen = Boolean(
      picker && picker.itemId === item.id && picker.unitIndex === unitIndex,
    );
    const singleExcludedMember = getSingleExcludedMember(
      item,
      members,
      unitIndex ?? undefined,
    );

    const allMemberEntries: ScopeAvatarEntry[] = members.map((member) => {
      const count = countByMember.get(member.id) ?? 0;
      const state: 'on' | 'part' | 'off' =
        count === 0 ? 'off' : count === scopeQty ? 'on' : 'part';
      const title = memberCircleLabel(member.display_name, count, scopeQty);
      const badge = getMemberBadge(member.id);
      return {
        member,
        initials: badge.initials,
        style: badge.style,
        state,
        count,
        scopeQty,
        title,
      };
    });

    const claimedEntries = allMemberEntries.filter((e) => e.count > 0);
    const maxShown = 4;
    const shownClaimedEntries = claimedEntries.slice(0, maxShown);
    const extraClaimedCount = Math.max(0, claimedEntries.length - shownClaimedEntries.length);

    const singleExcludedBadge = singleExcludedMember
      ? getMemberBadge(singleExcludedMember.id)
      : null;

    return {
      scopeQty,
      label,
      allOn,
      pickerOpen,
      singleExcluded:
        singleExcludedMember && singleExcludedBadge
          ? {
              member: singleExcludedMember,
              initials: singleExcludedBadge.initials,
              firstName: firstName(singleExcludedMember.display_name),
              style: singleExcludedBadge.style,
            }
          : null,
      allMemberEntries,
      shownClaimedEntries,
      extraClaimedCount,
      claimedCount: claimedEntries.length,
    };
  }

  function computeSelfState(
    item: ExpenseItem,
    unitIndex: number | null,
  ): 'on' | 'part' | 'off' {
    if (!currentMemberId) return 'off';
    const scope = getScopeCounts(item, unitIndex);
    const cnt = scope.countByMember.get(currentMemberId) ?? 0;
    if (cnt === scope.scopeQty) return 'on';
    if (cnt > 0) return 'part';
    return 'off';
  }

  function unitPriceLabel(item: ExpenseItem): string {
    const qty = normalizeQty(item);
    if (qty <= 1) return '';
    const unit = formatMinor(getUnitAmounts(item)[0], paidCurrency);
    return item.amount_minor % qty === 0 ? unit : `≈ ${unit}`;
  }

  function itemSubtext(item: ExpenseItem): string {
    const qty = normalizeQty(item);
    if (qty > 1) {
      const unitAmts = getUnitAmounts(item);
      const exact = item.amount_minor % qty === 0;
      return exact
        ? `${formatMinor(unitAmts[0], paidCurrency)} ea`
        : `≈ ${formatMinor(unitAmts[0], paidCurrency)} ea`;
    }
    return '';
  }

  /** Walk label for a quick-select circle: one tap adds the next unit, the tap after the last clears. */
  function memberCircleLabel(displayName: string, count: number, scopeQty: number): string {
    if (scopeQty > 1) {
      if (count === 0) return `${displayName} · tap to add`;
      if (count >= scopeQty) return `${displayName} · all ${scopeQty} · tap to clear`;
      return `${displayName} · ${count} of ${scopeQty} · tap to add more`;
    }
    return `${displayName} · ${count > 0 ? 'tap to remove' : 'tap to add'}`;
  }

  function readonlyCircleLabel(displayName: string, count: number, qty: number): string {
    return qty > 1 && count > 0 ? `${displayName} · ${count} of ${qty}` : displayName;
  }

  function isDimmedByHover(memberId: string): boolean {
    return hoveredMemberId !== null && hoveredMemberId !== memberId;
  }

  function finePointer(): boolean {
    return (
      typeof window !== 'undefined' &&
      window.matchMedia('(hover: hover) and (pointer: fine)').matches
    );
  }

  // Precomputed view models (runes-idiomatic, zero {@const} in markup)
  let itemRows = $derived.by<ItemRowViewModel[]>(() =>
    claimPreview.map(({ item }) => {
      const qty = normalizeQty(item);
      const isMulti = qty > 1;
      return {
        item,
        qty,
        qtyLabel: formatReceiptQuantity(qty),
        isMulti,
        isExpanded: isMulti && Boolean(expandedItemIds[item.id]),
        unclaimedUnits: qty - getUnitClaimants(item).size,
        isEditing: editingItemId === item.id,
        formattedAmount: formatMinor(item.amount_minor, paidCurrency),
        subtext: itemSubtext(item),
        unitLabel: paper ? unitPriceLabel(item) : '',
        scope: buildScopeViewModel(item, null),
        selfState: computeSelfState(item, null),
      };
    }),
  );

  let personRows = $derived.by<PersonRowViewModel[]>(() =>
    members.map((member) => {
      const isPayer = member.id === detail.expense.paid_by_member_id;
      const isYou = Boolean(currentMemberId && member.id === currentMemberId);
      const breakdown = breakdownByMember.get(member.id);
      const split = splitByMember.get(member.id);
      const ledgerShareMinor = breakdown?.total_minor ?? 0;
      const paidShareMinor = ledgerShareMinor - (isPayer ? displayedSummary.unclaimed_with_extras_minor : 0);
      const itemSubMinor = breakdown?.item_subtotal_minor ?? 0;
      const extrasMinor = paidShareMinor - itemSubMinor;
      const settleShareMinor =
        split?.share_minor ?? breakdown?.settle_minor ?? ledgerShareMinor;
      const remainingMinor = split ? remainingShareMinor(split) : settleShareMinor;
      const isFullyPaid = !isPayer && settleShareMinor > 0 && remainingMinor === 0;

      let subtext: string;
      if (extrasMinor > 0) {
        subtext = `${formatMinor(itemSubMinor, paidCurrency)} + ${formatMinor(extrasMinor, paidCurrency)} tax & tip`;
      } else if (extrasMinor < 0) {
        subtext = `${formatMinor(itemSubMinor, paidCurrency)} − ${formatMinor(-extrasMinor, paidCurrency)} discount`;
      } else {
        subtext = `${formatMinor(itemSubMinor, paidCurrency)} items`;
      }

      let payState: PersonRowViewModel['payState'] = 'none';
      if (isPayer) payState = 'payer';
      else if (isFullyPaid) payState = 'paid';
      else if (remainingMinor > 0 && canAssignOthers && onSettleMember) payState = 'payable';

      const badge = getMemberBadge(member.id);
      return {
        member,
        initials: badge.initials,
        style: badge.style,
        isYou,
        formattedShare: formatMinor(paidShareMinor, paidCurrency),
        isZero: paidShareMinor === 0,
        subtext,
        payState,
        remainingMinor,
      };
    }),
  );

  let pickerTarget = $derived.by(() => {
    if (!picker) return null;
    const item = claimPreview.find(({ item }) => item.id === picker?.itemId)?.item;
    if (!item) return null;
    const { scopeQty, countByMember } = getScopeCounts(item, picker.unitIndex);
    const label =
      picker.unitIndex !== null
        ? `${item.description} #${picker.unitIndex}`
        : item.description;
    const rows: PickerRowViewModel[] = members.map((member) => {
      const count = countByMember.get(member.id) ?? 0;
      const state: 'on' | 'part' | 'off' =
        count === 0 ? 'off' : count === scopeQty ? 'on' : 'part';
      const badge = getMemberBadge(member.id);
      return {
        member,
        initials: badge.initials,
        style: badge.style,
        state,
        count,
        scopeQty,
      };
    });
    return { item, unitIndex: picker.unitIndex, label, rows };
  });

  // Mutations
  async function toggleMemberClaim(
    item: ExpenseItem,
    memberId: string,
    unitIndex: number | null,
  ): Promise<void> {
    const scope = getScopeCounts(item, unitIndex);
    const cnt = scope.countByMember.get(memberId) ?? 0;
    const nextOn = cnt < scope.scopeQty;
    if (onBatchSaveClaims) {
      stageClaim(item.id, { unitIndex, memberId, on: nextOn });
      return;
    }
    if (!onToggleClaim) return;
    await runMutation(
      () => onToggleClaim(item.id, memberId, nextOn, unitIndex),
      'Could not update item claim.',
    );
  }

  async function toggleAllClaim(
    item: ExpenseItem,
    unitIndex: number | null,
  ): Promise<void> {
    if (!canAssignOthers) return;
    const scope = getScopeCounts(item, unitIndex);
    await setScopeClaims(item, [], unitIndex, scope.allOn ? undefined : { all: true });
  }

  async function setScopeClaims(
    item: ExpenseItem,
    memberIds: string[],
    unitIndex: number | null,
    opts?: { all?: boolean },
  ): Promise<void> {
    if (onBatchSaveClaims) {
      stageClaim(item.id, { unitIndex, memberIds, all: opts?.all });
      return;
    }
    if (!onSetClaims) return;
    await runMutation(
      () => onSetClaims(item.id, memberIds, unitIndex, opts),
      'Could not update item claims.',
    );
  }

  /** On the shared link only the viewer may change claims; without an identity, ask for one. */
  function guardSharedMutation(memberId: string): boolean {
    if (canAssignOthers) return true;
    if (!canSelfClaim || !currentMemberId) {
      onNeedIdentity?.();
      return false;
    }
    return memberId === currentMemberId;
  }

  async function setMemberUnit(
    item: ExpenseItem,
    memberId: string,
    on: boolean,
    unitIndex: number | null,
  ): Promise<void> {
    if (!guardSharedMutation(memberId)) return;
    if (onBatchSaveClaims) {
      stageClaim(item.id, { unitIndex, memberId, on });
      return;
    }
    if (!onToggleClaim) return;
    await runMutation(
      () => onToggleClaim(item.id, memberId, on, unitIndex),
      'Could not update item claim.',
    );
  }

  /** Quick-select tap: add the next unit (walk), clearing every unit once full. */
  function handleWalkMember(item: ExpenseItem, memberId: string): void {
    const qty = normalizeQty(item);
    if (qty === 1) {
      void setMemberUnit(item, memberId, getMemberUnitCount(item, memberId) === 0, null);
      return;
    }
    const unit = getNextWalkUnit(item, memberId);
    if (unit !== null) void setMemberUnit(item, memberId, true, unit);
    else void setMemberUnit(item, memberId, false, null);
  }

  function handleDecrementMember(item: ExpenseItem, memberId: string): void {
    const unit = getLastClaimedUnit(item, memberId);
    if (unit !== null) void setMemberUnit(item, memberId, false, unit);
  }

  function handleGridToggleUnit(
    item: ExpenseItem,
    unitIndex: number,
    memberId: string,
    on: boolean,
  ): void {
    void setMemberUnit(item, memberId, on, unitIndex);
  }

  function handleToggleColumnAll(item: ExpenseItem, unitIndex: number): void {
    if (!canAssignOthers) return;
    if (areAllMembersOnUnit(item, unitIndex, allMemberIds)) {
      void setScopeClaims(item, [], unitIndex);
    } else {
      void setScopeClaims(item, [], unitIndex, { all: true });
    }
  }

  function handleCycleMember(item: ExpenseItem, memberId: string): void {
    const on = getMemberUnitCount(item, memberId) !== normalizeQty(item);
    void setMemberUnit(item, memberId, on, null);
  }

  function handleClearMember(item: ExpenseItem, memberId: string): void {
    void setMemberUnit(item, memberId, false, null);
  }

  async function handleGridAddPerson(displayName: string): Promise<boolean> {
    if (!onAddPerson || submittingPerson) return false;
    submittingPerson = true;
    try {
      const ok = await runMutation(async () => {
        await onAddPerson(displayName);
        return true;
      }, 'Could not add person.');
      return ok === true;
    } finally {
      submittingPerson = false;
    }
  }

  /** Shared link strip: the viewer first, then anyone else with units on the item. */
  function sharedStripEntries(item: ExpenseItem): SharedStripEntry[] {
    const entries: SharedStripEntry[] = [];
    const viewer = currentMemberId ? memberById.get(currentMemberId) : undefined;
    if (viewer) {
      const badge = getMemberBadge(viewer.id);
      entries.push({
        member: viewer,
        initials: badge.initials,
        style: badge.style,
        count: getMemberUnitCount(item, viewer.id),
        isViewer: true,
      });
    }
    for (const member of members) {
      if (member.id === currentMemberId) continue;
      const count = getMemberUnitCount(item, member.id);
      if (count === 0) continue;
      const badge = getMemberBadge(member.id);
      entries.push({
        member,
        initials: badge.initials,
        style: badge.style,
        count,
        isViewer: false,
      });
    }
    return entries;
  }

  /** Everyone on an item, for the static stack on a link page. Counts show only where they differ. */
  function paperPeopleOf(item: ExpenseItem): { people: SharedStripEntry[]; showCounts: boolean } {
    const people = sharedStripEntries(item).filter((entry) => entry.count > 0);
    return { people, showCounts: new Set(people.map((entry) => entry.count)).size > 1 };
  }

  function roundsMembersFor(item: ExpenseItem): RoundsMember[] {
    if (canAssignOthers) {
      return members.map((member) => {
        const badge = getMemberBadge(member.id);
        return {
          member,
          initials: badge.initials,
          style: badge.style,
          count: getMemberUnitCount(item, member.id),
          interactive: true,
          dimmed: isDimmedByHover(member.id),
        };
      });
    }
    return sharedStripEntries(item).map((entry) => ({
      member: entry.member,
      initials: entry.initials,
      style: entry.style,
      count: entry.count,
      interactive: entry.isViewer && canSelfClaim && Boolean(currentMemberId),
      dimmed: entry.isViewer ? isDimmedByHover(entry.member.id) : true,
    }));
  }

  // Inline add-person (item strip tail, person-picker footer, and the grid adapter).
  async function openInlineAdd(itemId: string): Promise<void> {
    inlineAddItemId = itemId;
    inlineAddName = '';
    await tick();
    focusInView(inlineAddEl);
  }

  function cancelInlineAdd(restoreFocus = true): void {
    const itemId = inlineAddItemId;
    inlineAddItemId = null;
    inlineAddName = '';
    if (restoreFocus && itemId) {
      void tick().then(() => {
        document
          .querySelector<HTMLElement>(`[data-inline-add-trigger="${itemId}"]`)
          ?.focus();
      });
    }
  }

  function handleInlineAddBlur(e: FocusEvent): void {
    if (submittingPerson || inlineAddName.trim() !== '') return;
    const next = e.relatedTarget;
    if (next instanceof Element && next.classList.contains('ei-inline-add-cancel')) return;
    cancelInlineAdd(false);
  }

  async function submitInlineAdd(itemId: string, e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onAddPerson || submittingPerson) return;
    const name = inlineAddName.trim();
    if (!name) {
      focusInView(inlineAddEl);
      return;
    }
    submittingPerson = true;
    try {
      const ok = await runMutation(async () => {
        await onAddPerson(name);
        return true;
      }, 'Could not add person.');
      if (ok && inlineAddItemId === itemId) cancelInlineAdd();
    } finally {
      submittingPerson = false;
    }
  }

  async function openPickerAdd(): Promise<void> {
    pickerAddOpen = true;
    pickerAddName = '';
    await tick();
    focusInView(pickerAddEl);
  }

  function cancelPickerAdd(restoreFocus = true): void {
    pickerAddOpen = false;
    pickerAddName = '';
    if (restoreFocus) {
      void tick().then(() => {
        document.querySelector<HTMLElement>('[data-picker-add-trigger]')?.focus();
      });
    }
  }

  function handlePickerAddBlur(e: FocusEvent): void {
    if (submittingPerson || pickerAddName.trim() !== '') return;
    const next = e.relatedTarget;
    if (next instanceof Element && next.classList.contains('ei-inline-add-cancel')) return;
    cancelPickerAdd(false);
  }

  async function submitPickerAdd(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onAddPerson || submittingPerson) return;
    const name = pickerAddName.trim();
    if (!name) {
      focusInView(pickerAddEl);
      return;
    }
    submittingPerson = true;
    try {
      const ok = await runMutation(async () => {
        await onAddPerson(name);
        return true;
      }, 'Could not add person.');
      if (ok) cancelPickerAdd();
    } finally {
      submittingPerson = false;
    }
  }

  /** Strict whole-number quantity: digits only, 1..MAX_ITEM_QUANTITY (rejects 2.9, 2abc, 0, >999). */
  function parseQtyStrict(raw: string): number | null {
    const trimmed = raw.trim();
    if (!/^\d+$/.test(trimmed)) return null;
    const value = BigInt(trimmed);
    if (value < 1n || value > BigInt(MAX_ITEM_QUANTITY)) return null;
    return Number(value);
  }

  function stepQty(which: 'add' | 'edit', delta: number): void {
    const raw = which === 'add' ? addQty : editQty;
    const parsed = parseQtyStrict(raw);
    const base =
      parsed !== null
        ? Math.min(MAX_ITEM_QUANTITY, Math.max(1, parsed))
        : 1;
    const next = String(Math.min(MAX_ITEM_QUANTITY, Math.max(1, base + delta)));
    if (which === 'add') addQty = next;
    else editQty = next;
  }

  async function handleItemRowClick(item: ExpenseItem): Promise<void> {
    if (editingItemId === item.id) return;
    await handleUnitRowClick(item, null);
  }

  async function handleUnitRowClick(item: ExpenseItem, unitIndex: number | null): Promise<void> {
    if (!canSelfClaim || !currentMemberId) {
      onNeedIdentity?.();
      return;
    }
    await toggleMemberClaim(item, currentMemberId, unitIndex);
  }

  function toggleExpandUnits(itemId: string): void {
    const opening = !expandedItemIds[itemId];
    if (!opening && gridAddStates[itemId] === 'saving') return;
    expandedItemIds = {
      ...expandedItemIds,
      [itemId]: opening,
    };
    if (!opening && itemId in gridAddStates) {
      const next = { ...gridAddStates };
      delete next[itemId];
      gridAddStates = next;
    }
  }

  function openPicker(itemId: string, unitIndex: number | null, anchorEl: HTMLElement): void {
    if (picker && picker.itemId === itemId && picker.unitIndex === unitIndex) {
      picker = null;
      return;
    }
    picker = { itemId, unitIndex, anchorEl };
  }

  // Add item form
  async function openAddItem(): Promise<void> {
    editingItemId = null;
    addingItem = true;
    addDesc = '';
    addQty = '1';
    addAmount = '';
    await tick();
    focusInView(addDescEl);
  }

  function cancelAddItem(): void {
    addingItem = false;
    addDesc = '';
    addQty = '1';
    addAmount = '';
  }

  let addItemHint = $derived.by(() => {
    const q = parseQtyStrict(addQty);
    const parsed = parseToMinor(addAmount, paidCurrency);
    if (q !== null && q > 1 && parsed !== null && parsed > 0) {
      const total = BigInt(parsed);
      const divisor = BigInt(q);
      const each = Number(total / divisor);
      const approx = total % divisor !== 0n ? '≈ ' : '';
      return `${q} units · ${approx}${formatMinor(each, paidCurrency)} each · Enter to add`;
    }
    return 'Enter to add · Esc to cancel';
  });

  async function handleAddItemSubmit(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onAddItem || submittingAddItem) return;

    const description = addDesc.trim();
    const qty = parseQtyStrict(addQty.trim() === '' ? '1' : addQty);
    const amountMinor = parseToMinor(addAmount, paidCurrency);

    if (!description) {
      errorNotice = { message: 'Enter an item name.' };
      focusInView(addDescEl);
      return;
    }
    if (qty === null) {
      errorNotice = {
        message: `Quantity must be a whole number between 1 and ${MAX_ITEM_QUANTITY}.`,
      };
      return;
    }
    if (amountMinor === null || amountMinor < 0 || amountMinor > MAX_AMOUNT_MINOR) {
      errorNotice = { message: `Enter a valid ${paidCurrencyInfo.code} line total.` };
      return;
    }
    if (detail.summary.total_minor + amountMinor <= 0) {
      errorNotice = { message: 'Expense total must remain greater than zero.' };
      return;
    }

    submittingAddItem = true;
    try {
      const ok = await runMutation(async () => {
        await onAddItem({
          description,
          quantity: qty,
          amount_minor: amountMinor,
        });
        return true;
      }, 'Could not add item.');
      if (ok) {
        addDesc = '';
        addQty = '1';
        addAmount = '';
        await tick();
        focusInView(addDescEl);
      }
    } finally {
      submittingAddItem = false;
    }
  }

  // Inline item edit
  async function startEditItem(item: ExpenseItem): Promise<void> {
    if (!onUpdateItem) return;
    addingItem = false;
    picker = null;
    editingItemId = item.id;
    editDesc = item.description;
    editQty = String(normalizeQty(item));
    editAmount = minorToInputString(item.amount_minor, paidCurrency);
    await tick();
    focusInView(editDescEl);
  }

  let editUnitHint = $derived.by(() => {
    const q = parseQtyStrict(editQty);
    const parsed = parseToMinor(editAmount, paidCurrency);
    if (q !== null && q > 1 && parsed !== null && parsed > 0) {
      const total = BigInt(parsed);
      const divisor = BigInt(q);
      const each = Number(total / divisor);
      const approx = total % divisor !== 0n ? '≈ ' : '';
      return `${approx}${formatMinor(each, paidCurrency)} each`;
    }
    return 'Enter to save · Esc to cancel';
  });

  let itemEditDirty = $derived.by(() => {
    const item = detail.items.find((i) => i.id === editingItemId);
    if (!item) return false;
    return (
      editDesc.trim() !== item.description ||
      editQty.trim() !== String(normalizeQty(item)) ||
      parseToMinor(editAmount, paidCurrency) !== item.amount_minor
    );
  });

  function cancelEditItem(): void {
    editingItemId = null;
  }

  async function handleEditItemSubmit(item: ExpenseItem, e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onUpdateItem || submittingEditItem) return;

    const description = editDesc.trim();
    const qty = parseQtyStrict(editQty.trim() === '' ? '1' : editQty);
    const amountMinor = parseToMinor(editAmount, paidCurrency);

    if (!description) {
      errorNotice = { message: 'Item name cannot be empty.' };
      focusInView(editDescEl);
      return;
    }
    if (qty === null) {
      errorNotice = {
        message: `Quantity must be a whole number between 1 and ${MAX_ITEM_QUANTITY}.`,
      };
      return;
    }
    if (amountMinor === null || amountMinor < 0 || amountMinor > MAX_AMOUNT_MINOR) {
      errorNotice = { message: `Enter a valid ${paidCurrencyInfo.code} line total.` };
      return;
    }
    if (detail.summary.total_minor - item.amount_minor + amountMinor <= 0) {
      errorNotice = { message: 'Expense total must remain greater than zero.' };
      return;
    }

    const patch: UpdateExpenseItemInput = {};
    if (description !== item.description) patch.description = description;
    if (qty !== normalizeQty(item)) patch.quantity = qty;
    if (amountMinor !== item.amount_minor) patch.amount_minor = amountMinor;

    if (Object.keys(patch).length === 0) {
      editingItemId = null;
      return;
    }

    submittingEditItem = true;
    try {
      const ok = await runMutation(async () => {
        await onUpdateItem(item.id, patch);
        return true;
      }, 'Could not update item.');
      if (ok) {
        editingItemId = null;
      }
    } finally {
      submittingEditItem = false;
    }
  }

  async function handleDeleteItemClick(item: ExpenseItem): Promise<void> {
    confirmingRemoval = null;
    if (!onDeleteItem || detail.items.length <= 1 || pendingCount || hasStagedClaims(item.id)) return;
    await runMutation(() => onDeleteItem(item.id), 'Could not remove item.');
  }

  // Collapsed Tax & Tip row
  let extrasTitle = $derived.by(() => {
    const hasFee = detail.summary.fee_minor > 0;
    const hasDiscount = detail.summary.discount_minor > 0;
    if (hasFee && hasDiscount) return 'Tax, tip & extras';
    if (hasFee) return 'Tax, tip & fees';
    if (hasDiscount) return 'Tax, tip & discount';
    return 'Tax & tip';
  });

  let extrasDetailLabel = $derived.by(() => {
    const { items_subtotal_minor, tax_minor, tip_minor, fee_minor, discount_minor } =
      detail.summary;
    const pct = (val: number) =>
      items_subtotal_minor > 0
        ? `${(Math.round((val * 1000) / items_subtotal_minor) / 10).toFixed(1)}%`
        : '';
    const bits: string[] = [];
    if (tax_minor > 0) bits.push(pct(tax_minor) ? `${pct(tax_minor)} tax` : 'tax');
    if (tip_minor > 0) bits.push(pct(tip_minor) ? `${pct(tip_minor)} tip` : 'tip');
    if (fee_minor > 0) bits.push('fees');
    if (discount_minor > 0) bits.push('discount');
    return bits.join(' · ');
  });

  function syncChargesDraft(): void {
    const s = detail.summary;
    draftTax = s.tax_minor > 0 ? minorToInputString(s.tax_minor, paidCurrency) : '';
    draftTip = s.tip_minor > 0 ? minorToInputString(s.tip_minor, paidCurrency) : '';
    draftFee = s.fee_minor > 0 ? minorToInputString(s.fee_minor, paidCurrency) : '';
    draftDiscount =
      s.discount_minor > 0 ? minorToInputString(s.discount_minor, paidCurrency) : '';
  }

  async function toggleExtras(): Promise<void> {
    extrasOpen = !extrasOpen;
    if (extrasOpen) {
      syncChargesDraft();
      if (canAssignOthers && onUpdateCharges) {
        await tick();
        focusInView(taxInputEl);
      }
    }
  }

  function parseOptionalCharge(raw: string): number | null {
    const trimmed = raw.trim();
    if (!trimmed) return 0;
    const parsed = parseToMinor(trimmed, paidCurrency);
    if (parsed === null || parsed < 0 || parsed > MAX_AMOUNT_MINOR) return null;
    return parsed;
  }

  let chargesDirty = $derived.by(() => {
    const t = parseOptionalCharge(draftTax);
    const p = parseOptionalCharge(draftTip);
    const f = parseOptionalCharge(draftFee);
    const d = parseOptionalCharge(draftDiscount);
    const s = detail.summary;
    return (
      t !== s.tax_minor ||
      p !== s.tip_minor ||
      f !== s.fee_minor ||
      d !== s.discount_minor
    );
  });

  async function handleSaveCharges(e?: Event): Promise<void> {
    e?.preventDefault();
    if (!onUpdateCharges || savingCharges) return;
    const tax_minor = parseOptionalCharge(draftTax);
    const tip_minor = parseOptionalCharge(draftTip);
    const fee_minor = parseOptionalCharge(draftFee);
    const discount_minor = parseOptionalCharge(draftDiscount);

    if (
      tax_minor === null ||
      tip_minor === null ||
      fee_minor === null ||
      discount_minor === null
    ) {
      errorNotice = {
        message: `Enter valid ${paidCurrencyInfo.code} amounts for charges.`,
      };
      return;
    }

    if (!chargesDirty) {
      extrasOpen = false;
      return;
    }

    savingCharges = true;
    try {
      const ok = await runMutation(async () => {
        await onUpdateCharges({ tax_minor, tip_minor, fee_minor, discount_minor });
        return true;
      }, 'Could not update charges.');
      if (ok) {
        extrasOpen = false;
      }
    } finally {
      savingCharges = false;
    }
  }

  function cancelCharges(): void {
    syncChargesDraft();
    extrasOpen = false;
  }
</script>

<div
  bind:this={rootEl}
  class={[
    'ei-sheet',
    variant === 'sheet' && 'ei-sheet-variant',
    !canAssignOthers && 'ei-mode-self',
    paper && 'ei-paper',
    pendingCount > 0 && 'ei-busy',
  ]}
>
  <!-- Header -->
  {#if !hideHeader}
    <div class="ei-head">
      <div class={['ei-title-row', canAssignOthers && onGetShareLink && sharingAvailable && 'ei-has-share']}>
        <h2 class="ei-title" title={detail.expense.title}>{detail.expense.title}</h2>
        {#if canAssignOthers && onGetShareLink && sharingAvailable}
          <button
            type="button"
            class="ei-btn"
            disabled={preparingShare || resettingLink}
            onclick={handleShareClick}
          >
            <Icon name="share" size={13} />
            <span>{shareReady ? 'Tap to share' : 'Share'}</span>
          </button>
        {/if}
        {#if canAssignOthers && onCopyLink}
          <button
            type="button"
            class={['ei-btn', copiedLink && 'ei-btn-copied']}
            onclick={handleCopyLinkClick}
            aria-label="Copy share link"
          >
            <Icon name={copiedLink ? 'check' : 'link'} size={13} />
            <span>{copiedLink ? 'Copied' : 'Copy link'}</span>
          </button>
        {/if}
        {#if showOverflowMenu}
          <button
            bind:this={menuTriggerEl}
            type="button"
            class={['ei-btn', 'ei-btn-icon', menuOpen && 'ei-btn-active']}
            onclick={() => {
              if (menuOpen) closeMenu();
              else menuOpen = true;
            }}
            aria-label="More actions"
            aria-expanded={menuOpen}
            aria-haspopup="menu"
          >
            <Icon name="more-horizontal" size={14} />
          </button>
        {/if}
      </div>

      <div class="ei-head-body">
        <div class="ei-head-info">
          <div class="ei-total mono-num">
            {formatMinor(detail.summary.total_minor, paidCurrency)}
            {#if isForeignFx}
              <span class="ei-total-fx">
                ≈ {formatMinor(detail.summary.settle_total_minor, settleCurrency)}
              </span>
            {/if}
          </div>

          <div class="ei-meta">
            <span>{formatExpenseDate(detail.expense.expense_date)}</span>
            <span class="ei-dot-sep" aria-hidden="true">·</span>
            <span class="ei-paid-by">
              Paid by
              {#if payer}
                <span
                  class="ei-av ei-av-on ei-av-xs"
                  style={getMemberBadge(payer.id).style}
                  aria-hidden="true"
                >
                  {getMemberBadge(payer.id).initials}
                </span>
                <span class="ei-payer-name">{payer.display_name}</span>
              {:else}
                <span class="ei-payer-name">Unknown</span>
              {/if}
            </span>
          </div>
        </div>

        {#if canEditReceipt || (detail.has_receipt && detail.receipt_id)}
          <ReceiptSlot
            receiptId={detail.has_receipt && detail.receipt_id ? detail.receipt_id : null}
            uploading={receiptBusy}
            variant="inspector"
            ariaLabel={detail.has_receipt && detail.receipt_id
              ? `View receipt for ${detail.expense.title}`
              : `Add receipt to ${detail.expense.title}`}
            title={detail.has_receipt && detail.receipt_id ? 'View receipt' : 'Add receipt'}
            onclick={() => {
              if (onReceiptSlotClick) {
                onReceiptSlotClick();
              } else if (detail.has_receipt && detail.receipt_id) {
                receiptLightboxOpen = true;
              }
            }}
          />
        {/if}
      </div>

      {#if canAssignOthers && onCopyLink && shareGroupName}
        <p class="ei-share-note">Anyone with this link can join {shareGroupName}.</p>
      {/if}

      {#if menuOpen && showOverflowMenu && !isNarrowViewport}
        <div bind:this={menuEl} class="ei-menu" role="menu">
          {@render overflowMenuItems()}
        </div>
      {/if}
    </div>
  {/if}

  <!-- Inline Error Notice -->
  {#if errorNotice}
    <div class="ei-error" role="alert">
      <Icon name="alert-circle" size={14} class="ei-error-ic" />
      <div class="ei-error-body">
        <span>{errorNotice.message}</span>
        {#if errorNotice.code}
          <span class="ei-error-code mono-num">{errorNotice.code}</span>
        {/if}
      </div>
      <button
        type="button"
        class="ei-error-dismiss"
        onclick={() => (errorNotice = null)}
        aria-label="Dismiss error"
      >
        <Icon name="x" size={12} />
      </button>
    </div>
  {/if}

  <!-- Line Items -->
  <div class="ei-items">
    {#if itemRows.length > 0 && (!paper || canSelfClaim)}
      <p class="ei-items-hint">
        {canAssignOthers ? 'Who had what?' : 'Tap the items you had'}
      </p>
    {/if}
    {#each itemRows as row (row.item.id)}
      {#if row.isEditing}
        <form
          class="ei-add-form"
          onsubmit={(e) => handleEditItemSubmit(row.item, e)}
        >
          <div class="ei-add-grid">
            <input
              bind:this={editDescEl}
              type="text"
              class="ei-inp"
              placeholder="Item name"
              maxlength="120"
              bind:value={editDesc}
              aria-label="Item name"
            />
            <div class="ei-add-row2">
              <div class="ei-stepper">
                <button
                  type="button"
                  class="ei-step-btn"
                  aria-label="Decrease qty"
                  disabled={submittingEditItem}
                  onclick={() => stepQty('edit', -1)}
                >
                  <Icon name="minus" size={13} />
                </button>
                <input
                  type="text"
                  class="ei-inp ei-step-inp mono-num"
                  inputmode="numeric"
                  placeholder="Qty"
                  bind:value={editQty}
                  aria-label="Quantity"
                />
                <button
                  type="button"
                  class="ei-step-btn"
                  aria-label="Increase qty"
                  disabled={submittingEditItem}
                  onclick={() => stepQty('edit', 1)}
                >
                  <Icon name="plus" size={13} />
                </button>
              </div>
              <div class="ei-money">
                <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                <input
                  type="text"
                  class="ei-inp mono-num"
                  inputmode={moneyInputMode}
                  placeholder={moneyPlaceholder}
                  bind:value={editAmount}
                  aria-label="Amount"
                />
              </div>
              <span class="ei-add-hint">{editUnitHint}</span>
              <div class="ei-add-actions">
                <button type="button" class="ei-btn ei-btn-sm" onclick={cancelEditItem}>
                  Cancel
                </button>
                <button
                  type="submit"
                  class="ei-btn ei-btn-sm ei-btn-primary"
                  disabled={submittingEditItem}
                >
                  Save
                </button>
              </div>
            </div>
          </div>
        </form>
      {:else if paper && !canAssignOthers}
        <!-- Link page row: name and price, then quantity, people and Unclaimed in words. Circles only once someone can claim. -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <div
          class={[
            'ei-item',
            'ei-pr',
            canSelfClaim && 'ei-pr-tappable',
            row.selfState === 'on' && 'ei-pr-on',
            row.selfState === 'part' && 'ei-pr-part',
          ]}
          onclick={row.isMulti && !canSelfClaim ? () => onNeedIdentity?.() : undefined}
        >
          {#if row.isMulti}
            <div class="ei-pr-line">
              <button
                type="button"
                class={['ei-pr-main', 'ei-qty', row.isExpanded && 'ei-qty-open']}
                aria-expanded={row.isExpanded}
                aria-label="{row.isExpanded ? 'Collapse' : 'Expand'} {row.qty} units of {row.item.description}"
                onclick={(e) => {
                  e.stopPropagation();
                  if (!canSelfClaim) {
                    onNeedIdentity?.();
                    return;
                  }
                  toggleExpandUnits(row.item.id);
                }}
              >
                <span class="ei-item-name">{row.item.description}</span>
                <span class="ei-chev" aria-hidden="true"><Icon name="chevron-right" size={13} /></span>
              </button>
              <span class="ei-pr-amt mono-num">{row.formattedAmount}</span>
              {#if canSelfClaim}
                {@render selfCheckCircle(row.selfState)}
              {/if}
            </div>
            <div class="ei-pr-sub">
              <span class="ei-pr-qty mono-num">{row.qty} × {row.unitLabel}</span>
              {#if canSelfClaim}
                {#if sharedStripEntries(row.item).length}
                  {@render sharedStrip(row.item)}
                {/if}
              {:else}
                {@render paperPeople(row.item)}
              {/if}
              {@render paperUnclaimed(row)}
            </div>
            {#if row.isExpanded}
              {@render roundsGrid(row)}
            {/if}
          {:else}
            <button
              type="button"
              class="ei-pr-main ei-pr-toggle"
              aria-pressed={canSelfClaim ? row.selfState === 'on' : undefined}
              onclick={() => handleItemRowClick(row.item)}
            >
              <span class="ei-pr-body">
                <span class="ei-item-name">{row.item.description}</span>
                <span class="ei-pr-sub">
                  {@render paperPeople(row.item)}
                  {@render paperUnclaimed(row)}
                </span>
              </span>
              <span class="ei-pr-amt mono-num">{row.formattedAmount}</span>
              {#if canSelfClaim}
                {@render selfCheckCircle(row.selfState)}
              {/if}
            </button>
          {/if}
        </div>
      {:else if !canAssignOthers}
        <!-- Self-claim row: the title toggle (qty 1) and strip are sibling buttons, never nested. -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <div
          class={[
            'ei-item',
            'ei-item-selfclaim',
            row.selfState === 'on' && 'ei-item-self-on',
            row.selfState === 'part' && 'ei-item-self-part',
          ]}
          onclick={row.isMulti && !canSelfClaim
            ? () => onNeedIdentity?.()
            : undefined}
        >
          <div class="ei-item-top">
            {#if row.isMulti}
              {@render unclaimedIndicator(row)}
              <button
                type="button"
                class={['ei-qty', row.isExpanded && 'ei-qty-open']}
                aria-expanded={row.isExpanded}
                aria-label="{row.isExpanded ? 'Collapse' : 'Expand'} {row.qty} units of {row.item.description}"
                onclick={(e) => {
                  e.stopPropagation();
                  if (!canSelfClaim) {
                    onNeedIdentity?.();
                    return;
                  }
                  toggleExpandUnits(row.item.id);
                }}
              >
                <span class="ei-qty-num mono-num">{row.qtyLabel}</span>
                <span class="ei-item-name">{row.item.description}</span>
                <span class="ei-chev" aria-hidden="true"><Icon name="chevron-right" size={13} /></span>
              </button>
              <span class="ei-item-price">
                <span class="ei-item-amt mono-num">{row.formattedAmount}</span>
                {#if row.subtext}
                  <span class="ei-item-unit mono-num">{row.subtext}</span>
                {/if}
              </span>
              {@render selfCheckCircle(row.selfState)}
            {:else}
              <button
                type="button"
                class="ei-qty1-toggle"
                aria-pressed={row.selfState === 'on'}
                onclick={() => handleItemRowClick(row.item)}
              >
                {@render unclaimedIndicator(row)}
                <span class="ei-item-name">{row.item.description}</span>
                <span class="ei-item-price">
                  <span class="ei-item-amt mono-num">{row.formattedAmount}</span>
                </span>
                {@render selfCheckCircle(row.selfState)}
              </button>
            {/if}
          </div>

          {#if sharedStripEntries(row.item).length}
            <div class="ei-item-sub">
              {@render sharedStrip(row.item)}
            </div>
          {/if}

          {#if row.isExpanded}
            {@render roundsGrid(row)}
          {/if}
        </div>
      {:else}
        <!-- Organizer Item Row (Price Flush Right) -->
        <div data-demo="ei-item-{row.item.id}" class="ei-item">
          <div class="ei-item-top">
            {@render unclaimedIndicator(row)}
            {#if row.isMulti}
              <button
                type="button"
                class={['ei-qty', row.isExpanded && 'ei-qty-open']}
                aria-expanded={row.isExpanded}
                aria-label="{row.isExpanded ? 'Collapse' : 'Expand'} {row.qty} units of {row.item.description}"
                onclick={(e) => {
                  e.stopPropagation();
                  toggleExpandUnits(row.item.id);
                }}
              >
                <span class="ei-qty-num mono-num">{row.qtyLabel}</span>
                <span class="ei-item-name">{row.item.description}</span>
                <span class="ei-chev" aria-hidden="true"><Icon name="chevron-right" size={13} /></span>
              </button>
            {:else}
              <span class="ei-item-name" title={row.item.description}>
                {row.item.description}
              </span>
            {/if}

            {#if onUpdateItem || (onDeleteItem && detail.items.length > 1)}
              {@render itemActions(row.item, confirmingRemoval === row.item.id, hasStagedClaims(row.item.id))}
            {/if}
            <span class="ei-item-price">
              <span class="ei-item-amt mono-num">{row.formattedAmount}</span>
              {#if row.isMulti && row.subtext}
                <span class="ei-item-unit mono-num">{row.subtext}</span>
              {/if}
            </span>
          </div>

          <div class="ei-item-sub">
            {@render organizerStrip(row.item, row.scope)}
          </div>

          {#if row.isExpanded}
            {@render roundsGrid(row)}
          {/if}
        </div>
      {/if}
    {/each}

    <!-- Inline Add Item -->
    {#if canAssignOthers && onAddItem}
      {#if addingItem}
        <form class="ei-add-form" onsubmit={handleAddItemSubmit}>
          <div class="ei-add-grid">
            <input
              bind:this={addDescEl}
              type="text"
              class="ei-inp"
              placeholder="Item name"
              maxlength="120"
              bind:value={addDesc}
              aria-label="Item name"
            />
            <div class="ei-add-row2">
              <div class="ei-stepper">
                <button
                  type="button"
                  class="ei-step-btn"
                  aria-label="Decrease qty"
                  disabled={submittingAddItem}
                  onclick={() => stepQty('add', -1)}
                >
                  <Icon name="minus" size={13} />
                </button>
                <input
                  type="text"
                  class="ei-inp ei-step-inp mono-num"
                  inputmode="numeric"
                  placeholder="Qty"
                  bind:value={addQty}
                  aria-label="Quantity"
                />
                <button
                  type="button"
                  class="ei-step-btn"
                  aria-label="Increase qty"
                  disabled={submittingAddItem}
                  onclick={() => stepQty('add', 1)}
                >
                  <Icon name="plus" size={13} />
                </button>
              </div>
              <div class="ei-money">
                <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                <input
                  type="text"
                  class="ei-inp mono-num"
                  inputmode={moneyInputMode}
                  placeholder={moneyPlaceholder}
                  bind:value={addAmount}
                  aria-label="Amount"
                />
              </div>
              <span class="ei-add-hint">{addItemHint}</span>
              <div class="ei-add-actions">
                <button type="button" class="ei-btn ei-btn-sm" onclick={cancelAddItem}>
                  Cancel
                </button>
                <button
                  type="submit"
                  class="ei-btn ei-btn-sm ei-btn-primary"
                  disabled={submittingAddItem}
                >
                  Add
                </button>
              </div>
            </div>
          </div>
        </form>
      {:else}
        <button type="button" class="ei-add-btn" onclick={openAddItem}>
          <Icon name="plus" size={13} />
          <span>Add item</span>
        </button>
      {/if}
    {/if}
  </div>

  {#if onBatchSaveClaims && !paper}
    <ClaimSaveBar
      count={claimCount()}
      busy={editState() === 'saving'}
      onSave={saveClaims}
      onDiscard={discardClaims}
    />
  {/if}

  <!-- Collapsed Tax & Tip Row -->
  <div class={['ei-extras', extrasOpen && 'ei-extras-open']}>
    <button
      type="button"
      class="ei-extras-row"
      aria-expanded={extrasOpen}
      onclick={toggleExtras}
    >
      <span class="ei-extras-lbl">{extrasTitle}</span>
      {#if canAssignOthers}
        <Icon name="chevron-right" size={14} class="ei-extras-chev" />
      {/if}
      {#if extrasDetailLabel}
        <span class="ei-extras-detail">{extrasDetailLabel}</span>
      {/if}
      <span class="ei-spacer"></span>
      <span class="ei-extras-val mono-num">
        {formatMinor(detail.summary.extras_net_minor, paidCurrency, { signed: true })}
      </span>
      {#if !canAssignOthers}
        <span class="ei-right-slot" aria-hidden="true">
          <Icon name="chevron-right" size={14} class="ei-extras-chev" />
        </span>
      {/if}
    </button>

    {#if extrasOpen}
      <div transition:reveal={{ instant: skipMotion }} {@attach inertWhileClosing}>
        {#if canAssignOthers && onUpdateCharges}
          <form class="ei-extras-form" onsubmit={handleSaveCharges}>
            <div class="ei-extras-grid">
              <div class="ei-field">
                <label for="ei-tax-{detail.expense.id}">Tax</label>
                <div class="ei-money">
                  <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                  <input
                    bind:this={taxInputEl}
                    id="ei-tax-{detail.expense.id}"
                    type="text"
                    class="ei-inp mono-num"
                    inputmode={moneyInputMode}
                    placeholder={moneyPlaceholder}
                    bind:value={draftTax}
                    onkeydown={(e) => {
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelCharges();
                      }
                    }}
                  />
                </div>
              </div>
              <div class="ei-field">
                <label for="ei-tip-{detail.expense.id}">Tip</label>
                <div class="ei-money">
                  <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                  <input
                    id="ei-tip-{detail.expense.id}"
                    type="text"
                    class="ei-inp mono-num"
                    inputmode={moneyInputMode}
                    placeholder={moneyPlaceholder}
                    bind:value={draftTip}
                    onkeydown={(e) => {
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelCharges();
                      }
                    }}
                  />
                </div>
              </div>
              <div class="ei-field">
                <label for="ei-fee-{detail.expense.id}">Fees</label>
                <div class="ei-money">
                  <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>{currencySymbol}</span>
                  <input
                    id="ei-fee-{detail.expense.id}"
                    type="text"
                    class="ei-inp mono-num"
                    inputmode={moneyInputMode}
                    placeholder={moneyPlaceholder}
                    bind:value={draftFee}
                    onkeydown={(e) => {
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelCharges();
                      }
                    }}
                  />
                </div>
              </div>
              <div class="ei-field">
                <label for="ei-disc-{detail.expense.id}">Discount</label>
                <div class="ei-money">
                  <span class="ei-money-pre" {@attach shareWidth('--ei-symbol-width')}>−{currencySymbol}</span>
                  <input
                    id="ei-disc-{detail.expense.id}"
                    type="text"
                    class="ei-inp mono-num ei-inp-disc"
                    inputmode={moneyInputMode}
                    placeholder={moneyPlaceholder}
                    bind:value={draftDiscount}
                    onkeydown={(e) => {
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        e.stopPropagation();
                        cancelCharges();
                      }
                    }}
                  />
                </div>
              </div>
            </div>
            <div class="ei-extras-actions">
              <button type="button" class="ei-btn ei-btn-sm" onclick={cancelCharges}>
                Cancel
              </button>
              <button
                type="submit"
                class="ei-btn ei-btn-sm ei-btn-primary"
                disabled={savingCharges || !chargesDirty}
              >
                {savingCharges ? 'Saving…' : 'Save'}
              </button>
            </div>
          </form>
        {:else}
          <div class="ei-extras-readonly">
            <div class="ei-ro-row">
              <span>Items subtotal</span>
              <span class="mono-num">
                {formatMinor(detail.summary.items_subtotal_minor, paidCurrency)}
              </span>
            </div>
            {#if detail.summary.tax_minor > 0}
              <div class="ei-ro-row">
                <span>Tax</span>
                <span class="mono-num">
                  +{formatMinor(detail.summary.tax_minor, paidCurrency)}
                </span>
              </div>
            {/if}
            {#if detail.summary.tip_minor > 0}
              <div class="ei-ro-row">
                <span>Tip</span>
                <span class="mono-num">
                  +{formatMinor(detail.summary.tip_minor, paidCurrency)}
                </span>
              </div>
            {/if}
            {#if detail.summary.fee_minor > 0}
              <div class="ei-ro-row">
                <span>Fees</span>
                <span class="mono-num">
                  +{formatMinor(detail.summary.fee_minor, paidCurrency)}
                </span>
              </div>
            {/if}
            {#if detail.summary.discount_minor > 0}
              <div class="ei-ro-row">
                <span>Discount</span>
                <span class="mono-num">
                  −{formatMinor(detail.summary.discount_minor, paidCurrency)}
                </span>
              </div>
            {/if}
          </div>
        {/if}
      </div>
    {/if}
  </div>

  <!-- Breakdown -->
  {#if canAssignOthers}
    <div class="ei-people" data-demo="ei-people">
      <div class="ei-people-head">
        <h3 class="ei-sec-label">Breakdown</h3>
      </div>

      {#each personRows as row (row.member.id)}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="ei-person"
          onpointerenter={() => {
            if (finePointer()) hoveredMemberId = row.member.id;
          }}
          onpointerleave={() => {
            if (hoveredMemberId === row.member.id) hoveredMemberId = null;
          }}
        >
          <span class="ei-av ei-av-on ei-av-md" style={row.style} aria-hidden="true">
            {row.initials}
          </span>

          <div class="ei-who">
            <div class="ei-nm">
              <span class="ei-nm-text">{row.member.display_name}</span>
              {#if row.isYou}
                <span class="ei-you">(you)</span>
              {/if}
            </div>
            <div class="ei-sub">{row.subtext}</div>
          </div>

          <div class={['ei-amt', 'mono-num', row.isZero && 'ei-amt-zero']}>
            {row.formattedShare}
          </div>

          <div class="ei-act">
            {#if row.payState === 'payer'}
              <span class="ei-payer-tag">Paid by</span>
            {:else if row.payState === 'paid'}
              <span class="ei-paid-pill">
                <Icon name="check" size={11} strokeWidth={2.4} />
                <span>Paid</span>
              </span>
            {:else if row.payState === 'payable' && onSettleMember}
              <button
                type="button"
                class="ei-btn-pay"
                disabled={claimCount() > 0}
                onclick={() => onSettleMember(row.member.id, row.remainingMinor)}
              >
                Settle
              </button>
            {/if}
          </div>
        </div>
      {/each}
      {@render unclaimedBreakdown()}
    </div>
  {:else}
    <div class={['ei-people-collapsible', peopleOpen && 'ei-people-open']}>
      <button
        type="button"
        class="ei-people-toggle"
        aria-expanded={peopleOpen}
        onclick={() => (peopleOpen = !peopleOpen)}
      >
        <span class="ei-people-toggle-lbl">Breakdown</span>
        <span class="ei-spacer"></span>
        <span class="ei-right-slot" aria-hidden="true">
          <Icon name="chevron-right" size={14} class="ei-people-chev" />
        </span>
      </button>

      {#if peopleOpen}
        <div class="ei-people-list-self" transition:reveal={{ instant: skipMotion }} {@attach inertWhileClosing}>
          {#each personRows as row (row.member.id)}
            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div
              class="ei-person ei-person-self"
              onpointerenter={() => {
                if (finePointer()) hoveredMemberId = row.member.id;
              }}
              onpointerleave={() => {
                if (hoveredMemberId === row.member.id) hoveredMemberId = null;
              }}
            >
              <span class="ei-av ei-av-on ei-av-md" style={row.style} aria-hidden="true">
                {row.initials}
              </span>

              <div class="ei-who">
                <div class="ei-nm">
                  <span class="ei-nm-text">{row.member.display_name}</span>
                  {#if row.isYou}
                    <span class="ei-you">(you)</span>
                  {/if}
                  {#if row.payState === 'payer'}
                    <span class="ei-payer-tag-inline">Paid the bill</span>
                  {:else if row.payState === 'paid'}
                    <span class="ei-paid-pill-inline">
                      <Icon name="check" size={10} strokeWidth={2.5} />
                      <span>Paid</span>
                    </span>
                  {/if}
                </div>
                <div class="ei-sub">{row.subtext}</div>
              </div>

              <div class={['ei-amt', 'mono-num', row.isZero && 'ei-amt-zero']}>
                {row.formattedShare}
              </div>
            </div>
          {/each}
          {@render unclaimedBreakdown()}
        </div>
      {/if}
    </div>
  {/if}
</div>

{#snippet itemActions(item: ExpenseItem, confirming: boolean, staged: boolean)}
  <div class={['ei-item-actions', confirming && 'ei-confirming']}>
    {#if onUpdateItem || confirming}
      <button
        type="button"
        class="ei-item-act"
        disabled={staged || pendingCount > 0}
        aria-label={confirming ? 'Confirm removal' : `Edit ${item.description}`}
        title={staged ? 'Save or discard claims first' : confirming ? 'Confirm removal' : 'Edit item'}
        onclick={() => confirming ? handleDeleteItemClick(item) : startEditItem(item)}
      >
        <Icon name={confirming ? 'check' : 'edit'} size={13} />
      </button>
    {/if}
    {#if onDeleteItem && detail.items.length > 1}
      <button
        type="button"
        class="ei-item-x"
        disabled={staged || pendingCount > 0}
        aria-label={confirming ? 'Cancel removal' : `Remove ${item.description}`}
        title={staged ? 'Save or discard claims first' : confirming ? 'Cancel removal' : 'Remove item'}
        onclick={() => (confirmingRemoval = confirming ? null : item.id)}
      >
        <Icon name="x" size={13} />
      </button>
    {/if}
  </div>
{/snippet}

{#snippet paperUnclaimed(row: ItemRowViewModel)}
  {#if row.unclaimedUnits > 0}
    <span class="ei-pr-unclaimed">
      {row.unclaimedUnits < row.qty ? `${row.unclaimedUnits} of ${row.qty} unclaimed` : 'Unclaimed'}
    </span>
  {/if}
{/snippet}

{#snippet paperPeople(item: ExpenseItem)}
  {@render paperStack(paperPeopleOf(item))}
{/snippet}

{#snippet paperStack({ people, showCounts }: { people: SharedStripEntry[]; showCounts: boolean })}
  {#if people.length}
    <span
      class={['ei-pr-stack', showCounts && 'ei-pr-stack-counts']}
      role="img"
      aria-label="Shared by {people
        .map((entry) => (showCounts ? `${entry.member.display_name} (${entry.count})` : entry.member.display_name))
        .join(', ')}"
    >
      {#each people as entry (entry.member.id)}
        <span class="ei-pr-person" aria-hidden="true">
          <span class="ei-pr-av" style={entry.style}>{entry.initials}</span>
          {#if showCounts}<span class="ei-pr-cnt mono-num">×{entry.count}</span>{/if}
        </span>
      {/each}
    </span>
  {/if}
{/snippet}

{#snippet unclaimedIndicator(row: ItemRowViewModel)}
  {#if row.unclaimedUnits > 0}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboard access to the tooltip) -->
    <span
      class="ei-unclaimed-icon"
      role="img"
      tabindex="0"
      aria-label={row.unclaimedUnits < row.qty ? `Unclaimed · ${row.unclaimedUnits} of ${row.qty} left` : 'Unclaimed'}
    >
      <Icon name="alert-circle" size={14} />
    </span>
  {/if}
{/snippet}

{#snippet unclaimedBreakdown()}
  {#if itemRows.some((row) => row.unclaimedUnits > 0)}
    <div class={['ei-person', !canAssignOthers && 'ei-person-self']}>
      <span class="ei-av ei-av-md ei-unclaimed-icon" aria-hidden="true">
        <Icon name="alert-circle" size={14} />
      </span>
      <div class="ei-who">
        <div class="ei-nm">Unclaimed</div>
      </div>
      <div class="ei-amt mono-num">
        {formatMinor(displayedSummary.unclaimed_with_extras_minor, paidCurrency)}
      </div>
      {#if canAssignOthers}
        <div class="ei-act"></div>
      {/if}
    </div>
  {/if}
{/snippet}

{#snippet overflowMenuItems()}
  {#if onResetLink}
    <button
      type="button"
      class="ei-menu-item"
      role="menuitem"
      disabled={resettingLink || preparingShare}
      onclick={handleResetLinkClick}
    >
      <Icon name="refresh" size={14} />
      <span>
        Reset share link
        <small>The old link stops working</small>
      </span>
    </button>
  {/if}

  {#if onAddPerson}
    {#if onResetLink}
      <div class="ei-menu-sep"></div>
    {/if}
    {#if addingPerson}
      <form class="ei-menu-form" onsubmit={handleAddPersonSubmit}>
        <input
          bind:this={newPersonInputEl}
          type="text"
          class="ei-inp"
          placeholder="Name, e.g. Mia Chen"
          maxlength="60"
          bind:value={newPersonName}
          readonly={submittingPerson}
          aria-label="Person display name"
        />
        <button
          type="submit"
          class="ei-btn ei-btn-primary"
          disabled={submittingPerson || !newPersonName.trim()}
        >
          Add
        </button>
      </form>
    {:else}
      <button
        type="button"
        class="ei-menu-item"
        role="menuitem"
        onclick={openAddPerson}
      >
        <Icon name="user-plus" size={14} />
        <span>
          Add person
          <small>Appears as a new circle on every item</small>
        </span>
      </button>
    {/if}
  {/if}

  {#if onDeleteExpense}
    {#if onResetLink || onAddPerson}
      <div class="ei-menu-sep"></div>
    {/if}
    <button
      type="button"
      class="ei-menu-item ei-menu-danger"
      role="menuitem"
      disabled={deletingExpense || claimCount() > 0}
      onclick={handleDeleteExpenseClick}
    >
      <Icon name="trash" size={14} />
      <span>
        {confirmDeleteExpense ? 'Confirm delete expense?' : 'Delete expense'}
        {#if confirmDeleteExpense}
          <small>Click again to permanently remove</small>
        {/if}
      </span>
    </button>
  {/if}
{/snippet}

{#snippet selfCheckCircle(state: 'on' | 'part' | 'off')}
  <span
    class={[
      'ei-sc-check',
      state === 'on' && 'ei-sc-check-on',
      state === 'part' && 'ei-sc-check-part',
    ]}
    aria-hidden="true"
  >
    {#if state === 'on'}
      <Icon name="check" size={13} strokeWidth={2.6} />
    {:else if state === 'part'}
      <svg class="ei-sc-half" viewBox="0 0 24 24" width="24" height="24">
        <circle cx="12" cy="12" r="10.25" fill="var(--bg-selected)" stroke="var(--focus-ring)" stroke-width="1.5" />
        <path d="M12 1.75 A10.25 10.25 0 0 0 12 22.25 Z" fill="var(--focus-ring)" />
      </svg>
    {/if}
  </span>
{/snippet}

{#snippet roundsGrid(row: ItemRowViewModel)}
  <div class="ei-rounds-wrap" transition:reveal={{ instant: skipMotion }} {@attach inertWhileClosing}>
    <ItemRoundsGrid
      item={row.item}
      members={roundsMembersFor(row.item)}
      allMembers={members}
      canAssignOthers={canAssignOthers}
      canAddPerson={canAssignOthers && Boolean(onAddPerson)}
      disabled={savingClaims || pendingCount > 0}
      onToggleUnit={(unitIndex, memberId, on) =>
        handleGridToggleUnit(row.item, unitIndex, memberId, on)}
      onToggleColumnAll={(unitIndex) => handleToggleColumnAll(row.item, unitIndex)}
      onToggleItemAll={() => toggleAllClaim(row.item, null)}
      onCycleMember={(memberId) => handleCycleMember(row.item, memberId)}
      onClearMember={(memberId) => handleClearMember(row.item, memberId)}
      onIncrementMember={(memberId) => handleWalkMember(row.item, memberId)}
      onDecrementMember={(memberId) => handleDecrementMember(row.item, memberId)}
      onAddPerson={onAddPerson ? (name) => handleGridAddPerson(name) : undefined}
      onAddDraftChange={gridAddHandler(row.item.id)}
      onNeedIdentity={canSelfClaim ? undefined : onNeedIdentity}
    />
  </div>
{/snippet}

{#snippet sharedStrip(item: ExpenseItem)}
  <div class="ei-strip">
    {#each sharedStripEntries(item) as entry (entry.member.id)}
      {#if entry.isViewer}
        <span class="ei-av-wrap" style={entry.style}>
          <button
            type="button"
            data-demo="ei-claim-{entry.member.id}"
            class={[
              'ei-av',
              entry.count > 0 && 'ei-av-on',
              entry.count === 0 && 'ei-av-off',
              isDimmedByHover(entry.member.id) && 'dim',
            ]}
            style={entry.style}
            title={memberCircleLabel(entry.member.display_name, entry.count, normalizeQty(item))}
            aria-label={memberCircleLabel(entry.member.display_name, entry.count, normalizeQty(item))}
            aria-pressed={entry.count > 0}
            onclick={(e) => {
              e.stopPropagation();
              handleWalkMember(item, entry.member.id);
            }}
          >
            <span>{entry.initials}</span>
            {#if normalizeQty(item) > 1 && entry.count > 0}
              {#key entry.count}
                <span
                  class={[
                    'ei-av-cnt',
                    entry.count === normalizeQty(item) && 'ei-av-cnt-full',
                  ]}
                >
                  {entry.count}
                </span>
              {/key}
            {/if}
          </button>
          {#if normalizeQty(item) > 1 && entry.count > 0}
            <button
              type="button"
              class="ei-av-dec"
              aria-label="Remove 1 unit for {entry.member.display_name}"
              title="Remove 1 unit for {entry.member.display_name}"
              onclick={(e) => {
                e.stopPropagation();
                handleDecrementMember(item, entry.member.id);
                if (entry.count === 1) {
                  e.currentTarget
                    .closest('.ei-av-wrap')
                    ?.querySelector<HTMLElement>('.ei-av')
                    ?.focus();
                }
              }}
            >
              −
            </button>
          {/if}
        </span>
      {:else}
        <span
          class={[
            'ei-av',
            'ei-av-on',
            'ei-av-static',
            isDimmedByHover(entry.member.id) && 'dim',
          ]}
          style={entry.style}
          title={readonlyCircleLabel(entry.member.display_name, entry.count, normalizeQty(item))}
          aria-label={readonlyCircleLabel(entry.member.display_name, entry.count, normalizeQty(item))}
        >
          <span>{entry.initials}</span>
          {#if normalizeQty(item) > 1 && entry.count > 0}
            <span
              class={[
                'ei-av-cnt',
                entry.count === normalizeQty(item) && 'ei-av-cnt-full',
              ]}
            >
              {entry.count}
            </span>
          {/if}
        </span>
      {/if}
    {/each}
  </div>
{/snippet}

<!-- Snippets for Smart Density Claimant Strips -->
{#snippet organizerStrip(item: ExpenseItem, scope: ScopeViewModel)}
  <div class="ei-strip">
    {#if members.length <= 5}
      {#each scope.allMemberEntries as entry (entry.member.id)}
        {@render avatarButton(item, entry)}
      {/each}
      {#if inlineAddItemId === item.id && onAddPerson}
        <form class="ei-inline-add-form" onsubmit={(e) => submitInlineAdd(item.id, e)}>
          <input
            bind:this={inlineAddEl}
            type="text"
            class="ei-inp ei-inline-add-inp"
            placeholder="Name…"
            maxlength="60"
            autocomplete="off"
            bind:value={inlineAddName}
            readonly={submittingPerson}
            aria-label="New person name"
            onblur={handleInlineAddBlur}
            onkeydown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                cancelInlineAdd();
              }
            }}
          />
          <button
            type="button"
            class="ei-inline-add-cancel"
            aria-label="Cancel adding person"
            title="Cancel"
            onclick={() => cancelInlineAdd()}
          >
            <Icon name="x" size={13} />
          </button>
        </form>
      {:else}
        <button
          type="button"
          data-demo="ei-claim-all"
          class={['ei-pill', scope.allOn && 'ei-pill-on']}
          aria-pressed={scope.allOn}
          title={scope.allOn
            ? `Clear everyone from ${scope.label}`
            : `Everyone shared ${scope.label}`}
          onclick={(e) => {
            e.stopPropagation();
            toggleAllClaim(item, null);
          }}
        >
          <span>All</span>
        </button>
        {#if onAddPerson}
          <button
            type="button"
            class="ei-inline-add-btn"
            data-inline-add-trigger={item.id}
            aria-label="Add person"
            title="Add person"
            onclick={(e) => {
              e.stopPropagation();
              openInlineAdd(item.id);
            }}
          >
            <Icon name="plus" size={13} />
          </button>
        {/if}
      {/if}
    {:else if scope.allOn}
      <button
        type="button"
        class={['ei-pill', 'ei-pill-on']}
        aria-pressed={true}
        title="Clear everyone from {scope.label}"
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, null);
        }}
      >
        <Icon name="check" size={11} strokeWidth={2.4} />
        <span>All {members.length}</span>
      </button>
      <button
        type="button"
        class={[
          'ei-av',
          'ei-av-plus',
          scope.pickerOpen && 'ei-av-plus-open',
        ]}
        aria-label="Choose who had {scope.label}"
        aria-expanded={scope.pickerOpen}
        title="Choose people"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, null, e.currentTarget);
        }}
      >
        <Icon name="plus" size={12} />
      </button>
    {:else if scope.singleExcluded}
      <button
        type="button"
        class={['ei-pill', 'ei-pill-except']}
        title="Everyone except {scope.singleExcluded.member.display_name}. Tap to adjust"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, null, e.currentTarget);
        }}
      >
        <span>All except</span>
        <span class="ei-av ei-av-off ei-ex-av" style={scope.singleExcluded.style}>
          {scope.singleExcluded.initials}
        </span>
        <span class="ei-ex-name">{scope.singleExcluded.firstName}</span>
      </button>
      <button
        type="button"
        class={['ei-pill']}
        aria-pressed={false}
        title="Everyone shared {scope.label}"
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, null);
        }}
      >
        <span>All</span>
      </button>
      <button
        type="button"
        class={[
          'ei-av',
          'ei-av-plus',
          scope.pickerOpen && 'ei-av-plus-open',
        ]}
        aria-label="Choose who had {scope.label}"
        aria-expanded={scope.pickerOpen}
        title="Choose people"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, null, e.currentTarget);
        }}
      >
        <Icon name="plus" size={12} />
      </button>
    {:else}
      {#each scope.shownClaimedEntries as entry (entry.member.id)}
        {@render avatarButton(item, entry)}
      {/each}
      {#if scope.extraClaimedCount > 0}
        <button
          type="button"
          class={['ei-av', 'ei-av-more', 'mono-num']}
          title="{scope.extraClaimedCount} more · tap to see everyone"
          onclick={(e) => {
            e.stopPropagation();
            openPicker(item.id, null, e.currentTarget);
          }}
        >
          +{scope.extraClaimedCount}
        </button>
      {/if}
      <button
        type="button"
        class={['ei-pill']}
        aria-pressed={false}
        title="Everyone shared {scope.label}"
        onclick={(e) => {
          e.stopPropagation();
          toggleAllClaim(item, null);
        }}
      >
        <span>All</span>
      </button>
      <button
        type="button"
        class={[
          'ei-av',
          'ei-av-plus',
          scope.pickerOpen && 'ei-av-plus-open',
        ]}
        aria-label="Choose who had {scope.label}"
        aria-expanded={scope.pickerOpen}
        title="Choose people"
        onclick={(e) => {
          e.stopPropagation();
          openPicker(item.id, null, e.currentTarget);
        }}
      >
        <Icon name="plus" size={12} />
      </button>
    {/if}
  </div>
{/snippet}

{#snippet avatarButton(item: ExpenseItem, entry: ScopeAvatarEntry)}
  <span class="ei-av-wrap" style={entry.style}>
    <button
      type="button"
      data-demo="ei-claim-{entry.member.id}"
      class={[
        'ei-av',
        entry.state === 'on' && 'ei-av-on',
        entry.state === 'off' && 'ei-av-off',
        entry.state === 'part' && 'ei-av-part',
        isDimmedByHover(entry.member.id) && 'dim',
      ]}
      style={entry.style}
      title={entry.title}
      aria-label={entry.title}
      aria-pressed={entry.count > 0}
      onclick={(e) => {
        e.stopPropagation();
        handleWalkMember(item, entry.member.id);
      }}
    >
      <span>{entry.initials}</span>
      {#if entry.scopeQty > 1 && entry.count > 0}
        {#key entry.count}
          <span class={['ei-av-cnt', entry.count === entry.scopeQty && 'ei-av-cnt-full']}>
            {entry.count}
          </span>
        {/key}
      {/if}
    </button>
    {#if entry.scopeQty > 1 && entry.count > 0}
      <button
        type="button"
        class="ei-av-dec"
        aria-label="Remove 1 unit for {entry.member.display_name}"
        title="Remove 1 unit for {entry.member.display_name}"
        onclick={(e) => {
          e.stopPropagation();
          const wrap = e.currentTarget.closest('.ei-av-wrap');
          const strip = e.currentTarget.closest('.ei-strip');
          const wasLastUnit = entry.count === 1;
          handleDecrementMember(item, entry.member.id);
          if (wasLastUnit) {
            void tick().then(() => {
              const avatar = wrap?.querySelector<HTMLElement>('.ei-av');
              if (avatar?.isConnected) {
                avatar.focus({ preventScroll: true });
              } else {
                strip
                  ?.querySelector<HTMLElement>('.ei-av-plus')
                  ?.focus({ preventScroll: true });
              }
            });
          }
        }}
      >
        −
      </button>
    {/if}
  </span>
{/snippet}

<!-- Portaled Mobile Overflow Menu Bottom Sheet (< 640px) -->
{#if menuOpen && showOverflowMenu && isNarrowViewport}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div {@attach portal} class="ei-sheet-backdrop" onclick={menuOverlay.requestClose}></div>
  <div
    {@attach portal}
    bind:this={menuEl}
    class="ei-menu ei-menu-sheet"
    role="menu"
    aria-label="More actions"
  >
    <div class="ei-sheet-handle" aria-hidden="true"><span></span></div>
    {@render overflowMenuItems()}
  </div>
{/if}

<!-- Portaled Member Picker Popover (Desktop) / Bottom Sheet (< 640px) -->
{#if picker && pickerTarget}
  {#if isNarrowViewport}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <div {@attach portal} class="ei-sheet-backdrop" onclick={() => (picker = null)}></div>
  {/if}
  <div
    {@attach portal}
    bind:this={pickerEl}
    class={[
      'ei-picker',
      pickerPlacedAbove && !isNarrowViewport && 'ei-picker-above',
      isNarrowViewport && 'ei-picker-sheet',
    ]}
    style={isNarrowViewport ? '' : pickerStyle}
    role="dialog"
    tabindex="-1"
    aria-label="Who had {pickerTarget.label}"
  >
    {#if isNarrowViewport}
      <div class="ei-sheet-handle" aria-hidden="true"><span></span></div>
    {/if}
    <div class="ei-pk-head">
      <span class="ei-pk-title" title={pickerTarget.label}>{pickerTarget.label}</span>
      <button
        type="button"
        class="ei-pk-link"
        onclick={() =>
          pickerTarget &&
          setScopeClaims(pickerTarget.item, [], pickerTarget.unitIndex, { all: true })}
      >
        All
      </button>
      <span class="ei-pk-dot" aria-hidden="true">·</span>
      <button
        type="button"
        class="ei-pk-link"
        onclick={() =>
          pickerTarget && setScopeClaims(pickerTarget.item, [], pickerTarget.unitIndex)}
      >
        Clear
      </button>
    </div>
    <div class="ei-pk-list">
      {#each pickerTarget.rows as row (row.member.id)}
        <button
          type="button"
          class={['ei-pk-row', row.state === 'off' && 'ei-pk-row-off']}
          role="menuitemcheckbox"
          aria-checked={row.state === 'on'}
          onclick={() => {
            if (!pickerTarget) return;
            if (
              pickerTarget.unitIndex === null &&
              normalizeQty(pickerTarget.item) >= 2
            ) {
              handleWalkMember(pickerTarget.item, row.member.id);
            } else {
              toggleMemberClaim(
                pickerTarget.item,
                row.member.id,
                pickerTarget.unitIndex,
              );
            }
          }}
        >
          <span
            class={[
              'ei-av',
              'ei-av-sm',
              row.state !== 'off' ? 'ei-av-on' : 'ei-av-off',
            ]}
            style={row.style}
            aria-hidden="true"
          >
            {row.initials}
          </span>
          <span class="ei-pk-name">{row.member.display_name}</span>
          {#if row.state === 'part'}
            <span class="ei-pk-frac mono-num">{row.count}/{row.scopeQty}</span>
          {/if}
          <span class="ei-pk-check" aria-hidden="true">
            {#if row.state === 'on'}
              <Icon name="check" size={13} strokeWidth={2.4} />
            {/if}
          </span>
        </button>
      {/each}
    </div>
    {#if onAddPerson}
      {#if pickerAddOpen}
        <form class="ei-pk-add-form" onsubmit={submitPickerAdd}>
          <input
            bind:this={pickerAddEl}
            type="text"
            class="ei-inp ei-pk-add-inp"
            placeholder="Name…"
            maxlength="60"
            autocomplete="off"
            bind:value={pickerAddName}
            readonly={submittingPerson}
            aria-label="New person name"
            onblur={handlePickerAddBlur}
            onkeydown={(e) => {
              if (e.key === 'Escape') {
                e.preventDefault();
                e.stopPropagation();
                cancelPickerAdd();
              }
            }}
          />
          <button
            type="button"
            class="ei-inline-add-cancel"
            aria-label="Cancel adding person"
            title="Cancel"
            onclick={() => cancelPickerAdd()}
          >
            <Icon name="x" size={13} />
          </button>
        </form>
      {:else}
        <button
          type="button"
          class="ei-pk-row ei-pk-add"
          data-picker-add-trigger="true"
          onclick={() => openPickerAdd()}
        >
          <Icon name="plus" size={12} />
          <span>Add person…</span>
        </button>
      {/if}
    {/if}
  </div>
{/if}

<!-- Receipt Lightbox -->
<ReceiptLightbox
  open={receiptLightboxOpen && Boolean(detail.receipt_id)}
  src={detail.receipt_id ? api.receipts.getImageUrl(detail.receipt_id) : null}
  alt={`Receipt for ${detail.expense.title}`}
  title={detail.expense.title}
  onClose={() => (receiptLightboxOpen = false)}
/>

<style>
  .ei-sheet {
    /* Sections open and close in this time (`REVEAL_MS`), and their chevrons turn with them. */
    --reveal-duration: 200ms;
    display: flex;
    flex-direction: column;
    min-height: 0;
    color: var(--ink-primary);
    background: var(--bg-canvas);
  }

  .ei-spacer {
    flex: 1;
    min-width: 4px;
  }

  /* ---------- Header ---------- */
  .ei-head {
    padding: 16px 18px 14px;
    border-bottom: 1px solid var(--border-hairline);
    position: relative;
  }

  .ei-sheet-variant .ei-head {
    padding-top: 14px;
  }

  .ei-title-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .ei-title {
    font-size: 15px;
    font-weight: 600;
    line-height: 1.3;
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* Phone: Share and Copy link would squeeze the title, so it takes its own line */
  @media (max-width: 639px) {
    .ei-title-row.ei-has-share {
      flex-wrap: wrap;
    }

    .ei-has-share .ei-title {
      flex-basis: 100%;
    }
  }

  .ei-total {
    font-size: 24px;
    font-weight: 600;
    letter-spacing: -0.02em;
    margin-top: 8px;
    line-height: 1.15;
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }

  .ei-head-body {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    margin-top: 6px;
  }

  .ei-head-info {
    min-width: 0;
    flex: 1;
  }

  .ei-total-fx {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  .ei-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--ink-secondary);
    font-size: 12px;
    margin-top: 5px;
    flex-wrap: wrap;
  }

  .ei-dot-sep {
    color: var(--ink-muted);
  }

  .ei-paid-by {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  .ei-payer-name {
    color: var(--ink-primary);
    font-weight: 500;
  }

  /* ---------- Buttons ---------- */
  .ei-btn {
    height: 28px;
    padding: 0 10px;
    border-radius: 6px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-size: 12px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    white-space: nowrap;
    color: var(--ink-primary);
    flex-shrink: 0;
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .ei-btn:active:not(:disabled) {
    transform: scale(0.97);
  }

  .ei-btn-sm {
    height: 26px;
    padding: 0 9px;
    font-size: 12px;
  }

  .ei-btn-icon {
    width: 28px;
    padding: 0;
  }

  .ei-btn-active {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .ei-btn-copied {
    color: var(--pos-ink);
    border-color: var(--pos-border);
    background: var(--pos-bg);
  }

  .ei-btn-copied:hover:not(:disabled) {
    color: var(--pos-ink);
    border-color: var(--pos-border);
    background: var(--pos-bg);
  }

  .ei-btn-primary {
    background: var(--action-primary);
    color: var(--ink-inverse);
    border-color: var(--action-primary);
  }

  .ei-btn-primary:hover:not(:disabled) {
    background: var(--action-primary-hover);
    border-color: var(--action-primary-hover);
  }

  /* ---------- Overflow Menu ---------- */
  .ei-menu {
    position: absolute;
    right: 14px;
    top: 46px;
    width: 236px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-hairline);
    border-radius: 10px;
    box-shadow: var(--shadow-popover);
    padding: 4px;
    z-index: var(--z-popover);
    animation: ei-menu-in 150ms var(--ease-out);
    transform-origin: top right;
  }

  @keyframes ei-menu-in {
    from {
      opacity: 0;
      transform: scale(0.96) translateY(-3px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  .ei-menu-item {
    display: flex;
    align-items: center;
    gap: 9px;
    width: 100%;
    min-height: 32px;
    padding: 6px 8px;
    border-radius: 6px;
    font-size: 12.5px;
    text-align: left;
    color: var(--ink-primary);
    transition: background var(--dur-fast) var(--ease-out), color var(--dur-fast);
  }

  .ei-menu-item:hover:not(:disabled) {
    background: var(--bg-hover);
  }

  .ei-menu-item small {
    display: block;
    font-size: 11px;
    color: var(--ink-muted);
    margin-top: 1px;
  }

  .ei-menu-danger:hover:not(:disabled) {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .ei-menu-danger:hover:not(:disabled) small {
    color: var(--neg-ink);
    opacity: 0.85;
  }

  .ei-menu-sep {
    height: 1px;
    background: var(--border-hairline);
    margin: 4px;
  }

  .ei-menu-form {
    display: flex;
    gap: 6px;
    padding: 6px;
  }

  /* ---------- Inline Error Notice ---------- */
  .ei-error {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin: 10px 14px 2px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
    font-size: 12px;
    line-height: 1.4;
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-error-body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .ei-error-code {
    font-size: 10px;
    padding: 1px 5px;
    border-radius: 4px;
    border: 1px solid var(--neg-border);
    background: rgba(255, 255, 255, 0.7);
  }

  .ei-error-dismiss {
    width: 20px;
    height: 20px;
    border-radius: 4px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--neg-ink);
    flex-shrink: 0;
  }

  .ei-error-dismiss:hover {
    background: rgba(225, 29, 72, 0.1);
  }

  /* ---------- Avatars ---------- */
  .ei-av {
    --size: 30px;
    position: relative;
    width: var(--size);
    height: var(--size);
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.01em;
    line-height: 1;
    user-select: none;
    -webkit-user-select: none;
    transition:
      background var(--dur-normal) var(--ease-out),
      border-color var(--dur-normal) var(--ease-out),
      color var(--dur-normal) var(--ease-out),
      opacity var(--dur-normal) var(--ease-out),
      transform var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-normal) var(--ease-out);
  }

  .ei-av-on {
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1.5px var(--av-border, solid) var(--av-ring);
  }

  .ei-av-off {
    background: var(--bg-canvas);
    color: var(--ink-muted);
    border: 1px solid var(--border-hairline);
  }

  button.ei-av-off:hover {
    border-color: var(--av-ring);
    color: var(--av-ink);
  }

  button.ei-av-on:hover {
    border-color: var(--av-dot);
  }

  button.ei-av:active {
    transform: scale(0.91);
  }

  .ei-av.dim {
    opacity: 0.28;
  }

  .ei-av-static {
    opacity: 0.55;
    cursor: default;
  }

  .ei-av-part {
    background: color-mix(in srgb, var(--av-bg) 70%, #ffffff);
    color: var(--av-ink);
    border: 1px solid transparent;
  }

  .ei-av-wrap {
    position: relative;
    display: inline-flex;
    flex-shrink: 0;
  }

  /* Bottom-right walk count on multi-unit circles; solid once every unit is theirs. */
  .ei-av-cnt {
    position: absolute;
    right: -6px;
    bottom: -5px;
    min-width: 16px;
    height: 16px;
    padding: 0 4px;
    border-radius: 9999px;
    display: inline-grid;
    place-items: center;
    background: #fff;
    border: 1px solid var(--av-ring);
    color: var(--av-ink);
    font-family: var(--font-mono);
    font-size: 9px;
    font-weight: 700;
    line-height: 1;
    box-shadow: 0 0 0 2px var(--bg-canvas);
    pointer-events: none;
    z-index: 2;
    animation: eiCntPop 180ms var(--ease-out);
  }

  .ei-av-cnt-full {
    background: var(--av-ink);
    border-color: var(--av-ink);
    color: #fff;
  }

  @keyframes eiCntPop {
    0% {
      transform: scale(0.4);
    }
    60% {
      transform: scale(1.15);
    }
    100% {
      transform: scale(1);
    }
  }

  /* Bottom-left −1 chip: desktop fine-pointer hover only, never a touch target. */
  .ei-av-dec {
    display: none;
    position: absolute;
    left: -6px;
    bottom: -5px;
    width: 16px;
    height: 16px;
    padding: 0;
    border-radius: 9999px;
    place-items: center;
    background: #fff;
    border: 1px solid var(--border-strong);
    color: var(--ink-secondary);
    font-size: 11px;
    line-height: 1;
    box-shadow: 0 0 0 2px var(--bg-canvas);
    cursor: pointer;
    z-index: 3;
  }

  .ei-av-dec:hover {
    color: var(--neg-ink);
    border-color: var(--neg-border);
    background: var(--neg-bg);
  }

  @media (hover: hover) and (pointer: fine) {
    .ei-av-wrap,
    .ei-av-static {
      /* 80ms delay on closing prevents gap flicker while sweeping across chips. */
      transition: transform 180ms var(--ease-out) 80ms;
    }

    /* Invisible hover bridge across the 8px strip gap; wider on the left while parted.
       The button and dec paint above it (dom order, dec z-index 3), so it never
       blocks clicks meant for a neighbouring circle. */
    .ei-av-wrap::before {
      content: '';
      position: absolute;
      inset: -4px;
    }
    .ei-av-wrap:has(> .ei-av-dec):hover::before {
      left: -12px;
    }

    .ei-av-dec {
      display: inline-grid;
      opacity: 0;
      pointer-events: none;
      transform: translateX(4px) scale(0.6);
      transition:
        opacity var(--dur-fast) var(--ease-out),
        transform 180ms var(--ease-out),
        color var(--dur-fast) var(--ease-out),
        border-color var(--dur-fast) var(--ease-out),
        background var(--dur-fast) var(--ease-out);
    }

    /* Hover wins; keyboard focus reveals only when nothing in the strip is hovered. */
    .ei-av-wrap:hover .ei-av-dec,
    .ei-strip:not(:has(.ei-av-wrap:hover)) .ei-av-wrap:has(:focus-visible) .ei-av-dec {
      opacity: 1;
      pointer-events: auto;
      transform: none;
    }

    /* Part ONLY chips to the left of a hovered/keyboard-focused chip that has a − badge.
       Never nest :has() inside :has(); sibling combinators with direct children instead. */
    :is(.ei-av-wrap, .ei-av-static):has(~ .ei-av-wrap:hover > .ei-av-dec),
    .ei-strip:not(:has(.ei-av-wrap:hover)) :is(.ei-av-wrap, .ei-av-static):has(~ .ei-av-wrap > .ei-av:focus-visible + .ei-av-dec),
    .ei-strip:not(:has(.ei-av-wrap:hover)) :is(.ei-av-wrap, .ei-av-static):has(~ .ei-av-wrap > .ei-av-dec:focus-visible) {
      transform: translateX(-8px);
      transition-delay: 0ms;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .ei-av-wrap,
    .ei-av-static,
    .ei-av-dec {
      transition: none;
    }
  }

  .ei-av-sm {
    --size: 24px;
    font-size: 9px;
  }

  .ei-av-xs {
    --size: 20px;
    font-size: 7.5px;
    letter-spacing: 0;
    border-width: 1px;
  }

  .ei-av-md {
    --size: 30px;
    font-size: 10.5px;
  }

  .ei-av-plus {
    background: var(--bg-canvas);
    color: var(--ink-muted);
    border: 1px dashed var(--border-strong);
  }

  .ei-av-plus:hover {
    color: var(--ink-primary);
    border-style: solid;
    background: var(--bg-hover);
  }

  .ei-av-plus-open {
    color: var(--ink-primary);
    border-style: solid;
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .ei-av-more {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    border: 1px solid var(--border-hairline);
    font-size: 10px;
  }

  button.ei-av-more:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  /* ---------- Pills & Strip ---------- */
  .ei-strip {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    min-width: 0;
  }

  .ei-inline-add-btn {
    position: relative;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    display: inline-grid;
    place-items: center;
    background: transparent;
    border: 1px solid transparent;
    color: var(--ink-muted);
    flex-shrink: 0;
    cursor: pointer;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-inline-add-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-inline-add-btn:active {
    transform: scale(0.91);
  }

  /* Base field styles live above their variants below (.ei-inp.ei-step-inp etc.). */
  .ei-inp {
    height: 30px;
    width: 100%;
    border: 1px solid var(--border-hairline);
    border-radius: 6px;
    padding: 0 8px;
    background: var(--bg-canvas);
    color: var(--ink-primary);
    outline: none;
    font-size: 12.5px;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out);
  }

  .ei-inp:focus {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .ei-inp::placeholder {
    color: var(--ink-muted);
  }

  .ei-inline-add-form {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: 1 1 150px;
    min-width: 0;
    max-width: 210px;
    animation: ei-unfold 160ms var(--ease-out);
  }

  .ei-inp.ei-inline-add-inp {
    border-radius: 9999px;
    padding: 0 12px;
    min-width: 0;
  }

  .ei-inline-add-cancel {
    position: relative;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    display: inline-grid;
    place-items: center;
    background: transparent;
    border: 1px solid transparent;
    color: var(--ink-muted);
    flex-shrink: 0;
    cursor: pointer;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-inline-add-cancel:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-inline-add-cancel:active {
    transform: scale(0.91);
  }

  .ei-rounds-wrap {
    margin-top: 10px;
  }

  .ei-pill {
    height: 26px;
    min-width: 44px;
    padding: 0 10px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    white-space: nowrap;
    flex-shrink: 0;
    user-select: none;
    -webkit-user-select: none;
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  button.ei-pill:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  button.ei-pill:active {
    transform: scale(0.95);
  }

  .ei-pill-on {
    background: var(--bg-selected);
    border-color: var(--accent-border);
    color: var(--accent-ink);
  }

  button.ei-pill-on:hover {
    border-color: var(--accent-border-strong);
    color: #1e40af;
  }

  .ei-pill-except {
    color: var(--ink-primary);
    padding-left: 10px;
    padding-right: 6px;
    gap: 5px;
  }

  .ei-pill-except .ei-ex-av {
    --size: 18px;
    font-size: 7.5px;
  }

  .ei-ex-name {
    max-width: 88px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--ink-muted);
    text-decoration: line-through;
    text-decoration-color: var(--border-strong);
  }

  /* ---------- Line Items ---------- */
  .ei-items {
    padding: 6px 8px 4px;
  }

  .ei-mode-self .ei-items {
    padding: 0;
  }

  .ei-items-hint {
    margin: 0;
    padding: 6px 10px 2px;
    font-size: 12px;
    color: var(--ink-muted);
  }

  .ei-mode-self .ei-items-hint {
    padding: 12px 18px 2px;
  }

  .ei-item {
    position: relative;
    padding: 10px 10px 11px;
    border-bottom: 1px solid var(--border-subtle);
    border-radius: 8px;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-item:hover {
    background: var(--bg-sidebar);
  }

  .ei-unclaimed-icon {
    display: inline-flex;
    flex-shrink: 0;
    position: relative;
    color: var(--neg-ink);
  }

  .ei-unclaimed-icon[aria-label]:is(:hover, :focus-visible)::after {
    content: attr(aria-label);
    position: absolute;
    left: 0;
    top: calc(100% + 4px);
    z-index: var(--z-popover);
    padding: 4px 8px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-popover);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11.5px;
    font-weight: 600;
    pointer-events: none;
    white-space: nowrap;
  }

  /* Self-claim mode rows: native mobile sheet feel */
  .ei-item-selfclaim {
    padding: 13px 18px 14px;
    border-radius: 0;
    user-select: none;
    -webkit-user-select: none;
    -webkit-tap-highlight-color: transparent;
  }

  .ei-item-selfclaim:hover {
    background: var(--bg-sidebar);
  }

  .ei-item-self-on,
  .ei-item-self-part {
    background: color-mix(in srgb, var(--bg-selected) 46%, transparent);
  }

  .ei-item-self-on:hover,
  .ei-item-self-part:hover {
    background: color-mix(in srgb, var(--bg-selected) 78%, transparent);
  }

  .ei-item-selfclaim .ei-item-name {
    font-size: 15px;
  }

  .ei-item-selfclaim .ei-item-amt {
    font-size: 14.5px;
  }

  .ei-sc-check {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    border: 1.5px solid var(--border-strong);
    background: var(--bg-canvas);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    color: var(--ink-inverse);
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-sc-check-on {
    background: var(--focus-ring);
    border-color: var(--focus-ring);
  }

  .ei-sc-check-part {
    border: none;
    background: transparent;
  }

  .ei-sc-half {
    display: block;
    width: 24px;
    height: 24px;
  }

  .ei-item-top {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 20px;
  }

  .ei-item-name {
    flex: 0 1 auto;
    min-width: 0;
    font-weight: 500;
    font-size: 13.5px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-item-price {
    margin-left: auto;
    flex-shrink: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
  }

  .ei-item-amt {
    font-size: 13px;
    font-weight: 500;
    line-height: 16px;
    flex-shrink: 0;
    text-align: right;
  }

  .ei-item-unit {
    font-size: 10.5px;
    line-height: 12px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  /* Qty + title + chevron as one quiet toggle; the name span inside keeps its exact text. */
  .ei-qty {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    margin-left: -2px;
    padding: 3px 6px 3px 2px;
    border: 1px solid transparent;
    border-radius: 6px;
    background: transparent;
    font: inherit;
    color: var(--ink-primary);
    text-align: left;
    cursor: pointer;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }

  .ei-qty:hover {
    background: var(--bg-hover);
  }

  /* Qty-1 shared row toggle: spans indicator, name, price and check circle without nested buttons. */
  .ei-qty1-toggle {
    position: relative;
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1;
    width: 100%;
    min-width: 0;
    margin: -3px -4px;
    padding: 3px 4px;
    border: 1px solid transparent;
    border-radius: 6px;
    background: transparent;
    font: inherit;
    color: var(--ink-primary);
    text-align: left;
    cursor: pointer;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }

  .ei-qty1-toggle:hover {
    background: var(--bg-hover);
  }

  .ei-qty1-toggle:active {
    background: var(--bg-selected);
  }

  .ei-qty:active {
    background: var(--bg-selected);
  }

  .ei-qty-open {
    background: var(--bg-subtle);
  }

  .ei-qty-num {
    font-family: var(--font-mono);
    font-size: 12px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .ei-chev {
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: transform var(--reveal-duration) var(--ease-out);
  }

  .ei-qty:hover .ei-chev {
    color: var(--ink-primary);
  }

  .ei-qty-open .ei-chev {
    transform: rotate(90deg);
  }

  /* Quick-select strip under the title line. */
  .ei-item-sub {
    display: flex;
    gap: 6px;
    margin-top: 9px;
    align-items: center;
    flex-wrap: wrap;
    min-width: 0;
  }

  .ei-item-actions {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    flex-shrink: 0;
  }

  .ei-item-act,
  .ei-item-x {
    width: 24px;
    height: 24px;
    border-radius: 5px;
    color: var(--ink-muted);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out);
  }

  .ei-item-act:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-item-x:hover {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .ei-confirming .ei-item-act {
    color: var(--pos-ink);
    background: var(--pos-bg);
  }

  .ei-confirming .ei-item-x {
    color: var(--ink-secondary);
  }

  @media (prefers-reduced-motion: no-preference) {
    .ei-confirming button {
      animation: reveal-actions 150ms var(--ease-out);
    }
    @keyframes reveal-actions {
      from { transform: translateX(-5px); opacity: 0.35; }
    }
  }

  @media (hover: hover) and (min-width: 640px) {
    .ei-item-actions {
      opacity: 0;
      transition: opacity var(--dur-fast) var(--ease-out);
    }
    .ei-item:hover .ei-item-actions,
    .ei-item:focus-within .ei-item-actions,
    .ei-item-actions.ei-confirming {
      opacity: 1;
    }
  }

  @keyframes ei-unfold {
    from {
      opacity: 0;
      transform: translateY(-4px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  /* ---------- Inline Add / Edit Form ---------- */
  .ei-add-btn {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--ink-secondary);
    font-size: 12.5px;
    font-weight: 500;
    padding: 8px 10px;
    border-radius: 8px;
    width: 100%;
    transition: background var(--dur-fast) var(--ease-out), color var(--dur-fast);
  }

  .ei-add-btn:hover {
    background: var(--bg-sidebar);
    color: var(--ink-primary);
  }

  .ei-add-form {
    padding: 10px;
    border-radius: 10px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-subtle);
    margin: 6px 0;
    animation: ei-unfold 180ms var(--ease-out);
  }

  .ei-add-grid {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ei-add-row2 {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .ei-stepper {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
    border: 1px solid var(--border-hairline);
    border-radius: 6px;
    background: var(--bg-canvas);
    overflow: hidden;
    transition:
      border-color var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out);
  }

  .ei-stepper:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .ei-step-btn {
    position: relative;
    width: 28px;
    height: 30px;
    display: grid;
    place-items: center;
    background: transparent;
    color: var(--ink-secondary);
    flex-shrink: 0;
    cursor: pointer;
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast) var(--ease-out);
  }

  .ei-step-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ei-step-btn:active:not(:disabled) {
    transform: scale(0.91);
  }

  .ei-step-btn:disabled {
    opacity: 0.45;
    cursor: default;
  }

  .ei-inp.ei-step-inp {
    width: 44px;
    height: 30px;
    border: none;
    border-radius: 0;
    background: transparent;
    text-align: center;
    padding: 0 2px;
  }

  .ei-inp.ei-step-inp:focus {
    box-shadow: none;
  }

  .ei-add-row2 .ei-money {
    flex: 0 1 150px;
    min-width: 110px;
  }

  .ei-add-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin-left: auto;
    flex-shrink: 0;
  }

  .ei-add-hint {
    font-size: 11.5px;
    color: var(--ink-muted);
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-money {
    position: relative;
  }

  .ei-money-pre {
    position: absolute;
    left: 8px;
    top: 50%;
    transform: translateY(-50%);
    color: var(--ink-muted);
    font-family: var(--font-mono);
    font-size: 11.5px;
    pointer-events: none;
  }

  /* Clear of the symbol, whatever its length, with room for 12345.67 after it. */
  .ei-money .ei-inp {
    --pad-left: max(var(--ei-money-pad, 24px), calc(var(--ei-symbol-width, 0px) + 13px));
    padding-left: var(--pad-left);
    min-width: calc(var(--pad-left) + 8ch + 10px);
  }

  .ei-money .ei-inp-disc {
    --ei-money-pad: 30px;
  }

  /* ---------- Tax & Tip Row ---------- */
  .ei-extras {
    border-top: 1px solid var(--border-hairline);
  }

  .ei-extras-row {
    display: flex;
    align-items: center;
    width: 100%;
    min-height: 44px;
    padding: 11px 18px;
    gap: 8px;
    color: var(--ink-secondary);
    text-align: left;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-mode-self .ei-extras-row {
    gap: 12px;
    min-height: 52px;
  }

  .ei-right-slot {
    width: 24px;
    height: 24px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    color: var(--ink-muted);
  }

  .ei-extras-row:hover {
    background: var(--bg-sidebar);
  }

  .ei-extras-lbl {
    color: var(--ink-primary);
    font-weight: 500;
    font-size: 13px;
    white-space: nowrap;
  }

  .ei-mode-self .ei-extras-lbl,
  .ei-mode-self .ei-extras-val {
    font-size: 14px;
  }

  .ei-extras-detail {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  .ei-extras-val {
    color: var(--ink-primary);
    font-weight: 500;
    font-size: 13px;
    white-space: nowrap;
    text-align: right;
  }

  .ei-extras-row :global(.ei-extras-chev) {
    color: var(--ink-muted);
    transition: transform var(--reveal-duration) var(--ease-out);
  }

  .ei-extras-open .ei-extras-row :global(.ei-extras-chev) {
    transform: rotate(90deg);
  }

  .ei-extras-form {
    padding: 2px 18px 14px;
  }

  .ei-extras-grid {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px 12px;
  }

  .ei-field label {
    display: block;
    font-size: 11px;
    color: var(--ink-muted);
    margin-bottom: 4px;
    font-weight: 500;
  }

  .ei-extras-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    margin-top: 10px;
  }

  .ei-extras-readonly {
    padding: 2px 18px 14px;
    display: flex;
    flex-direction: column;
    gap: 5px;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .ei-ro-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }

  /* ---------- Breakdown ---------- */
  .ei-people {
    border-top: 1px solid var(--border-hairline);
    padding: 12px 8px 14px;
  }

  .ei-people-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 0 10px 6px;
    min-width: 0;
  }

  .ei-sec-label {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-muted);
    letter-spacing: 0.05em;
    text-transform: uppercase;
  }

  .ei-person {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 10px;
  }

  .ei-who {
    flex: 1;
    min-width: 0;
  }

  .ei-nm {
    font-weight: 500;
    font-size: 13px;
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }

  .ei-nm-text {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .ei-you {
    color: var(--ink-muted);
    font-weight: 400;
    flex-shrink: 0;
  }

  .ei-sub {
    font-size: 11.5px;
    color: var(--ink-muted);
    margin-top: 1px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .ei-amt {
    font-size: 13px;
    font-weight: 500;
    flex-shrink: 0;
  }

  .ei-amt-zero {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .ei-act {
    min-width: 58px;
    display: flex;
    justify-content: flex-end;
    flex-shrink: 0;
  }

  .ei-payer-tag {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .ei-paid-pill {
    height: 24px;
    padding: 0 8px;
    border-radius: 6px;
    font-size: 11.5px;
    font-weight: 500;
    white-space: nowrap;
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .ei-btn-pay {
    height: 24px;
    padding: 0 9px;
    font-size: 11.5px;
    border-radius: 6px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-weight: 500;
    white-space: nowrap;
    transition:
      background var(--dur-fast) var(--ease-out),
      border-color var(--dur-fast) var(--ease-out),
      transform var(--dur-fast);
  }

  .ei-btn-pay:hover {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }

  .ei-btn-pay:active {
    transform: scale(0.96);
  }

  /* ---------- Collapsible Breakdown ---------- */
  .ei-people-collapsible {
    border-top: 1px solid var(--border-hairline);
  }

  .ei-people-toggle {
    display: flex;
    align-items: center;
    width: 100%;
    min-height: 52px;
    padding: 11px 18px;
    gap: 6px;
    text-align: left;
    color: var(--ink-primary);
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-people-toggle:hover {
    background: var(--bg-sidebar);
  }

  .ei-people-toggle-lbl {
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .ei-people-toggle :global(.ei-people-chev) {
    color: var(--ink-muted);
    transition: transform var(--reveal-duration) var(--ease-out);
  }

  .ei-people-open .ei-people-toggle :global(.ei-people-chev) {
    transform: rotate(90deg);
  }

  .ei-people-list-self {
    padding: 0 8px 12px;
  }

  .ei-person-self {
    min-height: 48px;
  }

  .ei-payer-tag-inline {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    border-radius: var(--radius-full);
    padding: 1px 7px;
    flex-shrink: 0;
  }

  .ei-paid-pill-inline {
    font-size: 11px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    border-radius: var(--radius-full);
    padding: 1px 6px;
    display: inline-flex;
    align-items: center;
    gap: 3px;
    flex-shrink: 0;
  }

  /* ---------- Portaled Mobile Bottom Sheets & Member Picker ---------- */
  :global(.ei-sheet-backdrop) {
    position: fixed;
    inset: 0;
    z-index: calc(var(--z-popover) - 1);
    background: rgba(15, 23, 42, 0.36);
    backdrop-filter: blur(2px);
    animation: ei-fade-in 140ms ease-out;
  }

  @keyframes ei-fade-in {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @keyframes ei-sheet-up {
    from {
      opacity: 0;
      transform: translateY(24px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  .ei-sheet-handle {
    display: flex;
    justify-content: center;
    padding: 6px 0 10px;
    flex-shrink: 0;
  }

  .ei-sheet-handle span {
    width: 36px;
    height: 4px;
    border-radius: var(--radius-full);
    background: var(--border-strong);
  }

  :global(.ei-menu.ei-menu-sheet) {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    top: auto;
    width: 100%;
    border-radius: 16px 16px 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    padding: 6px 10px calc(14px + env(safe-area-inset-bottom));
    box-shadow: var(--shadow-modal);
    animation: ei-sheet-up 200ms var(--ease-out);
    transform-origin: bottom center;
  }

  :global(.ei-menu.ei-menu-sheet) .ei-menu-item {
    min-height: 48px;
    padding: 10px 12px;
    font-size: 14px;
  }

  :global(.ei-menu.ei-menu-sheet) .ei-menu-form {
    padding: 8px 6px;
  }

  :global(.ei-menu.ei-menu-sheet) .ei-inp,
  :global(.ei-menu.ei-menu-sheet) .ei-btn {
    height: 44px;
    font-size: 14px;
  }

  :global(.ei-picker) {
    position: fixed;
    width: 252px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-hairline);
    border-radius: 10px;
    box-shadow: var(--shadow-popover);
    padding: 4px;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    animation: ei-menu-in 150ms var(--ease-out);
    transform-origin: top left;
  }

  :global(.ei-picker.ei-picker-above) {
    transform-origin: bottom left;
  }

  :global(.ei-picker.ei-picker-sheet) {
    left: 0;
    right: 0;
    bottom: 0;
    top: auto;
    width: 100%;
    max-height: 74dvh;
    border-radius: 16px 16px 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    padding: 6px 10px calc(14px + env(safe-area-inset-bottom));
    box-shadow: var(--shadow-modal);
    animation: ei-sheet-up 200ms var(--ease-out);
    transform-origin: bottom center;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-head {
    padding: 6px 10px 10px;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-title {
    font-size: 14px;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-link {
    font-size: 13.5px;
    min-height: 44px;
    min-width: 44px;
    justify-content: center;
    padding: 0 6px;
    display: inline-flex;
    align-items: center;
  }

  :global(.ei-picker.ei-picker-sheet) .ei-pk-row {
    height: 46px;
    padding: 0 10px;
    font-size: 14px;
  }

  .ei-pk-head {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border-subtle);
    margin-bottom: 3px;
    flex-shrink: 0;
  }

  .ei-pk-title {
    flex: 1;
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-primary);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-pk-link {
    font-size: 12px;
    color: var(--focus-ring);
    font-weight: 500;
    flex-shrink: 0;
  }

  .ei-pk-link:hover {
    text-decoration: underline;
  }

  .ei-pk-dot {
    color: var(--ink-muted);
  }

  .ei-pk-list {
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-height: 0;
  }

  .ei-pk-row {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 34px;
    padding: 0 8px;
    border-radius: 6px;
    text-align: left;
    font-size: 12.5px;
    width: 100%;
    color: var(--ink-primary);
    flex-shrink: 0;
    transition: background var(--dur-fast) var(--ease-out);
  }

  .ei-pk-row:hover {
    background: var(--bg-hover);
  }

  .ei-pk-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ei-pk-row-off .ei-pk-name {
    color: var(--ink-secondary);
  }

  .ei-pk-frac {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .ei-pk-check {
    color: var(--focus-ring);
    width: 14px;
    display: inline-flex;
    justify-content: flex-end;
    flex-shrink: 0;
  }

  .ei-pk-add {
    color: var(--ink-secondary);
    border-top: 1px solid var(--border-subtle);
    border-radius: 0 0 6px 6px;
    margin-top: 3px;
  }

  .ei-pk-add:hover {
    color: var(--ink-primary);
  }

  .ei-pk-add-form {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 4px 2px;
    border-top: 1px solid var(--border-subtle);
    margin-top: 3px;
    animation: ei-unfold 150ms var(--ease-out);
  }

  .ei-inp.ei-pk-add-inp {
    border-radius: 9999px;
    padding: 0 12px;
    min-width: 0;
    flex: 1;
  }

  @media (max-width: 767px) {
    .ei-head {
      padding: 14px 16px 12px;
    }

    .ei-btn {
      min-height: 36px;
    }

    .ei-btn-icon {
      width: 36px;
      height: 36px;
    }

    .ei-items {
      padding: 4px 6px;
    }

    .ei-mode-self .ei-items {
      padding: 0;
    }

    .ei-mode-self .ei-items-hint {
      padding: 12px 16px 2px;
    }

    .ei-item-selfclaim {
      padding: 13px 16px 14px;
    }

    .ei-extras-row,
    .ei-people-toggle {
      padding-left: 16px;
      padding-right: 16px;
    }

    .ei-extras-form,
    .ei-extras-readonly {
      padding-left: 16px;
      padding-right: 16px;
    }

    .ei-item-act,
    .ei-item-x {
      width: 32px;
      height: 32px;
      opacity: 0.78;
    }

    /* 30px circles, 14px apart: 44px center-to-center, so each ::before tap area stays its own. */
    .ei-strip,
    .ei-item-sub {
      gap: 14px;
    }

    /* Five circles + All + plus need 312px but the strip box is 292px at 360px.
       Reclaim the difference without touching circle-to-circle centers (44px):
       widen the sub-row 6px into the item padding on each side, shrink the pill
       to its 44px floor, and pull it 4px toward each neighbour — neighbouring
       centers stay 47px apart, clear of the 44px tap-area halves. */
    .ei-item-sub {
      margin-inline: -6px;
    }

    .ei-strip .ei-pill {
      margin-inline: -4px;
    }

    .ei-item-actions {
      gap: 12px;
    }

    /* Keep each action’s 44px tap area clear of the avatars below. */
    .ei-item-top {
      min-height: 40px;
      margin-top: -4px;
    }

    .ei-item-top .ei-qty {
      padding: 6px 8px 6px 4px;
    }

    /* Stepper buttons grow to a real 44px: a ::before would spill over the quantity field. */
    .ei-step-btn {
      width: 44px;
      height: 44px;
    }

    .ei-inline-add-cancel {
      min-width: 44px;
      min-height: 44px;
    }

    .ei-qty1-toggle {
      &::before {
        content: '';
        position: absolute;
        top: 50%;
        left: 50%;
        width: max(100%, 44px);
        height: max(100%, 44px);
        transform: translate(-50%, -50%);
      }
    }

    .ei-rounds-wrap {
      padding-left: 0;
    }

    .ei-people-head {
      min-height: 44px;
      padding-bottom: 0;
    }

    .ei-menu-item,
    .ei-pk-row {
      min-height: 44px;
    }

    .ei-pk-link {
      min-width: 44px;
      min-height: 44px;
    }

    .ei-add-btn {
      min-height: 44px;
      font-size: 13.5px;
    }

    .ei-person {
      min-height: 48px;
      padding: 8px 10px;
    }

    .ei-btn-pay {
      min-height: 34px;
      padding: 0 12px;
      font-size: 12.5px;
    }

    .ei-av {
      font-size: 10.5px;
    }

    .ei-av-sm {
      --size: 28px;
      font-size: 9.5px;
    }

    .ei-av-xs {
      --size: 20px;
      font-size: 7.5px;
    }

    .ei-pill {
      height: 32px;
      min-width: 44px;
      padding: 0 10px;
      font-size: 12px;
    }

    .ei-add-row2 .ei-money {
      flex: 1 1 120px;
    }

    .ei-add-hint {
      order: 3;
      flex: 1 1 100%;
    }

    .ei-inp {
      font-size: 14px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .ei-av-cnt {
      animation: none;
    }

    .ei-inline-add-form,
    .ei-pk-add-form {
      animation: none;
    }

    .ei-chev,
    .ei-extras-row :global(.ei-extras-chev),
    .ei-people-toggle :global(.ei-people-chev) {
      transition: none;
    }
  }
  /* ---------- Share note (inspector) ---------- */
  .ei-share-note {
    margin: 8px 0 0;
    font-size: 12px;
    line-height: 1.4;
    color: var(--ink-secondary);
  }

  /* ---------- On a link page's slip (`paper`) ---------- */
  .ei-paper {
    background: transparent;
  }

  .ei-paper .ei-items {
    padding: 0;
  }

  .ei-paper .ei-items-hint {
    padding: 0 20px 12px;
    font-size: 13.5px;
    color: var(--ink-secondary);
    text-align: center;
  }

  .ei-pr {
    display: flex;
    flex-direction: column;
    justify-content: center;
    min-height: 66px;
    padding: 12px 20px;
    border: none;
    border-top: var(--slip-rule, 1px dashed var(--border-strong));
    border-radius: 0;
    user-select: none;
    -webkit-user-select: none;
    -webkit-tap-highlight-color: transparent;
  }

  .ei-pr:hover {
    background: transparent;
  }

  .ei-pr.ei-pr-on {
    background: var(--bg-selected);
  }

  .ei-pr.ei-pr-part {
    background: color-mix(in srgb, var(--bg-selected) 55%, transparent);
  }

  @media (hover: hover) {
    .ei-pr:hover {
      background: var(--bg-sidebar);
    }

    .ei-pr.ei-pr-on:hover {
      background: var(--bg-selected);
    }
  }

  .ei-pr-line {
    display: flex;
    align-items: center;
    gap: 14px;
  }

  .ei-pr-main {
    color: var(--ink-primary);
    text-align: left;
  }

  /* A qty-1 row is one button: name and the small line on the left, the price, then the circle */
  .ei-pr-toggle {
    display: flex;
    align-items: center;
    gap: 14px;
    width: calc(100% + 40px);
    min-height: 66px;
    margin: -12px -20px;
    padding: 12px 20px;
    background: transparent;
    border: none;
    cursor: pointer;
  }

  .ei-pr-toggle:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: -3px;
  }

  .ei-pr-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
  }

  .ei-pr .ei-item-name {
    font-size: 15px;
    font-weight: 500;
    letter-spacing: -0.01em;
    white-space: normal;
    overflow-wrap: anywhere;
  }

  /* The multi-quantity toggle keeps the rounds grid behind a quiet name and chevron */
  /* A multi-unit row starts with the 44px toggle, so it needs less padding above */
  .ei-pr:has(> .ei-pr-line) {
    padding-top: 2px;
  }

  .ei-pr .ei-qty {
    flex: 1;
    justify-content: flex-start;
    min-height: 44px;
    margin-left: -6px;
    padding: 4px 6px;
  }

  .ei-pr .ei-qty-open {
    background: transparent;
  }

  .ei-pr-amt {
    margin-left: auto;
    flex-shrink: 0;
    font-size: 14.5px;
    font-weight: 500;
    text-align: right;
  }

  .ei-pr-sub {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px 8px;
    margin-top: 5px;
    min-width: 0;
    font-size: 12.5px;
    color: var(--ink-secondary);
  }

  .ei-pr-sub:empty {
    display: none;
  }

  /* The circles' tap areas reach 7px above them: keep them clear of the toggle */
  .ei-pr-line + .ei-pr-sub {
    margin-top: 8px;
  }

  .ei-pr-qty {
    white-space: nowrap;
  }

  .ei-pr-unclaimed {
    color: var(--neg-ink);
  }

  .ei-pr-stack {
    display: inline-flex;
  }

  .ei-pr-av {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    display: inline-grid;
    place-items: center;
    flex: none;
    font-size: 8.5px;
    font-weight: 600;
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px var(--av-border, solid) var(--av-ring);
    box-shadow: 0 0 0 1.5px var(--bg-canvas);
  }

  .ei-pr-on .ei-pr-av {
    box-shadow: 0 0 0 1.5px var(--bg-selected);
  }

  .ei-pr-person {
    display: inline-flex;
    align-items: center;
    gap: 3px;
  }

  .ei-pr-person + .ei-pr-person {
    margin-left: -3px;
  }

  .ei-pr-stack-counts {
    gap: 8px;
  }

  .ei-pr-stack-counts .ei-pr-person + .ei-pr-person {
    margin-left: 0;
  }

  .ei-pr-cnt {
    font-size: 11.5px;
    color: var(--ink-secondary);
  }

  .ei-pr .ei-av-cnt {
    box-shadow: 0 0 0 2px var(--bg-canvas);
  }

  .ei-pr .ei-rounds-wrap {
    margin-top: 12px;
  }

  /* Tax and Breakdown: quiet rows under a dashed rule */
  .ei-paper .ei-extras,
  .ei-paper .ei-people-collapsible {
    border-top: var(--slip-rule, 1px dashed var(--border-strong));
  }

  .ei-paper .ei-people-collapsible {
    border-top: none;
  }

  .ei-paper .ei-extras-row,
  .ei-paper .ei-people-toggle {
    min-height: 44px;
    padding: 8px 20px;
    color: var(--ink-secondary);
  }

  .ei-paper .ei-extras {
    padding-top: 4px;
  }

  .ei-paper .ei-people-collapsible {
    padding-bottom: 6px;
  }

  .ei-paper .ei-extras-lbl,
  .ei-paper .ei-extras-val,
  .ei-paper .ei-people-toggle-lbl {
    font-size: 13.5px;
    font-weight: 400;
    color: var(--ink-secondary);
  }

  .ei-paper .ei-extras-val {
    font-family: var(--font-mono);
  }

  .ei-paper .ei-extras-row:hover,
  .ei-paper .ei-people-toggle:hover {
    background: transparent;
    color: var(--ink-primary);
  }

  .ei-paper .ei-extras-readonly {
    padding: 0 20px 8px;
  }

  .ei-paper .ei-people-list-self {
    padding: 0 12px 6px;
  }

  @media (forced-colors: active) {
    .ei-pr.ei-pr-on {
      outline: 2px solid Highlight;
      outline-offset: -2px;
    }
  }
</style>
