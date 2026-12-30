/** Drag past this much of the sheet, or this far, and letting go closes it. */
const CLOSE_FRACTION = 0.3;
const CLOSE_PX = 140;
/** px per ms. A quick flick closes however short it is. */
const FLICK_SPEED = 0.5;
const FLICK_MIN_PX = 12;
/** Movement before a press counts as a drag, so taps on the header stay taps. */
const SLOP_PX = 4;

interface DragOptions {
  panel: () => HTMLElement | null;
  /** How far down the sheet should sit, in its own px. Null when the drag ends. */
  onMove: (offset: number | null) => void;
  onDismiss: () => void;
}

/** `pointerdown` handler for a sheet's handle or header, which also need `touch-action: none`. */
export function startSheetDrag(e: PointerEvent, { panel, onMove, onDismiss }: DragOptions): void {
  const el = panel();
  if (!el || !e.isPrimary || e.button !== 0) return;
  if ((e.target as Element).closest('button, a, input, textarea, [role="button"]')) return;

  const height = el.offsetHeight;
  // The landing page scales its phone with CSS `zoom`, so pointer px aren't always sheet px.
  const zoom = el.getBoundingClientRect().height / height || 1;
  const startY = e.clientY;
  let offset = 0;
  let dragging = false;
  let last = { y: e.clientY, time: e.timeStamp };
  let speed = 0;

  const move = (ev: PointerEvent) => {
    if (ev.pointerId !== e.pointerId) return;
    const travelled = (ev.clientY - startY) / zoom;
    if (!dragging && Math.abs(travelled) < SLOP_PX) return;
    dragging = true;
    offset = Math.max(0, travelled);
    const elapsed = ev.timeStamp - last.time;
    if (elapsed > 0) {
      speed = (ev.clientY - last.y) / zoom / elapsed;
      last = { y: ev.clientY, time: ev.timeStamp };
    }
    onMove(offset);
  };
  const end = (ev: PointerEvent) => {
    if (ev.pointerId !== e.pointerId) return;
    window.removeEventListener('pointermove', move);
    window.removeEventListener('pointerup', end);
    window.removeEventListener('pointercancel', end);
    if (!dragging) return;
    const paused = ev.timeStamp - last.time > 100;
    const flicked = !paused && speed > FLICK_SPEED && offset > FLICK_MIN_PX;
    const dismiss =
      ev.type === 'pointerup' && (flicked || offset > Math.min(CLOSE_PX, height * CLOSE_FRACTION));
    if (dismiss) onDismiss();
    onMove(null);
  };
  window.addEventListener('pointermove', move);
  window.addEventListener('pointerup', end);
  window.addEventListener('pointercancel', end);
}
