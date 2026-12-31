import { readVisibleArea } from './viewport';

/** For menus and popovers portaled to `<body>` with `position: fixed`, on their own or opened from a sheet. */

export interface PlacementOptions {
  /** Height the popover wants, in px. */
  height: number;
  /** Never shrink below this, even if that means covering the trigger. */
  minHeight: number;
  maxHeight: number;
  /** Space kept clear at the edges of the visible area. */
  margin: number;
  /** Space between the trigger and the popover. */
  gap: number;
}

export interface Placement {
  above: boolean;
  /** `top` or `bottom`, plus `max-height`, as inline CSS. */
  css: string;
}

/**
 * Height of the box `position: fixed` elements are laid out in. `innerHeight` isn't it: on iOS that shrinks with
 * the keyboard while the box doesn't.
 */
function fixedAreaHeight(): number {
  const probe = document.createElement('div');
  probe.style.cssText = 'position:fixed;inset:0;visibility:hidden;pointer-events:none';
  // Not in <body>: App watches its children to spot popovers.
  document.documentElement.append(probe);
  const height = probe.offsetHeight;
  probe.remove();
  return height;
}

/** Puts a popover under its anchor, or over it when there's more room there, and always above the keyboard. */
export function placePopover(
  anchor: { top: number; bottom: number },
  { height, minHeight, maxHeight, margin, gap }: PlacementOptions,
): Placement {
  const layoutHeight = fixedAreaHeight();
  const area = readVisibleArea(layoutHeight);
  const first = area.top + margin;
  const last = area.top + area.height - margin;

  const roomBelow = last - anchor.bottom - gap;
  const roomAbove = anchor.top - gap - first;
  const above = roomBelow < height && roomAbove > roomBelow;

  const limit = Math.min(maxHeight, last - first, Math.max(minHeight, above ? roomAbove : roomBelow));
  const used = Math.min(height, limit);
  const edge = above
    ? layoutHeight - clamp(anchor.top - gap, first + used, last)
    : clamp(anchor.bottom + gap, first, last - used);

  return {
    above,
    css: `${above ? 'bottom' : 'top'}:${Math.round(edge)}px;max-height:${Math.round(limit)}px;`,
  };
}

function clamp(value: number, min: number, max: number): number {
  return Math.max(min, Math.min(value, max));
}

/**
 * Calls back when the page resizes, anything scrolls, or the keyboard comes or goes. Keyboard changes wait a frame,
 * so a sheet that was already open has moved its trigger by then.
 */
export function onPlacementChange(update: () => void): () => void {
  let frame = 0;
  const queue = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(update);
  };
  const viewport = window.visualViewport;
  window.addEventListener('resize', update, { passive: true });
  window.addEventListener('scroll', update, { capture: true, passive: true });
  viewport?.addEventListener('resize', queue);
  viewport?.addEventListener('scroll', queue);
  return () => {
    cancelAnimationFrame(frame);
    window.removeEventListener('resize', update);
    window.removeEventListener('scroll', update, true);
    viewport?.removeEventListener('resize', queue);
    viewport?.removeEventListener('scroll', queue);
  };
}

/**
 * Call from a capture-phase `pointerdown` on `window` when a press outside a popover dismisses it. Without this,
 * a press on the backdrop of the sheet underneath would close the sheet as well.
 */
export function keepSheetOpen(e: PointerEvent): void {
  if (e.target instanceof Element && e.target.closest('[data-sheet-scrim]')) e.stopPropagation();
}

/** The landing page's phone runs real components but must leave browser history alone. */
export function usesHistory(trigger: Element | null): boolean {
  return !trigger?.closest('[data-no-overlay-history]');
}
