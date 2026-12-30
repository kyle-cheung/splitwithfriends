/** Runs `navigate` for a plain left click on a link, and leaves new-tab and modified clicks to the browser. */
export function interceptLinkClick(e: MouseEvent, navigate: () => void): void {
  if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
    return;
  }
  e.preventDefault();
  navigate();
}
