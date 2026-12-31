/**
 * The landing demo's scripted fingertip: tap, type, wait and scroll inside the phone, on the real components.
 *
 * A run is one pass of one scenario's script. Starting another run, or the visitor taking over, ends it: every
 * pending `wait` rejects with `STOP`, so a script needs no checks of its own and simply stops where it was.
 */
import { tick } from 'svelte';

export const STOP = Symbol('demo-stop');

/** Containers a scripted tap scrolls to bring its target into view. */
const SCROLLERS = '.bp-scroll, .phone-list, [data-sheet-body], [data-sheet-scroll], .cc-choices';
const PRESS_MS = 120;
const RELEASE_MS = 135;
const GLIDE_MS = 500;
const SCROLL_MS = 300;

export interface TapOptions {
  /** Runs instead of clicking the target. Use it for anything whose click would move focus later. */
  then?: () => void | Promise<void>;
  /** Draw a focus ring instead of clicking, so no keyboard opens. For text fields the script types into. */
  focus?: boolean;
  /** Pause after the tap, in ms. */
  after?: number;
  /** How long the fingertip takes to glide to the target, in ms. Short for taps next to the last one. */
  glide?: number;
}

/** What a scenario's script can do. */
export interface DemoRun {
  wait(ms: number): Promise<void>;
  /** The element marked `data-demo="<hook>"` inside the phone. A missing one ends the run. */
  find(hook: string): HTMLElement;
  /** Glides to the target, presses it, and clicks it unless `then` or `focus` says otherwise. */
  tap(target: string | HTMLElement, options?: TapOptions): Promise<void>;
  /** Calls `apply` with each longer prefix of `text`, like someone typing. */
  type(text: string, apply: (partial: string) => void, charMs?: number): Promise<void>;
  /** Scrolls the element's nearest scroller until the element is comfortably in view. */
  scrollTo(el: HTMLElement): Promise<void>;
}

/** The parts of a run only `PhoneDemo` uses, to bring the fingertip in and out around a script. */
export interface DemoRunControl extends DemoRun {
  readonly alive: boolean;
  moveTip(x: number, y: number, ms?: number): Promise<void>;
}

export interface TipState {
  x: number;
  y: number;
  visible: boolean;
  down: boolean;
  /** Jump without the glide transition. */
  instant: boolean;
  /** The glide transition's length, in ms, so the fingertip arrives just as the tap waits for it. */
  glideMs: number;
}

interface WaitEntry {
  id: ReturnType<typeof setTimeout> | null;
  remaining: number;
  startedAt: number;
  resolve: () => void;
  reject: (reason: unknown) => void;
}

export class Choreo {
  tip = $state<TipState>({ x: 268, y: 580, visible: false, down: false, instant: false, glideMs: GLIDE_MS });

  #token = 0;
  #paused = false;
  #waits = new Set<WaitEntry>();
  #screen: () => HTMLElement | null;
  #phone: () => HTMLElement | null;

  constructor(screen: () => HTMLElement | null, phone: () => HTMLElement | null) {
    this.#screen = screen;
    this.#phone = phone;
  }

  get isPaused(): boolean {
    return this.#paused;
  }

