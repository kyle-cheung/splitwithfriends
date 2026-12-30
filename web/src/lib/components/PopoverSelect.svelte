<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';

  export interface PopoverSelectOption {
    value: string;
    label: string;
    sublabel?: string;
    badge?: string;
    dotColor?: string;
    emoji?: string;
    disabled?: boolean;
  }

  interface Props {
    options: PopoverSelectOption[];
    value: string;
    onSelect: (value: string, option: PopoverSelectOption) => void;
    onOpenChange?: (open: boolean) => void;
    placeholder?: string;
    /** Show the filter input as soon as the menu opens, whatever the list length. */
    searchable?: boolean;
    align?: 'left' | 'right';
    compact?: boolean;
    disabled?: boolean;
    title?: string;
    ariaLabel?: string;
    id?: string;
    minWidth?: number;
    emptyText?: string;
    class?: string;
  }

  let {
    options,
    value,
    onSelect,
    onOpenChange,
    placeholder = 'Select...',
    searchable = false,
    align = 'left',
    compact = false,
    disabled = false,
    title,
    ariaLabel,
    id,
    minWidth,
    emptyText = 'No matches',
    class: className = '',
  }: Props = $props();

  const FILTER_ON_OPEN_ABOVE = 6;
  const MAX_NUMBERED_OPTIONS = 9;

  let open = $state(false);
  let filterVisible = $state(false);
  let searchQuery = $state('');
  let highlightedIndex = $state(-1);
  let placedAbove = $state(false);
  let menuStyle = $state('');

  let triggerEl = $state<HTMLButtonElement | null>(null);
  let menuEl = $state<HTMLDivElement | null>(null);
  let searchInputEl = $state<HTMLInputElement | null>(null);
  let listEl = $state<HTMLDivElement | null>(null);

  const listboxId = `ps-list-${Math.random().toString(36).slice(2, 9)}`;

  let selectedOption = $derived(options.find((opt) => opt.value === value) ?? null);

  // Nothing to choose: render a plain label. An already open menu stays usable until it closes.
  let isStatic = $derived(!open && options.length === 1 && selectedOption !== null);

  let query = $derived(searchQuery.trim().toLowerCase());

  // Label matches come first so Enter picks the name you typed rather than, say, the "c" in
  // "Unclaimed". Values are not matched: many are opaque IDs.
  function matchRank(opt: PopoverSelectOption, q: string): number {
    const label = opt.label.toLowerCase();
    if (label.startsWith(q)) return 0;
    if (label.includes(q)) return 1;
    const inDetails =
      opt.sublabel?.toLowerCase().includes(q) || opt.badge?.toLowerCase().includes(q);
    return inDetails ? 2 : -1;
  }

  let filteredOptions = $derived.by(() => {
    if (!query) return options;
    return options
      .map((opt) => ({ opt, rank: matchRank(opt, query) }))
      .filter(({ rank }) => rank >= 0)
      .sort((a, b) => a.rank - b.rank)
      .map(({ opt }) => opt);
  });

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function findFirstEnabledIndex(list: PopoverSelectOption[]): number {
    return list.findIndex((o) => !o.disabled);
  }

  function findLastEnabledIndex(list: PopoverSelectOption[]): number {
    for (let i = list.length - 1; i >= 0; i--) {
      if (!list[i].disabled) return i;
    }
    return -1;
  }

  function stepHighlight(delta: 1 | -1): void {
    const list = filteredOptions;
    if (!list.length) {
      highlightedIndex = -1;
      return;
    }
    const len = list.length;
    let idx = highlightedIndex;
    for (let i = 0; i < len; i++) {
      idx = idx < 0 ? (delta > 0 ? 0 : len - 1) : (idx + delta + len) % len;
      if (!list[idx].disabled) {
        highlightedIndex = idx;
        scrollHighlightedIntoView();
        return;
      }
    }
  }

  function findDefaultIndex(list: PopoverSelectOption[]): number {
    const selectedIdx = list.findIndex((o) => o.value === value && !o.disabled);
    return selectedIdx >= 0 ? selectedIdx : findFirstEnabledIndex(list);
  }

  function setQuery(next: string): void {
    searchQuery = next;
    highlightedIndex = query
      ? findFirstEnabledIndex(filteredOptions)
      : findDefaultIndex(filteredOptions);
    scrollHighlightedIntoView();
  }

  async function typeIntoFilter(char: string): Promise<void> {
    filterVisible = true;
    setQuery(searchQuery + char);
    await tick();
    searchInputEl?.focus({ preventScroll: true });
    searchInputEl?.setSelectionRange(searchQuery.length, searchQuery.length);
  }

  function scrollHighlightedIntoView(): void {
    tick().then(() => {
      if (!listEl || highlightedIndex < 0) return;
      const item = listEl.querySelector<HTMLElement>(
        `[data-option-index="${highlightedIndex}"]`,
      );
      item?.scrollIntoView({ block: 'nearest' });
    });
  }

  function updatePosition(): void {
    if (!triggerEl || !open) return;
    const rect = triggerEl.getBoundingClientRect();
    const margin = 8;
    const gap = 4;

    const desiredMinWidth = minWidth ?? Math.max(rect.width, compact ? 150 : 188);
    const measuredWidth = menuEl?.offsetWidth ?? desiredMinWidth;
    const menuWidth = Math.min(
      Math.max(desiredMinWidth, measuredWidth),
      window.innerWidth - margin * 2,
    );

    const estimatedHeight =
      menuEl?.offsetHeight ??
      Math.min(280, filteredOptions.length * 32 + (filterVisible ? 42 : 10));

    const spaceBelow = window.innerHeight - rect.bottom - margin - gap;
    const spaceAbove = rect.top - margin - gap;

    const shouldFlip = spaceBelow < estimatedHeight && spaceAbove > spaceBelow;
    placedAbove = shouldFlip;

    const availableHeight = Math.max(120, Math.min(300, shouldFlip ? spaceAbove : spaceBelow));

    let left = align === 'right' ? rect.right - menuWidth : rect.left;
    left = Math.max(margin, Math.min(left, window.innerWidth - menuWidth - margin));

    if (shouldFlip) {
      const bottom = window.innerHeight - rect.top + gap;
      menuStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;min-width:${Math.round(desiredMinWidth)}px;max-height:${Math.round(availableHeight)}px;`;
    } else {
      const top = rect.bottom + gap;
      menuStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;min-width:${Math.round(desiredMinWidth)}px;max-height:${Math.round(availableHeight)}px;`;
    }
  }

  export async function openMenu(): Promise<void> {
    if (disabled || open || isStatic) return;
    open = true;
    onOpenChange?.(true);
    filterVisible = searchable || options.length > FILTER_ON_OPEN_ABOVE;
    setQuery('');

    await tick();
    updatePosition();
    scrollHighlightedIntoView();

    if (searchInputEl) {
      searchInputEl.focus({ preventScroll: true });
    } else if (menuEl) {
      menuEl.focus({ preventScroll: true });
    }
  }

  export function closeMenu(returnFocus = false): void {
    if (!open) return;
    open = false;
    onOpenChange?.(false);
    searchQuery = '';
    if (returnFocus) {
      triggerEl?.focus({ preventScroll: true });
    }
  }

  function toggleMenu(): void {
    if (open) {
      closeMenu(true);
    } else {
      openMenu();
    }
  }

  function pickOption(opt: PopoverSelectOption): void {
    if (opt.disabled) return;
    onSelect(opt.value, opt);
    closeMenu(true);
  }

  function handleTriggerKeydown(e: KeyboardEvent): void {
    if (disabled) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      openMenu();
    }
  }

  function handleMenuKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      stepHighlight(1);
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      stepHighlight(-1);
      return;
    }
    if (e.key === 'Home') {
      e.preventDefault();
      e.stopPropagation();
      highlightedIndex = findFirstEnabledIndex(filteredOptions);
      scrollHighlightedIntoView();
      return;
    }
    if (e.key === 'End') {
      e.preventDefault();
      e.stopPropagation();
      highlightedIndex = findLastEnabledIndex(filteredOptions);
      scrollHighlightedIntoView();
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      e.stopPropagation();
      const target = filteredOptions[highlightedIndex];
      if (target && !target.disabled) {
        pickOption(target);
      }
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      closeMenu(true);
      return;
    }
    if (e.key === 'Tab') {
      // The menu is portaled to <body>: return to the trigger so Tab continues from there
      closeMenu(true);
      return;
    }

    if (e.key.length !== 1 || e.metaKey || e.ctrlKey || e.altKey) return;
    // Typed characters belong to this menu, never to global or table hotkeys
    e.stopPropagation();

    if (!query && e.key >= '1' && e.key <= String(MAX_NUMBERED_OPTIONS)) {
      e.preventDefault();
      const target = options[Number(e.key) - 1];
      if (target) pickOption(target);
      return;
    }
    if (!query && e.key === ' ') {
      e.preventDefault();
      return;
    }
    if (e.target !== searchInputEl) {
      e.preventDefault();
      void typeIntoFilter(e.key);
    }
  }

  // Keep highlight valid when the options change
  $effect(() => {
    const list = filteredOptions;
    if (!open) return;
    if (highlightedIndex < 0 || highlightedIndex >= list.length || list[highlightedIndex]?.disabled) {
      highlightedIndex = findDefaultIndex(list);
    }
    tick().then(() => updatePosition());
  });

  // Global outside-click, Escape capture & viewport reposition listeners while open
  $effect(() => {
    if (!open) return;

    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (triggerEl?.contains(target) || menuEl?.contains(target)) return;
      closeMenu(false);
    };

    const handleEscapeCapture = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !e.isComposing) {
        e.preventDefault();
        e.stopPropagation();
        closeMenu(true);
      }
    };

    const handleReposition = () => {
      updatePosition();
    };

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleEscapeCapture, true);
    window.addEventListener('resize', handleReposition, { passive: true });
    window.addEventListener('scroll', handleReposition, { capture: true, passive: true });

    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleEscapeCapture, true);
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
    };
  });
