<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { mobileViewport } from '../overlays/viewport';

  /** A popover anchored to its trigger on desktop, and the shared bottom sheet below 768px. */
  interface Props {
    open: boolean;
    onClose: () => void;
    title: string;
    /** Accessible name of the popover. The sheet uses `title`. */
    label: string;
    closeLabel: string;
    anchorEl: HTMLElement | null;
    width: number;
    align?: 'left' | 'right';
    /** Class on whichever panel is showing, for styling the content in both. */
    class?: string;
    /** Sheet only, as in `Sheet`. */
    dirty?: boolean;
    busy?: boolean;
    /** Small status next to the title. */
    status?: Snippet;
    children: Snippet;
    footer?: Snippet;
  }

  let {
    open,
    onClose,
    title,
    label,
    closeLabel,
    anchorEl,
    width,
    align = 'left',
    class: panelClass = '',
    dirty = false,
    busy = false,
    status,
    children,
    footer,
  }: Props = $props();

  let popoverEl = $state<HTMLDivElement | null>(null);
  let popoverStyle = $state('');
  let asPopover = $derived(open && !mobileViewport.current);

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => node.remove();
  }

  function updatePosition(): void {
    const margin = 12;
    const clampedWidth = Math.min(width, window.innerWidth - margin * 2);
    if (!anchorEl) {
      const left = Math.max(margin, Math.round((window.innerWidth - clampedWidth) / 2));
      popoverStyle = `left:${left}px;top:62px;width:${Math.round(clampedWidth)}px;`;
      return;
    }
    const rect = anchorEl.getBoundingClientRect();
    let left = align === 'right' ? rect.right - clampedWidth : rect.left;
    left = Math.max(margin, Math.min(left, window.innerWidth - clampedWidth - margin));
    const top = Math.max(margin, Math.min(rect.bottom + 6, window.innerHeight - 160));
    popoverStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;width:${Math.round(clampedWidth)}px;`;
  }

  // The popover closes on an outside press or Escape. The sheet brings its own ways to close.
  $effect(() => {
    if (!asPopover) return;
    updatePosition();

    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Element | null;
      if (!target) return;
      // Menus opened from in here are portaled, so they count as inside.
      if (target.closest?.('.ps-menu, .ep-popover')) return;
      if (!anchorEl?.contains(target) && !popoverEl?.contains(target)) onClose();
    };

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || document.querySelector('.ps-menu, .ep-popover')) return;
      e.preventDefault();
      e.stopPropagation();
      onClose();
      anchorEl?.focus({ preventScroll: true });
    };

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeydown);
    window.addEventListener('resize', updatePosition, { passive: true });

    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeydown);
      window.removeEventListener('resize', updatePosition);
    };
  });
</script>

{#if asPopover}
  <div
    {@attach portal}
    bind:this={popoverEl}
    class={['gh-popover', panelClass]}
    style={popoverStyle}
    role="dialog"
    aria-label={label}
  >
    <div class="pop-header">
      <div class="pop-header-left">
        <span class="pop-title">{title}</span>
        {@render status?.()}
      </div>
      <button type="button" class="btn-icon" aria-label={closeLabel} onclick={onClose}>
        <Icon name="x" size={14} />
      </button>
    </div>
    {@render children()}
    {@render footer?.()}
  </div>
{/if}

<Sheet
  open={open && !asPopover}
  {onClose}
  {title}
  {dirty}
  {busy}
  class={panelClass}
  headerExtra={status}
  footer={footer && sheetFooter}
>
  {@render children()}
</Sheet>

{#snippet sheetFooter()}
  {@render footer?.()}
{/snippet}

<style>
  :global(.gh-popover) {
    position: fixed;
    z-index: calc(var(--z-popover) - 5);
    max-height: calc(100dvh - 76px);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-popover);
    overflow-y: auto;
    animation: ghPopIn 120ms var(--ease-out);
  }

  @keyframes ghPopIn {
    from {
      opacity: 0;
      transform: translateY(-3px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  .pop-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .pop-header-left {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .pop-title {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  @media (prefers-reduced-motion: reduce) {
    :global(.gh-popover) {
      animation: none;
    }
  }
</style>
