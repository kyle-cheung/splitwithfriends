export type ToastVariant = 'default' | 'success' | 'error' | 'warning';

export interface ToastAction {
  label: string;
  icon?: 'undo';
  shortcut?: 'Z';
  onClick: () => void | Promise<void>;
}

export interface ToastItem {
  id: string;
  message: string;
  variant: ToastVariant;
  action?: ToastAction;
  durationMs: number;
  paused: boolean;
  exiting: boolean;
}

export interface ToastOptions {
  variant?: ToastVariant;
  action?: ToastAction;
  durationMs?: number;
}

interface TimerEntry {
  timer: ReturnType<typeof setTimeout> | null;
  remainingMs: number;
  startedAt: number | null;
}

const DEFAULT_DURATION_MS = 4000;
const EXIT_DURATION_MS = 180;
const REDUCED_EXIT_DURATION_MS = 120;
const MAX_VISIBLE_TOASTS = 4;

const timers = new Map<string, TimerEntry>();
const exitTimers = new Map<string, ReturnType<typeof setTimeout>>();

let seq = 0;

function nowMs(): number {
  return typeof performance !== 'undefined' ? performance.now() : Date.now();
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );
}

class ToastStore {
  items = $state<ToastItem[]>([]);

  push(message: string, options: ToastOptions = {}): string {
    const id = `toast_${++seq}_${Date.now()}`;
    const durationMs =
      options.durationMs ?? (options.action ? 5500 : DEFAULT_DURATION_MS);

    const item: ToastItem = {
      id,
      message,
      variant: options.variant ?? 'default',
      action: options.action,
      durationMs,
      paused: false,
      exiting: false,
    };

    // Keep at most 4 active stacked toasts so the viewport stays calm.
    const active = this.items.filter((t) => !t.exiting);
    if (active.length >= MAX_VISIBLE_TOASTS) {
      const oldest = active[0];
      if (oldest) this.dismiss(oldest.id);
    }

    this.items = [...this.items, item];

    if (durationMs > 0) {
      const timer = setTimeout(() => {
        this.dismiss(id);
      }, durationMs);
      timers.set(id, {
        timer,
        remainingMs: durationMs,
        startedAt: nowMs(),
      });
    }

    return id;
  }

  info(message: string, options: Omit<ToastOptions, 'variant'> = {}): string {
    return this.push(message, { ...options, variant: 'default' });
  }

  success(message: string, options: Omit<ToastOptions, 'variant'> = {}): string {
    return this.push(message, { ...options, variant: 'success' });
  }

  error(message: string, options: Omit<ToastOptions, 'variant'> = {}): string {
    return this.push(message, {
      durationMs: 5500,
      ...options,
      variant: 'error',
    });
  }

  warning(message: string, options: Omit<ToastOptions, 'variant'> = {}): string {
    return this.push(message, { ...options, variant: 'warning' });
  }

  async runAction(item: ToastItem): Promise<void> {
    if (!item.action || item.exiting) return;
    this.dismiss(item.id);
    await item.action.onClick();
  }

  pause(id: string): void {
    const item = this.items.find((t) => t.id === id);
    if (!item || item.exiting || item.paused || item.durationMs <= 0) return;

    const entry = timers.get(id);
    if (entry && entry.timer !== null) {
      clearTimeout(entry.timer);
      entry.timer = null;
      if (entry.startedAt !== null) {
        const elapsed = nowMs() - entry.startedAt;
        entry.remainingMs = Math.max(0, entry.remainingMs - elapsed);
        entry.startedAt = null;
      }
    }

    item.paused = true;
  }

  resume(id: string): void {
    const item = this.items.find((t) => t.id === id);
    if (!item || item.exiting || !item.paused || item.durationMs <= 0) return;

    item.paused = false;

    const entry = timers.get(id);
    if (!entry || entry.timer !== null) return;

    if (entry.remainingMs <= 0) {
      this.dismiss(id);
      return;
    }

    entry.startedAt = nowMs();
    entry.timer = setTimeout(() => {
      this.dismiss(id);
    }, entry.remainingMs);
  }

  dismiss(id: string): void {
    const item = this.items.find((t) => t.id === id);
    if (!item || item.exiting) return;

    const entry = timers.get(id);
    if (entry) {
      if (entry.timer !== null) {
        clearTimeout(entry.timer);
      }
      timers.delete(id);
    }

    item.paused = true;
    item.exiting = true;

    const exitDelay = prefersReducedMotion()
      ? REDUCED_EXIT_DURATION_MS
      : EXIT_DURATION_MS;

    const exitTimer = setTimeout(() => {
      this.remove(id);
    }, exitDelay);
    exitTimers.set(id, exitTimer);
  }

  private remove(id: string): void {
    const exitTimer = exitTimers.get(id);
    if (exitTimer) {
      clearTimeout(exitTimer);
      exitTimers.delete(id);
    }
    const entry = timers.get(id);
    if (entry) {
      if (entry.timer !== null) {
        clearTimeout(entry.timer);
      }
      timers.delete(id);
    }
    this.items = this.items.filter((t) => t.id !== id);
  }

  clear(): void {
    for (const entry of timers.values()) {
      if (entry.timer !== null) {
        clearTimeout(entry.timer);
      }
    }
    timers.clear();

    for (const exitTimer of exitTimers.values()) {
      clearTimeout(exitTimer);
    }
    exitTimers.clear();

    this.items = [];
  }
}

export const toast = new ToastStore();
