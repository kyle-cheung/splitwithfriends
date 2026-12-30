/**
 * The phone's native share sheet. Links shared here carry secret tokens: never
 * log them, and never put them (or the browser's error) in a toast.
 */

export type ShareResult = 'shared' | 'cancelled' | 'gesture-expired' | 'failed';

/** Touch devices only, so a mouse desktop keeps Copy as its single action. */
export function canShare(): boolean {
  return (
    typeof navigator !== 'undefined' &&
    typeof navigator.share === 'function' &&
    window.matchMedia('(pointer: coarse)').matches
  );
}

/**
 * Must be reached from a tap with little or nothing awaited in between:
 * browsers reject a share once the gesture has expired ('gesture-expired').
 */
export async function shareLink(url: string, title: string): Promise<ShareResult> {
  try {
    await navigator.share({ title, url });
    return 'shared';
  } catch (err) {
    const name = err instanceof DOMException ? err.name : '';
    // AbortError: sheet dismissed. InvalidStateError: a sheet is already open.
    if (name === 'AbortError' || name === 'InvalidStateError') return 'cancelled';
    if (name === 'NotAllowedError') return 'gesture-expired';
    return 'failed';
  }
}