  /** Freezes all pending waits in place so `resume()` can pick up with their remaining time. */
  pause(): void {
    if (this.#paused) return;
    this.#paused = true;
    const now = Date.now();
    for (const entry of this.#waits) {
      if (entry.id !== null) {
        clearTimeout(entry.id);
        entry.id = null;
      }
      entry.remaining = Math.max(0, entry.remaining - (now - entry.startedAt));
    }
  }

  /** Resumes waits frozen by `pause()`. */
  resume(): void {
    if (!this.#paused) return;
    this.#paused = false;
    const now = Date.now();
    for (const entry of this.#waits) {
      entry.startedAt = now;
      entry.id = setTimeout(() => {
        this.#waits.delete(entry);
        entry.resolve();
      }, entry.remaining);
    }
  }

  /** Ends the current run now: its pending waits reject instead of waiting for their timers. */
  abort(): void {
    this.#paused = false;
    this.#token += 1;
    for (const entry of this.#waits) {
      if (entry.id !== null) clearTimeout(entry.id);
      entry.reject(STOP);
    }
    this.#waits.clear();
  }

  /** Ends any current run and starts a new one. */
  begin(): DemoRunControl {
    this.abort();
    const token = this.#token;
    const alive = () => token === this.#token;
    const wait = (ms: number) => this.#wait(ms, token);
    const run: DemoRunControl = {
      get alive() {
        return alive();
      },
      wait,
      find: (hook) => this.#find(hook),
      tap: (target, options) => this.#tap(target, options ?? {}, wait, alive),
      type: async (text, apply, charMs = 48) => {
        let built = '';
        for (const ch of text) {
          if (!alive()) throw STOP;
          built += ch;
          apply(built);
          await wait(charMs);
        }
      },
      scrollTo: (el) => this.#scrollTo(el, wait),
      moveTip: async (x, y, ms = GLIDE_MS) => {
        if (!alive()) throw STOP;
        this.tip.instant = false;
        this.tip.glideMs = ms;
        this.tip.x = x;
        this.tip.y = y;
        await wait(ms);
      },
    };
    return run;
  }

  /** Puts the fingertip at rest in the bottom-right corner without animating, hidden. */
  parkTip(): void {
    const rest = this.restPoint();
    this.tip.visible = false;
    this.tip.down = false;
    this.tip.instant = true;
    this.tip.x = rest.x;
    this.tip.y = rest.y;
  }

  restPoint(): { x: number; y: number } {
    const screen = this.#screen();
    if (!screen) return { x: 268, y: 580 };
    return {
      x: Math.max(40, screen.clientWidth - 52),
      y: Math.max(120, screen.clientHeight - 48),
    };
  }

  /** Removes the press and focus effects a tap left behind. */
  clearFaux(): void {
    this.#screen()
      ?.querySelectorAll('.demo-press, .demo-faux-focus')
      .forEach((el) => el.classList.remove('demo-press', 'demo-faux-focus'));
  }

  /** Viewport px per phone-local px: client rects include the frame's CSS `zoom`, local lengths don't. */
  frameZoom(): number {
    const screen = this.#screen();
    if (!screen || screen.offsetWidth === 0) return 1;
    return screen.getBoundingClientRect().width / screen.offsetWidth || 1;
  }

  #wait(ms: number, token: number): Promise<void> {
    return new Promise((resolve, reject) => {
      if (token !== this.#token) {
        reject(STOP);
        return;
      }
      const entry: WaitEntry = {
        id: null,
        remaining: Math.max(0, ms),
        startedAt: Date.now(),
        resolve,
        reject,
      };
      this.#waits.add(entry);
      if (!this.#paused) {
        entry.id = setTimeout(() => {
          this.#waits.delete(entry);
          resolve();
        }, entry.remaining);
      }
    });
  }

  #find(hook: string): HTMLElement {
    const el = this.#screen()?.querySelector<HTMLElement>(`[data-demo="${hook}"]`);
    if (!el) throw STOP;
    return el;
  }

  #pointInScreen(el: Element): { x: number; y: number } {
    const screen = this.#screen();
    if (!screen) return { x: 160, y: 320 };
    const zoom = this.frameZoom();
    const s = screen.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    const width = r.width / zoom;
    // Wide targets are pressed right of centre, where a thumb lands
    const offsetX = width > 200 ? width * 0.56 : width / 2;
    return {
      x: (r.left - s.left) / zoom + offsetX,
      y: (r.top - s.top + r.height / 2) / zoom + 2,
    };
  }

  async #scrollTo(el: HTMLElement, wait: (ms: number) => Promise<void>): Promise<void> {
    // Scroll only the phone's own containers, never the page
    const scroller = el.parentElement?.closest<HTMLElement>(SCROLLERS);
    if (!scroller) return;
    const box = scroller.getBoundingClientRect();
    const target = el.getBoundingClientRect();
    if (target.bottom <= box.bottom - 12 && target.top >= box.top + 12) return;
    const delta = (target.top - box.top) / this.frameZoom() - scroller.clientHeight * 0.4;
    scroller.scrollTo({ top: Math.max(0, scroller.scrollTop + delta), behavior: 'smooth' });
    await wait(SCROLL_MS);
  }

  async #tap(
    target: string | HTMLElement,
    { then, focus = false, after = 360, glide = GLIDE_MS }: TapOptions,
    wait: (ms: number) => Promise<void>,
    alive: () => boolean,
  ): Promise<void> {
    if (!alive()) throw STOP;
    const el = typeof target === 'string' ? this.#find(target) : target;
    await this.#scrollTo(el, wait);

    const pos = this.#pointInScreen(el);
    this.tip.instant = false;
    this.tip.glideMs = glide;
    this.tip.x = pos.x;
    this.tip.y = pos.y;
    await wait(glide);

    this.tip.down = true;
    el.classList.add('demo-press');
    await wait(PRESS_MS);

    this.clearFaux();
    if (focus) el.classList.add('demo-faux-focus');

    // Real focus stays where the visitor left it, even if what the tap opens focuses something in the phone
    const phone = this.#phone();
    const active = document.activeElement;
    const outside = active instanceof HTMLElement && phone && !phone.contains(active) ? active : null;

    if (then) await then();
    else if (!focus) el.click();

    await tick();
    // Stopped meanwhile: the visitor may have taken over, so leave their focus alone
    if (!alive()) throw STOP;
    const now = document.activeElement;
    if (phone && now instanceof HTMLElement && phone.contains(now)) {
      if (outside?.isConnected) outside.focus({ preventScroll: true });
      else now.blur();
    }

    await wait(RELEASE_MS);
    this.tip.down = false;
    el.classList.remove('demo-press');
    if (after > 0) await wait(after);
  }
}
