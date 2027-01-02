import { expoOut } from 'svelte/easing';
import { prefersReducedMotion } from 'svelte/motion';
import { slide, type TransitionConfig } from 'svelte/transition';

/** How long a section takes to open or close. Chevrons turn in the same time (`--reveal-duration`). */
export const REVEAL_MS = 200;

/**
 * Opens and closes a section by its height and opacity together, on the app's ease-out curve. Toggled again
 * mid-way, it turns around from where it is. `instant` skips it, and so does reduced motion.
 */
export function reveal(node: Element, { instant = false }: { instant?: boolean } = {}): TransitionConfig {
  if (instant || prefersReducedMotion.current) return { duration: 0 };
  const config = slide(node, { duration: REVEAL_MS, easing: expoOut });
  const css = config.css;
  return { ...config, css: (t, u) => `${css?.(t, u) ?? ''}opacity: ${t};` };
}

/** Attach beside `reveal`: while a section closes, nothing in it can be clicked or focused. */
export function inertWhileClosing(node: HTMLElement): () => void {
  const closing = () => {
    node.inert = true;
  };
  const opening = () => {
    node.inert = false;
  };
  node.addEventListener('outrostart', closing);
  node.addEventListener('introstart', opening);
  return () => {
    node.removeEventListener('outrostart', closing);
    node.removeEventListener('introstart', opening);
  };
}
