/**
 * Carries an expense typed on the landing page ("Ramen in Ebisu $64") through signup. Lives in
 * sessionStorage so it survives the Google OAuth redirect.
 */
const STORAGE_KEY = 'swf_pending_expense';

/**
 * Trailing amount, with or without "$". Commas count only as thousands separators, so "12,50" is left in
 * the title rather than read as 1250. Other symbols stay there too: the group may not use that currency.
 */
const TRAILING_AMOUNT_RE = /^(.*\S)\s+\$?((?:\d{1,3}(?:,\d{3})+|\d+)(?:\.\d{1,2})?)$/;

export function readPendingExpense(): string {
  try {
    return (window.sessionStorage.getItem(STORAGE_KEY) ?? '').trim();
  } catch {
    return '';
  }
}

export function writePendingExpense(text: string): void {
  try {
    if (text) {
      window.sessionStorage.setItem(STORAGE_KEY, text);
    } else {
      window.sessionStorage.removeItem(STORAGE_KEY);
    }
  } catch {
    // Storage can be blocked. Signup still works; the expense just isn't prefilled.
  }
}

export function clearPendingExpense(): void {
  writePendingExpense('');
}

/** Splits free text into a composer draft. The visitor reviews it before anything is saved. */
export function parseExpenseText(text: string): { title: string; amount: string } {
  const trimmed = text.trim();
  const match = trimmed.match(TRAILING_AMOUNT_RE);
  if (!match) return { title: trimmed, amount: '' };
  return { title: match[1], amount: match[2].replaceAll(',', '') };
}
