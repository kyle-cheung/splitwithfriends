import type { Attachment } from 'svelte/attachments';

/** Keeps `property` on the parent equal to this element's width, so a sibling can make room for it. */
export function shareWidth(property: `--${string}`): Attachment<HTMLElement> {
  return (node) => {
    const update = () => node.parentElement?.style.setProperty(property, `${node.offsetWidth}px`);
    const observer = new ResizeObserver(update);
    update();
    observer.observe(node);
    return () => observer.disconnect();
  };
}
