/**
 * Compact relative timestamp formatting for audit trails and activity timelines.
 * - < 60s: "just now"
 * - < 60m: "5m ago"
 * - < 24h: "2h ago"
 * - < 7d: "3d ago"
 * - Same calendar year: "Dec 28"
 * - Older year: "Dec 28, 2025"
 */
export function formatRelativeTime(iso: string, now: Date = new Date()): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso.slice(0, 10);

  const diffMs = now.getTime() - date.getTime();
  // Allow small negative clock skew (< 60s) to still read as "just now".
  if (diffMs < 60_000 && diffMs >= -60_000) {
    return 'just now';
  }

  if (diffMs >= 60_000) {
    const diffSec = Math.floor(diffMs / 1000);
    if (diffSec < 3600) {
      return `${Math.floor(diffSec / 60)}m ago`;
    }
    if (diffSec < 86_400) {
      return `${Math.floor(diffSec / 3600)}h ago`;
    }
    if (diffSec < 7 * 86_400) {
      return `${Math.floor(diffSec / 86_400)}d ago`;
    }
  }

  if (date.getFullYear() === now.getFullYear()) {
    return date.toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
    });
  }

  return date.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
}

/**
 * Full readable local date & time for HTML title tooltips (e.g., "Dec 28, 2026, 4:15 PM").
 */
export function formatFullDateTime(iso: string): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;

  return date.toLocaleString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}

/**
 * Format a YYYY-MM-DD calendar date without timezone shift (e.g., "Dec 28" or "Dec 28, 2025").
 */
export function formatShortCalendarDate(dateStr: string, now: Date = new Date()): string {
  if (!dateStr) return '—';
  const parts = dateStr.slice(0, 10).split('-').map(Number);
  if (parts.length !== 3 || parts.some(Number.isNaN)) return dateStr;
  const d = new Date(parts[0], parts[1] - 1, parts[2]);
  if (parts[0] === now.getFullYear()) {
    return d.toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
    });
  }
  return d.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
}
