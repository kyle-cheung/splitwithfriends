import { MediaQuery } from 'svelte/reactivity';

/** Same breakpoint as the stylesheets. Unlike `innerWidth`, it doesn't move when the page is pinch-zoomed. */
export const mobileViewport = new MediaQuery('max-width: 767px');

export interface VisibleArea {
  /** Distance from the top of the layout viewport, in CSS px. */
  top: number;
  height: number;
  keyboardOpen: boolean;
}

/** Rounding while zoomed can leave the two viewports a few px apart with no keyboard. */
const TOLERANCE_PX = 8;

/**
 * The part of the page the on-screen keyboard leaves visible.
 *
 * Pinch-zoom shrinks `visualViewport` too, but by exactly its scale, so `height * scale` only drops when a
 * keyboard is covering the page. `offsetTop` while zoomed is just where the user panned to, so it's ignored.
 *
 * @param layoutHeight height of a `position: fixed; inset: 0` element, which neither zoom nor the keyboard changes
 */
export function readVisibleArea(layoutHeight: number): VisibleArea {
  const vv = window.visualViewport;
  if (!vv) return { top: 0, height: layoutHeight, keyboardOpen: false };
  const height = Math.min(layoutHeight, Math.round(vv.height * vv.scale));
  const keyboardOpen = layoutHeight - height > TOLERANCE_PX;
  const zoomed = Math.abs(vv.scale - 1) > 0.01;
  return {
    top: keyboardOpen && !zoomed ? Math.max(0, Math.round(vv.offsetTop)) : 0,
    height: keyboardOpen ? height : layoutHeight,
    keyboardOpen,
  };
}

/**
 * Attachment for a `position: fixed; inset: 0` element. Keeps `--visible-top`, `--visible-height` and
 * `data-keyboard` on it, so its contents can lay themselves out above the keyboard with CSS alone.
 */
export function followVisibleArea(onChange?: () => void): (root: HTMLElement) => () => void {
  return (root) => {
    let frame = 0;
    const update = () => {
      frame = 0;
      const area = readVisibleArea(root.offsetHeight);
      root.style.setProperty('--visible-top', `${area.top}px`);
      root.style.setProperty('--visible-height', area.keyboardOpen ? `${area.height}px` : '100%');
      root.toggleAttribute('data-keyboard', area.keyboardOpen);
      onChange?.();
    };
    const queue = () => {
      if (frame === 0) frame = requestAnimationFrame(update);
    };
    update();
    window.visualViewport?.addEventListener('resize', queue);
    window.visualViewport?.addEventListener('scroll', queue);
    window.addEventListener('resize', queue);
    return () => {
      cancelAnimationFrame(frame);
      window.visualViewport?.removeEventListener('resize', queue);
      window.visualViewport?.removeEventListener('scroll', queue);
      window.removeEventListener('resize', queue);
    };
  };
}

let locks = 0;
let releasePage: (() => void) | null = null;

/** Stops the page behind an overlay from scrolling. Locks nest; the last release restores the page. */
export function lockPageScroll(): () => void {
  locks += 1;
  if (locks === 1) {
    const root = document.documentElement;
    const previous = root.style.overflow;
    const { scrollX, scrollY } = window;
    root.style.overflow = 'hidden';
    releasePage = () => {
      root.style.overflow = previous;
      // iOS can still nudge the page while bringing a focused field into view.
      if (window.scrollX !== scrollX || window.scrollY !== scrollY) window.scrollTo(scrollX, scrollY);
    };
  }
  let released = false;
  return () => {
    if (released) return;
    released = true;
    locks -= 1;
    if (locks === 0) {
      releasePage?.();
      releasePage = null;
    }
  };
}
