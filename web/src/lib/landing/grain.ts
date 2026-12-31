/**
 * Deterministic, error-diffused paper grain canvas renderer.
 *
 * Implements the Opus 5.6 Floyd–Steinberg stipple field: a clean calm center
 * behind hero typography with subtle ink-tinted tactile stipple rising softly
 * toward the diagonal bands and edges.
 */

export interface PaperGrainOptions {
  /** Maximum backing-store width in pixels (default: 960). */
  maxWidth?: number;
  /** Maximum devicePixelRatio multiplier applied to backing store (default: 1). */
  maxDpr?: number;
  /** Ink alpha (0–255) for stipple dots (default: 30, matching rgba(17,24,39,0.118)). */
  dotAlpha?: number;
  /** Re-render even when target pixel dimensions match current canvas size. */
  force?: boolean;
}

export interface AttachPaperGrainOptions extends PaperGrainOptions {
  /** Resize debounce delay in milliseconds (default: 160). */
  debounceMs?: number;
}

// The grain is drawn `image-rendering: pixelated`, so a CSS-pixel backing store keeps its look at a fraction of the cost
const DEFAULT_MAX_WIDTH = 960;
const DEFAULT_MAX_DPR = 1;
const DEFAULT_DOT_ALPHA = 30;
const DEFAULT_DEBOUNCE_MS = 160;

// Ink RGB (#111827 -> 17, 24, 39)
const INK_R = 17;
const INK_G = 24;
const INK_B = 39;

const IS_LITTLE_ENDIAN = (() => {
  const buf = new ArrayBuffer(4);
  new DataView(buf).setUint32(0, 0x0a0b0c0d, true);
  return new Uint8Array(buf)[0] === 0x0d;
})();

function packRGBA(r: number, g: number, b: number, a: number): number {
  if (IS_LITTLE_ENDIAN) {
    return ((a & 0xff) << 24) | ((b & 0xff) << 16) | ((g & 0xff) << 8) | (r & 0xff);
  }
  return ((r & 0xff) << 24) | ((g & 0xff) << 16) | ((b & 0xff) << 8) | (a & 0xff);
}

function resolveCanvasDimensions(
  canvas: HTMLCanvasElement,
  maxWidth: number,
  maxDpr: number,
): { width: number; height: number } {
  const win = canvas.ownerDocument?.defaultView ?? (typeof window !== 'undefined' ? window : null);
  const cssWidth = canvas.clientWidth || win?.innerWidth || 0;
  const cssHeight = canvas.clientHeight || win?.innerHeight || 0;
  if (cssWidth <= 0 || cssHeight <= 0) {
    return { width: 0, height: 0 };
  }

  const dpr = Math.max(1, Math.min(win?.devicePixelRatio || 1, maxDpr));
  const targetWidth = Math.max(1, Math.min(Math.round(cssWidth * dpr), maxWidth));
  const targetHeight = Math.max(1, Math.round((targetWidth * cssHeight) / cssWidth));
  return { width: targetWidth, height: targetHeight };
}

/**
 * Render the deterministic Floyd–Steinberg paper grain into `canvas`.
 * Computes the pixel buffer before mutating `canvas.width`/`canvas.height`
 * so resizes never flash an empty frame.
 */
export function renderPaperGrain(
  canvas: HTMLCanvasElement,
  options: PaperGrainOptions = {},
): void {
  const maxWidth = options.maxWidth ?? DEFAULT_MAX_WIDTH;
  const maxDpr = options.maxDpr ?? DEFAULT_MAX_DPR;
  const dotAlpha = options.dotAlpha ?? DEFAULT_DOT_ALPHA;

  const { width: w, height: h } = resolveCanvasDimensions(canvas, maxWidth, maxDpr);
  if (w <= 0 || h <= 0) return;

  if (!options.force && canvas.width === w && canvas.height === h) {
    return;
  }

  const ctx = canvas.getContext('2d');
  if (!ctx) return;

  // Build the entire stipple buffer before resizing the canvas to eliminate flicker.
  const img = ctx.createImageData(w, h);
  const px = new Uint32Array(img.data.buffer);
  let cur = new Float32Array(w + 2);
  let nxt = new Float32Array(w + 2);
  let seed = 7;

  const dot = packRGBA(INK_R, INK_G, INK_B, dotAlpha);
  const invW = 1 / w;
  const invH = 1 / h;

  for (let y = 0; y < h; y++) {
    const v = y * invH;
    const rowOffset = y * w;
    const dv = v - 0.5;
    const vPhase = v * 3.4 - 1.2;

    for (let i = 0; i < w; i++) {
      const t = i * invW;
      const band = Math.sin(t * 4.1 + vPhase) * 0.5 + 0.5;
      const dt = (t - 0.3) * 0.9;
      const edge = Math.hypot(dt, dv);
      const density =
        0.05 + 0.3 * band * band * (edge * 1.5 < 1 ? edge * 1.5 : 1) + cur[i + 1];

      seed = (seed * 16807) % 2147483647;
      const threshold = 0.5 + (seed / 2147483647 - 0.5) * 0.5;
      const on = density > threshold ? 1 : 0;
      const err = density - on;

      if (on) {
        px[rowOffset + i] = dot;
      }

      cur[i + 2] += err * 0.4375;
      nxt[i] += err * 0.1875;
      nxt[i + 1] += err * 0.3125;
      nxt[i + 2] += err * 0.0625;
    }

    const swap = cur;
    cur = nxt;
    nxt = swap;
    nxt.fill(0);
  }

  if (canvas.width !== w) canvas.width = w;
  if (canvas.height !== h) canvas.height = h;
  ctx.putImageData(img, 0, 0);
}

/**
 * Render paper grain immediately and keep it crisp across viewport/element resizes.
 * Returns a cleanup callback suitable for Svelte `$effect` / `onMount`.
 */
export function attachPaperGrain(
  canvas: HTMLCanvasElement,
  options: AttachPaperGrainOptions = {},
): () => void {
  const debounceMs = options.debounceMs ?? DEFAULT_DEBOUNCE_MS;
  const win = canvas.ownerDocument?.defaultView ?? (typeof window !== 'undefined' ? window : null);

  renderPaperGrain(canvas, options);

  let timer: ReturnType<typeof setTimeout> | null = null;
  const scheduleRender = () => {
    if (timer !== null) clearTimeout(timer);
    timer = setTimeout(() => {
      timer = null;
      renderPaperGrain(canvas, options);
    }, debounceMs);
  };

  win?.addEventListener('resize', scheduleRender, { passive: true });

  let observer: ResizeObserver | null = null;
  if (typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(scheduleRender);
    observer.observe(canvas);
  }

  return () => {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
    win?.removeEventListener('resize', scheduleRender);
    observer?.disconnect();
  };
}
