const TYPE_MS = 58;
const DELETE_MS = 24;
const HOLD_MS = 1700;
const GAP_MS = 320;
const PAUSED_POLL_MS = 300;

/**
 * Types and deletes each phrase in turn, forever. `isPaused` is checked before every step, so typing
 * resumes from the same character. Stops ticking while the tab is hidden. Returns a stop function.
 */
export function startTypewriter(
  phrases: readonly string[],
  onFrame: (text: string, phrase: string) => void,
  isPaused: () => boolean,
): () => void {
  let phraseIndex = 0;
  let length = 0;
  let deleting = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  function step(): number {
    if (isPaused()) return PAUSED_POLL_MS;

    const phrase = phrases[phraseIndex];
    length += deleting ? -1 : 1;
    onFrame(phrase.slice(0, length), phrase);

    if (!deleting && length === phrase.length) {
      deleting = true;
      return HOLD_MS;
    }
    if (deleting && length === 0) {
      deleting = false;
      phraseIndex = (phraseIndex + 1) % phrases.length;
      return GAP_MS;
    }
    return deleting ? DELETE_MS : TYPE_MS;
  }

  function schedule(delayMs: number): void {
    timer = setTimeout(() => {
      timer = undefined;
      // Hidden: leave the timer off until the tab shows again
      if (!document.hidden) schedule(step());
    }, delayMs);
  }

  function handleVisibility(): void {
    if (!document.hidden && timer === undefined) schedule(TYPE_MS);
  }

  document.addEventListener('visibilitychange', handleVisibility);
  schedule(GAP_MS);
  return () => {
    clearTimeout(timer);
    document.removeEventListener('visibilitychange', handleVisibility);
  };
}
