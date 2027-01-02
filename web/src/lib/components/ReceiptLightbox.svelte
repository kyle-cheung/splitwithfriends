<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import { keepTabInside } from '../overlays/focus';
  import { useOverlay } from '../overlays/stack.svelte';
  import { lockPageScroll } from '../overlays/viewport';

  interface Props {
    open: boolean;
    src: string | null;
    alt?: string;
    title?: string;
    canEdit?: boolean;
    busy?: boolean;
    onClose: () => void;
    onItemize?: () => void;
    onReplace?: () => void;
    onRemove?: () => void;
  }

  let {
    open,
    src,
    alt = 'Receipt photo',
    title = 'Receipt',
    canEdit = false,
    busy = false,
    onClose,
    onItemize,
    onReplace,
    onRemove,
  }: Props = $props();

  let isOpen = $derived(open && Boolean(src));
  let zoomed = $state(false);
  let zoomWidthPx = $state<number | null>(null);
  let imgFailed = $state(false);

  let backdropEl = $state<HTMLDivElement | null>(null);
  let closeBtnEl = $state<HTMLButtonElement | null>(null);
  let imgEl = $state<HTMLImageElement | null>(null);
  let pointerDownOnBackdrop = false;

  const overlay = useOverlay(() => ({
    open: isOpen,
    onClose,
    busy,
  }));

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  // Reset zoom and error state when image or visibility changes
  $effect(() => {
    void isOpen;
    void src;
    zoomed = false;
    zoomWidthPx = null;
    imgFailed = false;
  });

  // Lock page scroll and manage focus while open
  $effect(() => {
    if (!isOpen) {
      pointerDownOnBackdrop = false;
      return;
    }

    pointerDownOnBackdrop = false;
    const previouslyFocused = document.activeElement as HTMLElement | null;
    const releaseScroll = lockPageScroll();

    tick().then(() => {
      (closeBtnEl ?? backdropEl)?.focus({ preventScroll: true });
    });

    return () => {
      releaseScroll();
      previouslyFocused?.focus?.({ preventScroll: true });
    };
  });

  // Capture-phase Escape handler so Escape closes only the lightbox before any parent sheet/modal.
  // Needed alongside useOverlay because overlay stack defers Escape when [data-lightbox-open="true"] is present.
  $effect(() => {
    if (!isOpen) return;
    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation();
        if (!busy) {
          overlay.requestClose();
        }
        return;
      }
      if (e.key === 'Tab' && backdropEl) {
        keepTabInside(backdropEl, e, true);
      }
    };
    window.addEventListener('keydown', handleKeydown, true);
    return () => {
      window.removeEventListener('keydown', handleKeydown, true);
    };
  });

  function handleBackdropPointerDown(e: PointerEvent): void {
    const target = e.target as HTMLElement | null;
    pointerDownOnBackdrop = Boolean(
      target && (target === e.currentTarget || target.classList.contains('rlb-stage')),
    );
  }

  function handleBackdropClick(e: MouseEvent): void {
    const target = e.target as HTMLElement | null;
    const startedOnBackdrop = pointerDownOnBackdrop;
    pointerDownOnBackdrop = false;
    if (
      startedOnBackdrop &&
      !busy &&
      target &&
      (target === e.currentTarget || target.classList.contains('rlb-stage'))
    ) {
      overlay.requestClose();
    }
  }

  function toggleZoom(): void {
    if (imgFailed) return;
    if (zoomed) {
      zoomed = false;
      zoomWidthPx = null;
      return;
    }
    if (imgEl) {
      const renderedWidth = imgEl.clientWidth || 0;
      const naturalWidth = imgEl.naturalWidth || 0;
      const targetWidth = Math.round(
        Math.max(renderedWidth * 1.5, Math.min(naturalWidth, 1600)),
      );
      zoomWidthPx = targetWidth > 0 ? targetWidth : null;
    }
    zoomed = true;
  }
</script>

