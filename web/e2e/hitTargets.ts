import type { Locator } from '@playwright/test';

/** What a finger can actually hit, found by hit-testing: bounding boxes miss `::before` extenders and stolen taps. */

const MIN = 44;

interface Options {
  /** Controls inside these are left out. */
  except?: string;
}

/** One line for each visible control under `root` that is too small to tap or has part of itself covered. */
export function badTargets(root: Locator, { except }: Options = {}): Promise<string[]> {
  return root.evaluate(
    async (scope, { min, except }) => {
      const CONTROL = [
        'a[href]',
        'button',
        'summary',
        'textarea',
        'input:not([type=hidden])',
        ...['button', 'tab', 'option', 'menuitem', 'switch', 'checkbox', 'radio'].map((role) => `[role=${role}]`),
      ].join(',');
      const REACH = min + 8;
      const STEP = 0.5;

      const ending = document.getAnimations().filter((a) => a.effect?.getComputedTiming().endTime !== Infinity);
      await Promise.allSettled(ending.map((animation) => animation.finished));

      /** The control a tap here would work. A label works the field it belongs to. */
      const controlAt = (x: number, y: number): Element | null => {
        const hit = document.elementFromPoint(x, y);
        const control = hit?.closest(CONTROL) ?? null;
        const label = hit?.closest('label') ?? null;
        return label?.control && !(control && label.contains(control)) ? label.control : control;
      };

      const isShown = (el: Element) => {
        const { width, height } = el.getBoundingClientRect();
        return width > 1 && height > 1 && el.checkVisibility({ opacityProperty: true, visibilityProperty: true });
      };

      const isLinkInText = (el: Element) => {
        const text = el.matches('a') && el.closest('p, li')?.textContent?.trim();
        return Boolean(text) && text !== el.textContent?.trim();
      };

      /** The unbroken stretch through a point that belongs to `el`, along one axis. */
      const stretch = (el: Element, x: number, y: number, dx: number, dy: number) => {
        const reach = (sign: number) => {
          let far = 0;
          while (far < REACH && controlAt(x + sign * dx * (far + STEP), y + sign * dy * (far + STEP)) === el) far += STEP;
          return far;
        };
        const [before, after] = [reach(-1), reach(1)];
        const size = before + after + STEP;
        // How far to move so that a full-size target fits around the point, or to the middle if none does.
        const half = min / 2;
        const shift = size < min ? (after - before) / 2 : Math.max(0, half - before) - Math.max(0, half - after);
        return { size, shift };
      };

      /** The size of the area around a point, and whether it's roughly a square rather than a thin cross. */
      const areaAt = (el: Element, x: number, y: number) => {
        if (controlAt(x, y) !== el) return { width: 0, height: 0 };
        const across = stretch(el, x, y, 1, 0);
        const cx = x + across.shift;
        const down = stretch(el, cx, y, 0, 1);
        const cy = y + down.shift;
        const { size: width } = stretch(el, cx, cy, 1, 0);
        const inset = min / 2 - 8;
        const square = [-inset, inset].every((dx) => [-inset, inset].every((dy) => controlAt(cx + dx, cy + dy) === el));
        const isCross = !square && width >= min && down.size >= min;
        return { width: isCross ? min - 8 : width, height: down.size };
      };

      const describe = (el: Element) => {
        const text = el.getAttribute('aria-label') ?? el.textContent?.trim().replace(/\s+/g, ' ').slice(0, 40);
        const name = text || el.getAttribute('placeholder') || el.id;
        return `${el.tagName.toLowerCase()}.${[...el.classList].filter((c) => !c.startsWith('svelte-')).join('.')} "${name}"`;
      };

      const problems: string[] = [];
      for (const el of scope.querySelectorAll(CONTROL)) {
        if (!isShown(el) || isLinkInText(el) || (except && el.closest(except))) continue;
        el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
        const box = el.getBoundingClientRect();
        const isOffScreen = box.right <= 0 || box.left >= innerWidth || box.bottom <= 0 || box.top >= innerHeight;
        if (isOffScreen || getComputedStyle(el).pointerEvents === 'none') continue;
        const at = (fx: number, fy: number) => [box.x + box.width * fx, box.y + box.height * fy] as const;

        // The middle first. A row with buttons of its own may only be free elsewhere.
        const smaller = (area: { width: number; height: number }) => Math.min(area.width, area.height);
        let best = areaAt(el, ...at(0.5, 0.5));
        for (const [fx, fy] of [[0.25, 0.5], [0.75, 0.5], [0.5, 0.25], [0.5, 0.75], [0.1, 0.5], [0.9, 0.5]]) {
          if (smaller(best) >= min - 1) break;
          const area = areaAt(el, ...at(fx, fy));
          if (smaller(area) > smaller(best)) best = area;
        }
        // Stepping by half a pixel can come up half a pixel short.
        if (smaller(best) < min - STEP) problems.push(`${describe(el)} is ${best.width}x${best.height}`);

        // Nothing else may take taps that land on what the person sees.
        const [ix, iy] = [Math.min(3, box.width / 4) / box.width, Math.min(3, box.height / 4) / box.height];
        for (const [fx, fy] of [[ix, 0.5], [1 - ix, 0.5], [0.5, iy], [0.5, 1 - iy]]) {
          const owner = controlAt(...at(fx, fy));
          if (owner && owner !== el && !el.contains(owner) && !owner.contains(el)) {
            problems.push(`${describe(el)} is partly covered by ${describe(owner)}`);
            break;
          }
        }
      }
      return problems;
    },
    { min: MIN, except },
  );
}
