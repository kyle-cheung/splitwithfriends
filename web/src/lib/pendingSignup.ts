import type { PendingSignup } from './types';

/**
 * Remembers an unfinished email signup, so the code step is still there if the phone reloads this tab after a
 * trip to the mail app. Never holds the name or password.
 */
const STORAGE_KEY = 'swf_pending_signup';

/** The server drops an unfinished signup after an hour, and a code expires 10 minutes after it is sent. */
const MAX_AGE_AFTER_EXPIRY_MS = 50 * 60 * 1000;

function parsePendingSignup(raw: string | null): PendingSignup | null {
  if (!raw) return null;
  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }
  if (!value || typeof value !== 'object') return null;

  const { verification_id, email, expires_at, resend_at } = value as Record<string, unknown>;
  if (typeof verification_id !== 'string' || !verification_id) return null;
  if (typeof email !== 'string' || !email) return null;
  if (typeof expires_at !== 'string' || typeof resend_at !== 'string') return null;
  if (Number.isNaN(Date.parse(resend_at))) return null;
  // Written so that an unreadable date also counts as too old.
  if (!(Date.now() < Date.parse(expires_at) + MAX_AGE_AFTER_EXPIRY_MS)) return null;

  return { verification_id, email, expires_at, resend_at };
}

export function readPendingSignup(): PendingSignup | null {
  try {
    const pending = parsePendingSignup(window.sessionStorage.getItem(STORAGE_KEY));
    if (!pending) window.sessionStorage.removeItem(STORAGE_KEY);
    return pending;
  } catch {
    return null;
  }
}

export function writePendingSignup(pending: PendingSignup): void {
  const { verification_id, email, expires_at, resend_at } = pending;
  try {
    window.sessionStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({ verification_id, email, expires_at, resend_at }),
    );
  } catch {
    // Storage can be blocked. Signup still works; the code step just won't survive a reload.
  }
}

export function clearPendingSignup(): void {
  try {
    window.sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    // Blocked storage has nothing to clear.
  }
}
