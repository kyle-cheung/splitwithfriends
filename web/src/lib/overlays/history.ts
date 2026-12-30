/**
 * Keeps browser history in step with the overlay stack: one extra entry per open overlay.
 *
 * Every entry carries a marker in `history.state` saying how many overlays were open when it was made, so the
 * real position is always read back from the browser, never assumed. `sync()` compares that with how many
 * entries the stack wants and moves by the difference. Overlays that swap within one tick cancel out.
 *
 * This module knows nothing about Svelte or the overlays themselves (see `stack.svelte.ts`).
 */

const MARKER = 'rcOverlay';
/** Lets an overlay that opens just after another closes reuse its entry instead of going back and re-adding it. */
const BACK_DELAY_MS = 50;
/** `history.go` reports nothing when it has nowhere to go. */
const TRAVERSAL_TIMEOUT_MS = 1000;

interface Marker {
  /** Entries made by one unbroken stretch of open overlays share a run, base entry included. */
  run: string;
  depth: number;
}

export interface OverlayHistoryDriver {
  /** How many open overlays should own a history entry. */
  wantedDepth: () => number;
  /** The user went back over this many overlays. Close them from the top; any that stay open are restored. */
  onBack: (steps: number) => void;
  /** Resolves once pending UI state is applied, so `wantedDepth` is current. */
  settled: () => Promise<void>;
}

export interface OverlayHistory {
  scheduleSync: () => void;
}

function readMarker(): Marker | null {
  const state: unknown = window.history.state;
  if (typeof state !== 'object' || state === null) return null;
  const marker = (state as Record<string, unknown>)[MARKER] as Partial<Marker> | undefined;
  if (typeof marker?.run !== 'string' || typeof marker.depth !== 'number') return null;
  return { run: marker.run, depth: marker.depth };
}

function stateWith(marker: Marker): Record<string, unknown> {
  const state: unknown = window.history.state;
  return { ...(typeof state === 'object' ? state : null), [MARKER]: marker };
}

function currentDepth(): number {
  return readMarker()?.depth ?? 0;
}

export function createOverlayHistory(driver: OverlayHistoryDriver): OverlayHistory {
  let run = readMarker()?.run ?? '';
  let syncQueued = false;
  /** Set while our own `history.go` is in flight. */
  let traversal: ReturnType<typeof setTimeout> | null = null;
  let backTimer: ReturnType<typeof setTimeout> | null = null;
  /** After a Back that didn't close its overlay, the entry it left is still there to step forward onto. */
  let canStepForward = false;

  function cancelBack(): void {
    if (backTimer !== null) clearTimeout(backTimer);
    backTimer = null;
  }

  function push(count: number): void {
    const depth = currentDepth();
    if (depth === 0) {
      run = Math.random().toString(36).slice(2, 10);
      window.history.replaceState(stateWith({ run, depth: 0 }), '');
    }
    for (let i = 1; i <= count; i += 1) {
      window.history.pushState(stateWith({ run, depth: depth + i }), '');
    }
  }

  function traverse(delta: number): void {
    traversal = setTimeout(() => {
      // Nothing moved: rewrite the entry we're on so it no longer claims an overlay it hasn't got.
      traversal = null;
      if (delta < 0) window.history.replaceState(stateWith({ run, depth: driver.wantedDepth() }), '');
      else push(delta);
    }, TRAVERSAL_TIMEOUT_MS);
    window.history.go(delta);
  }

  function sync(): void {
    if (traversal !== null) return; // The popstate that ends it syncs again.
    const missing = driver.wantedDepth() - currentDepth();
    const stepForward = canStepForward;
    canStepForward = false;
    cancelBack();
    if (missing > 0) {
      // Stepping forward keeps the original entry. One pushed here, outside a tap, is one that browsers may
      // skip over on the next Back.
      if (stepForward) traverse(missing);
      else push(missing);
    } else if (missing < 0) {
      backTimer = setTimeout(() => {
        backTimer = null;
        const extra = currentDepth() - driver.wantedDepth();
        if (traversal === null && extra > 0) traverse(-extra);
        else scheduleSync();
      }, BACK_DELAY_MS);
    }
  }

  function scheduleSync(): void {
    if (syncQueued) return;
    syncQueued = true;
    void driver.settled().then(() => {
      syncQueued = false;
      sync();
    });
  }

  function handlePopstate(e: PopStateEvent): void {
    if (traversal !== null) {
      clearTimeout(traversal);
      traversal = null;
      scheduleSync();
      return;
    }
    // LegalLinks announces its own pushState with a synthetic popstate. Nobody went back.
    if (!e.isTrusted) {
      scheduleSync();
      return;
    }
    const marker = readMarker();
    const steps = driver.wantedDepth() - (marker?.depth ?? 0);
    if (steps > 0) {
      canStepForward = marker?.run === run;
      driver.onBack(steps);
    }
    // Also covers landing on an entry whose overlay is long gone, which steps back off it.
    scheduleSync();
  }

  window.addEventListener('popstate', handlePopstate);
  // After a reload the entry still says an overlay is open, but nothing is.
  scheduleSync();

  return { scheduleSync };
}
