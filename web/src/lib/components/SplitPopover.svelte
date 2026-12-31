<script lang="ts" module>
  export type { SplitDraft } from '../splitEditor.svelte';
</script>

<script lang="ts">
  import { tick, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import {
    formatMinor,
    getCurrencyInfo,
    amountPlaceholder,
  } from '../currency';
  import { SplitEditor, type SplitDraft, type SplitEditorConfig } from '../splitEditor.svelte';
  import { formatBpsToPercentString } from '../splitMath';
  import type { DefaultSplitType } from '../types';

  interface Props extends SplitEditorConfig {
    /** Edit a split the caller owns (built from this same config) instead of a private one. */
    editor?: SplitEditor;
    mode?: 'popover' | 'inline' | 'anchored';
    anchorEl?: HTMLElement | null;
    align?: 'left' | 'right';
    compact?: boolean;
    disabled?: boolean;
    saving?: boolean;
    paidByMember?: Record<string, number>;
    headerHint?: string;
    ariaLabel?: string;
    onChange?: (draft: SplitDraft) => void;
    onConfirm?: (draft: SplitDraft) => void | Promise<void>;
    onCancel?: () => void;
    onSelectItemized?: () => void;
  }

  const SPLIT_MODES: DefaultSplitType[] = ['equal', 'exact', 'percentage'];
  const MODE_BY_HOTKEY: Partial<Record<string, DefaultSplitType>> = {
    e: 'equal',
    x: 'exact',
    p: 'percentage',
    '%': 'percentage',
  };
  const MAX_MEMBER_HOTKEYS = 9;
  const SPLIT_HOTKEY = /^[exp%iacf1-9]$/i;

  let {
    members,
    totalMinor,
    currency,
    splitType,
    splitScope = 'all_group',
    initialSplits,
    resetKey,
    mode = 'popover',
    anchorEl = null,
    align = 'right',
    compact = false,
    disabled = false,
    saving = false,
    hideBackfill = false,
    paidByMember,
    headerHint,
    ariaLabel = 'Edit expense split',
    onChange,
    onConfirm,
    onCancel,
    onSelectItemized,
    composer = false,
    editor: sharedEditor,
  }: Props = $props();

  const editor = untrack(
    () =>
      sharedEditor ??
      new SplitEditor(() => ({
        members,
        totalMinor,
        currency,
        splitType,
        splitScope,
        initialSplits,
        resetKey,
        hideBackfill,
        composer,
      })),
  );

  let open = $state(false);
  let placedAbove = $state(false);
  let menuStyle = $state('');
  let triggerEl = $state<HTMLButtonElement | null>(null);
  let panelEl = $state<HTMLDivElement | null>(null);
  let tabsEl = $state<HTMLDivElement | null>(null);

  // Emit draft whenever it actually changes
  let lastEmittedSig = '';
  $effect(() => {
    const d = editor.draft;
    const sig = `${d.split_type}:${d.split_scope}:${d.isValid}:${d.splits
      .map((s) => `${s.member_id}=${s.share_minor ?? ''}/${s.input_value_minor ?? ''}`)
      .join(',')}`;
    if (sig !== lastEmittedSig) {
      lastEmittedSig = sig;
      onChange?.(d);
    }
  });

  // Trigger summary label
  let triggerSummary = $derived.by(() => {
    const count = editor.selectedIds.length;
    if (editor.activeType === 'equal') {
      if (editor.allSelected && editor.fullGroupMembers.length > 0 && editor.includeFutureMembers) {
        return `Equal · All (${count})`;
      }
      return `Equal · ${count}`;
    }
    if (editor.activeType === 'exact') return `Exact · ${count}`;
    return `% · ${count}`;
  });

  // Popover portal & positioning
  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) node.parentNode.removeChild(node);
    };
  }

  function updatePosition(): void {
    const referenceEl = mode === 'anchored' ? anchorEl : triggerEl;
    if (!referenceEl || (mode === 'popover' && !open)) return;
    const rect = referenceEl.getBoundingClientRect();
    const margin = 10;
    const gap = 5;
    const width = Math.min(340, window.innerWidth - margin * 2);
    const estimatedHeight = panelEl?.offsetHeight ?? 360;

    const spaceBelow = window.innerHeight - rect.bottom - margin - gap;
    const spaceAbove = rect.top - margin - gap;
    const shouldFlip = spaceBelow < estimatedHeight && spaceAbove > spaceBelow;
    placedAbove = shouldFlip;

    const maxHeight = Math.max(220, Math.min(440, shouldFlip ? spaceAbove : spaceBelow));
    let left = align === 'right' ? rect.right - width : rect.left;
    left = Math.max(margin, Math.min(left, window.innerWidth - width - margin));

    if (shouldFlip) {
      const bottom = window.innerHeight - rect.top + gap;
      menuStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;width:${Math.round(width)}px;max-height:${Math.round(maxHeight)}px;`;
    } else {
      const top = rect.bottom + gap;
      menuStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;width:${Math.round(width)}px;max-height:${Math.round(maxHeight)}px;`;
    }
  }

  function focusFirstInteractive(): void {
    if (!panelEl) return;
    const activeTab = panelEl.querySelector<HTMLButtonElement>(
      '[role="tab"][aria-selected="true"]:not(:disabled)',
    );
    if (activeTab) {
      activeTab.focus({ preventScroll: true });
      return;
    }
    const fallback = panelEl.querySelector<HTMLElement>(
      'button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex="-1"])',
    );
    (fallback ?? panelEl).focus({ preventScroll: true });
  }

  function closePopover(returnFocus = true): void {
    open = false;
    if (returnFocus) {
      triggerEl?.focus({ preventScroll: true });
    }
  }

  function cancelAnchored(returnFocus = true): void {
    if (saving) return;
    const returnTarget = anchorEl;
    onCancel?.();
    if (returnFocus && returnTarget?.isConnected) {
      returnTarget.focus({ preventScroll: true });
    }
  }

  type SplitTabKey = DefaultSplitType | 'itemized';

  function handleSelectItemized(): void {
    if (!onSelectItemized) return;
    open = false;
    onSelectItemized();
  }

  function handleTabKeydown(e: KeyboardEvent, current: SplitTabKey): void {
    if (e.isComposing) return;
    const modes: readonly SplitTabKey[] = onSelectItemized
      ? ['equal', 'exact', 'percentage', 'itemized']
      : SPLIT_MODES;
    let next: SplitTabKey | null = null;
    const idx = modes.indexOf(current);
    if (e.key === 'ArrowRight') {
      next = modes[(idx + 1) % modes.length];
    } else if (e.key === 'ArrowLeft') {
      next = modes[(idx - 1 + modes.length) % modes.length];
    } else if (e.key === 'Home') {
      next = modes[0];
    } else if (e.key === 'End') {
      next = modes[modes.length - 1];
    }
    if (!next) return;
    e.preventDefault();
    e.stopPropagation();
    if (next === 'itemized') {
      tabsEl
        ?.querySelector<HTMLButtonElement>('[data-split-tab="itemized"]')
        ?.focus({ preventScroll: true });
      return;
    }
    editor.switchType(next);
    void tick().then(focusActiveTab);
  }

  function focusActiveTab(): void {
    tabsEl
      ?.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]')
      ?.focus({ preventScroll: true });
  }

  function getHotkeyAction(key: string): (() => void) | null {
    const k = key.toLowerCase();
    const nextMode = MODE_BY_HOTKEY[k];
    if (nextMode) {
      return () => {
        editor.switchType(nextMode);
        void tick().then(focusActiveTab);
      };
    }
    if (k === 'i' && onSelectItemized) return handleSelectItemized;
    if (k === 'a') return () => editor.selectAll();
    if (k === 'c') return () => editor.clearAll();
    if (k === 'f' && editor.showFutureToggle) {
      return () => {
        editor.toggleFutureMembers();
      };
    }
    if (/^[1-9]$/.test(k)) {
      const index = Number(k) - 1;
      const member = editor.visibleMembers[index];
      if (!member) return null;
      return () => {
        editor.toggleMember(member.id);
        // Long groups scroll: never toggle someone the user cannot see
        panelEl?.querySelectorAll('.sp-member-row')[index]?.scrollIntoView({ block: 'nearest' });
      };
    }
    return null;
  }

  // Capture phase, so a handled key never also reaches the table/global hotkeys
  function handleHotkey(e: KeyboardEvent): void {
    if (mode === 'popover' && !open) return;
    if (e.isComposing || e.metaKey || e.ctrlKey || e.altKey) return;
    const target = e.target;
    if (target instanceof HTMLInputElement && target.type !== 'checkbox') return;
    const insideEditor = target instanceof Node && Boolean(panelEl?.contains(target));
    if (!insideEditor && (mode === 'inline' || target !== document.body)) return;

    // Swallow every split key, even one with nothing to act on, so it never triggers a global hotkey
    if (!SPLIT_HOTKEY.test(e.key)) return;
    e.preventDefault();
    e.stopPropagation();
    const action = getHotkeyAction(e.key);
    if (!action || e.repeat || disabled || saving) return;
    action();
    // The key may have removed the focused control (e.g. the future-members toggle)
    void tick().then(() => {
      if (document.activeElement === document.body) focusActiveTab();
    });
  }

  async function toggleOpen(): Promise<void> {
    if (disabled) return;
    if (open) {
      closePopover(true);
      return;
    }
    open = true;
    await tick();
    updatePosition();
    focusFirstInteractive();
  }

  $effect(() => {
    const isFloatingOpen = (mode === 'popover' && open) || mode === 'anchored';
    const referenceEl = mode === 'anchored' ? anchorEl : triggerEl;
    if (!isFloatingOpen) return;

    if (mode === 'anchored') {
      if (referenceEl) {
        updatePosition();
      }
      void tick().then(() => {
        updatePosition();
        focusFirstInteractive();
      });
    }

    const handlePointerDown = (e: PointerEvent) => {
      if (mode === 'anchored' && saving) return;
      const target = e.target as Node | null;
      if (!target) return;
      if (referenceEl?.contains(target) || panelEl?.contains(target)) return;
      if (mode === 'anchored') {
        onCancel?.();
      } else {
        open = false;
      }
    };

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      if (e.key === 'Escape') {
        // A save in flight may be waiting on a confirmation dialog, which owns Escape
        if (mode === 'anchored' && saving) return;
        e.preventDefault();
        e.stopPropagation();
        if (mode === 'anchored') {
          cancelAnchored(true);
        } else {
          closePopover(true);
        }
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
        if (!panelEl?.contains(e.target as Node | null) && e.target !== panelEl) {
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        if (!editor.draft.isValid || saving) return;
        if (mode === 'anchored') {
          void onConfirm?.(editor.draft);
        } else {
          void onConfirm?.(editor.draft);
          closePopover(true);
        }
      }
    };

    const handleReposition = () => updatePosition();

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeydown, true);
    window.addEventListener('resize', handleReposition, { passive: true });
    window.addEventListener('scroll', handleReposition, { capture: true, passive: true });

    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeydown, true);
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
    };
  });

  let currencyInfo = $derived(getCurrencyInfo(currency));
  let currencySymbol = $derived(currencyInfo.symbol.trim());
  let exactPlaceholder = $derived(amountPlaceholder(currencyInfo.code));

  let exactStatusClass = $derived(
    editor.exactParsed.hasInvalidInput
      ? 'status-err'
      : editor.exactParsed.remaining === 0
        ? 'status-ok'
        : editor.exactParsed.remaining > 0
          ? 'status-warn'
          : 'status-err',
  );

  let pctStatusClass = $derived(
    editor.pctParsed.hasInvalidInput
      ? 'status-err'
      : editor.pctParsed.remainingBps === 0
        ? 'status-ok'
        : editor.pctParsed.remainingBps > 0
          ? 'status-warn'
          : 'status-err',
  );

  let memberRows = $derived(
    editor.visibleMembers.map((member) => ({
      member,
      checked: editor.selectedSet.has(member.id),
      paidMinor: paidByMember?.[member.id] ?? 0,
    })),
  );

  function handleInputEnter(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey && editor.draft.isValid && !saving) {
      if (mode === 'anchored') {
        e.preventDefault();
        e.stopPropagation();
        void onConfirm?.(editor.draft);
      } else if (mode === 'popover') {
        e.preventDefault();
        e.stopPropagation();
        void onConfirm?.(editor.draft);
        closePopover(true);
      }
    }
  }

  function handleCheckboxKeydown(e: KeyboardEvent, onToggle: () => void): void {
    if (e.isComposing) return;
    if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey) {
      e.preventDefault();
      e.stopPropagation();
      onToggle();
    }
  }
