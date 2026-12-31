<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import { keepSheetOpen, onPlacementChange, placePopover } from '../overlays/popover';
  import { useOverlay } from '../overlays/stack.svelte';
  import { GROUP_EMOJI_CATEGORIES, type GroupEmojiItem } from '../groupEmoji';

  interface Props {
    open: boolean;
    anchorEl: HTMLElement | null;
    selectedEmoji: string;
    autoEmoji: string;
    onSelect: (emoji: string) => void;
    onClose: (returnFocus?: boolean) => void;
    align?: 'left' | 'right';
  }

  let {
    open,
    anchorEl,
    selectedEmoji,
    autoEmoji,
    onSelect,
    onClose,
    align = 'left',
  }: Props = $props();

  useOverlay(() => ({ open, onClose: () => onClose(true) }));

  let searchQuery = $state('');
  let placedAbove = $state(false);
  let popoverStyle = $state('');

  let popoverEl = $state<HTMLDivElement | null>(null);
  let bodyEl = $state<HTMLDivElement | null>(null);
  let searchInputEl = $state<HTMLInputElement | null>(null);

  const POPOVER_WIDTH = 288;
  const PHONE_POPOVER_WIDTH = 340; // Seven 44px columns
  const VIEWPORT_MARGIN = 12;
  const ANCHOR_GAP = 6;

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function extractFirstGrapheme(input: string): string {
    const SegmenterCtor = (
      Intl as unknown as {
        Segmenter?: new (
          locale?: string,
          options?: { granularity: 'grapheme' },
        ) => { segment: (s: string) => Iterable<{ segment: string }> };
      }
    ).Segmenter;

    if (typeof SegmenterCtor === 'function') {
      const segmenter = new SegmenterCtor(undefined, { granularity: 'grapheme' });
      for (const part of segmenter.segment(input)) {
        if (part.segment.trim()) return part.segment;
      }
    }
    return Array.from(input)[0] ?? input;
  }

  function detectCustomEmoji(raw: string): string | null {
    const trimmed = raw.trim();
    if (!trimmed) return null;

    // Require non-ASCII or explicit pictographic/emoji symbol
    const hasEmoji = /\p{Extended_Pictographic}/u.test(trimmed);
    const hasNonAscii = /[^\x20-\x7E]/.test(trimmed);
    if (!hasEmoji && !hasNonAscii) return null;

    const grapheme = extractFirstGrapheme(trimmed).trim();
    if (!grapheme || /^[\x20-\x7E]+$/.test(grapheme)) return null;
    return grapheme;
  }

  let trimmedQuery = $derived(searchQuery.trim());
  let normalizedQuery = $derived(trimmedQuery.toLowerCase());
  let customEmojiCandidate = $derived(detectCustomEmoji(searchQuery));

  let filteredCategories = $derived.by(() => {
    const q = normalizedQuery;
    if (!q) return GROUP_EMOJI_CATEGORIES;

    return GROUP_EMOJI_CATEGORIES.map((cat) => ({
      ...cat,
      items: cat.items.filter(
        (item) =>
          item.emoji === trimmedQuery ||
          item.label.toLowerCase().includes(q) ||
          item.keywords.toLowerCase().includes(q) ||
          cat.label.toLowerCase().includes(q),
      ),
    })).filter((cat) => cat.items.length > 0);
  });

  let totalMatches = $derived(
    filteredCategories.reduce((sum, cat) => sum + cat.items.length, 0),
  );

  let isExactCuratedMatch = $derived.by(() => {
    if (!customEmojiCandidate) return false;
    return GROUP_EMOJI_CATEGORIES.some((cat) =>
      cat.items.some((item) => item.emoji === customEmojiCandidate),
    );
  });

  let activeSelected = $derived(selectedEmoji.trim());

  function updatePosition(): void {
    if (!anchorEl || !open) return;
    const rect = anchorEl.getBoundingClientRect();
    const fullWidth = window.innerWidth < 768 ? PHONE_POPOVER_WIDTH : POPOVER_WIDTH;
    const width = Math.min(fullWidth, window.innerWidth - VIEWPORT_MARGIN * 2);
    // The picker may still be cut short from when there was less room, so add back what its list hides.
    const wantedHeight = popoverEl
      ? popoverEl.offsetHeight + (bodyEl ? bodyEl.scrollHeight - bodyEl.clientHeight : 0)
      : 344;
    const placement = placePopover(rect, {
      height: Math.min(wantedHeight, 376),
      minHeight: 180,
      maxHeight: 376,
      margin: VIEWPORT_MARGIN,
      gap: ANCHOR_GAP,
    });
    placedAbove = placement.above;

    let left = align === 'right' ? rect.right - width : rect.left;
    left = Math.max(
      VIEWPORT_MARGIN,
      Math.min(left, window.innerWidth - width - VIEWPORT_MARGIN),
    );

    popoverStyle = `left:${Math.round(left)}px;width:${Math.round(width)}px;${placement.css}`;
  }

  function handlePick(emoji: string): void {
    onSelect(emoji);
    onClose(true);
  }

  function handleResetAuto(): void {
    onSelect('');
    onClose(true);
  }

  function handleSearchKeydown(e: KeyboardEvent): void {
    if (e.key === 'Enter') {
      e.preventDefault();
      e.stopPropagation();
      if (customEmojiCandidate && (totalMatches === 0 || !isExactCuratedMatch)) {
        handlePick(customEmojiCandidate);
        return;
      }
      const firstItem: GroupEmojiItem | undefined = filteredCategories[0]?.items[0];
      if (firstItem) {
        handlePick(firstItem.emoji);
      }
    }
  }

  // Open lifecycle: reset query, position, and focus search input cleanly
  $effect(() => {
    if (!open) {
      searchQuery = '';
      return;
    }

    tick().then(() => {
      updatePosition();
      searchInputEl?.focus({ preventScroll: true });
    });
  });

  // Reposition when filtered height changes while open
  $effect(() => {
    if (!open) return;
    void totalMatches;
    void customEmojiCandidate;
    tick().then(() => updatePosition());
  });

  // Capture-phase Escape isolation, outside pointerdown, and viewport reposition
  $effect(() => {
    if (!open) return;

    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (popoverEl?.contains(target) || anchorEl?.contains(target)) return;
      onClose(false);
      keepSheetOpen(e);
    };

    const handleEscapeCapture = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose(true);
      }
    };

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleEscapeCapture, true);
    const stopFollowing = onPlacementChange(updatePosition);

    return () => {
      stopFollowing();
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleEscapeCapture, true);
    };
  });
