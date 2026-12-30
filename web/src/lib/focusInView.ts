/**
 * Focus without letting the browser scroll the page (on iOS that shifts fixed
 * sheets out from under the keyboard), then bring the field into view inside its
 * own scroll container. Nothing outside that container moves.
 */
export function focusInView(el: HTMLElement | null | undefined): void {
  if (!el) return;
  el.focus({ preventScroll: true });

  for (let box = el.parentElement; box && box !== document.body; box = box.parentElement) {
    if (box.scrollHeight <= box.clientHeight) continue;
    if (!/^(auto|scroll)$/.test(getComputedStyle(box).overflowY)) continue;

    const field = el.getBoundingClientRect();
    const view = box.getBoundingClientRect();
    if (field.top < view.top) box.scrollTop -= view.top - field.top;
    else if (field.bottom > view.bottom) box.scrollTop += field.bottom - view.bottom;
    return;
  }
}