</script>

<svelte:window onkeydowncapture={handleHotkey} />

{#snippet hint(key: string)}
  <kbd class="sp-kbd" aria-hidden="true">{key}</kbd>
{/snippet}

{#snippet editorBody()}
  <div class="sp-editor">
    {#if headerHint}
      <div class="sp-header-hint">
        <Icon name="info" size={12} />
        <span>{headerHint}</span>
      </div>
    {/if}

    <!-- Segmented Split Mode Tabs -->
    <div
      bind:this={tabsEl}
      class="sp-tabs {onSelectItemized ? 'has-itemized' : ''}"
      role="tablist"
      aria-label="Split mode"
    >
      <button
        type="button"
        role="tab"
        data-split-tab="equal"
        aria-selected={editor.activeType === 'equal'}
        tabindex={editor.activeType === 'equal' ? 0 : -1}
        class="sp-tab {editor.activeType === 'equal' ? 'active' : ''}"
        onclick={() => editor.switchType('equal')}
        onkeydown={(e) => handleTabKeydown(e, 'equal')}
        aria-keyshortcuts="E"
      >
        Equal{@render hint('E')}
      </button>
      <button
        type="button"
        role="tab"
        data-split-tab="exact"
        aria-selected={editor.activeType === 'exact'}
        tabindex={editor.activeType === 'exact' ? 0 : -1}
        class="sp-tab {editor.activeType === 'exact' ? 'active' : ''}"
        onclick={() => editor.switchType('exact')}
        onkeydown={(e) => handleTabKeydown(e, 'exact')}
        aria-keyshortcuts="X"
      >
        Exact{@render hint('X')}
      </button>
      <button
        type="button"
        role="tab"
        data-split-tab="percentage"
        aria-selected={editor.activeType === 'percentage'}
        tabindex={editor.activeType === 'percentage' ? 0 : -1}
        class="sp-tab {editor.activeType === 'percentage' ? 'active' : ''}"
        onclick={() => editor.switchType('percentage')}
        onkeydown={(e) => handleTabKeydown(e, 'percentage')}
        aria-keyshortcuts="P"
      >
        %{@render hint('P')}
      </button>
      {#if onSelectItemized}
        <button
          type="button"
          role="tab"
          data-split-tab="itemized"
          aria-selected="false"
          tabindex={-1}
          class="sp-tab sp-tab-itemized"
          onclick={handleSelectItemized}
          onkeydown={(e) => handleTabKeydown(e, 'itemized')}
          aria-keyshortcuts="I"
        >
          Itemized{@render hint('I')}
        </button>
      {/if}
    </div>

    <!-- Selection Header + All-Group Badge -->
    <div class="sp-subbar">
      <div class="sp-select-actions">
        <button type="button" class="sp-link-btn" onclick={() => editor.selectAll()} aria-keyshortcuts="A">
          Select all{@render hint('A')}
        </button>
        <span class="sp-sep" aria-hidden="true">·</span>
        <button type="button" class="sp-link-btn" onclick={() => editor.clearAll()} aria-keyshortcuts="C">
          Clear{@render hint('C')}
        </button>
      </div>
      {#if editor.showFutureToggle && editor.includeFutureMembers}
        <span class="sp-backfill-badge" title="New members who join later can optionally be added to this expense">
          <span class="sp-dot"></span>
          All group
        </span>
      {:else}
        <span class="sp-count-hint">
          {editor.selectedIds.length} of {editor.visibleMembers.length}
        </span>
      {/if}
    </div>

    <!-- Member Checklist -->
    <div class="sp-members">
      {#if editor.visibleMembers.length === 0}
        <div class="sp-empty">No members in this group yet.</div>
      {:else}
        {#each memberRows as row, i (row.member.id)}
          <div class="sp-member-row {row.checked ? 'checked' : 'unchecked'}">
            <label class="sp-member-check">
              <input
                type="checkbox"
                checked={row.checked}
                onchange={() => editor.toggleMember(row.member.id)}
                onkeydown={(e) => handleCheckboxKeydown(e, () => editor.toggleMember(row.member.id))}
                aria-keyshortcuts={i < MAX_MEMBER_HOTKEYS ? String(i + 1) : undefined}
              />
              <span class="sp-member-name" title={row.member.display_name}>
                {row.member.display_name}
              </span>
              {#if i < MAX_MEMBER_HOTKEYS}
                {@render hint(String(i + 1))}
              {/if}
              {#if row.paidMinor > 0}
                <span class="sp-paid-hint mono-num" title="Already paid for this expense">
                  {formatMinor(row.paidMinor, currency)} paid
                </span>
              {/if}
            </label>

            <div class="sp-member-value">
              {#if editor.activeType === 'equal'}
                <span class="sp-share-preview mono-num">
                  {#if row.checked && totalMinor > 0}
                    {formatMinor(editor.equalShares.get(row.member.id) ?? 0, currency)}
                  {:else if row.checked}
                    —
                  {:else}
                    {formatMinor(0, currency)}
                  {/if}
                </span>
              {:else if editor.activeType === 'exact'}
                <div class="sp-num-box {row.checked ? '' : 'muted'}">
                  <span class="sp-unit">{currencySymbol}</span>
                  <input
                    type="text"
                    inputmode={currencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                    class="sp-num-input mono-num"
                    placeholder={exactPlaceholder}
                    disabled={!row.checked}
                    aria-label="Exact share for {row.member.display_name}"
                    value={row.checked ? (editor.exactInputs[row.member.id] ?? '') : ''}
                    oninput={(e) => {
                      editor.setExactInput(row.member.id, e.currentTarget.value);
                    }}
                    onkeydown={handleInputEnter}
                  />
                </div>
              {:else}
                <div class="sp-pct-wrap">
                  {#if row.checked && totalMinor > 0}
                    <span class="sp-pct-preview mono-num">
                      {formatMinor(editor.pctParsed.sharePreview.get(row.member.id) ?? 0, currency)}
                    </span>
                  {/if}
                  <div class="sp-num-box sp-pct-box {row.checked ? '' : 'muted'}">
                    <input
                      type="text"
                      inputmode="decimal"
                      class="sp-num-input mono-num"
                      placeholder="0"
                      disabled={!row.checked}
                      aria-label="Percentage share for {row.member.display_name}"
                      value={row.checked ? (editor.pctInputs[row.member.id] ?? '') : ''}
                      oninput={(e) => {
                        editor.setPctInput(row.member.id, e.currentTarget.value);
                      }}
                      onkeydown={handleInputEnter}
                    />
                    <span class="sp-unit">%</span>
                  </div>
                </div>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>

    {#if editor.showFutureToggle}
      <label class="sp-backfill-toggle {editor.includeFutureMembers ? 'active' : ''}">
        <input
          type="checkbox"
          checked={editor.includeFutureMembers}
          onchange={() => editor.toggleFutureMembers()}
          onkeydown={(e) => handleCheckboxKeydown(e, () => editor.toggleFutureMembers())}
          aria-keyshortcuts="F"
        />
        <span>Include future members who join with backfill</span>
        {@render hint('F')}
      </label>
    {/if}

    <!-- Live Validation / Remaining Footer Bar -->
    {#if editor.selectedIds.length === 0}
      <div class="sp-status status-err">
        <Icon name="alert-circle" size={13} />
        <span>Select at least one person</span>
      </div>
    {:else if editor.activeType === 'exact'}
      <div class="sp-status {exactStatusClass}">
        <span class="sp-status-text mono-num">
          {#if editor.exactParsed.hasInvalidInput}
            Invalid amount
          {:else if editor.exactParsed.remaining === 0}
            {formatMinor(0, currency)} remaining
          {:else if editor.exactParsed.remaining > 0}
            {formatMinor(editor.exactParsed.remaining, currency)} remaining
          {:else}
            {formatMinor(Math.abs(editor.exactParsed.remaining), currency)} over
          {/if}
        </span>
        {#if editor.exactParsed.remaining !== 0 && totalMinor > 0}
          <button type="button" class="sp-helper-btn" onclick={() => editor.splitRemainderExact()}>
            Split remainder
          </button>
        {/if}
      </div>
    {:else if editor.activeType === 'percentage'}
      <div class="sp-status {pctStatusClass}">
        <span class="sp-status-text mono-num">
          {#if editor.pctParsed.hasInvalidInput}
            Invalid percentage
          {:else if editor.pctParsed.remainingBps === 0}
            100% allocated
          {:else if editor.pctParsed.remainingBps > 0}
            {formatBpsToPercentString(editor.pctParsed.sumBps)}% allocated ({formatBpsToPercentString(editor.pctParsed.remainingBps)}% left)
          {:else}
            {formatBpsToPercentString(editor.pctParsed.sumBps)}% allocated ({formatBpsToPercentString(Math.abs(editor.pctParsed.remainingBps))}% over)
          {/if}
        </span>
        {#if editor.pctParsed.remainingBps !== 0}
          <button type="button" class="sp-helper-btn" onclick={() => editor.splitRemainderPct()}>
            {editor.pctParsed.remainingBps > 0 ? 'Split remainder' : 'Distribute evenly'}
          </button>
        {/if}
      </div>
    {/if}
  </div>
{/snippet}

{#if mode === 'inline'}
  <div bind:this={panelEl} class="sp-inline-card" role="group" tabindex="-1" aria-label={ariaLabel}>
    {@render editorBody()}
  </div>
{:else if mode === 'anchored'}
  <div
    {@attach portal}
    bind:this={panelEl}
    class="sp-popover {placedAbove ? 'above' : 'below'} {saving ? 'is-saving' : ''}"
    style={menuStyle}
    role="dialog"
    tabindex="-1"
    aria-label={ariaLabel}
  >
    {@render editorBody()}
    <div class="sp-popover-footer sp-anchored-footer">
      <button
        type="button"
        class="btn btn-sm"
        disabled={saving}
        onclick={() => cancelAnchored(true)}
      >
        Cancel
      </button>
      <button
        type="button"
        class="btn btn-sm btn-primary"
        disabled={!editor.draft.isValid || saving}
        onclick={() => void onConfirm?.(editor.draft)}
      >
        {saving ? 'Saving...' : 'Save split'}
      </button>
    </div>
  </div>
{:else}
  <button
    bind:this={triggerEl}
    type="button"
    class="sp-trigger {compact ? 'compact' : ''} {open ? 'open' : ''} {!editor.draft.isValid ? 'invalid' : ''}"
    {disabled}
    aria-haspopup="dialog"
    aria-expanded={open}
    aria-label={ariaLabel}
    onclick={toggleOpen}
  >
    <Icon name="split" size={12} strokeWidth={1.85} />
    <span class="sp-trigger-label">{triggerSummary}</span>
    {#if !editor.draft.isValid}
      <span class="sp-invalid-dot" aria-label="Split incomplete"></span>
    {/if}
    <Icon name="chevron-down" size={12} strokeWidth={1.85} />
  </button>

  {#if open}
    <div
      {@attach portal}
      bind:this={panelEl}
      class="sp-popover {placedAbove ? 'above' : 'below'}"
      style={menuStyle}
      role="dialog"
      tabindex="-1"
      aria-label={ariaLabel}
    >
      {@render editorBody()}
      <div class="sp-popover-footer">
        <button
          type="button"
          class="btn btn-sm btn-primary"
          onclick={() => closePopover(true)}
        >
          Done
        </button>
      </div>
    </div>
  {/if}
{/if}

<style>
  .sp-trigger {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 30px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .sp-trigger.compact {
    height: 26px;
    padding: 0 8px;
    background: var(--bg-subtle);
    border-color: transparent;
  }

  .sp-trigger:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .sp-trigger.open {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }

  .sp-trigger.invalid {
    border-color: var(--warn-border);
    background: var(--warn-bg);
    color: var(--warn-ink);
  }

  .sp-invalid-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--warn-ink);
  }

  .sp-inline-card {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    padding: 10px;
    outline: none;
  }

  :global(.sp-popover) {
    position: fixed;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    padding: 10px;
    box-shadow: var(--shadow-popover);
    overflow-y: auto;
    outline: none;
    animation: spPopIn 115ms cubic-bezier(0.16, 1, 0.3, 1);
  }

  /* Let a save confirmation dialog cover the editor */
  :global(.sp-popover.is-saving) {
    z-index: calc(var(--z-modal) - 1);
  }

  @keyframes spPopIn {
    from {
      opacity: 0;
      transform: translateY(-2px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.sp-popover-footer) {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    margin-top: 10px;
    padding-top: 8px;
    border-top: 1px solid var(--border-subtle);
  }

  :global(.sp-paid-hint) {
    font-size: 10px;
    color: var(--pos-ink);
    background: var(--pos-bg);
    padding: 1px 5px;
    border-radius: var(--radius-full);
    white-space: nowrap;
    flex-shrink: 0;
  }

  :global(.sp-editor) {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  :global(.sp-header-hint) {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-selected);
    border: 1px solid var(--border-selected);
    color: var(--ink-primary);
    font-size: 11.5px;
    line-height: 1.35;
  }

  :global(.sp-tabs) {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    padding: 2px;
    background: var(--bg-subtle);
    border-radius: var(--radius-sm);
    gap: 2px;
  }

  :global(.sp-tabs.has-itemized) {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }

  :global(.sp-tab) {
    height: 25px;
    padding: 0 6px;
    border-radius: 5px;
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    color: var(--ink-secondary);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  :global(.sp-tabs.has-itemized .sp-tab) {
    padding: 0 4px;
    font-size: 11.5px;
  }

  :global(.sp-tab:hover) {
    color: var(--ink-primary);
  }

  :global(.sp-tab.active) {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  :global(.sp-tab:focus-visible) {
    outline: none;
    box-shadow:
      0 0 0 2px var(--focus-ring),
      var(--shadow-xs);
  }

  /* Hotkey hints: same keycap look as .et-kbd in ExpenseTable */
  :global(.sp-kbd) {
    min-width: 0;
    width: 14px;
    height: 14px;
    padding: 0;
    margin-left: 4px;
    font-size: 9px;
    line-height: 1;
    color: var(--ink-muted);
    border: none;
    border-radius: 3px;
    box-shadow: inset 0 0 0 1px var(--border-hairline);
    flex-shrink: 0;
    vertical-align: 1px;
    pointer-events: none;
    user-select: none;
    transition: opacity var(--dur-fast) ease;
  }

  :global(label .sp-kbd) {
    margin-left: 0;
  }

  /* Hotkeys are off while typing an amount, or when focus is outside an inline editor */
  :global(.sp-editor:has(.sp-num-input:focus) .sp-kbd),
  :global(.sp-inline-card:not(:focus-within) .sp-kbd) {
    opacity: 0.35;
  }

  @media (hover: none), (pointer: coarse) {
    :global(.sp-kbd) {
      display: none;
    }
  }

  :global(.sp-subbar) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 20px;
  }

  :global(.sp-select-actions) {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
  }

  :global(.sp-link-btn) {
    font-size: 11.5px;
    color: var(--ink-secondary);
    font-weight: 500;
  }

  :global(.sp-link-btn:hover) {
    color: var(--ink-primary);
    text-decoration: underline;
  }

  :global(.sp-sep) {
    color: var(--ink-muted);
  }

  :global(.sp-backfill-badge) {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 10.5px;
    font-weight: 500;
    color: var(--focus-ring);
    background: var(--bg-selected);
    padding: 2px 6px;
    border-radius: var(--radius-full);
    white-space: nowrap;
  }

  :global(.sp-dot) {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: var(--focus-ring);
  }

  :global(.sp-count-hint) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.sp-members) {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 220px;
    overflow-y: auto;
  }

  :global(.sp-empty) {
    padding: 12px 6px;
    text-align: center;
    font-size: 12px;
    color: var(--ink-muted);
  }

  :global(.sp-member-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 6px;
    border-radius: var(--radius-sm);
    transition: background var(--dur-fast) ease;
  }

  :global(.sp-member-row:hover) {
    background: var(--bg-sidebar);
  }

  :global(.sp-member-row.unchecked .sp-member-name) {
    color: var(--ink-muted);
  }

  :global(.sp-member-check) {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1;
    cursor: pointer;
  }

  :global(.sp-member-check input[type='checkbox']) {
    width: 14px;
    height: 14px;
    accent-color: var(--action-primary);
    cursor: pointer;
    flex-shrink: 0;
  }

  :global(.sp-member-name) {
    font-size: 12.5px;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.sp-member-value) {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
  }

  :global(.sp-share-preview) {
    font-size: 12px;
    color: var(--ink-secondary);
  }

  :global(.sp-member-row.unchecked .sp-share-preview) {
    color: var(--ink-muted);
  }

  :global(.sp-pct-wrap) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  :global(.sp-pct-preview) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.sp-num-box) {
    display: inline-flex;
    align-items: center;
    height: 26px;
    padding: 0 6px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-xs);
    background: var(--bg-canvas);
    gap: 3px;
    width: 88px;
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  :global(.sp-num-box.sp-pct-box) {
    width: 66px;
  }

  :global(.sp-num-box.muted) {
    background: var(--bg-subtle);
    border-color: transparent;
    opacity: 0.55;
  }

  :global(.sp-num-box:focus-within) {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  :global(.sp-unit) {
    font-size: 11px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  :global(.sp-num-input) {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 12px;
    color: var(--ink-primary);
  }

  :global(.sp-backfill-toggle) {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    font-size: 11.5px;
    line-height: 1.3;
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  :global(.sp-backfill-toggle.active) {
    background: var(--pos-bg);
    border-color: var(--pos-border);
    color: var(--pos-ink);
  }

  :global(.sp-backfill-toggle input[type='checkbox']) {
    width: 13px;
    height: 13px;
    accent-color: var(--action-primary);
    cursor: pointer;
    flex-shrink: 0;
  }

  :global(.sp-status) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    font-size: 11.5px;
    font-weight: 500;
    border: 1px solid transparent;
  }

  :global(.sp-status.status-ok) {
    background: var(--pos-bg);
    color: var(--pos-ink);
    border-color: var(--pos-border);
  }

  :global(.sp-status.status-warn) {
    background: var(--warn-bg);
    color: var(--warn-ink);
    border-color: var(--warn-border);
  }

  :global(.sp-status.status-err) {
    background: var(--neg-bg);
    color: var(--neg-ink);
    border-color: var(--neg-border);
  }

  :global(.sp-status-text) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.sp-helper-btn) {
    font-size: 11px;
    font-weight: 600;
    padding: 2px 6px;
    border-radius: var(--radius-xs);
    background: rgba(255, 255, 255, 0.75);
    border: 1px solid currentColor;
    color: inherit;
    white-space: nowrap;
    flex-shrink: 0;
  }

  :global(.sp-helper-btn:hover) {
    background: #ffffff;
  }

  @media (max-width: 767px) {
    :global(.sp-tab),
    :global(.sp-link-btn) {
      min-width: 44px;
      height: 44px;
    }

    :global(.sp-subbar) {
      margin: -8px 0;
    }

    /* "Clear" is centred in its 44px, which already spaces it from the dot */
    :global(.sp-select-actions) {
      gap: 0;
    }

    :global(.sp-sep) {
      margin-left: 7px;
    }

    :global(.sp-member-row) {
      padding: 0 6px;
    }

    :global(.sp-member-check),
    :global(.sp-backfill-toggle),
    :global(.sp-status) {
      min-height: 44px;
    }

    :global(.sp-num-box) {
      height: 46px;
    }

    :global(.sp-num-input) {
      height: 44px;
    }

    /* The sheet scrolls, so the list inside it doesn't have to */
    :global(.sp-inline-card .sp-members) {
      max-height: none;
    }
  }
</style>