</script>

{#if open}
  <div
    {@attach portal}
    bind:this={popoverEl}
    class="ep-popover {placedAbove ? 'above' : 'below'} {align === 'right' ? 'align-right' : 'align-left'}"
    style={popoverStyle}
    role="dialog"
    aria-label="Choose group emoji"
  >
    <div class="ep-top">
      <div class="ep-search-wrap">
        <span class="ep-search-icon" aria-hidden="true">
          <Icon name="search" size={13} />
        </span>
        <input
          bind:this={searchInputEl}
          bind:value={searchQuery}
          type="text"
          class="ep-search-input"
          placeholder="Search emoji..."
          aria-label="Search or paste emoji"
          autocomplete="off"
          spellcheck="false"
          onkeydown={handleSearchKeydown}
        />
        {#if searchQuery}
          <button
            type="button"
            class="ep-clear-btn"
            aria-label="Clear search"
            onclick={() => {
              searchQuery = '';
              searchInputEl?.focus({ preventScroll: true });
            }}
          >
            <Icon name="x" size={12} />
          </button>
        {/if}
      </div>

      <div class="ep-status-row">
        {#if activeSelected}
          <span class="ep-status-label">
            Custom · <span class="ep-status-emoji" aria-hidden="true">{activeSelected}</span>
          </span>
          <button
            type="button"
            class="ep-auto-btn"
            title="Reset to automatic emoji based on group name"
            onclick={handleResetAuto}
          >
            <span>Auto</span>
            <span class="ep-auto-sep" aria-hidden="true">·</span>
            <span class="ep-auto-emoji" aria-hidden="true">{autoEmoji}</span>
          </button>
        {:else}
          <span class="ep-status-pill" title="Picked automatically from group name">
            <span>Auto</span>
            <span class="ep-auto-sep" aria-hidden="true">·</span>
            <span class="ep-auto-emoji" aria-hidden="true">{autoEmoji}</span>
          </span>
          <span class="ep-status-hint">Or pick any icon</span>
        {/if}
      </div>
    </div>

    <div bind:this={bodyEl} class="ep-body">
      {#if customEmojiCandidate && !isExactCuratedMatch}
        <button
          type="button"
          class="ep-custom-use"
          onclick={() => handlePick(customEmojiCandidate)}
        >
          <span class="ep-custom-emoji" aria-hidden="true">{customEmojiCandidate}</span>
          <span class="ep-custom-text">Use {customEmojiCandidate}</span>
        </button>
      {/if}

      {#if totalMatches === 0}
        {#if !customEmojiCandidate}
          <div class="ep-empty">
            <span class="ep-empty-title">No matching emoji</span>
            <span class="ep-empty-hint">Try another keyword or paste any emoji</span>
          </div>
        {/if}
      {:else}
        {#each filteredCategories as category (category.id)}
          <div class="ep-section">
            <div class="ep-section-label">{category.label}</div>
            <div class="ep-grid" role="group" aria-label={category.label}>
              {#each category.items as item (item.emoji)}
                <button
                  type="button"
                  class="ep-cell {activeSelected === item.emoji ? 'selected' : ''} {!activeSelected && autoEmoji === item.emoji ? 'auto-active' : ''}"
                  title={item.label}
                  aria-label={item.label}
                  aria-pressed={activeSelected === item.emoji || (!activeSelected && autoEmoji === item.emoji)}
                  onclick={() => handlePick(item.emoji)}
                >
                  <span class="ep-cell-glyph" aria-hidden="true">{item.emoji}</span>
                </button>
              {/each}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </div>
{/if}

<style>
  :global(.ep-popover) {
    position: fixed;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background: var(--bg-elevated, #ffffff);
    border: 1px solid var(--border-hairline, #e5e7eb);
    border-radius: 10px;
    box-shadow: var(
      --shadow-popover,
      0 10px 28px -6px rgba(15, 23, 42, 0.12),
      0 2px 6px rgba(15, 23, 42, 0.05)
    );
    overflow: hidden;
    animation: epPopIn 115ms cubic-bezier(0.16, 1, 0.3, 1);
  }

  :global(.ep-popover.below.align-left) {
    transform-origin: top left;
  }

  :global(.ep-popover.below.align-right) {
    transform-origin: top right;
  }

  :global(.ep-popover.above.align-left) {
    transform-origin: bottom left;
  }

  :global(.ep-popover.above.align-right) {
    transform-origin: bottom right;
  }

  @keyframes epPopIn {
    from {
      opacity: 0;
      transform: translateY(-2px) scale(0.98);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.ep-top) {
    padding: 8px 8px 6px;
    border-bottom: 1px solid var(--border-subtle, #f0f1f3);
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex-shrink: 0;
    background: var(--bg-canvas, #ffffff);
  }

  :global(.ep-search-wrap) {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 30px;
    padding: 0 8px;
    border-radius: var(--radius-sm, 6px);
    background: var(--bg-sidebar, #f7f8fa);
    border: 1px solid var(--border-hairline, #e5e7eb);
    transition:
      border-color var(--dur-fast, 120ms) ease,
      box-shadow var(--dur-fast, 120ms) ease,
      background var(--dur-fast, 120ms) ease;
  }

  :global(.ep-search-wrap:focus-within) {
    background: var(--bg-canvas, #ffffff);
    border-color: var(--focus-ring, #2563eb);
    box-shadow: 0 0 0 2.5px var(--focus-ring-soft, rgba(37, 99, 235, 0.14));
  }

  :global(.ep-search-icon) {
    display: inline-flex;
    color: var(--ink-muted, #9ca3af);
    flex-shrink: 0;
  }

  :global(.ep-search-input) {
    flex: 1;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 12.5px;
    color: var(--ink-primary, #111827);
  }

  :global(.ep-search-input::placeholder) {
    color: var(--ink-muted, #9ca3af);
  }

  :global(.ep-clear-btn) {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 18px;
    height: 18px;
    border-radius: 4px;
    color: var(--ink-muted, #9ca3af);
    flex-shrink: 0;
    transition:
      color var(--dur-fast, 120ms) ease,
      background var(--dur-fast, 120ms) ease;
  }

  :global(.ep-clear-btn:hover) {
    color: var(--ink-primary, #111827);
    background: var(--bg-hover, #eef0f3);
  }

  :global(.ep-status-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 0 2px;
    min-height: 22px;
  }

  :global(.ep-status-label) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary, #4b5563);
  }

  :global(.ep-status-emoji),
  :global(.ep-auto-emoji) {
    font-size: 12.5px;
    line-height: 1;
  }

  :global(.ep-auto-sep) {
    color: var(--ink-muted, #9ca3af);
  }

  :global(.ep-auto-btn) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-full, 9999px);
    border: 1px solid var(--border-hairline, #e5e7eb);
    background: var(--bg-sidebar, #f7f8fa);
    color: var(--ink-secondary, #4b5563);
    font-size: 11px;
    font-weight: 500;
    line-height: 1;
    transition:
      background var(--dur-fast, 120ms) ease,
      border-color var(--dur-fast, 120ms) ease,
      color var(--dur-fast, 120ms) ease;
  }

  :global(.ep-auto-btn:hover) {
    background: var(--bg-hover, #eef0f3);
    border-color: var(--border-strong, #d1d5db);
    color: var(--ink-primary, #111827);
  }

  :global(.ep-auto-btn:focus-visible) {
    outline: none;
    border-color: var(--focus-ring, #2563eb);
    box-shadow: 0 0 0 2.5px var(--focus-ring-soft, rgba(37, 99, 235, 0.14));
  }

  :global(.ep-status-pill) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 20px;
    padding: 0 7px;
    border-radius: var(--radius-full, 9999px);
    background: var(--bg-subtle, #f3f4f6);
    color: var(--ink-secondary, #4b5563);
    font-size: 11px;
    font-weight: 500;
    line-height: 1;
  }

  :global(.ep-status-hint) {
    font-size: 11px;
    color: var(--ink-muted, #9ca3af);
  }

  :global(.ep-body) {
    overflow-y: auto;
    overscroll-behavior: contain;
    padding: 8px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  :global(.ep-custom-use) {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 9px;
    border-radius: var(--radius-sm, 6px);
    border: 1px solid var(--border-selected, #dbeafe);
    background: var(--bg-selected, #eff6ff);
    color: var(--ink-primary, #111827);
    font-size: 12.5px;
    font-weight: 500;
    text-align: left;
    transition:
      background var(--dur-fast, 120ms) ease,
      border-color var(--dur-fast, 120ms) ease;
  }

  :global(.ep-custom-use:hover) {
    border-color: var(--focus-ring, #2563eb);
  }

  :global(.ep-custom-emoji) {
    font-size: 16px;
    line-height: 1;
    flex-shrink: 0;
  }

  :global(.ep-custom-text) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.ep-section) {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  :global(.ep-section-label) {
    padding: 0 3px;
    font-size: 10.5px;
    font-weight: 500;
    letter-spacing: 0.02em;
    color: var(--ink-muted, #9ca3af);
  }

  :global(.ep-grid) {
    display: grid;
    grid-template-columns: repeat(8, 32px);
    justify-content: space-between;
    row-gap: 2px;
  }

  :global(.ep-cell) {
    width: 32px;
    height: 32px;
    border-radius: 6px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: transparent;
    transition:
      background 80ms ease,
      transform 80ms ease,
      box-shadow 80ms ease;
  }

  :global(.ep-cell:hover) {
    background: var(--bg-hover, #eef0f3);
  }

  :global(.ep-cell:active) {
    transform: scale(0.94);
  }

  :global(.ep-cell:focus-visible) {
    outline: none;
    box-shadow: inset 0 0 0 1.5px var(--focus-ring, #2563eb);
  }

  :global(.ep-cell.selected) {
    background: var(--bg-selected, #eff6ff);
    box-shadow: inset 0 0 0 1.5px var(--focus-ring, #2563eb);
  }

  :global(.ep-cell.auto-active) {
    background: var(--bg-subtle, #f3f4f6);
    box-shadow: inset 0 0 0 1px var(--border-strong, #d1d5db);
  }

  :global(.ep-cell-glyph) {
    font-size: 17px;
    line-height: 1;
    user-select: none;
  }

  :global(.ep-empty) {
    padding: 20px 12px;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 3px;
  }

  :global(.ep-empty-title) {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary, #4b5563);
  }

  :global(.ep-empty-hint) {
    font-size: 11.5px;
    color: var(--ink-muted, #9ca3af);
  }

  @media (max-width: 767px) {
    :global(.ep-search-wrap) {
      height: 46px;
      padding-right: 0;
    }

    :global(.ep-search-input),
    :global(.ep-custom-use) {
      min-height: 44px;
    }

    :global(.ep-clear-btn) {
      width: 44px;
      height: 44px;
    }

    :global(.ep-status-row) {
      min-height: 36px;
    }

    :global(.ep-grid) {
      grid-template-columns: repeat(auto-fill, 44px);
      row-gap: 0;
    }

    :global(.ep-cell) {
      width: 44px;
      height: 44px;
    }

    :global(.ep-cell-glyph) {
      font-size: 22px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    :global(.ep-popover) {
      animation: none;
    }

    :global(.ep-cell:active) {
      transform: none;
    }
  }
</style>
