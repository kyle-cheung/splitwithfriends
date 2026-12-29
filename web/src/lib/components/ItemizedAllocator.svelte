<script lang="ts">
  import Icon from './Icon.svelte';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
  } from '../currency';
  import {
    QUANTITY_SCALE,
    formatQuantityMilli,
    parseQuantityToMilli,
  } from '../itemized';
  import type {
    ExpenseItemResponse,
    ItemAllocationResponse,
  } from '../types';

  export interface AllocatorMember {
    id: string;
    display_name: string;
  }

  interface Props {
    items: ExpenseItemResponse[];
    members: AllocatorMember[];
    currency: string;
    currentMemberId?: string | null;
    mode?: 'editor' | 'self-claim' | 'demo';
    readonly?: boolean;
    busy?: boolean;
    onCreateAllocation?: (
      itemId: string,
      quantityMilli: number,
      memberIds: string[],
    ) => void | Promise<void>;
    onUpdateAllocation?: (
      allocationId: string,
      quantityMilli: number,
      memberIds: string[],
    ) => void | Promise<void>;
    onDeleteAllocation?: (allocationId: string) => void | Promise<void>;
    onToggleSelfClaim?: (itemId: string) => void | Promise<void>;
    onJoinAllocation?: (allocationId: string) => void | Promise<void>;
    onLeaveAllocation?: (allocationId: string) => void | Promise<void>;
    onAddItem?: (
      description: string,
      quantityMilli: number,
      amountMinor: number,
    ) => void | Promise<void>;
    onUpdateItem?: (
      itemId: string,
      patch: { description?: string; quantity_milli?: number; amount_minor?: number },
    ) => void | Promise<void>;
    onDeleteItem?: (itemId: string) => void | Promise<void>;
  }

  let {
    items,
    members,
    currency,
    currentMemberId = null,
    mode = 'editor',
    readonly = false,
    busy = false,
    onCreateAllocation,
    onUpdateAllocation,
    onDeleteAllocation,
    onToggleSelfClaim,
    onJoinAllocation,
    onLeaveAllocation,
    onAddItem,
    onUpdateItem,
    onDeleteItem,
  }: Props = $props();

  let filter = $state<'all' | 'unclaimed'>('all');

  // Expanded "Split with others…" for single-qty items in self-claim mode
  let expandedSplitItemIds = $state<Record<string, boolean>>({});

  // Multi-qty inline allocation builder state (keyed by itemId)
  let openBuilderItemId = $state<string | null>(null);
  let builderQtyInput = $state('1');
  let builderMemberIds = $state<string[]>([]);

  // Inline edit allocation slice state
  let editingAllocId = $state<string | null>(null);
  let editAllocQtyInput = $state('1');
  let editAllocMemberIds = $state<string[]>([]);

  // Inline edit item state (editor mode)
  let editingItemId = $state<string | null>(null);
  let editItemDesc = $state('');
  let editItemQty = $state('1');
  let editItemAmt = $state('');

  // Inline add new item state (editor mode)
  let addingItem = $state(false);
  let newItemDesc = $state('');
  let newItemQty = $state('1');
  let newItemAmt = $state('');

  let currencySymbol = $derived(getCurrencyInfo(currency).symbol.trim());
  let currencyDecimals = $derived(getCurrencyInfo(currency).decimals);

  let memberMap = $derived.by(() => {
    const map = new Map<string, AllocatorMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  let unclaimedCount = $derived(
    items.filter((it) => it.remaining_quantity_milli > 0).length,
  );

  let visibleItems = $derived.by(() => {
    if (filter === 'unclaimed' && items.length > 3) {
      return items.filter((it) => it.remaining_quantity_milli > 0);
    }
    return items;
  });

  // Reset filter to 'all' if user clears all unclaimed items
  $effect(() => {
    if (filter === 'unclaimed' && unclaimedCount === 0) {
      filter = 'all';
    }
  });

  function shortMemberName(memberId: string, fallback?: string): string {
    if (currentMemberId && memberId === currentMemberId) return 'You';
    return memberMap.get(memberId)?.display_name ?? fallback ?? 'Member';
  }

  function formatSliceNames(alloc: ItemAllocationResponse): string {
    if (alloc.member_ids.length === 0) return 'Unassigned';
    return alloc.member_ids
      .map((id, i) => shortMemberName(id, alloc.member_names[i]))
      .join(', ');
  }

  function isSimpleSingleQty(item: ExpenseItemResponse): boolean {
    if (item.quantity_milli !== QUANTITY_SCALE) return false;
    if (item.allocations.length === 0) return true;
    if (
      item.allocations.length === 1 &&
      item.allocations[0].quantity_milli === item.quantity_milli
    ) {
      return true;
    }
    return false;
  }

  /** Exact BigInt slice amount preview (zero floating-point). */
  function computeSliceAmountMinor(
    itemAmountMinor: number,
    itemQtyMilli: number,
    sliceQtyMilli: number,
  ): number {
    if (itemAmountMinor <= 0 || itemQtyMilli <= 0 || sliceQtyMilli <= 0) return 0;
    const numer = BigInt(Math.trunc(itemAmountMinor)) * BigInt(Math.trunc(sliceQtyMilli));
    const denom = BigInt(Math.trunc(itemQtyMilli));
    // Rounded half-up display preview; backend Hamilton calculation is authoritative.
    return Number((numer + denom / 2n) / denom);
  }

  function formatPerPersonTag(totalMinor: number, count: number): string {
    if (count <= 1) return formatMinor(totalMinor, currency);
    const safeTotal = Math.max(0, Math.trunc(totalMinor));
    const base = Math.floor(safeTotal / count);
    const rem = safeTotal % count;
    if (rem === 0) {
      return `${formatMinor(base, currency)} ea`;
    }
    return `~${formatMinor(base, currency)} ea`;
  }

  // --- Single-quantity editor/demo chip toggle ---
  async function handleToggleSingleMember(
    item: ExpenseItemResponse,
    memberId: string,
  ): Promise<void> {
    if (readonly || busy) return;
    const existing = item.allocations[0] ?? null;

    if (!existing) {
      await onCreateAllocation?.(item.id, item.quantity_milli, [memberId]);
      return;
    }

    const has = existing.member_ids.includes(memberId);
    if (has) {
      const next = existing.member_ids.filter((id) => id !== memberId);
      if (next.length === 0) {
        await onDeleteAllocation?.(existing.id);
      } else {
        await onUpdateAllocation?.(existing.id, existing.quantity_milli, next);
      }
    } else {
      await onUpdateAllocation?.(existing.id, existing.quantity_milli, [
        ...existing.member_ids,
        memberId,
      ]);
    }
  }

  async function handleToggleSingleAll(item: ExpenseItemResponse): Promise<void> {
    if (readonly || busy || members.length === 0) return;
    const allIds = members.map((m) => m.id);
    const existing = item.allocations[0] ?? null;
    const allSelected =
      existing !== null &&
      allIds.length > 0 &&
      allIds.every((id) => existing.member_ids.includes(id));

    if (allSelected && existing) {
      await onDeleteAllocation?.(existing.id);
    } else if (existing) {
      await onUpdateAllocation?.(existing.id, existing.quantity_milli, allIds);
    } else {
      await onCreateAllocation?.(item.id, item.quantity_milli, allIds);
    }
  }

  // --- Self-claim 1-tap toggle for single-qty items ---
  async function handleSelfClaimButton(item: ExpenseItemResponse): Promise<void> {
    if (readonly || busy || !currentMemberId) return;
    if (onToggleSelfClaim) {
      await onToggleSelfClaim(item.id);
      return;
    }
    const existing = item.allocations[0] ?? null;
    if (!existing) {
      await onCreateAllocation?.(item.id, item.quantity_milli, [currentMemberId]);
    } else if (existing.member_ids.includes(currentMemberId)) {
      if (onLeaveAllocation) {
        await onLeaveAllocation(existing.id);
      } else {
        const next = existing.member_ids.filter((id) => id !== currentMemberId);
        if (next.length === 0) await onDeleteAllocation?.(existing.id);
        else await onUpdateAllocation?.(existing.id, existing.quantity_milli, next);
      }
    } else {
      if (onJoinAllocation) {
        await onJoinAllocation(existing.id);
      } else {
        await onUpdateAllocation?.(existing.id, existing.quantity_milli, [
          ...existing.member_ids,
          currentMemberId,
        ]);
      }
    }
  }

  function selfClaimLabel(item: ExpenseItemResponse): {
    text: string;
    active: boolean;
    shared: boolean;
  } {
    const existing = item.allocations[0] ?? null;
    if (!existing || existing.member_ids.length === 0) {
      return { text: 'Claim', active: false, shared: false };
    }
    const mine = Boolean(currentMemberId && existing.member_ids.includes(currentMemberId));
    if (mine) {
      if (existing.member_ids.length > 1) {
        return { text: 'Shared', active: true, shared: true };
      }
      return { text: 'Claimed', active: true, shared: false };
    }
    const otherNames = existing.member_ids.map(
      (id, i) => memberMap.get(id)?.display_name ?? existing.member_names[i] ?? 'friend',
    );
    if (otherNames.length === 1) {
      return { text: `Share with ${otherNames[0]}`, active: false, shared: true };
    }
    return {
      text: `Share with ${otherNames.length} people`,
      active: false,
      shared: true,
    };
  }

  // --- Multi-quantity inline builder ---
  function openBuilderForItem(item: ExpenseItemResponse): void {
    editingAllocId = null;
    openBuilderItemId = item.id;
    const defaultQty =
      item.remaining_quantity_milli >= QUANTITY_SCALE
        ? QUANTITY_SCALE
        : item.remaining_quantity_milli;
    builderQtyInput = formatQuantityMilli(defaultQty);
    if (mode === 'self-claim' && currentMemberId) {
      builderMemberIds = [currentMemberId];
    } else {
      builderMemberIds = [];
    }
  }

  function closeBuilder(): void {
    openBuilderItemId = null;
    builderMemberIds = [];
  }

  function stepBuilderQty(item: ExpenseItemResponse, deltaMilli: number): void {
    const current = parseQuantityToMilli(builderQtyInput) ?? QUANTITY_SCALE;
    const next = Math.max(
      1,
      Math.min(item.remaining_quantity_milli, current + deltaMilli),
    );
    builderQtyInput = formatQuantityMilli(next);
  }

  function toggleBuilderMember(memberId: string): void {
    if (builderMemberIds.includes(memberId)) {
      builderMemberIds = builderMemberIds.filter((id) => id !== memberId);
    } else {
      builderMemberIds = [...builderMemberIds, memberId];
    }
  }

  async function submitBuilder(item: ExpenseItemResponse): Promise<void> {
    if (readonly || busy) return;
    const qtyMilli = parseQuantityToMilli(builderQtyInput);
    if (!qtyMilli || qtyMilli <= 0 || qtyMilli > item.remaining_quantity_milli) return;
    if (builderMemberIds.length === 0) return;

    const remainingAfter = item.remaining_quantity_milli - qtyMilli;
    await onCreateAllocation?.(item.id, qtyMilli, [...builderMemberIds]);

    if (remainingAfter > 0) {
      // Keep builder open and prefill the remaining quantity so multi-slice allocation (e.g. 3x then 1x) is 2 taps!
      builderQtyInput = formatQuantityMilli(remainingAfter);
      if (mode === 'self-claim' && currentMemberId) {
        builderMemberIds = [currentMemberId];
      }
    } else {
      closeBuilder();
    }
  }

  async function handleQuickClaimOneUnit(item: ExpenseItemResponse): Promise<void> {
    if (readonly || busy || !currentMemberId || item.remaining_quantity_milli <= 0) return;
    const qty = Math.min(QUANTITY_SCALE, item.remaining_quantity_milli);
    await onCreateAllocation?.(item.id, qty, [currentMemberId]);
  }

  // --- Inline edit existing allocation slice ---
  function startEditAllocation(alloc: ItemAllocationResponse): void {
    openBuilderItemId = null;
    editingAllocId = alloc.id;
    editAllocQtyInput = formatQuantityMilli(alloc.quantity_milli);
    editAllocMemberIds = [...alloc.member_ids];
  }

  function toggleEditAllocMember(memberId: string): void {
    if (editAllocMemberIds.includes(memberId)) {
      editAllocMemberIds = editAllocMemberIds.filter((id) => id !== memberId);
    } else {
      editAllocMemberIds = [...editAllocMemberIds, memberId];
    }
  }

  async function saveEditAllocation(
    item: ExpenseItemResponse,
    alloc: ItemAllocationResponse,
  ): Promise<void> {
    if (readonly || busy) return;
    const maxAllowed = item.remaining_quantity_milli + alloc.quantity_milli;
    const qtyMilli = parseQuantityToMilli(editAllocQtyInput);
    if (!qtyMilli || qtyMilli <= 0 || qtyMilli > maxAllowed) return;
    if (editAllocMemberIds.length === 0) {
      await onDeleteAllocation?.(alloc.id);
      editingAllocId = null;
      return;
    }
    await onUpdateAllocation?.(alloc.id, qtyMilli, [...editAllocMemberIds]);
    editingAllocId = null;
  }

  // --- Inline edit item (editor mode) ---
  function startEditItem(item: ExpenseItemResponse): void {
    editingItemId = item.id;
    editItemDesc = item.description;
    editItemQty = formatQuantityMilli(item.quantity_milli);
    editItemAmt = minorToInputString(item.amount_minor, currency);
  }

  async function saveEditItem(item: ExpenseItemResponse): Promise<void> {
    if (readonly || busy) return;
    const desc = editItemDesc.trim();
    const qtyMilli = parseQuantityToMilli(editItemQty);
    const amtMinor = parseToMinor(editItemAmt, currency);
    if (!desc || !qtyMilli || amtMinor === null || amtMinor <= 0) return;

    await onUpdateItem?.(item.id, {
      description: desc,
      quantity_milli: qtyMilli,
      amount_minor: amtMinor,
    });
    editingItemId = null;
  }

  // --- Inline add new item (editor mode) ---
  async function submitNewItem(): Promise<void> {
    if (readonly || busy) return;
    const desc = newItemDesc.trim();
    const qtyMilli = parseQuantityToMilli(newItemQty);
    const amtMinor = parseToMinor(newItemAmt, currency);
    if (!desc || !qtyMilli || amtMinor === null || amtMinor <= 0) return;

    await onAddItem?.(desc, qtyMilli, amtMinor);
    newItemDesc = '';
    newItemQty = '1';
    newItemAmt = '';
    addingItem = false;
  }

  let parsedBuilderQty = $derived(parseQuantityToMilli(builderQtyInput) ?? 0);
  let allBuilderMembersPicked = $derived(
    members.length > 0 && members.every((m) => builderMemberIds.includes(m.id)),
  );

  let visibleItemModels = $derived.by(() =>
    visibleItems.map((item) => {
      const simpleSingle = isSimpleSingleQty(item);
      const isFullyAllocated = item.remaining_quantity_milli <= 0;
      const isUnclaimed = item.allocated_quantity_milli <= 0;
      const isBuilderOpen = openBuilderItemId === item.id;
      const builderQtyValid =
        parsedBuilderQty > 0 && parsedBuilderQty <= item.remaining_quantity_milli;
      const builderPreviewMinor = builderQtyValid
        ? computeSliceAmountMinor(item.amount_minor, item.quantity_milli, parsedBuilderQty)
        : 0;
      const singleAlloc = simpleSingle ? (item.allocations[0] ?? null) : null;
      const selectedIds = singleAlloc?.member_ids ?? [];
      const allSelected =
        members.length > 0 && members.every((m) => selectedIds.includes(m.id));
      const claimBtn = simpleSingle ? selfClaimLabel(item) : null;

      return {
        item,
        simpleSingle,
        isFullyAllocated,
        isUnclaimed,
        isBuilderOpen,
        builderQtyValid,
        builderPreviewMinor,
        singleAlloc,
        selectedIds,
        allSelected,
        claimBtn,
      };
    }),
  );

  let canSubmitNewItem = $derived.by(() => {
    const desc = newItemDesc.trim();
    const qty = parseQuantityToMilli(newItemQty);
    const amt = parseToMinor(newItemAmt, currency);
    return Boolean(desc && qty && amt !== null && amt > 0);
  });
</script>

<div class="ia-root">
  <!-- Filter Pills (when > 3 items) -->
  {#if items.length > 3}
    <div class="ia-filter-bar" role="tablist" aria-label="Filter line items">
      <button
        type="button"
        role="tab"
        aria-selected={filter === 'all'}
        class="ia-filter-pill {filter === 'all' ? 'active' : ''}"
        onclick={() => (filter = 'all')}
      >
        All <span class="mono-num">({items.length})</span>
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={filter === 'unclaimed'}
        class="ia-filter-pill {filter === 'unclaimed' ? 'active' : ''} {unclaimedCount > 0 ? 'has-warn' : ''}"
        disabled={unclaimedCount === 0}
        onclick={() => (filter = 'unclaimed')}
      >
        Unclaimed <span class="mono-num">({unclaimedCount})</span>
      </button>
    </div>
  {/if}

  <!-- Line Items List -->
  {#if items.length === 0}
    <div class="ia-empty">
      No line items yet. Add items to start allocating.
    </div>
  {:else}
    <div class="ia-list">
      {#each visibleItemModels as vm (vm.item.id)}
        <article
          class="ia-card {vm.isFullyAllocated ? 'complete' : vm.isUnclaimed ? 'unclaimed' : 'partial'}"
        >
          {#if editingItemId === vm.item.id && mode === 'editor' && !readonly}
            <!-- Inline Item Editor -->
            <form
              class="ia-item-edit"
              onsubmit={(e) => {
                e.preventDefault();
                void saveEditItem(vm.item);
              }}
            >
              <input
                type="text"
                class="input ia-edit-desc"
                bind:value={editItemDesc}
                placeholder="Item description"
                aria-label="Item description"
              />
              <div class="ia-item-edit-row">
                <label class="ia-mini-field">
                  <span>Qty</span>
                  <input
                    type="text"
                    inputmode="decimal"
                    class="input mono-num ia-mini-input"
                    bind:value={editItemQty}
                    aria-label="Item quantity"
                  />
                </label>
                <label class="ia-mini-field flex-1">
                  <span>Total ({currencySymbol})</span>
                  <input
                    type="text"
                    inputmode="decimal"
                    class="input mono-num ia-mini-input right"
                    bind:value={editItemAmt}
                    placeholder={currencyDecimals === 0 ? '0' : '0.00'}
                    aria-label="Item total amount"
                  />
                </label>
              </div>
              <div class="ia-inline-actions">
                <button
                  type="button"
                  class="btn btn-sm"
                  onclick={() => (editingItemId = null)}
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  class="btn btn-sm btn-primary"
                  disabled={busy}
                >
                  Save item
                </button>
              </div>
            </form>
          {:else}
            <!-- Item Header -->
            <div class="ia-card-head">
              <div class="ia-card-title-wrap">
                {#if vm.item.quantity_milli !== QUANTITY_SCALE}
                  <span class="ia-qty-badge mono-num">
                    {formatQuantityMilli(vm.item.quantity_milli)}×
                  </span>
                {/if}
                <span class="ia-item-desc" title={vm.item.description}>
                  {vm.item.description}
                </span>
              </div>

              <div class="ia-card-right">
                <span class="ia-item-amt mono-num">
                  {formatMinor(vm.item.amount_minor, currency)}
                </span>

                {#if mode === 'editor' && !readonly && (onUpdateItem || onDeleteItem)}
                  <div class="ia-item-tools">
                    {#if onUpdateItem}
                      <button
                        type="button"
                        class="ia-tool-btn"
                        title="Edit item"
                        aria-label="Edit {vm.item.description}"
                        disabled={busy}
                        onclick={() => startEditItem(vm.item)}
                      >
                        <Icon name="edit" size={12} />
                      </button>
                    {/if}
                    {#if onDeleteItem}
                      <button
                        type="button"
                        class="ia-tool-btn danger"
                        title="Delete item"
                        aria-label="Delete {vm.item.description}"
                        disabled={busy}
                        onclick={() => void onDeleteItem?.(vm.item.id)}
                      >
                        <Icon name="trash" size={12} />
                      </button>
                    {/if}
                  </div>
                {/if}
              </div>
            </div>

            <!-- Status Line -->
            <div class="ia-status-row">
              {#if vm.isFullyAllocated}
                <span class="ia-status-pill complete">
                  <Icon name="check" size={11} strokeWidth={2.4} />
                  <span>Allocated</span>
                </span>
              {:else if vm.isUnclaimed}
                <span class="ia-status-pill warn">Unclaimed</span>
              {:else}
                <span class="ia-status-pill warn mono-num">
                  {formatQuantityMilli(vm.item.remaining_quantity_milli)} of {formatQuantityMilli(vm.item.quantity_milli)} left
                </span>
              {/if}

              {#if vm.simpleSingle && vm.singleAlloc && vm.singleAlloc.member_ids.length > 1}
                <span class="ia-ea-hint mono-num">
                  {formatPerPersonTag(
                    vm.singleAlloc.amount_minor || vm.item.amount_minor,
                    vm.singleAlloc.member_ids.length,
                  )}
                </span>
              {/if}
            </div>

            <!-- CASE A: Single-Quantity Item (1× without partial slices) -->
            {#if vm.simpleSingle}
              {#if mode === 'self-claim' && vm.claimBtn}
                <div class="ia-self-row">
                  {#if vm.selectedIds.length > 0}
                    <div class="ia-claimed-by">
                      {#each vm.selectedIds as mid, idx (mid)}
                        <span class="ia-claimer-pill {mid === currentMemberId ? 'is-me' : ''}">
                          {shortMemberName(mid, vm.singleAlloc?.member_names[idx])}
                        </span>
                      {/each}
                    </div>
                  {/if}

                  {#if !readonly && currentMemberId}
                    <div class="ia-self-actions">
                      <button
                        type="button"
                        class="ia-claim-btn {vm.claimBtn.active ? 'active' : ''}"
                        disabled={busy}
                        onclick={() => void handleSelfClaimButton(vm.item)}
                      >
                        {#if vm.claimBtn.active}
                          <Icon name="check" size={13} strokeWidth={2.4} />
                        {/if}
                        <span>{vm.claimBtn.text}</span>
                      </button>

                      {#if members.length > 1}
                        <button
                          type="button"
                          class="ia-split-more-btn"
                          disabled={busy}
                          onclick={() => {
                            expandedSplitItemIds = {
                              ...expandedSplitItemIds,
                              [vm.item.id]: !expandedSplitItemIds[vm.item.id],
                            };
                          }}
                        >
                          {expandedSplitItemIds[vm.item.id] ? 'Hide' : 'Split…'}
                        </button>
                      {/if}
                    </div>
                  {/if}
                </div>

                {#if expandedSplitItemIds[vm.item.id] && !readonly}
                  <div class="ia-chips-wrap ia-chips-sub">
                    {#each members as m (m.id)}
                      <button
                        type="button"
                        class="ia-chip {vm.selectedIds.includes(m.id) ? 'active' : ''}"
                        disabled={busy}
                        onclick={() => void handleToggleSingleMember(vm.item, m.id)}
                      >
                        {#if vm.selectedIds.includes(m.id)}
                          <Icon name="check" size={11} strokeWidth={2.4} />
                        {/if}
                        <span>{m.id === currentMemberId ? 'You' : m.display_name}</span>
                      </button>
                    {/each}
                    {#if members.length > 1}
                      <button
                        type="button"
                        class="ia-chip ia-chip-all {vm.allSelected ? 'active' : ''}"
                        disabled={busy}
                        onclick={() => void handleToggleSingleAll(vm.item)}
                      >
                        All
                      </button>
                    {/if}
                  </div>
                {/if}
              {:else}
                <!-- Editor / Demo Mode: 1-tap member chips -->
                <div class="ia-chips-wrap">
                  {#if readonly}
                    {#if vm.selectedIds.length === 0}
                      <span class="ia-muted-note">No one assigned</span>
                    {:else}
                      {#each vm.selectedIds as mid, idx (mid)}
                        <span class="ia-claimer-pill {mid === currentMemberId ? 'is-me' : ''}">
                          {shortMemberName(mid, vm.singleAlloc?.member_names[idx])}
                        </span>
                      {/each}
                    {/if}
                  {:else}
                    {#each members as m (m.id)}
                      <button
                        type="button"
                        class="ia-chip {vm.selectedIds.includes(m.id) ? 'active' : ''}"
                        disabled={busy}
                        onclick={() => void handleToggleSingleMember(vm.item, m.id)}
                      >
                        {#if vm.selectedIds.includes(m.id)}
                          <Icon name="check" size={11} strokeWidth={2.4} />
                        {/if}
                        <span>{m.id === currentMemberId ? 'You' : m.display_name}</span>
                      </button>
                    {/each}
                    {#if members.length > 1}
                      <button
                        type="button"
                        class="ia-chip ia-chip-all {vm.allSelected ? 'active' : ''}"
                        disabled={busy}
                        onclick={() => void handleToggleSingleAll(vm.item)}
                      >
                        All
                      </button>
                    {/if}
                  {/if}
                </div>
              {/if}

            <!-- CASE B: Multi-Quantity Item (or partial slices) -->
            {:else}
              {#if vm.item.allocations.length > 0}
                <div class="ia-slices">
                  {#each vm.item.allocations as alloc (alloc.id)}
                    {#if editingAllocId === alloc.id && !readonly}
                      <div class="ia-builder ia-builder-edit">
                        <div class="ia-builder-top">
                          <span class="ia-builder-label">
                            Edit slice (max {formatQuantityMilli(vm.item.remaining_quantity_milli + alloc.quantity_milli)}×)
                          </span>
                          <button
                            type="button"
                            class="ia-link-btn"
                            onclick={() => (editingAllocId = null)}
                          >
                            Cancel
                          </button>
                        </div>

                        <div class="ia-qty-row">
                          <div class="ia-stepper">
                            <button
                              type="button"
                              class="ia-step-btn"
                              aria-label="Decrease quantity"
                              onclick={() => {
                                const cur = parseQuantityToMilli(editAllocQtyInput) ?? QUANTITY_SCALE;
                                const step = cur > QUANTITY_SCALE ? QUANTITY_SCALE : 500;
                                editAllocQtyInput = formatQuantityMilli(Math.max(1, cur - step));
                              }}
                            >
                              <Icon name="minus" size={12} />
                            </button>
                            <input
                              type="text"
                              inputmode="decimal"
                              class="ia-step-input mono-num"
                              bind:value={editAllocQtyInput}
                              aria-label="Slice quantity"
                            />
                            <button
                              type="button"
                              class="ia-step-btn"
                              aria-label="Increase quantity"
                              onclick={() => {
                                const cur = parseQuantityToMilli(editAllocQtyInput) ?? 0;
                                const next = Math.min(
                                  vm.item.remaining_quantity_milli + alloc.quantity_milli,
                                  cur + QUANTITY_SCALE,
                                );
                                editAllocQtyInput = formatQuantityMilli(next);
                              }}
                            >
                              <Icon name="plus" size={12} />
                            </button>
                          </div>
                        </div>

                        <div class="ia-chips-wrap">
                          {#each members as m (m.id)}
                            <button
                              type="button"
                              class="ia-chip {editAllocMemberIds.includes(m.id) ? 'active' : ''}"
                              onclick={() => toggleEditAllocMember(m.id)}
                            >
                              {#if editAllocMemberIds.includes(m.id)}
                                <Icon name="check" size={11} strokeWidth={2.4} />
                              {/if}
                              <span>{m.id === currentMemberId ? 'You' : m.display_name}</span>
                            </button>
                          {/each}
                        </div>

                        <div class="ia-inline-actions">
                          <button
                            type="button"
                            class="btn btn-sm"
                            disabled={busy}
                            onclick={() => void onDeleteAllocation?.(alloc.id)}
                          >
                            Remove
                          </button>
                          <button
                            type="button"
                            class="btn btn-sm btn-primary"
                            disabled={busy || editAllocMemberIds.length === 0}
                            onclick={() => void saveEditAllocation(vm.item, alloc)}
                          >
                            Update slice
                          </button>
                        </div>
                      </div>
                    {:else}
                      <div
                        class="ia-slice-row {currentMemberId && alloc.member_ids.includes(currentMemberId) ? 'mine' : ''}"
                      >
                        <div class="ia-slice-info">
                          <span class="ia-slice-qty mono-num">
                            {formatQuantityMilli(alloc.quantity_milli)}×
                          </span>
                          <span class="ia-slice-names" title={formatSliceNames(alloc)}>
                            {formatSliceNames(alloc)}
                          </span>
                        </div>

                        <div class="ia-slice-right">
                          <span class="ia-slice-amt mono-num">
                            {formatPerPersonTag(alloc.amount_minor, alloc.member_ids.length)}
                          </span>

                          {#if !readonly}
                            {#if mode === 'self-claim' && currentMemberId}
                              {#if alloc.member_ids.includes(currentMemberId)}
                                <button
                                  type="button"
                                  class="ia-slice-pill leave"
                                  disabled={busy}
                                  onclick={() => {
                                    if (onLeaveAllocation) {
                                      void onLeaveAllocation(alloc.id);
                                    } else {
                                      const next = alloc.member_ids.filter(
                                        (id) => id !== currentMemberId,
                                      );
                                      if (next.length === 0) void onDeleteAllocation?.(alloc.id);
                                      else void onUpdateAllocation?.(alloc.id, alloc.quantity_milli, next);
                                    }
                                  }}
                                >
                                  Leave
                                </button>
                              {:else}
                                <button
                                  type="button"
                                  class="ia-slice-pill join"
                                  disabled={busy}
                                  onclick={() => {
                                    if (onJoinAllocation) {
                                      void onJoinAllocation(alloc.id);
                                    } else {
                                      void onUpdateAllocation?.(alloc.id, alloc.quantity_milli, [
                                        ...alloc.member_ids,
                                        currentMemberId,
                                      ]);
                                    }
                                  }}
                                >
                                  Join
                                </button>
                              {/if}
                            {:else}
                              <button
                                type="button"
                                class="ia-tool-btn"
                                title="Edit allocation"
                                aria-label="Edit allocation"
                                disabled={busy}
                                onclick={() => startEditAllocation(alloc)}
                              >
                                <Icon name="edit" size={11} />
                              </button>
                              <button
                                type="button"
                                class="ia-tool-btn danger"
                                title="Remove allocation"
                                aria-label="Remove allocation"
                                disabled={busy}
                                onclick={() => void onDeleteAllocation?.(alloc.id)}
                              >
                                <Icon name="x" size={12} />
                              </button>
                            {/if}
                          {/if}
                        </div>
                      </div>
                    {/if}
                  {/each}
                </div>
              {/if}

              <!-- Allocate Remaining Trigger / Inline Builder -->
              {#if vm.item.remaining_quantity_milli > 0 && !readonly}
                {#if !vm.isBuilderOpen}
                  <div class="ia-multi-triggers">
                    {#if mode === 'self-claim' && currentMemberId}
                      <button
                        type="button"
                        class="ia-quick-claim-unit"
                        disabled={busy}
                        onclick={() => void handleQuickClaimOneUnit(vm.item)}
                      >
                        <Icon name="plus" size={12} strokeWidth={2.2} />
                        <span>
                          Claim {formatQuantityMilli(Math.min(QUANTITY_SCALE, vm.item.remaining_quantity_milli))}×
                        </span>
                      </button>
                    {/if}

                    <button
                      type="button"
                      class="ia-open-builder-btn"
                      disabled={busy}
                      onclick={() => openBuilderForItem(vm.item)}
                    >
                      <Icon name="split" size={12} />
                      <span>
                        {mode === 'self-claim'
                          ? 'Split / custom qty…'
                          : `Allocate ${formatQuantityMilli(vm.item.remaining_quantity_milli)}× left`}
                      </span>
                    </button>
                  </div>
                {:else}
                  <div class="ia-builder">
                    <div class="ia-builder-top">
                      <span class="ia-builder-label">
                        Allocate from <span class="mono-num">{formatQuantityMilli(vm.item.remaining_quantity_milli)}×</span> left
                      </span>
                      <button
                        type="button"
                        class="ia-link-btn"
                        onclick={closeBuilder}
                      >
                        Close
                      </button>
                    </div>

                    <!-- Quantity Stepper + Quick Pills -->
                    <div class="ia-qty-row">
                      <div class="ia-stepper">
                        <button
                          type="button"
                          class="ia-step-btn"
                          aria-label="Decrease quantity"
                          disabled={busy || parsedBuilderQty <= 500}
                          onclick={() =>
                            stepBuilderQty(
                              vm.item,
                              parsedBuilderQty > QUANTITY_SCALE ? -QUANTITY_SCALE : -500,
                            )}
                        >
                          <Icon name="minus" size={12} />
                        </button>
                        <input
                          type="text"
                          inputmode="decimal"
                          class="ia-step-input mono-num"
                          bind:value={builderQtyInput}
                          aria-label="Quantity to allocate"
                        />
                        <button
                          type="button"
                          class="ia-step-btn"
                          aria-label="Increase quantity"
                          disabled={busy || parsedBuilderQty >= vm.item.remaining_quantity_milli}
                          onclick={() => stepBuilderQty(vm.item, QUANTITY_SCALE)}
                        >
                          <Icon name="plus" size={12} />
                        </button>
                      </div>

                      <div class="ia-qty-pills">
                        <button
                          type="button"
                          class="ia-qpill"
                          onclick={() => {
                            builderQtyInput = formatQuantityMilli(
                              vm.item.remaining_quantity_milli,
                            );
                          }}
                        >
                          All left
                        </button>
                        {#if vm.item.remaining_quantity_milli >= QUANTITY_SCALE}
                          <button
                            type="button"
                            class="ia-qpill"
                            onclick={() => {
                              const half = Math.max(
                                1,
                                Math.floor(vm.item.remaining_quantity_milli / 2),
                              );
                              builderQtyInput = formatQuantityMilli(half);
                            }}
                          >
                            ½
                          </button>
                        {/if}
                      </div>
                    </div>

                    <!-- Member Chips -->
                    <div class="ia-builder-members">
                      <div class="ia-chips-wrap">
                        {#each members as m (m.id)}
                          <button
                            type="button"
                            class="ia-chip {builderMemberIds.includes(m.id) ? 'active' : ''}"
                            disabled={busy}
                            onclick={() => toggleBuilderMember(m.id)}
                          >
                            {#if builderMemberIds.includes(m.id)}
                              <Icon name="check" size={11} strokeWidth={2.4} />
                            {/if}
                            <span>{m.id === currentMemberId ? 'You' : m.display_name}</span>
                          </button>
                        {/each}

                        {#if currentMemberId && members.length > 1}
                          <button
                            type="button"
                            class="ia-chip ia-chip-all"
                            disabled={busy}
                            onclick={() => {
                              builderMemberIds = [currentMemberId];
                            }}
                          >
                            Just me
                          </button>
                        {/if}

                        {#if members.length > 1}
                          <button
                            type="button"
                            class="ia-chip ia-chip-all {allBuilderMembersPicked ? 'active' : ''}"
                            disabled={busy}
                            onclick={() => {
                              builderMemberIds = allBuilderMembersPicked
                                ? []
                                : members.map((m) => m.id);
                            }}
                          >
                            All
                          </button>
                        {/if}
                      </div>
                    </div>

                    <!-- Live Preview & Submit -->
                    <div class="ia-builder-foot">
                      <span class="ia-builder-preview mono-num">
                        {#if !vm.builderQtyValid}
                          Enter qty ≤ {formatQuantityMilli(vm.item.remaining_quantity_milli)}
                        {:else if builderMemberIds.length === 0}
                          Select who shared this
                        {:else if builderMemberIds.length === 1}
                          {formatMinor(vm.builderPreviewMinor, currency)}
                        {:else}
                          {formatMinor(vm.builderPreviewMinor, currency)} · {formatPerPersonTag(vm.builderPreviewMinor, builderMemberIds.length)}
                        {/if}
                      </span>

                      <button
                        type="button"
                        class="btn btn-sm btn-primary"
                        disabled={busy || !vm.builderQtyValid || builderMemberIds.length === 0}
                        onclick={() => void submitBuilder(vm.item)}
                      >
                        Allocate {vm.builderQtyValid ? `${formatQuantityMilli(parsedBuilderQty)}×` : ''}
                      </button>
                    </div>
                  </div>
                {/if}
              {/if}
            {/if}
          {/if}
        </article>
      {/each}
    </div>
  {/if}

  <!-- Add Line Item (Editor Mode) -->
  {#if mode === 'editor' && !readonly && onAddItem}
    {#if addingItem}
      <form
        class="ia-add-form"
        onsubmit={(e) => {
          e.preventDefault();
          void submitNewItem();
        }}
      >
        <input
          type="text"
          class="input"
          bind:value={newItemDesc}
          placeholder="Item description (e.g. Nachos)"
          aria-label="New item description"
          autocomplete="off"
        />
        <div class="ia-item-edit-row">
          <label class="ia-mini-field">
            <span>Qty</span>
            <input
              type="text"
              inputmode="decimal"
              class="input mono-num ia-mini-input"
              bind:value={newItemQty}
              aria-label="New item quantity"
            />
          </label>
          <label class="ia-mini-field flex-1">
            <span>Total ({currencySymbol})</span>
            <input
              type="text"
              inputmode="decimal"
              class="input mono-num ia-mini-input right"
              bind:value={newItemAmt}
              placeholder={currencyDecimals === 0 ? '0' : '0.00'}
              aria-label="New item total amount"
            />
          </label>
        </div>
        <div class="ia-inline-actions">
          <button
            type="button"
            class="btn btn-sm"
            onclick={() => {
              addingItem = false;
              newItemDesc = '';
              newItemQty = '1';
              newItemAmt = '';
            }}
          >
            Cancel
          </button>
          <button
            type="submit"
            class="btn btn-sm btn-primary"
            disabled={busy || !canSubmitNewItem}
          >
            Add item
          </button>
        </div>
      </form>
    {:else}
      <button
        type="button"
        class="ia-add-trigger"
        disabled={busy}
        onclick={() => (addingItem = true)}
      >
        <Icon name="plus" size={13} />
        <span>Add line item</span>
      </button>
    {/if}
  {/if}
</div>

<style>
  .ia-root {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }

  .ia-filter-bar {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .ia-filter-pill {
    height: 24px;
    padding: 0 9px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ia-filter-pill:hover:not(:disabled):not(.active) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ia-filter-pill.active {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  .ia-filter-pill.has-warn:not(.active) {
    color: var(--warn-ink);
    border-color: var(--warn-border);
    background: var(--warn-bg);
  }

  .ia-empty {
    padding: 16px 12px;
    border: 1px dashed var(--border-hairline);
    border-radius: var(--radius-md);
    font-size: 12px;
    color: var(--ink-muted);
    text-align: center;
    background: var(--bg-canvas);
  }

  .ia-list {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .ia-card {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    padding: 9px 10px;
    display: flex;
    flex-direction: column;
    gap: 7px;
    min-width: 0;
  }

  .ia-card.unclaimed {
    border-left: 2.5px solid var(--warn-ink);
  }

  .ia-card.partial {
    border-left: 2.5px solid var(--warn-ink);
  }

  .ia-card.complete {
    border-left: 2.5px solid var(--pos-ink);
  }

  .ia-card-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 8px;
    min-width: 0;
  }

  .ia-card-title-wrap {
    display: flex;
    align-items: baseline;
    gap: 6px;
    min-width: 0;
    flex: 1;
  }

  .ia-qty-badge {
    display: inline-flex;
    align-items: center;
    padding: 0 5px;
    height: 18px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 600;
    flex-shrink: 0;
  }

  .ia-item-desc {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    word-break: break-word;
    line-height: 1.35;
  }

  .ia-card-right {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .ia-item-amt {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .ia-item-tools {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    margin-left: 2px;
  }

  .ia-tool-btn {
    width: 22px;
    height: 22px;
    border-radius: var(--radius-xs);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--ink-muted);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ia-tool-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ia-tool-btn.danger:hover:not(:disabled) {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .ia-status-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ia-status-pill {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 10.5px;
    font-weight: 500;
    padding: 1px 6px;
    border-radius: var(--radius-full);
    line-height: 1.4;
  }

  .ia-status-pill.complete {
    color: var(--pos-ink);
    background: var(--pos-bg);
  }

  .ia-status-pill.warn {
    color: var(--warn-ink);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
  }

  .ia-ea-hint {
    font-size: 11px;
    color: var(--ink-muted);
  }

  /* Selectable Member Chips */
  .ia-chips-wrap {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
  }

  .ia-chips-sub {
    padding-top: 6px;
    border-top: 1px solid var(--border-subtle);
  }

  .ia-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    max-width: 100%;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ia-chip span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ia-chip:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .ia-chip.active {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  .ia-chip-all {
    border-style: dashed;
    background: var(--bg-canvas);
  }

  .ia-chip-all.active {
    border-style: solid;
  }

  .ia-muted-note {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  /* Self-Claim Single Row */
  .ia-self-row {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .ia-claimed-by {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .ia-claimer-pill {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    border-radius: var(--radius-full);
    padding: 1px 7px;
  }

  .ia-claimer-pill.is-me {
    color: var(--focus-ring);
    background: var(--bg-selected);
    border: 1px solid var(--border-selected);
  }

  .ia-self-actions {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .ia-claim-btn {
    flex: 1;
    min-height: 32px;
    padding: 0 12px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12.5px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .ia-claim-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .ia-claim-btn.active {
    background: var(--pos-bg);
    border-color: var(--pos-border);
    color: var(--pos-ink);
  }

  .ia-split-more-btn {
    min-height: 32px;
    padding: 0 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    flex-shrink: 0;
  }

  .ia-split-more-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Multi-Quantity Slices */
  .ia-slices {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .ia-slice-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-subtle);
    min-width: 0;
  }

  .ia-slice-row.mine {
    background: var(--bg-selected);
    border-color: var(--border-selected);
  }

  .ia-slice-info {
    display: flex;
    align-items: baseline;
    gap: 6px;
    min-width: 0;
    flex: 1;
  }

  .ia-slice-qty {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-primary);
    flex-shrink: 0;
  }

  .ia-slice-names {
    font-size: 11.5px;
    color: var(--ink-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ia-slice-right {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-shrink: 0;
  }

  .ia-slice-amt {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .ia-slice-pill {
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-full);
    font-size: 11px;
    font-weight: 500;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }

  .ia-slice-pill.join:hover:not(:disabled) {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  .ia-slice-pill.leave {
    color: var(--ink-secondary);
  }

  .ia-slice-pill.leave:hover:not(:disabled) {
    background: var(--neg-bg);
    border-color: var(--neg-border);
    color: var(--neg-ink);
  }

  .ia-multi-triggers {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .ia-quick-claim-unit {
    height: 30px;
    padding: 0 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--action-primary);
    background: var(--action-primary);
    color: var(--ink-inverse);
    font-size: 12px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .ia-quick-claim-unit:hover:not(:disabled) {
    background: var(--action-primary-hover);
  }

  .ia-open-builder-btn {
    height: 30px;
    padding: 0 10px;
    border-radius: var(--radius-sm);
    border: 1px dashed var(--border-strong);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease, border-color var(--dur-fast) ease;
  }

  .ia-open-builder-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--ink-muted);
    color: var(--ink-primary);
  }

  /* Inline Multi-Quantity Builder */
  .ia-builder {
    padding: 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ia-builder-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ia-builder-label {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .ia-link-btn {
    font-size: 11px;
    color: var(--ink-muted);
    padding: 2px 4px;
  }

  .ia-link-btn:hover {
    color: var(--ink-primary);
    text-decoration: underline;
  }

  .ia-qty-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }

  .ia-stepper {
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    overflow: hidden;
  }

  .ia-step-btn {
    width: 28px;
    height: 28px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--ink-secondary);
  }

  .ia-step-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ia-step-input {
    width: 48px;
    height: 28px;
    border: none;
    border-left: 1px solid var(--border-subtle);
    border-right: 1px solid var(--border-subtle);
    outline: none;
    text-align: center;
    font-size: 12px;
    font-weight: 600;
    background: transparent;
  }

  .ia-qty-pills {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .ia-qpill {
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
  }

  .ia-qpill:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .ia-builder-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding-top: 6px;
    border-top: 1px solid var(--border-subtle);
  }

  .ia-builder-preview {
    font-size: 11px;
    color: var(--ink-secondary);
    min-width: 0;
  }

  /* Item Edit / Add Forms */
  .ia-item-edit,
  .ia-add-form {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .ia-add-form {
    padding: 9px 10px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
  }

  .ia-item-edit-row {
    display: flex;
    gap: 8px;
  }

  .ia-mini-field {
    display: flex;
    flex-direction: column;
    gap: 3px;
    width: 78px;
  }

  .ia-mini-field.flex-1 {
    flex: 1;
    width: auto;
  }

  .ia-mini-field span {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  .ia-mini-input {
    height: 28px;
    font-size: 12px;
    padding: 0 7px;
  }

  .ia-mini-input.right {
    text-align: right;
  }

  .ia-inline-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }

  .ia-add-trigger {
    height: 32px;
    padding: 0 10px;
    border-radius: var(--radius-md);
    border: 1px dashed var(--border-strong);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease, border-color var(--dur-fast) ease;
  }

  .ia-add-trigger:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
    border-color: var(--ink-muted);
  }

  @media (max-width: 767px) {
    .ia-chip {
      min-height: 36px;
      padding: 0 12px;
      font-size: 12.5px;
    }

    .ia-claim-btn,
    .ia-split-more-btn,
    .ia-quick-claim-unit,
    .ia-open-builder-btn,
    .ia-add-trigger {
      min-height: 40px;
      font-size: 13px;
    }

    .ia-step-btn,
    .ia-step-input {
      height: 36px;
    }

    .ia-step-btn {
      width: 36px;
    }

    .ia-slice-pill {
      min-height: 32px;
      padding: 0 11px;
      font-size: 12px;
    }

    .ia-filter-pill {
      min-height: 34px;
      padding: 0 12px;
      font-size: 12px;
    }
  }
</style>
