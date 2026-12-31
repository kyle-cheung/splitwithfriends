/** Cloudflare Turnstile, the bot check on email signup. Nothing here runs until a form asks for it. */

const SCRIPT_URL = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';
const SCRIPT_TIMEOUT_MS = 15_000;
const TOKEN_TIMEOUT_MS = 20_000;
/** The narrowest box Turnstile's full-width layout fits in. */
const FLEXIBLE_MIN_WIDTH = 300;

interface TurnstileOptions {
  sitekey: string;
  action: string;
  appearance: 'interaction-only';
  size: 'flexible' | 'compact';
  theme: 'light';
  callback: (token: string) => void;
  /** Returning true tells Turnstile the error is handled. */
  'error-callback': (code?: string) => boolean;
  'expired-callback': () => void;
  'timeout-callback': () => void;
  'unsupported-callback': () => void;
  'before-interactive-callback': () => void;
  'after-interactive-callback': () => void;
}

interface TurnstileAPI {
  render(container: HTMLElement, options: TurnstileOptions): string | undefined;
  reset(widgetId: string): void;
  remove(widgetId: string): void;
}

declare global {
  interface Window {
    turnstile?: TurnstileAPI;
  }
}

/** `unavailable`: the script didn't load. `failed`: it ran, and said no or hit an error. */
export type TurnstileFailure = 'unavailable' | 'failed' | 'timeout' | 'cancelled';

export class TurnstileError extends Error {
  readonly reason: TurnstileFailure;

  constructor(reason: TurnstileFailure) {
    super(`Turnstile: ${reason}`);
    this.name = 'TurnstileError';
    this.reason = reason;
  }
}

let loading: Promise<TurnstileAPI> | null = null;

/** Loads the script once. A failed load is forgotten, so the next call tries again. */
function loadTurnstile(): Promise<TurnstileAPI> {
  if (window.turnstile) return Promise.resolve(window.turnstile);
  loading ??= new Promise<TurnstileAPI>((resolve, reject) => {
    const script = document.createElement('script');
    const finish = () => {
      clearTimeout(timer);
      // An ad blocker can answer with an empty script, which loads but defines nothing.
      if (window.turnstile) {
        resolve(window.turnstile);
        return;
      }
      script.remove();
      loading = null;
      reject(new TurnstileError('unavailable'));
    };
    const timer = setTimeout(finish, SCRIPT_TIMEOUT_MS);
    script.src = SCRIPT_URL;
    script.async = true;
    script.onload = finish;
    script.onerror = finish;
    document.head.append(script);
  });
  return loading;
}

interface Waiter {
  resolve: (token: string) => void;
  reject: (err: TurnstileError) => void;
}

/** One widget on one form. */
export class TurnstileWidget {
  private container: HTMLElement;
  private siteKey: string;
  private api: TurnstileAPI | null = null;
  private widgetId: string | null = null;
  private token = '';
  private starting = false;
  private failed = false;
  /** Cloudflare is showing a challenge. That gets as long as Cloudflare allows, not our timeout. */
  private challenging = false;
  private destroyed = false;
  private waiter: Waiter | null = null;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(container: HTMLElement, siteKey: string) {
    this.container = container;
    this.siteKey = siteKey;
    void this.start();
  }

  /** The current token, or the next one if the check is still running. Tries again if it failed before. */
  getToken(): Promise<string> {
    if (this.destroyed) return Promise.reject(new TurnstileError('cancelled'));
    if (this.token) return Promise.resolve(this.token);

    this.settle({ error: 'cancelled' });
    const next = new Promise<string>((resolve, reject) => {
      this.waiter = { resolve, reject };
    });
    if (!this.challenging) this.startTimer();
    if (this.widgetId === null) void this.start();
    else if (this.failed) this.reset();
    return next;
  }

  /** Tokens work once, so call this after every attempt that didn't create an account. */
  reset(): void {
    this.token = '';
    this.failed = false;
    this.challenging = false;
    if (this.widgetId !== null) this.api?.reset(this.widgetId);
  }

  destroy(): void {
    this.destroyed = true;
    this.token = '';
    this.settle({ error: 'cancelled' });
    if (this.widgetId !== null) this.api?.remove(this.widgetId);
    this.widgetId = null;
  }

  private async start(): Promise<void> {
    if (this.starting) return;
    this.starting = true;
    try {
      const api = await loadTurnstile();
      if (this.destroyed) return;
      this.api = api;
      this.widgetId = api.render(this.container, this.options()) ?? null;
      if (this.widgetId === null) this.fail('failed');
    } catch {
      // Blocked or offline. Said out loud only if someone submits, and getToken tries again then.
      this.fail('unavailable');
    } finally {
      this.starting = false;
    }
  }

  private options(): TurnstileOptions {
    return {
      sitekey: this.siteKey,
      action: 'signup',
      appearance: 'interaction-only',
      size: this.container.clientWidth < FLEXIBLE_MIN_WIDTH ? 'compact' : 'flexible',
      theme: 'light',
      callback: (token) => {
        this.failed = false;
        this.challenging = false;
        this.token = token;
        this.settle({ token });
      },
      'error-callback': () => {
        this.fail('failed');
        return true;
      },
      // Turnstile fetches a replacement by itself after either of these.
      'expired-callback': () => {
        this.token = '';
      },
      'timeout-callback': () => this.fail('timeout'),
      'unsupported-callback': () => this.fail('failed'),
      'before-interactive-callback': () => {
        this.challenging = true;
        clearTimeout(this.timer);
      },
      'after-interactive-callback': () => {
        this.challenging = false;
        if (this.waiter) this.startTimer();
      },
    };
  }

  private startTimer(): void {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.fail('timeout'), TOKEN_TIMEOUT_MS);
  }

  private fail(reason: TurnstileFailure): void {
    this.token = '';
    this.failed = true;
    this.challenging = false;
    this.settle({ error: reason });
  }

  private settle(result: { token: string } | { error: TurnstileFailure }): void {
    clearTimeout(this.timer);
    const waiter = this.waiter;
    this.waiter = null;
    if ('token' in result) waiter?.resolve(result.token);
    else waiter?.reject(new TurnstileError(result.error));
  }
}