{#if isOpen && src}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    {@attach portal}
    bind:this={backdropEl}
    class="ei-lightbox-backdrop rlb-backdrop"
    data-lightbox-open="true"
    role="dialog"
    aria-modal="true"
    aria-label="Receipt photo"
    tabindex="-1"
    onpointerdown={handleBackdropPointerDown}
    onclick={handleBackdropClick}
  >
    <div class="rlb-topbar">
      <div class="rlb-title-wrap">
        <span class="rlb-title">{title}</span>
      </div>

      <div class="rlb-actions">
        {#if canEdit && onItemize}
          <button
            type="button"
            class="rlb-btn"
            disabled={busy}
            onclick={onItemize}
          >
            <Icon name="receipt" size={14} />
            <span>Itemize</span>
          </button>
        {/if}

        {#if canEdit && onReplace}
          <button
            type="button"
            class="rlb-btn"
            disabled={busy}
            onclick={onReplace}
          >
            <Icon name="refresh" size={14} />
            <span>Replace</span>
          </button>
        {/if}

        {#if canEdit && onRemove}
          <button
            type="button"
            class="rlb-btn rlb-btn-danger"
            disabled={busy}
            onclick={onRemove}
          >
            <Icon name="trash" size={14} />
            <span>Remove</span>
          </button>
        {/if}

        <button
          bind:this={closeBtnEl}
          type="button"
          class="rlb-btn rlb-close"
          aria-label="Close receipt preview"
          disabled={busy}
          onclick={overlay.requestClose}
        >
          <Icon name="x" size={16} />
        </button>
      </div>
    </div>

    <div class={['rlb-stage', zoomed && 'rlb-stage-zoomed']}>
      {#if imgFailed}
        <div class="rlb-error" role="status">
          <Icon name="alert-circle" size={18} />
          <span>Could not load receipt photo.</span>
        </div>
      {:else}
        <button
          type="button"
          class={['rlb-img-btn', zoomed && 'rlb-zoomed']}
          aria-label={zoomed ? 'Zoom out receipt photo' : 'Zoom in receipt photo'}
          aria-pressed={zoomed}
          onclick={toggleZoom}
        >
          <img
            bind:this={imgEl}
            {src}
            {alt}
            class={['rlb-img', zoomed && 'rlb-img-zoomed']}
            style={zoomed && zoomWidthPx ? `width: ${zoomWidthPx}px;` : undefined}
            onerror={() => {
              imgFailed = true;
            }}
          />
        </button>
      {/if}
    </div>
  </div>
{/if}

<style>
  :global(.rlb-backdrop) {
    position: fixed;
    inset: 0;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background: rgba(15, 23, 42, 0.84);
    backdrop-filter: blur(4px);
    outline: none;
    animation: rlbFadeIn 120ms ease-out;
  }

  .rlb-topbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: max(12px, env(safe-area-inset-top, 0px)) 16px 12px;
    background: linear-gradient(
      to bottom,
      rgba(15, 23, 42, 0.72),
      rgba(15, 23, 42, 0)
    );
    flex-shrink: 0;
    z-index: 1;
  }

  .rlb-title-wrap {
    min-width: 0;
    flex: 1;
  }

  .rlb-title {
    display: block;
    font-size: 13.5px;
    font-weight: 500;
    color: rgba(255, 255, 255, 0.94);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .rlb-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
  }

  .rlb-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    height: 32px;
    padding: 0 11px;
    border-radius: var(--radius-sm);
    border: 1px solid rgba(255, 255, 255, 0.16);
    background: rgba(15, 23, 42, 0.62);
    color: #ffffff;
    font-size: 12.5px;
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .rlb-btn:hover:not(:disabled) {
    background: rgba(30, 41, 59, 0.88);
    border-color: rgba(255, 255, 255, 0.3);
  }

  .rlb-btn:focus-visible {
    outline: 2px solid #ffffff;
    outline-offset: 2px;
  }

  .rlb-btn-danger:hover:not(:disabled) {
    background: rgba(225, 29, 72, 0.82);
    border-color: rgba(254, 205, 211, 0.55);
  }

  .rlb-close {
    width: 32px;
    padding: 0;
    border-radius: var(--radius-full);
  }

  .rlb-stage {
    flex: 1;
    min-height: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 8px 20px max(24px, env(safe-area-inset-bottom, 0px));
    overflow: hidden;
  }

  .rlb-stage-zoomed {
    overflow: auto;
    align-items: flex-start;
    justify-content: flex-start;
    -webkit-overflow-scrolling: touch;
  }

  .rlb-img-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin: auto;
    padding: 0;
    border: none;
    background: transparent;
    border-radius: var(--radius-md);
    cursor: zoom-in;
    max-width: 100%;
    max-height: 100%;
  }

  .rlb-img-btn:focus-visible {
    outline: 2px solid rgba(255, 255, 255, 0.85);
    outline-offset: 3px;
  }

  .rlb-img-btn.rlb-zoomed {
    max-width: none;
    max-height: none;
    cursor: zoom-out;
  }

  .rlb-img {
    display: block;
    max-width: min(92vw, 960px);
    max-height: calc(100vh - 104px);
    object-fit: contain;
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    box-shadow: var(--shadow-modal);
    user-select: none;
  }

  .rlb-img-zoomed {
    max-width: none;
    max-height: none;
    width: 150%;
    height: auto;
  }

  .rlb-error {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 12px 16px;
    border-radius: var(--radius-md);
    background: rgba(15, 23, 42, 0.78);
    border: 1px solid rgba(255, 255, 255, 0.14);
    color: rgba(255, 255, 255, 0.9);
    font-size: 13px;
  }

  @keyframes rlbFadeIn {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @media (max-width: 767px) {
    .rlb-topbar {
      padding: max(10px, env(safe-area-inset-top, 0px)) 12px 10px;
      gap: 8px;
    }

    .rlb-actions {
      gap: 6px;
    }

    .rlb-btn {
      min-height: 44px;
      min-width: 44px;
      padding: 0 12px;
      font-size: 13px;
    }

    .rlb-close {
      width: 44px;
      padding: 0;
    }

    .rlb-stage {
      padding: 6px 12px max(20px, env(safe-area-inset-bottom, 0px));
    }

    .rlb-img {
      max-width: calc(100vw - 24px);
      max-height: calc(100vh - 116px);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    :global(.rlb-backdrop) {
      animation: none;
    }
  }
</style>
