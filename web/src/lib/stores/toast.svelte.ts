export type ToastVariant = 'default' | 'success' | 'error' | 'warning';

export interface ToastAction {
  label: string;
  onClick: () => void | Promise<void>;
}

export interface ToastItem {
  id: string;
  message: string;
  variant: ToastVariant;
  action?: ToastAction;
  durationMs: number;
}

export interface ToastOptions {
  variant?: ToastVariant;
  action?: ToastAction;
  durationMs?: number;
}

const DEFAULT_DURATION_MS = 4000;
const timers = new Map<string, ReturnType<typeof setTimeout>>();

let seq = 0;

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
    };

    // Keep at most 4 stacked toasts so the viewport stays calm.
    if (this.items.length >= 4) {
      const oldest = this.items[0];
      if (oldest) this.dismiss(oldest.id);
    }

    this.items = [...this.items, item];

    if (durationMs > 0) {
      const timer = setTimeout(() => {
        this.dismiss(id);
      }, durationMs);
      timers.set(id, timer);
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

  dismiss(id: string): void {
    const timer = timers.get(id);
    if (timer) {
      clearTimeout(timer);
      timers.delete(id);
    }
    this.items = this.items.filter((t) => t.id !== id);
  }

  clear(): void {
    for (const timer of timers.values()) {
      clearTimeout(timer);
    }
    timers.clear();
    this.items = [];
  }
}

export const toast = new ToastStore();
