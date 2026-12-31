<script lang="ts">
  import { tick, untrack, type Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
    title?: string;
    subtitle?: string;
    size?: 'sm' | 'md' | 'lg';
    closeOnBackdrop?: boolean;
    closeOnEscape?: boolean;
    hideCloseButton?: boolean;
    ariaLabel?: string;
    portalTarget?: HTMLElement | null;
    variant?: 'dialog' | 'sheet';
    autoFocus?: boolean;
    children: Snippet;
    headerExtra?: Snippet;
    footer?: Snippet;
  }

  let {
    open,
    onClose,
    title,
    subtitle,
    size = 'md',
    closeOnBackdrop = true,
    closeOnEscape = true,
    hideCloseButton = false,
    ariaLabel,
    portalTarget = null,
    variant = 'dialog',
    autoFocus = true,
    children,
    headerExtra,
    footer,
  }: Props = $props();

  let dialogEl = $state<HTMLDivElement | null>(null);
  let previouslyFocused: HTMLElement | null = null;
  let pointerDownOnBackdrop = false;

  const titleId = `modal-title-${Math.random().toString(36).slice(2, 9)}`;

  function portal(node: HTMLElement): () => void {
    const target = portalTarget ?? document.body;
    target.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function keepTabInside(e: KeyboardEvent): void {
    if (!dialogEl) return;
    const active = document.activeElement;
    // Popovers and lightboxes opened from the dialog are portaled beside it.
    const scope =
      active?.closest('.ep-popover, .im-backfill-tooltip, [data-lightbox-open="true"]') ?? dialogEl;
    const stops = Array.from(
      scope.querySelectorAll<HTMLElement>('button, [href], input, textarea, [tabindex]'),
    ).filter(
      (el) => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length > 0,
    );
    if (stops.length === 0) {
      e.preventDefault();
      return;
    }
    const edge = e.shiftKey ? stops[0] : stops[stops.length - 1];
    if (active !== edge && active !== scope && scope.contains(active)) return;
    e.preventDefault();
    (e.shiftKey ? stops[stops.length - 1] : stops[0]).focus();
  }

  $effect(() => {
    if (!open) {
      pointerDownOnBackdrop = false;
      return;
    }

    pointerDownOnBackdrop = false;
    const shouldAutoFocus = untrack(() => autoFocus);
    previouslyFocused = shouldAutoFocus
      ? (document.activeElement as HTMLElement | null)
      : null;
    const shouldLockBody = !portalTarget;
    const prevOverflow = document.body.style.overflow;
    if (shouldLockBody) {
      document.body.style.overflow = 'hidden';
    }

    if (shouldAutoFocus) {
      tick().then(() => {
        if (!dialogEl) return;
        const bodyEl = dialogEl.querySelector<HTMLElement>('.modal-body');
        const autoFocusTarget =
          dialogEl.querySelector<HTMLElement>(
            '[data-autofocus]:not([disabled]):not([tabindex="-1"])',
          ) ??
          bodyEl?.querySelector<HTMLElement>(
            'input:not([disabled]):not([readonly]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]):not([tabindex="-1"]), textarea:not([disabled]):not([readonly]):not([tabindex="-1"])',
          ) ??
          dialogEl.querySelector<HTMLElement>(
            'button:not([disabled]):not([tabindex="-1"]), [href]:not([tabindex="-1"]), input:not([disabled]):not([tabindex="-1"]), textarea:not([disabled]):not([tabindex="-1"]), [tabindex]:not([tabindex="-1"])',
          );
        if (autoFocusTarget) {
          autoFocusTarget.focus({ preventScroll: true });
        } else {
          dialogEl.focus({ preventScroll: true });
        }
      });
    }

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key === 'Tab' && !portalTarget && !e.defaultPrevented) {
        keepTabInside(e);
        return;
      }
      if (e.key === 'Escape' && closeOnEscape) {
        if (
          e.defaultPrevented ||
          document.querySelector(
            '.ps-menu, .sp-popover, .ep-popover, .im-backfill-tooltip, .sr-lightbox-backdrop, .ei-lightbox-backdrop, [data-lightbox-open="true"]',
          )
        ) {
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };

    window.addEventListener('keydown', handleKeydown);

    return () => {
      window.removeEventListener('keydown', handleKeydown);
      if (shouldLockBody) {
        document.body.style.overflow = prevOverflow;
      }
      if (shouldAutoFocus) {
        previouslyFocused?.focus?.({ preventScroll: true });
      }
    };
  });

  function handleBackdropPointerDown(e: PointerEvent): void {
    pointerDownOnBackdrop = e.target === e.currentTarget;
  }

  function handleBackdropClick(e: MouseEvent): void {
    const startedOnBackdrop = pointerDownOnBackdrop;
    pointerDownOnBackdrop = false;
    if (closeOnBackdrop && startedOnBackdrop && e.target === e.currentTarget) {
      onClose();
    }
  }
</script>

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    {@attach portal}
    class="modal-backdrop {portalTarget ? 'modal-contained' : ''} {variant === 'sheet' ? 'modal-variant-sheet' : ''}"
    onpointerdown={handleBackdropPointerDown}
    onclick={handleBackdropClick}
  >
    <div
      bind:this={dialogEl}
      class="modal-card size-{size}"
      role="dialog"
      aria-modal="true"
      aria-labelledby={title ? titleId : undefined}
      aria-label={!title ? (ariaLabel ?? 'Dialog') : undefined}
      tabindex="-1"
    >
      {#if title || !hideCloseButton || headerExtra}
        <div class="modal-header">
          <div class="modal-heading">
            {#if title}
              <h2 id={titleId} class="modal-title">{title}</h2>
            {/if}
            {#if subtitle}
              <p class="modal-subtitle">{subtitle}</p>
            {/if}
          </div>
          <div class="modal-header-actions">
            {#if headerExtra}
              {@render headerExtra()}
            {/if}
            {#if !hideCloseButton}
              <button
                type="button"
                class="btn-icon"
                aria-label="Close modal"
                onclick={onClose}
              >
                <Icon name="x" size={15} />
              </button>
            {/if}
          </div>
        </div>
      {/if}

      <div class="modal-body">
        {@render children()}
      </div>

      {#if footer}
        <div class="modal-footer">
          {@render footer()}
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  :global(.modal-backdrop) {
    position: fixed;
    inset: 0;
    z-index: var(--z-modal);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 16px;
    background: rgba(17, 24, 39, 0.34);
    backdrop-filter: blur(2px);
    animation: modalFadeIn 120ms ease-out;
  }

  :global(.modal-card) {
    width: 100%;
    max-height: calc(100vh - 32px);
    display: flex;
    flex-direction: column;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-modal);
    overflow: hidden;
    outline: none;
    animation: modalPopIn 140ms var(--ease-out);
  }

  :global(.modal-card.size-sm) {
    max-width: 380px;
  }

  :global(.modal-card.size-md) {
    max-width: 460px;
  }

  :global(.modal-card.size-lg) {
    max-width: 580px;
  }

  :global(.modal-header) {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding: 14px 18px;
    border-bottom: 1px solid var(--border-hairline);
    flex-shrink: 0;
  }

  :global(.modal-heading) {
    min-width: 0;
  }

  :global(.modal-title) {
    font-size: 14.5px;
    font-weight: 600;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
    line-height: 1.3;
  }

  :global(.modal-subtitle) {
    margin-top: 2px;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  :global(.modal-header-actions) {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  :global(.modal-body) {
    padding: 16px 18px;
    overflow-y: auto;
    flex: 1;
  }

  :global(.modal-footer) {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    padding: 12px 18px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    flex-shrink: 0;
  }

  :global(.modal-backdrop.modal-contained) {
    position: absolute;
    inset: 0;
    border-radius: inherit;
  }

  :global(.modal-backdrop.modal-contained .modal-card) {
    max-height: calc(100% - 24px);
  }

  :global(.modal-backdrop.modal-variant-sheet) {
    align-items: flex-end;
    padding: 0;
  }

  :global(.modal-backdrop.modal-variant-sheet .modal-card) {
    width: 100%;
    max-width: 100%;
    max-height: 90%;
    border-radius: 16px 16px 0 0;
    border-left: none;
    border-right: none;
    border-bottom: none;
    animation: modalSheetIn 180ms var(--ease-out);
  }

  @keyframes modalFadeIn {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @keyframes modalPopIn {
    from {
      opacity: 0;
      transform: translateY(4px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  @keyframes modalSheetIn {
    from {
      opacity: 0;
      transform: translateY(16px);
    }
    to {
      opacity: 1;
      transform: translateY(0);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    :global(.modal-backdrop),
    :global(.modal-card),
    :global(.modal-backdrop.modal-variant-sheet .modal-card) {
      animation: none;
    }
  }
</style>
