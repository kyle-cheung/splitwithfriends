import { tick, untrack } from 'svelte';
import { createOverlayHistory, type OverlayHistory } from './history';
import { mobileViewport } from './viewport';

/**
 * Every open overlay, in the order it opened. Decides what Escape and browser Back close, and asks before
 * closing something with unsaved work.
 *
 * Back closes overlays opened on, or carried over to, a phone-width screen. Only explicit always-on guards use desktop history.
 */

export interface OverlayOptions {
  open: boolean;
  /** Must set `open` to false. Called only once closing has been allowed. */
  onClose: () => void;
  /** Unsaved work: every close route asks "Discard changes?" first. */
  dirty?: boolean;
  /** Saving: every close route does nothing. */
  busy?: boolean;
  /** Back closes it on a phone by default. 'always' also protects unsaved work on desktop. */
  back?: boolean | 'always';
  /**
   * Going back returns somewhere instead of just closing: browser Back and `requestBack` call this, not `onClose`.
   * Must set `open` to false. Called only once going back has been allowed.
   */
  onBack?: () => void;
  /** Whether Escape closes it. Default true. */
  escape?: boolean;
}

export interface OverlayHandle {
  /** Close the way a user would: does nothing while busy, asks first when dirty. */
  requestClose: () => void;
  /** Go back the way browser Back does: `onBack` if given, else the same as `requestClose`. */
  requestBack: () => void;
  /** Whether nothing is open above it. */
  isTop: () => boolean;
}

interface Layer {
  options: () => OverlayOptions;
  /** Sticks once set, so turning a phone sideways doesn't drop Back support from an open sheet. */
  usesBack: boolean;
}

/** Popovers that handle Escape themselves and aren't in the stack. */
const ESCAPE_OWNERS =
  '.ps-menu, .sp-popover, .ep-popover, .im-backfill-tooltip, .sr-lightbox-backdrop, .ei-lightbox-backdrop, [data-lightbox-open="true"]';

/** The layer asking "Discard changes?", and what discarding does: close it, or go back from it. */
interface Discarding {
  layer: Layer;
  then: () => void;
}

/** Plain on purpose: an effect's teardown sees a signal's previous value, and would drop a layer just added. */
let layers: readonly Layer[] = [];
let openCount = $state(0);
let discarding = $state.raw<Discarding | null>(null);
let history: OverlayHistory | null = null;

function setLayers(next: readonly Layer[]): void {
  layers = next;
  openCount = next.length;
}

function requestLayerClose(layer: Layer, from: 'back' | 'close' = 'close'): void {
  const { busy, dirty, onClose, onBack } = layer.options();
  if (busy) return;
  const then = (from === 'back' && onBack) || onClose;
  if (dirty) discarding = { layer, then };
  else then();
}

/** One user action closes one thing: the discard question if it's showing, otherwise the topmost overlay. */
function dismissTop(from: 'back' | 'escape'): void {
  if (discarding) {
    discarding = null;
    return;
  }
  const top = layers.at(-1);
  if (top && (from === 'back' || top.options().escape !== false)) requestLayerClose(top, from === 'back' ? 'back' : 'close');
}

function handleBack(steps: number): void {
  if (steps === 1 || discarding) {
    dismissTop('back');
    return;
  }
  // Holding the Back button can jump several entries at once. Stop at the first overlay that has to ask.
  for (const layer of layers.slice(-steps).reverse()) {
    requestLayerClose(layer, 'back');
    if (discarding) return;
  }
}

function handleKeydown(e: KeyboardEvent): void {
  if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing || layers.length === 0) return;
  if (!discarding && document.querySelector(ESCAPE_OWNERS)) return;
  e.preventDefault();
  dismissTop('escape');
}

/** Call once at startup, before the app adds its own `popstate` listener. */
export function installOverlays(): void {
  if (history) return;
  history = createOverlayHistory({
    wantedDepth: () => layers.filter((layer) => layer.usesBack).length,
    onBack: handleBack,
    settled: tick,
  });
  window.addEventListener('keydown', handleKeydown);
}

/** Call during component setup. The overlay joins the stack while `options().open` is true. */
export function useOverlay(options: () => OverlayOptions): OverlayHandle {
  const layer: Layer = { options: () => untrack(options), usesBack: false };
  const open = $derived(options().open);
  const wantsBack = $derived(open && options().back !== false && (mobileViewport.current || options().back === 'always'));

  $effect(() => {
    if (!open) return;
    setLayers([...layers, layer]);
    return () => {
      setLayers(layers.filter((other) => other !== layer));
      if (discarding?.layer === layer) discarding = null;
      layer.usesBack = false;
      history?.scheduleSync();
    };
  });

  $effect(() => {
    if (!wantsBack) return;
    layer.usesBack = true;
    history?.scheduleSync();
  });

  return {
    requestClose: () => requestLayerClose(layer),
    requestBack: () => requestLayerClose(layer, 'back'),
    isTop: () => !discarding && layers.at(-1) === layer,
  };
}

/**
 * Asks "Discard changes?" for something that isn't an overlay itself, like leaving an edit form inside a sheet.
 * Returns a function that withdraws the question, for when the form goes away on its own.
 */
export function confirmDiscard(onDiscard: () => void): () => void {
  const asking: Discarding = {
    layer: { options: () => ({ open: true, onClose: onDiscard }), usesBack: false },
    then: onDiscard,
  };
  discarding = asking;
  return () => {
    if (discarding === asking) discarding = null;
  };
}

/** Whether anything in the stack is open. Reactive. While it is, Escape belongs to the stack. */
export function hasOpenOverlay(): boolean {
  return openCount > 0;
}

export const discardPrompt = {
  get open(): boolean {
    return discarding !== null;
  },
  keepEditing(): void {
    discarding = null;
  },
  discard(): void {
    const asking = discarding;
    discarding = null;
    asking?.then();
  },
};
