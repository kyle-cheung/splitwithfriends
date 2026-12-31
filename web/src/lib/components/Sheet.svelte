<script lang="ts" module>
  export interface SheetControls {
    /** Close the way X does: nothing while busy, "Discard changes?" when dirty. */
    close: () => void;
  }
</script>

<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
  import { prefersReducedMotion } from 'svelte/motion';
  import type { HTMLAttributes } from 'svelte/elements';
  import type { TransitionConfig } from 'svelte/transition';
  import { cubicIn, cubicOut } from 'svelte/easing';
  import Icon from './Icon.svelte';
  import { startSheetDrag } from '../overlays/drag';
  import { focusInitial, keepTabInside, revealFocused } from '../overlays/focus';
  import { useOverlay } from '../overlays/stack.svelte';
  import { followVisibleArea, lockPageScroll, mobileViewport } from '../overlays/viewport';

  /** See "Mobile sheets & the overlay stack" in docs/frontend-and-ux.md. */
  interface Props extends Omit<HTMLAttributes<HTMLDivElement>, 'title' | 'children' | 'class'> {
    open: boolean;
    /** Must set `open` to false. Called only once closing has been allowed. */
    onClose: () => void;
    /** Returns to where this was opened from: a ‹ before the title, and browser Back, call this instead of `onClose`. */
    onBack?: () => void;
    /** Accessible name for the ‹ button. */
    backLabel?: string;
    title?: string;
    subtitle?: string;
    /** Accessible name when there's no `title`. */
    label?: string;
    /** Unsaved work: every close route asks first. Closing by setting `open` yourself never asks. */
    dirty?: boolean;
    /** Saving: every close route does nothing. */
    busy?: boolean;
    /** `full` takes all the room there is instead of fitting its content. */
    height?: 'auto' | 'full';
    /** At 768px and up, show as a centred dialog of this size instead. Content isn't remounted. */
    dialog?: 'sm' | 'md' | 'lg';
    /** Stay inside the nearest positioned ancestor: no portal, history, page lock, Escape or keyboard tracking. */
    contained?: boolean;
    /** Pause app shortcuts and background sync while open. */
    blocking?: boolean;
    autoFocus?: boolean;
    closeOnBackdrop?: boolean;
    closeOnEscape?: boolean;
    closeOnBack?: boolean;
    hideCloseButton?: boolean;
    /**
     * The content brings its own header, scrolling and padding. Mark its header `data-sheet-drag` and its scroller
     * `data-sheet-scroll`, and add `var(--panel-bottom-inset, 0px)` under whatever sits at the bottom.
     */
    flush?: boolean;
    /** Extra class for the panel. */
    class?: string;
    /** Replaces the title row and its X. Still drags the sheet. */
    header?: Snippet<[SheetControls]>;
    headerExtra?: Snippet;
    children: Snippet<[SheetControls]>;
    /** Stays pinned under the scrolling body. */
    footer?: Snippet<[SheetControls]>;
  }

  let {
    open,
    onClose,
    onBack,
    backLabel = 'Back',
    title,
    subtitle,
    label,
    dirty = false,
    busy = false,
    height = 'auto',
    dialog,
    contained = false,
    blocking = true,
    autoFocus = true,
    closeOnBackdrop = true,
    closeOnEscape = true,
    closeOnBack = true,
    hideCloseButton = false,
    flush = false,
    class: panelClass = '',
    header,
    headerExtra,
    children,
    footer,
    ...panelAttrs
  }: Props = $props();

  const uid = $props.id();
  const titleId = `sheet-title-${uid}`;
  let panelEl = $state<HTMLDivElement | null>(null);
  let bodyEl = $state<HTMLDivElement | null>(null);
  let dragOffset = $state<number | null>(null);
  let pressedBackdrop = false;

  let asDialog = $derived(dialog !== undefined && !contained && !mobileViewport.current);

  const overlay = useOverlay(() => ({
    open: open && !contained,
    onClose,
    onBack,
    dirty,
    busy,
    back: closeOnBack,
    escape: closeOnEscape,
  }));

  export function requestClose(): void {
    if (!contained) overlay.requestClose();
    else if (!busy) onClose();
  }

  function requestBack(): void {
    if (!contained) overlay.requestBack();
    else if (!busy) (onBack ?? onClose)();
  }

  const controls: SheetControls = { close: requestClose };

  function portal(node: HTMLElement): (() => void) | void {
    if (untrack(() => contained)) return;
    document.body.appendChild(node);
    return () => node.remove();
  }

  function trackKeyboard(node: HTMLElement): (() => void) | void {
    if (untrack(() => contained)) return;
    return followVisibleArea(reveal)(node);
  }

  function reveal(): void {
    const scroller = flush ? document.activeElement?.closest<HTMLElement>('[data-sheet-scroll]') : bodyEl;
    if (scroller && bodyEl?.contains(scroller)) revealFocused(scroller);
  }

  $effect(() => {
    if (!open || contained) return;
    return lockPageScroll();
  });

  // Runs in the same flush that mounts the content, with no await. iOS only raises the keyboard for a focus made
  // inside the tap itself, so opening with `flushSync` (or focusing your own field right after one) must work.
  $effect(() => {
    if (!open || !untrack(() => autoFocus)) return;
    const previous = document.activeElement as HTMLElement | null;
    untrack(() => panelEl && focusInitial(panelEl, asDialog ? '[data-sheet-body]' : null));
    return () => previous?.focus?.({ preventScroll: true });
  });

  function slide(node: HTMLElement, { opening }: { opening: boolean }): TransitionConfig {
    if (asDialog || prefersReducedMotion.current) return { duration: 0 };
    // Opening always starts from rest, so skip the forced layout read. Leaving mid-drag carries on from where the
    // finger let go; the drag offset is usually cleared by then, so fall back to reading the transform.
    const from = opening ? 0 : (dragOffset ?? new DOMMatrixReadOnly(getComputedStyle(node).transform).m42);
    return {
      duration: opening ? 260 : 180,
      easing: opening ? cubicOut : cubicIn,
      css: (_t, u) => `transform: translate3d(0, calc(${from * (1 - u)}px + ${u * 100}%), 0)`,
    };
  }

  function fade(_node: HTMLElement): TransitionConfig {
    if (asDialog || prefersReducedMotion.current) return { duration: 0 };
    return { duration: 180, css: (t) => `opacity: ${t}` };
  }

  function handleDragStart(e: PointerEvent): void {
    if (asDialog) return;
    startSheetDrag(e, {
      panel: () => panelEl,
      onMove: (offset) => (dragOffset = offset),
      onDismiss: requestClose,
    });
  }

  function isBackdrop(e: Event): boolean {
    return e.target === e.currentTarget || (e.target as Element).hasAttribute('data-sheet-scrim');
  }

  function handleBackdropClick(e: MouseEvent): void {
    const startedThere = pressedBackdrop;
    pressedBackdrop = false;
    if (closeOnBackdrop && startedThere && isBackdrop(e)) requestClose();
  }
  function handleKeydown(e: KeyboardEvent): void {
    if (open && asDialog && panelEl) keepTabInside(panelEl, e, overlay.isTop());
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    {@attach portal}
    {@attach trackKeyboard}
    class={asDialog ? 'modal-backdrop' : ['sheet-root', { contained }]}
    data-sheet-root
    data-sheet-blocking={blocking ? '' : undefined}
    onpointerdown={(e) => (pressedBackdrop = isBackdrop(e))}
    onclick={handleBackdropClick}
  >
    <div class="sheet-scrim" hidden={asDialog} data-sheet-scrim transition:fade></div>
    <div class={['sheet-frame', { 'as-dialog': asDialog }]}>
      <div
        {...panelAttrs}
        bind:this={panelEl}
        class={[
          asDialog ? `modal-card size-${dialog}` : 'sheet-panel',
          !asDialog && { full: height === 'full', dragging: dragOffset !== null, flush },
          panelClass,
        ]}
        style:transform={dragOffset ? `translateY(${dragOffset}px)` : undefined}
        role="dialog"
        aria-modal="true"
        aria-labelledby={title && !header ? titleId : undefined}
        aria-label={title && !header ? undefined : (label ?? title ?? 'Dialog')}
        tabindex="-1"
        in:slide={{ opening: true }}
        out:slide={{ opening: false }}
      >
        <div class={['sheet-top', { 'as-dialog': asDialog }]} onpointerdown={handleDragStart}>
          <div class="sheet-handle" hidden={asDialog} data-sheet-handle></div>
          {#if header}
            {@render header(controls)}
          {:else if title || headerExtra || !hideCloseButton}
            <div class={[asDialog ? 'modal-header' : 'sheet-header', { 'has-back': onBack }]}>
              {#if onBack}
                <button
                  type="button"
                  class={['btn-icon', { 'sheet-back': !asDialog }]}
                  aria-label={backLabel}
                  disabled={busy}
                  onclick={requestBack}
                >
                  <Icon name="chevron-left" size={asDialog ? 15 : 18} />
                </button>
              {/if}
              <div class="modal-heading">
                {#if title}
                  <h2 id={titleId} class={asDialog ? 'modal-title' : 'sheet-title'}>{title}</h2>
                {/if}
                {#if subtitle}
                  <p class="modal-subtitle">{subtitle}</p>
                {/if}
              </div>
              <div class="modal-header-actions">
                {@render headerExtra?.()}
                {#if !hideCloseButton}
                  <button
                    type="button"
                    class={['btn-icon', { 'sheet-close': !asDialog }]}
                    aria-label={asDialog ? 'Close modal' : 'Close'}
                    disabled={busy}
                    onclick={requestClose}
                  >
                    <Icon name="x" size={asDialog ? 15 : 17} />
                  </button>
                {/if}
              </div>
            </div>
          {/if}
        </div>

        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          bind:this={bodyEl}
          class={asDialog ? 'modal-body' : 'sheet-body'}
          data-sheet-body
          onpointerdown={(e) => {
            if ((e.target as Element).closest('[data-sheet-drag]')) handleDragStart(e);
          }}
          onfocusin={() => {
            if (!contained) reveal();
          }}
        >
          {@render children(controls)}
        </div>

        {#if footer}
          <div class={asDialog ? 'modal-footer' : 'sheet-footer'}>
            {@render footer(controls)}
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}

<style>
  .sheet-root {
    position: fixed;
    inset: 0;
    z-index: var(--z-modal);
    /* clip, not hidden: focusing a field mid-slide must not scroll the sheet out of place */
    overflow: clip;
    pointer-events: none;
  }

  .sheet-root.contained {
    position: absolute;
    border-radius: inherit;
  }

  .sheet-scrim {
    position: absolute;
    inset: 0;
    background: rgba(17, 24, 39, 0.36);
    pointer-events: auto;
    touch-action: pinch-zoom;
  }

  .sheet-scrim[hidden],
  .sheet-handle[hidden] {
    display: none;
  }

  /* The part of the screen above the keyboard */
  .sheet-frame {
    position: absolute;
    left: 0;
    right: 0;
    top: var(--visible-top, 0px);
    height: var(--visible-height, 100%);
    padding-top: calc(24px + env(safe-area-inset-top, 0px));
    display: flex;
    flex-direction: column;
    justify-content: flex-end;
    align-items: center;
  }

  .sheet-root:global([data-keyboard]) .sheet-frame {
    padding-top: 8px;
  }

  /* Nothing shows through while the keyboard slides away ahead of its resize event */
  .sheet-root:global([data-keyboard]) .sheet-frame::after {
    content: '';
    position: absolute;
    top: 100%;
    left: 0;
    right: 0;
    height: 100vh;
    background: var(--bg-canvas);
  }

  .contained .sheet-frame {
    padding-top: 0;
  }

  .contained .sheet-panel {
    max-height: 86%;
  }

  .sheet-frame.as-dialog,
  .sheet-top.as-dialog {
    display: contents;
  }

  .sheet-panel {
    width: 100%;
    max-width: 640px;
    max-height: 100%;
    min-height: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg-canvas);
    border-radius: 16px 16px 0 0;
    box-shadow: var(--shadow-modal);
    overflow: hidden;
    outline: none;
    pointer-events: auto;
    transition: transform 200ms var(--ease-out);
  }

  .sheet-panel.full {
    height: 100%;
  }

  .sheet-panel.dragging {
    transition: none;
  }

  .sheet-panel .sheet-top {
    flex-shrink: 0;
  }

  .sheet-panel .sheet-top,
  .sheet-panel :global([data-sheet-drag]) {
    /* Down-drags move the sheet; pinching to zoom still works */
    touch-action: pinch-zoom;
    user-select: none;
    -webkit-user-select: none;
  }

  .sheet-handle {
    width: 36px;
    height: 5px;
    margin: 8px auto 3px;
    border-radius: var(--radius-full);
    background: var(--border-strong);
  }

  .sheet-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 44px;
    padding: 0 6px 2px 16px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .sheet-title {
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.015em;
    line-height: 1.3;
  }

  .sheet-close,
  .sheet-back {
    width: 44px;
    height: 44px;
  }

  /* ‹ Title ... X, like the composer's own header */
  .has-back {
    gap: 0;
    justify-content: flex-start;
  }

  .sheet-header.has-back {
    padding-left: 4px;
  }

  .has-back :global(.modal-heading) {
    flex: 1;
  }

  .modal-header.has-back {
    align-items: center;
    padding-left: 8px;
  }

  .sheet-body {
    flex: 1 1 auto;
    min-height: 0;
    padding: 14px 16px;
    overflow-y: auto;
    overscroll-behavior: contain;
  }

  .sheet-body:last-child {
    padding-bottom: calc(14px + env(safe-area-inset-bottom, 0px));
  }

  .sheet-panel.flush {
    --panel-bottom-inset: env(safe-area-inset-bottom, 0px);
  }

  .sheet-root:global([data-keyboard]) .sheet-panel.flush {
    --panel-bottom-inset: 0px;
  }

  .contained .sheet-panel.flush {
    --panel-bottom-inset: var(--sheet-bottom-inset, 0px);
  }

  .sheet-root .sheet-panel.flush .sheet-body {
    padding: 0;
    overflow: clip;
  }

  .sheet-footer {
    flex-shrink: 0;
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding: 10px 16px calc(10px + env(safe-area-inset-bottom, 0px));
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    touch-action: pinch-zoom;
  }

  .sheet-root:not(.contained) .sheet-footer :global(.btn) {
    min-height: 44px;
    padding-inline: 16px;
  }

  /* The keyboard covers the home indicator */
  .sheet-root:global([data-keyboard]) .sheet-footer {
    padding-bottom: 10px;
  }

  .sheet-root:global([data-keyboard]) .sheet-body:last-child {
    padding-bottom: 14px;
  }

  /* A drawn phone has its own, and must not pick up the real one's */
  .contained .sheet-footer,
  .contained .sheet-body:last-child {
    padding-bottom: var(--sheet-bottom-inset, 14px);
  }

  @media (prefers-reduced-motion: reduce) {
    .sheet-panel {
      transition: none;
    }
  }
</style>