</script>

{#snippet triggerContent()}
  <span class="ps-trigger-content">
    {#if selectedOption?.emoji}
      <span class="ps-emoji" aria-hidden="true">{selectedOption.emoji}</span>
    {:else if selectedOption?.dotColor}
      <span class="ps-dot" style="background:{selectedOption.dotColor}"></span>
    {/if}
    {#if selectedOption}
      <span class="ps-label">{selectedOption.label}</span>
      {#if selectedOption.badge}
        <span class="ps-trigger-badge">{selectedOption.badge}</span>
      {/if}
    {:else}
      <span class="ps-placeholder">{placeholder}</span>
    {/if}
  </span>
{/snippet}

{#if isStatic}
  <span
    {id}
    class="ps-trigger ps-static {compact ? 'compact' : ''} {className}"
    {title}
    role="group"
    aria-label={ariaLabel}
  >
    {@render triggerContent()}
  </span>
{:else}
  <button
    bind:this={triggerEl}
    type="button"
    {id}
    class="ps-trigger {compact ? 'compact' : ''} {open ? 'open' : ''} {className}"
    {disabled}
    {title}
    aria-haspopup="listbox"
    aria-expanded={open}
    aria-controls={open ? listboxId : undefined}
    aria-label={ariaLabel}
    onclick={toggleMenu}
    onkeydown={handleTriggerKeydown}
  >
    {@render triggerContent()}
    <span class="ps-chevron {open ? 'rotated' : ''}">
      <Icon name="chevron-down" size={compact ? 12 : 14} strokeWidth={1.85} />
    </span>
  </button>
{/if}

{#if open}
  <div
    {@attach portal}
    bind:this={menuEl}
    class="ps-menu {placedAbove ? 'above' : 'below'} {align === 'right' ? 'align-right' : 'align-left'}"
    style={menuStyle}
    role="listbox"
    id={listboxId}
    tabindex="-1"
    aria-label={ariaLabel ?? placeholder}
    onkeydown={handleMenuKeydown}
  >
    {#if filterVisible}
      <div class="ps-search-wrap">
        <span class="ps-search-icon">
          <Icon name="search" size={13} />
        </span>
        <input
          bind:this={searchInputEl}
          bind:value={() => searchQuery, setQuery}
          type="text"
          class="ps-search-input"
          placeholder="Filter..."
          aria-label="Filter options"
          autocomplete="off"
          spellcheck="false"
        />
      </div>
    {/if}

    <div bind:this={listEl} class="ps-list">
      {#if filteredOptions.length === 0}
        <div class="ps-empty">{emptyText}</div>
      {:else}
        {#each filteredOptions as opt, idx (opt.value)}
          <button
            type="button"
            role="option"
            data-option-index={idx}
            aria-selected={opt.value === value}
            aria-disabled={opt.disabled || undefined}
            disabled={opt.disabled}
            class="ps-option {idx === highlightedIndex ? 'highlighted' : ''} {opt.value === value ? 'selected' : ''}"
            onmousemove={() => {
              // Not mouseenter: that also fires when filtering slides a row under a resting mouse
              if (!opt.disabled) highlightedIndex = idx;
            }}
            onclick={() => pickOption(opt)}
          >
            <span class="ps-option-main">
              {#if opt.emoji}
                <span class="ps-emoji" aria-hidden="true">{opt.emoji}</span>
              {:else if opt.dotColor}
                <span class="ps-dot" style="background:{opt.dotColor}"></span>
              {/if}
              <span class="ps-option-text">
                <span class="ps-option-label">{opt.label}</span>
                {#if opt.sublabel}
                  <span class="ps-option-sublabel">{opt.sublabel}</span>
                {/if}
              </span>
            </span>

            <span class="ps-option-right">
              {#if opt.badge}
                <span class="ps-option-badge mono-num">{opt.badge}</span>
              {/if}
              <span class="ps-check {opt.value === value ? 'visible' : ''}">
                <Icon name="check" size={13} strokeWidth={2.2} />
              </span>
              <kbd
                class="ps-num {query || idx >= MAX_NUMBERED_OPTIONS ? 'off' : ''}"
                aria-hidden="true">{idx + 1}</kbd
              >
            </span>
          </button>
        {/each}
      {/if}
    </div>
  </div>
{/if}

<style>
  .ps-trigger {
    display: inline-flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    height: 30px;
    padding: 0 8px 0 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12.5px;
    font-weight: 500;
    line-height: 1;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
    max-width: 100%;
    white-space: nowrap;
  }

  .ps-trigger.compact {
    height: 26px;
    padding: 0 6px 0 8px;
    font-size: 12px;
    background: var(--bg-subtle);
    border-color: transparent;
    color: var(--ink-secondary);
  }

  .ps-trigger.ps-static {
    cursor: default;
  }

  button.ps-trigger:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  button.ps-trigger.compact:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  .ps-trigger.open,
  .ps-trigger:focus-visible {
    outline: none;
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }

  .ps-trigger-content {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    overflow: hidden;
  }

  .ps-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .ps-placeholder {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .ps-trigger-badge {
    font-family: var(--font-mono);
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .ps-chevron {
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    transition: transform var(--dur-fast) ease, color var(--dur-fast) ease;
    flex-shrink: 0;
  }

  .ps-trigger:hover .ps-chevron,
  .ps-trigger.open .ps-chevron {
    color: var(--ink-secondary);
  }

  .ps-chevron.rotated {
    transform: rotate(180deg);
  }

  .ps-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    flex-shrink: 0;
  }

  .ps-emoji,
  :global(.ps-emoji) {
    font-size: 13.5px;
    line-height: 1;
    flex-shrink: 0;
  }

  /* Floating Menu (portaled into document.body with fixed positioning) */
  :global(.ps-menu) {
    position: fixed;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background: #ffffff;
    border: 1px solid #e5e7eb;
    border-radius: 8px;
    padding: 4px;
    box-shadow:
      0 10px 28px -6px rgba(15, 23, 42, 0.12),
      0 2px 6px rgba(15, 23, 42, 0.05);
    outline: none;
    animation: psPopIn 115ms cubic-bezier(0.16, 1, 0.3, 1);
  }

  :global(.ps-menu.below.align-left) {
    transform-origin: top left;
  }

  :global(.ps-menu.below.align-right) {
    transform-origin: top right;
  }

  :global(.ps-menu.above.align-left) {
    transform-origin: bottom left;
  }

  :global(.ps-menu.above.align-right) {
    transform-origin: bottom right;
  }

  @keyframes psPopIn {
    from {
      opacity: 0;
      transform: translateY(-2px) scale(0.98);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.ps-search-wrap) {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 4px 8px 6px;
    margin-bottom: 4px;
    border-bottom: 1px solid var(--border-subtle);
    flex-shrink: 0;
  }

  :global(.ps-search-icon) {
    display: inline-flex;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  :global(.ps-search-input) {
    flex: 1;
    width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 12.5px;
    color: var(--ink-primary);
  }

  :global(.ps-search-input::placeholder) {
    color: var(--ink-muted);
  }

  :global(.ps-list) {
    overflow-y: auto;
    overscroll-behavior: contain;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  :global(.ps-empty) {
    padding: 12px 10px;
    text-align: center;
    font-size: 12px;
    color: var(--ink-muted);
  }

  :global(.ps-option) {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 8px;
    border-radius: 5px;
    text-align: left;
    font-size: 12.5px;
    color: var(--ink-primary);
    background: transparent;
    transition: background 80ms ease;
  }

  :global(.ps-option.highlighted) {
    background: #f3f4f6;
  }

  :global(.ps-option.selected) {
    font-weight: 500;
  }

  :global(.ps-option:disabled) {
    opacity: 0.45;
    cursor: not-allowed;
  }

  :global(.ps-option-main) {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
    flex: 1;
  }

  :global(.ps-option-text) {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  :global(.ps-option-label) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    line-height: 1.3;
  }

  :global(.ps-option-sublabel) {
    font-size: 11px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    line-height: 1.25;
  }

  :global(.ps-option-right) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  :global(.ps-option-badge) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.ps-check) {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 14px;
    height: 14px;
    color: var(--ink-primary);
    opacity: 0;
  }

  :global(.ps-check.visible) {
    opacity: 1;
  }

  /* The slot keeps its width while filtering so rows never shift */
  :global(kbd.ps-num) {
    width: 16px;
    min-width: 0;
    height: 16px;
    padding: 0;
    font-size: 9.5px;
    color: var(--ink-muted);
    border: none;
    border-radius: 3px;
    box-shadow: inset 0 0 0 1px var(--border-hairline);
  }

  :global(kbd.ps-num.off) {
    visibility: hidden;
  }

  @media (hover: none), (pointer: coarse) {
    :global(kbd.ps-num) {
      display: none;
    }
  }
</style>
