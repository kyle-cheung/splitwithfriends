const TEXT_FIELD =
  'input:not([disabled]):not([readonly]):not([type="hidden"]):not([type="checkbox"]):not([type="radio"]):not([tabindex="-1"]), textarea:not([disabled]):not([readonly]):not([tabindex="-1"])';
const ANYTHING =
  'button:not([disabled]):not([tabindex="-1"]), [href]:not([tabindex="-1"]), input:not([disabled]):not([tabindex="-1"]), textarea:not([disabled]):not([tabindex="-1"]), [tabindex]:not([tabindex="-1"])';

/**
 * Focus what a dialog should start on: its `data-autofocus`, then its first text field, then anything.
 * Without a `bodySelector` it's `data-autofocus` or the dialog itself, so a phone keyboard rises only if asked for.
 */
export function focusInitial(dialog: HTMLElement, bodySelector: string | null): void {
  const chosen = dialog.querySelector<HTMLElement>('[data-autofocus]:not([disabled]):not([tabindex="-1"])');
  const fallback = bodySelector
    ? (dialog.querySelector(bodySelector)?.querySelector<HTMLElement>(TEXT_FIELD) ??
      dialog.querySelector<HTMLElement>(ANYTHING))
    : null;
  const target = chosen ?? fallback ?? dialog;
  target.focus({ preventScroll: true });
}

/** Scrolls `scroller`, and nothing else, until the focused field inside it is fully visible. */
export function revealFocused(scroller: HTMLElement): void {
  const field = document.activeElement;
  if (!field || field === scroller || !scroller.contains(field)) return;
  const margin = 12;
  const box = scroller.getBoundingClientRect();
  const rect = field.getBoundingClientRect();
  if (rect.bottom > box.bottom - margin) {
    scroller.scrollTop += Math.min(rect.bottom - box.bottom + margin, rect.top - box.top - margin);
  } else if (rect.top < box.top + margin) {
    scroller.scrollTop -= box.top + margin - rect.top;
  }
}

/** Keeps Tab inside a desktop dialog. One that isn't on top still does so while focus is in it or its popovers. */
export function keepTabInside(dialog: HTMLElement, e: KeyboardEvent, isTop: boolean): void {
  if (e.key !== 'Tab' || e.defaultPrevented) return;
  const active = document.activeElement;
  // Popovers and lightboxes opened from the dialog are portaled beside it.
  const portaled = active?.closest('.ep-popover, .im-backfill-tooltip, [data-lightbox-open="true"]');
  if (!isTop && !portaled && !dialog.contains(active)) return;
  const scope = portaled ?? dialog;
  const stops = Array.from(
    scope.querySelectorAll<HTMLElement>('button, [href], input, textarea, [tabindex]'),
  ).filter((el) => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length > 0);
  if (stops.length === 0) {
    e.preventDefault();
    return;
  }
  const edge = e.shiftKey ? stops[0] : stops[stops.length - 1];
  if (active !== edge && active !== scope && scope.contains(active)) return;
  e.preventDefault();
  (e.shiftKey ? stops[stops.length - 1] : stops[0]).focus();
}
