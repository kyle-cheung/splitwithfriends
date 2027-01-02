<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { areAllMembersOnAllUnits, areAllMembersOnUnit, getUnitClaimants } from '../itemized';
  import type { ExpenseItem, GroupMember } from '../types';

  export interface RoundsMember {
    member: GroupMember;
    initials: string;
    style: string; // from memberBadges.ts: --av-bg, --av-ink, --av-ring, --av-dot, --av-border
    count: number; // 0..qty
    interactive: boolean; // false for non-viewer rows on shared link
    dimmed: boolean; // true when another member is focused from Breakdown or non-viewer on shared link
  }

  interface Props {
    item: ExpenseItem;
    members: RoundsMember[];
    allMembers: GroupMember[];
    canAssignOthers: boolean;
    canAddPerson: boolean;
    disabled?: boolean;
    onToggleUnit: (unitIndex: number, memberId: string, on: boolean) => void;
    onToggleColumnAll: (unitIndex: number) => void;
    onToggleItemAll: () => void;
    onCycleMember: (memberId: string) => void;
    onClearMember: (memberId: string) => void;
    onIncrementMember: (memberId: string) => void;
    onDecrementMember: (memberId: string) => void;
    onAddPerson?: (displayName: string) => Promise<boolean>;
    onAddDraftChange?: (state: 'clean' | 'dirty' | 'saving') => void;
    onNeedIdentity?: () => void;
  }

  let {
    item,
    members,
    allMembers,
    canAssignOthers,
    canAddPerson,
    disabled = false,
    onToggleUnit,
    onToggleColumnAll,
    onToggleItemAll,
    onCycleMember,
    onClearMember,
    onIncrementMember,
    onDecrementMember,
    onAddPerson,
    onAddDraftChange,
    onNeedIdentity,
  }: Props = $props();

  const qty = $derived.by(() => {
    const q = Math.trunc(item.quantity);
    return Number.isFinite(item.quantity) && q >= 1 ? q : 1;
  });
  const unitIndexes = $derived(Array.from({ length: qty }, (_, i) => i + 1));
  const isLarge = $derived(qty > 8);
  const unitClaimants = $derived(getUnitClaimants(item));
  const allMemberIds = $derived(allMembers.map((m) => m.id));
  const allFull = $derived(areAllMembersOnAllUnits(item, allMemberIds));
  const unclaimedUnits = $derived(
    unitIndexes.filter((u) => (unitClaimants.get(u)?.length ?? 0) === 0).length,
  );

  let hoveredCol = $state<number | null>(null);

  function claimantCount(unitIndex: number): number {
    return unitClaimants.get(unitIndex)?.length ?? 0;
  }
  function isOn(memberId: string, unitIndex: number): boolean {
    return unitClaimants.get(unitIndex)?.includes(memberId) ?? false;
  }
  function isAllOnUnit(unitIndex: number): boolean {
    return areAllMembersOnUnit(item, unitIndex, allMemberIds);
  }
  function handleColEnter(unitIndex: number): void {
    if (canAssignOthers) hoveredCol = unitIndex;
  }
  function handleColLeave(unitIndex: number): void {
    if (hoveredCol === unitIndex) hoveredCol = null;
  }

  /* -------- Drag-to-paint across one person's pips (same row only) -------- */
  interface PaintState {
    pointerId: number;
    memberId: string;
    targetState: boolean;
    paintedUnits: Set<number>;
  }
  let paint: PaintState | null = null;
  let suppressPipClick = false;
  let suppressTimer: ReturnType<typeof setTimeout> | undefined = undefined;
  let gridEl = $state<HTMLDivElement | null>(null);

  // Clear any pending click-suppression timer when this grid unmounts.
  $effect(() => {
    return () => {
      if (suppressTimer) clearTimeout(suppressTimer);
      paint = null;
    };
  });

  function paintUnit(memberId: string, unitIndex: number): void {
    if (!paint || paint.memberId !== memberId || paint.paintedUnits.has(unitIndex)) return;
    paint.paintedUnits.add(unitIndex);
    if (isOn(memberId, unitIndex) !== paint.targetState) {
      onToggleUnit(unitIndex, memberId, paint.targetState);
    }
  }

  function handlePipPointerDown(e: PointerEvent, row: RoundsMember, unitIndex: number): void {
    // Touch never starts a paint: the browser classifies tap vs scroll, so a swipe
    // starting on a pip scrolls cleanly with zero accidental claims (tap still toggles via click).
    // Mouse and pen keep instant drag-to-paint.
    if (e.pointerType === 'touch') return;
    if (disabled || !row.interactive || !e.isPrimary || e.button !== 0) return;
    const memberId = row.member.id;
    const targetState = !isOn(memberId, unitIndex);
    paint = { pointerId: e.pointerId, memberId, targetState, paintedUnits: new Set([unitIndex]) };
    if (suppressTimer) {
      clearTimeout(suppressTimer);
      suppressTimer = undefined;
    }
    suppressPipClick = true;
    try {
      // Let pointerenter / elementFromPoint see neighbouring pips (touch gets implicit capture).
      (e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
    } catch {
      // Capture may already be released; painting still works via window pointermove.
    }
    onToggleUnit(unitIndex, memberId, targetState);
  }

  function handlePipPointerEnter(e: PointerEvent, row: RoundsMember, unitIndex: number): void {
    if (!paint || paint.pointerId !== e.pointerId || !row.interactive) return;
    paintUnit(row.member.id, unitIndex);
  }

  function handlePaintMove(e: PointerEvent): void {
    if (!paint || paint.pointerId !== e.pointerId) return;
    const found = document
      .elementFromPoint(e.clientX, e.clientY)
      ?.closest<HTMLElement>('[data-irg-unit]');
    // Never paint another item's grid that happens to share the screen.
    if (!found || !gridEl || !gridEl.contains(found)) return;
    const unitIndex = Number(found.dataset.irgUnit);
    const memberId = found.dataset.irgMember;
    if (!memberId || !Number.isFinite(unitIndex)) return;
    paintUnit(memberId, unitIndex);
  }

  function endPaint(): void {
    if (!paint) return;
    paint = null;
    if (suppressTimer) clearTimeout(suppressTimer);
    suppressTimer = setTimeout(() => {
      suppressPipClick = false;
      suppressTimer = undefined;
    }, 80);
  }

  function handlePipClick(row: RoundsMember, unitIndex: number): void {
    // A pointerdown already painted this pip; swallow its trailing click so it never double-toggles.
    // Keyboard Space/Enter arrives as a click with no preceding paint and toggles cleanly here.
    if (suppressPipClick) {
      suppressPipClick = false;
      if (suppressTimer) {
        clearTimeout(suppressTimer);
        suppressTimer = undefined;
      }
      return;
    }
    if (disabled || !row.interactive) return;
    onToggleUnit(unitIndex, row.member.id, !isOn(row.member.id, unitIndex));
  }

  /* -------- Person label -------- */
  function personTitle(row: RoundsMember): string | undefined {
    if (!row.interactive) {
      return !canAssignOthers && onNeedIdentity ? 'Claim your seat to claim units' : undefined;
    }
    if (row.count >= qty) return `Clear ${row.member.display_name} from all ${qty} units`;
    return `Assign ${row.member.display_name} to all ${qty} units`;
  }

  function handlePersonClick(row: RoundsMember): void {
    if (disabled) return;
    if (row.interactive) {
      onCycleMember(row.member.id);
    } else if (!canAssignOthers) {
      onNeedIdentity?.();
    }
  }

  /* -------- Inline add-person -------- */
  let addOpen = $state(false);
  let addName = $state('');
  let addError = $state(false);
  let addBusy = $state(false);
  let addInputEl = $state<HTMLInputElement | null>(null);
  let addBtnEl = $state<HTMLButtonElement | null>(null);

  // Report the inline draft's lifecycle to the parent (save-bar dirty tracking).
  // Use untrack() so reading/writing parent state inside onAddDraftChange never creates a feedback loop.
  $effect(() => {
    const state: 'clean' | 'dirty' | 'saving' = addBusy
      ? 'saving'
      : addOpen && addName.trim() !== ''
        ? 'dirty'
        : 'clean';
    untrack(() => onAddDraftChange?.(state));
  });
  $effect(() => () => {
    untrack(() => onAddDraftChange?.('clean'));
  });

  function openAdd(): void {
    addOpen = true;
    addName = '';
    addError = false;
    void tick().then(() => addInputEl?.focus());
  }

  function closeAdd(restoreFocus = false): void {
    addOpen = false;
    addName = '';
    addError = false;
    if (restoreFocus) {
      void tick().then(() => addBtnEl?.focus());
    }
  }

  function cancelAdd(): void {
    if (addBusy) return;
    closeAdd(true);
  }

  async function submitAdd(): Promise<void> {
    if (addBusy) return;
    const name = addName.trim().replace(/\s+/g, ' ');
    if (!name || !onAddPerson) {
      addError = true;
      await tick();
      addInputEl?.focus();
      addInputEl?.select();
      return;
    }
    addBusy = true;
    let ok = false;
    try {
      ok = await onAddPerson(name);
    } catch {
      ok = false;
    }
    // Re-enable the input before refocusing: focus() on a disabled field is silently ignored.
    addBusy = false;
    if (ok) {
      closeAdd();
      return;
    }
    addError = true;
    await tick();
    addInputEl?.focus();
    addInputEl?.select();
  }

  function handleAddKeydown(e: KeyboardEvent): void {
    if (e.key === 'Escape') {
      // Cancel just the inline field; never let the sheet/back handling see this Escape.
      e.stopImmediatePropagation();
      e.stopPropagation();
      e.preventDefault();
      closeAdd(true);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      void submitAdd();
    }
  }

  function handleAddInput(): void {
    if (addError) addError = false;
  }

  function handleAddBlur(e: FocusEvent): void {
    if (addBusy) return;
    // Focus moving to the cancel button is handled by its own click, not a blur-close.
    const related = e.relatedTarget as HTMLElement | null;
    if (related?.classList.contains('irg-add-cancel')) return;
    if (addName.trim() === '') closeAdd();
  }

  function handleAddCancelPointerDown(e: PointerEvent): void {
    // Keep focus in the input until the click closes it (and restores focus to the trigger).
    e.preventDefault();
  }
</script>

{#snippet allToggle()}
  <button
    type="button"
    class={`irg-all-btn${allFull ? ' irg-all-btn--active' : ''}`}
    title={allFull ? 'Clear everyone from all units' : 'Everyone on all units'}
    aria-pressed={allFull}
    {disabled}
    onclick={() => onToggleItemAll()}
  >
    All
  </button>
{/snippet}

{#snippet addRow()}
  {#if canAssignOthers && canAddPerson && onAddPerson}
    <div class="irg-add-row">
      {#if addOpen}
        <span class="irg-add-field">
          <input
            bind:this={addInputEl}
            bind:value={addName}
            class={`irg-add-input${addError ? ' irg-add-input--error' : ''}`}
            type="text"
            placeholder="Add person…"
            aria-label="New person name"
            aria-invalid={addError}
            maxlength="60"
            autocomplete="off"
            disabled={addBusy}
            onkeydowncapture={handleAddKeydown}
            onkeydown={handleAddKeydown}
            onblur={handleAddBlur}
            oninput={handleAddInput}
          />
          <button
            type="button"
            class="irg-add-cancel"
            title="Cancel"
            aria-label="Cancel adding person"
            disabled={addBusy}
            onpointerdown={handleAddCancelPointerDown}
            onclick={cancelAdd}
          >
            ×
          </button>
        </span>
      {:else}
        <button bind:this={addBtnEl} type="button" class="irg-add-btn" {disabled} onclick={openAdd}>
          + Add person…
        </button>
      {/if}
    </div>
  {/if}
{/snippet}

<svelte:window
  onpointermove={handlePaintMove}
  onpointerup={endPaint}
  onpointercancel={endPaint}
/>

<div class="irg" bind:this={gridEl}>
  {#if isLarge}
    <div class="irg-step-head">
      {#if canAssignOthers}
        {@render allToggle()}
      {/if}
      {#if unclaimedUnits > 0}
        <span
          class="irg-unclaimed-badge"
          role="img"
          aria-label={`${unclaimedUnits} unclaimed unit${unclaimedUnits === 1 ? '' : 's'}`}
        >
          {unclaimedUnits} unclaimed
        </span>
      {/if}
    </div>
    {#each members as row (row.member.id)}
      <div
        class={`irg-step-row${row.dimmed ? ' irg-row--dimmed' : ''}`}
        style={row.style}
      >
        <span class="irg-step-who">
          <span class="irg-avatar" aria-hidden="true">{row.initials}</span>
          <span class="irg-name">{row.member.display_name}</span>
        </span>
        <button
          type="button"
          class="irg-step-btn irg-step-dec"
          title={`Remove one unit from ${row.member.display_name}`}
          aria-label={`Remove one unit from ${row.member.display_name}`}
          disabled={disabled || !row.interactive || row.count <= 0}
          onclick={() => onDecrementMember(row.member.id)}
        >
          −
        </button>
        <span class="irg-step-count">
          {#key row.count}<span class="irg-step-count-tick">{row.count}</span>{/key}<span
            class="irg-step-total"> / {qty}</span
          >
        </span>
        <button
          type="button"
          class="irg-step-btn irg-step-inc"
          title={`Add one unit for ${row.member.display_name}`}
          aria-label={`Add one unit for ${row.member.display_name}`}
          disabled={disabled || !row.interactive || row.count >= qty}
          onclick={() => onIncrementMember(row.member.id)}
        >
          +
        </button>
      </div>
    {/each}
    {@render addRow()}
  {:else}
    <div class="irg-matrix-scroll"><div class="irg-matrix">
    <div class="irg-row irg-row--head">
      <div class="irg-who">
        {#if canAssignOthers}
          {@render allToggle()}
        {:else}
          <span aria-hidden="true"></span>
        {/if}
      </div>
      <div class="irg-cells">
          {#each unitIndexes as unitIndex (unitIndex)}
            {#if canAssignOthers}
              <button
                type="button"
                class={`irg-col${isAllOnUnit(unitIndex) ? ' irg-col--full' : ''}${claimantCount(unitIndex) === 0 ? ' irg-col--empty' : ''}${hoveredCol === unitIndex ? ' irg-col--hovered' : ''}`}
                title={isAllOnUnit(unitIndex)
                  ? `Clear everyone on #${unitIndex}`
                  : `Everyone on #${unitIndex}`}
                aria-label={`Toggle everyone on unit ${unitIndex}`}
                aria-pressed={isAllOnUnit(unitIndex)}
                {disabled}
                onclick={() => onToggleColumnAll(unitIndex)}
                onpointerenter={() => handleColEnter(unitIndex)}
                onpointerleave={() => handleColLeave(unitIndex)}
                onfocus={() => handleColEnter(unitIndex)}
                onblur={() => handleColLeave(unitIndex)}
              >
                {unitIndex}
              </button>
            {:else}
              <span
                class={`irg-col irg-col--static${isAllOnUnit(unitIndex) ? ' irg-col--full' : ''}${claimantCount(unitIndex) === 0 ? ' irg-col--empty' : ''}`}
              >
                {unitIndex}
              </span>
            {/if}
          {/each}
      </div>
    </div>
    {#each members as row (row.member.id)}
      <div class={`irg-row${row.dimmed ? ' irg-row--dimmed' : ''}`} style={row.style}>
        {#if row.interactive || (!canAssignOthers && onNeedIdentity)}
          <button
            type="button"
            class="irg-person"
            title={personTitle(row)}
            {disabled}
            onclick={() => handlePersonClick(row)}
          >
            <span class="irg-avatar" aria-hidden="true">{row.initials}</span>
            <span class="irg-name">{row.member.display_name}</span>
          </button>
        {:else}
          <span class="irg-person irg-person--static" title={personTitle(row)}>
            <span class="irg-avatar" aria-hidden="true">{row.initials}</span>
            <span class="irg-name">{row.member.display_name}</span>
          </span>
        {/if}
        <div class="irg-cells">
            {#each unitIndexes as unitIndex (unitIndex)}
              {#if row.interactive}
                <button
                  type="button"
                  class={`irg-pip${isOn(row.member.id, unitIndex) ? ' irg-pip--on' : ''}${claimantCount(unitIndex) === 0 ? ' irg-pip--empty-col' : ''}${hoveredCol === unitIndex ? ' irg-pip--col-hover' : ''}`}
                  data-irg-member={row.member.id}
                  data-irg-unit={unitIndex}
                  title={`${row.member.display_name} · unit ${unitIndex}`}
                  aria-pressed={isOn(row.member.id, unitIndex)}
                  aria-label={`${row.member.display_name} · unit ${unitIndex}`}
                  {disabled}
                  onpointerdown={(e) => handlePipPointerDown(e, row, unitIndex)}
                  onpointerenter={(e) => handlePipPointerEnter(e, row, unitIndex)}
                  onclick={() => handlePipClick(row, unitIndex)}
                >
                  <span class="irg-pip-dot" aria-hidden="true"></span>
                </button>
              {:else}
                <span
                  class={`irg-pip irg-pip--static${isOn(row.member.id, unitIndex) ? ' irg-pip--on' : ''}${claimantCount(unitIndex) === 0 ? ' irg-pip--empty-col' : ''}${hoveredCol === unitIndex ? ' irg-pip--col-hover' : ''}`}
                  data-irg-member={row.member.id}
                  data-irg-unit={unitIndex}
                  role="img"
                  aria-label={`${row.member.display_name} · unit ${unitIndex} · ${isOn(row.member.id, unitIndex) ? 'claimed' : 'not claimed'}`}
                  title={`${row.member.display_name} · unit ${unitIndex}`}
                >
                  <span class="irg-pip-dot" aria-hidden="true"></span>
                </span>
              {/if}
            {/each}
        </div>
        <span class={`irg-count${row.count === 0 ? ' irg-count--zero' : ''}`}>
          {#key row.count}<span class="irg-count-tick">{row.count}</span>{/key}
        </span>
        {#if row.interactive && row.count > 0 && canAssignOthers}
          <button
            type="button"
            class="irg-clear-btn"
            title={`Clear ${row.member.display_name} from this item`}
            aria-label={`Remove ${row.member.display_name} from this item`}
            {disabled}
            onclick={() => onClearMember(row.member.id)}
          >
            ×
          </button>
        {:else}
          <span class="irg-clear-slot" aria-hidden="true"></span>
        {/if}
      </div>
    {/each}
    </div></div>
    {@render addRow()}
  {/if}
</div>

<style>
  .irg {
    --irg-cell: 28px;
    --irg-who: 112px;
    --irg-dot: 18px;
    --irg-neg: var(--neg, var(--neg-ink, #e11d48));
    --irg-neg-line: var(--neg-line, var(--neg-border, #fecdd3));
    --irg-neg-bg: var(--neg-bg, #fff1f2);
    --irg-accent: var(--accent, var(--focus-ring, #2563eb));
    --irg-accent-soft: var(--accent-soft, var(--bg-selected, #eff6ff));
    --irg-accent-ring: var(--accent-ring, var(--border-selected, #dbeafe));
    box-sizing: border-box;
    width: 100%;
    min-width: 0;
    max-width: 100%;
    padding: 6px 0 2px;
    color: var(--ink-primary);
    font-family: var(--font-sans);
    animation: irgExpand 0.16s var(--ease-out, cubic-bezier(0.16, 1, 0.3, 1));
  }
  .irg *,
  .irg *::before,
  .irg *::after {
    box-sizing: border-box;
  }
  /* Zero-specificity reset: single-class state rules (.irg-col--full, .irg-step-btn, …) must win. */
  :where(.irg button) {
    font: inherit;
    color: inherit;
    background: none;
    border: 0;
    padding: 0;
    cursor: pointer;
    -webkit-tap-highlight-color: transparent;
  }
  :where(.irg button:disabled) {
    cursor: default;
  }
  :where(.irg button:focus-visible),
  :where(.irg input:focus-visible) {
    outline: 2px solid var(--focus-ring, #2563eb);
    outline-offset: 1px;
  }
  @keyframes irgExpand {
    from {
      opacity: 0;
      transform: translateY(-3px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }
  @keyframes irgPipPop {
    0% {
      transform: scale(0.6);
    }
    55% {
      transform: scale(1.18);
    }
    100% {
      transform: scale(1);
    }
  }
  @keyframes irgCountTick {
    from {
      transform: scale(0.7);
      opacity: 0.4;
    }
    to {
      transform: scale(1);
      opacity: 1;
    }
  }

  .irg-row {
    display: flex;
    align-items: center;
    gap: 4px;
    min-height: 34px;
    min-width: 0;
    max-width: 100%;
    transition: opacity 0.13s ease;
  }
  .irg-row--head {
    min-height: 26px;
  }
  .irg-row--dimmed {
    opacity: 0.42;
  }
  .irg-who {
    width: var(--irg-who);
    flex: none;
    display: flex;
    align-items: center;
    min-width: 0;
    height: 100%;
    position: sticky;
    left: 0;
    z-index: 2;
    background: var(--bg-canvas, #ffffff);
    box-shadow: inset -1px 0 0 var(--border-hairline);
  }
  .irg-person {
    width: var(--irg-who);
    flex: none;
    min-height: 28px;
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 2px 6px 2px 0;
    border-radius: 8px;
    text-align: left;
    min-width: 0;
    position: sticky;
    left: 0;
    z-index: 2;
    background: var(--bg-canvas, #ffffff);
    box-shadow: inset -1px 0 0 var(--border-hairline);
  }
  .irg-person:hover .irg-name {
    color: var(--ink-primary);
  }
  .irg-person--static {
    cursor: default;
  }
  .irg-person--static:hover .irg-name {
    color: var(--ink-secondary);
  }
  .irg-avatar {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    background: var(--av-bg, #f3f4f6);
    color: var(--av-ink, #4b5563);
    border: 1px solid var(--av-ring, #d1d5db);
    font-size: 8.5px;
    font-weight: 700;
    display: inline-grid;
    place-items: center;
    flex: none;
    line-height: 1;
  }
  .irg-name {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  /* One shared horizontal scroller for header + all rows, so columns never drift apart. */
  .irg-matrix-scroll {
    overflow-x: auto;
    overflow-y: hidden;
    min-width: 0;
    max-width: 100%;
    padding: 4px 3px;
    scrollbar-width: none;
  }
  .irg-matrix-scroll::-webkit-scrollbar {
    display: none;
  }
  .irg-matrix {
    min-width: 100%;
    width: max-content;
  }
  .irg-cells {
    display: flex;
    align-items: center;
    flex: none;
  }
  .irg-col {
    width: var(--irg-cell);
    height: 24px;
    flex: none;
    display: grid;
    place-items: center;
    border-radius: 6px;
    font-family: var(--font-mono);
    font-size: 10.5px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    color: var(--ink-muted);
    transition:
      background 0.13s ease,
      color 0.13s ease,
      box-shadow 0.13s ease;
  }
  button.irg-col:hover,
  .irg-col--hovered {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .irg-col--empty {
    color: var(--irg-neg);
  }
  .irg-col--full {
    background: var(--irg-accent-soft);
    color: var(--irg-accent);
    box-shadow: inset 0 0 0 1px var(--irg-accent-ring);
  }
  button.irg-col--full:hover,
  .irg-col--full.irg-col--hovered {
    background: var(--irg-accent-soft);
    color: var(--irg-accent);
  }
  .irg-col--static {
    cursor: default;
  }
  .irg-pip {
    width: var(--irg-cell);
    height: var(--irg-cell);
    flex: none;
    display: grid;
    place-items: center;
    border-radius: 8px;
    touch-action: manipulation;
    user-select: none;
    -webkit-user-select: none;
    cursor: pointer;
    transition: background 0.13s ease;
  }
  .irg-pip--static {
    cursor: default;
  }
  .irg-pip-dot {
    width: var(--irg-dot);
    height: var(--irg-dot);
    border-radius: 50%;
    border: 1.5px solid var(--border-strong);
    background: var(--bg-elevated, #ffffff);
    display: block;
    transition:
      transform 0.12s var(--ease-out, cubic-bezier(0.16, 1, 0.3, 1)),
      background 0.13s ease,
      border-color 0.13s ease;
  }
  .irg-pip--on .irg-pip-dot {
    background: var(--av-dot, #9ca3af);
    border-color: var(--av-dot, #9ca3af);
    animation: irgPipPop 0.18s var(--ease-out, cubic-bezier(0.16, 1, 0.3, 1));
  }
  .irg-pip--empty-col .irg-pip-dot {
    border-color: var(--irg-neg-line);
  }
  @media (hover: hover) and (pointer: fine) {
    button.irg-pip:hover .irg-pip-dot {
      transform: scale(1.12);
    }
    button.irg-pip:hover:not(.irg-pip--on):not(.irg-pip--empty-col) .irg-pip-dot {
      border-color: var(--av-dot, #9ca3af);
    }
    button.irg-pip--empty-col:hover .irg-pip-dot {
      border-color: var(--irg-neg);
    }
  }
  .irg-pip--col-hover {
    background: var(--bg-hover);
    background: color-mix(in srgb, var(--irg-accent) 7%, transparent);
  }
  .irg-pip--col-hover .irg-pip-dot {
    transform: scale(1.1);
    border-color: var(--av-ring, var(--av-dot, #9ca3af));
  }
  .irg-pip--on.irg-pip--col-hover .irg-pip-dot {
    border-color: var(--av-dot, #9ca3af);
  }
  button.irg-pip:active .irg-pip-dot {
    transform: scale(0.86);
  }
  .irg-count {
    width: 22px;
    flex: none;
    text-align: right;
    font-family: var(--font-mono);
    font-size: 11px;
    font-variant-numeric: tabular-nums;
    color: var(--ink-primary);
  }
  .irg-count--zero {
    color: var(--ink-muted);
  }
  .irg-count-tick {
    display: inline-block;
    animation: irgCountTick 0.16s var(--ease-out, cubic-bezier(0.16, 1, 0.3, 1));
  }
  .irg-clear-btn {
    width: 22px;
    height: 22px;
    flex: none;
    display: grid;
    place-items: center;
    border-radius: 50%;
    color: var(--ink-muted);
    font-size: 14px;
    line-height: 1;
    opacity: 0;
    transition:
      opacity 0.13s ease,
      color 0.13s ease,
      background 0.13s ease;
  }
  .irg-row:focus-within .irg-clear-btn {
    opacity: 1;
  }
  @media (hover: hover) and (pointer: fine) {
    .irg-row:hover .irg-clear-btn {
      opacity: 1;
    }
  }
  .irg-clear-btn:hover {
    color: var(--irg-neg);
    background: var(--irg-neg-bg);
  }
  .irg-clear-slot {
    width: 22px;
    flex: none;
  }
  .irg-all-btn {
    min-width: 36px;
    height: 24px;
    padding: 0 10px;
    border-radius: var(--radius-full, 9999px);
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-muted);
    flex: none;
    transition:
      background 0.13s ease,
      color 0.13s ease,
      box-shadow 0.13s ease;
  }
  .irg-all-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .irg-all-btn--active,
  .irg-all-btn--active:hover {
    background: var(--irg-accent-soft);
    color: var(--irg-accent);
    box-shadow: inset 0 0 0 1px var(--irg-accent-ring);
  }
  .irg-add-row {
    padding-top: 4px;
    min-width: 0;
    display: flex;
    align-items: center;
  }
  .irg-add-field {
    display: flex;
    align-items: center;
    gap: 4px;
    flex: 1;
    min-width: 0;
  }
  .irg-add-cancel {
    width: 28px;
    height: 28px;
    min-width: 28px;
    flex: none;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: var(--ink-muted);
    font-size: 15px;
    line-height: 1;
    transition:
      color 0.13s ease,
      background 0.13s ease,
      opacity 0.13s ease;
  }
  .irg-add-cancel:hover:not(:disabled) {
    color: var(--irg-neg);
    background: var(--irg-neg-bg);
  }
  .irg-add-cancel:disabled {
    opacity: 0.35;
  }
  .irg-add-btn {
    min-height: 28px;
    min-width: 44px;
    padding: 2px 8px 2px 0;
    border-radius: 8px;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-muted);
    text-align: left;
    transition:
      color 0.13s ease,
      background 0.13s ease;
  }
  .irg-add-btn:hover {
    color: var(--ink-secondary);
    background: var(--bg-hover);
  }
  .irg-add-input {
    flex: 1;
    min-width: 0;
    width: 100%;
    max-width: 240px;
    height: 30px;
    padding: 3px 1px;
    border: 0;
    border-bottom: 1.5px solid var(--border-strong);
    border-radius: 0;
    background: transparent;
    font-size: 13px;
    font-family: inherit;
    color: var(--ink-primary);
  }
  .irg-add-input::placeholder {
    color: var(--ink-muted);
  }
  .irg-add-input:focus-visible {
    outline: none;
    border-bottom-color: var(--irg-accent);
  }
  .irg-add-input--error {
    border-bottom-color: var(--irg-neg);
  }
  .irg-step-head {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 28px;
    padding-bottom: 2px;
    min-width: 0;
  }
  .irg-unclaimed-badge {
    margin-left: auto;
    flex: none;
    white-space: nowrap;
    border-radius: var(--radius-full, 9999px);
    border: 1px solid var(--irg-neg-line);
    background: var(--irg-neg-bg);
    color: var(--irg-neg);
    font-size: 11px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    padding: 2px 8px;
    line-height: 1.4;
  }
  .irg-step-row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 36px;
    min-width: 0;
    max-width: 100%;
    transition: opacity 0.13s ease;
  }
  .irg-step-who {
    display: flex;
    align-items: center;
    gap: 7px;
    flex: 1;
    min-width: 0;
  }
  .irg-step-btn {
    width: 28px;
    height: 28px;
    flex: none;
    border-radius: 50%;
    border: 1.5px solid var(--border-strong);
    background: var(--bg-elevated, #ffffff);
    color: var(--ink-secondary);
    font-size: 16px;
    line-height: 1;
    display: grid;
    place-items: center;
    transition:
      transform 0.12s var(--ease-out, cubic-bezier(0.16, 1, 0.3, 1)),
      background 0.13s ease,
      border-color 0.13s ease,
      color 0.13s ease,
      opacity 0.13s ease;
  }
  .irg-step-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--ink-muted);
    color: var(--ink-primary);
  }
  .irg-step-btn:active:not(:disabled) {
    transform: scale(0.9);
  }
  .irg-step-btn:disabled {
    opacity: 0.35;
  }
  .irg-step-count {
    min-width: 54px;
    flex: none;
    text-align: center;
    font-family: var(--font-mono);
    font-size: 12.5px;
    font-variant-numeric: tabular-nums;
    color: var(--ink-primary);
  }
  .irg-step-total {
    color: var(--ink-muted);
  }
  .irg-step-count-tick {
    display: inline-block;
    animation: irgCountTick 0.16s var(--ease-out, cubic-bezier(0.16, 1, 0.3, 1));
  }

  @media (pointer: coarse) {
    .irg-add-input {
      font-size: 16px;
    }
  }

  @media (max-width: 767px) {
    .irg {
      --irg-cell: 44px;
      --irg-who: 72px;
      --irg-dot: 22px;
      padding-top: 2px;
    }
    .irg-row {
      min-height: 44px;
      gap: 2px;
    }
    .irg-row--head {
      min-height: 44px;
    }
    .irg-person {
      min-height: 44px;
      gap: 6px;
      padding-right: 2px;
    }
    .irg-avatar {
      width: 24px;
      height: 24px;
      font-size: 9px;
    }
    .irg-name {
      font-size: 13px;
    }
    .irg-col {
      height: 44px;
      font-size: 12px;
      border-radius: 8px;
    }
    .irg-count {
      width: 22px;
      font-size: 12px;
    }
    .irg-clear-btn,
    .irg-clear-slot {
      display: none;
    }
    .irg-all-btn {
      min-width: 44px;
      min-height: 44px;
      height: 44px;
      padding: 0 12px;
      font-size: 13px;
    }
    .irg-add-btn {
      min-height: 44px;
      padding: 0 10px 0 2px;
      font-size: 13px;
    }
    .irg-add-input {
      height: 44px;
      max-width: 100%;
    }
    .irg-add-cancel {
      width: 44px;
      height: 44px;
      min-width: 44px;
      min-height: 44px;
      font-size: 18px;
    }
    .irg-step-head {
      min-height: 44px;
    }
    .irg-step-row {
      min-height: 48px;
    }
    .irg-step-btn {
      width: 44px;
      height: 44px;
      font-size: 20px;
    }
    .irg-step-count {
      min-width: 56px;
      font-size: 14px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .irg,
    .irg *,
    .irg *::before,
    .irg *::after {
      animation-duration: 0.01ms !important;
      transition-duration: 0.01ms !important;
    }
  }
</style>


