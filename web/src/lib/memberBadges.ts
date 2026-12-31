import type { GroupMember } from './types';

export interface MemberBadge {
  initials: string;
  bg: string;
  fg: string;
  ring: string;
  dot: string;
  unclaimed: boolean;
  style: string;
}

export interface BadgeColor {
  bg: string;
  fg: string;
  ring: string;
  dot: string;
}

/**
 * 12-color muted "Calm Linear" pastel palette (blue, teal, violet, amber,
 * blush pink, sky, indigo, peach, sage, slate, cyan, warm stone).
 * Excludes harsh red/rose and neon hues so rose financial amounts stay distinct.
 * High-contrast dark ink on soft pastel fill with a crisp border ring.
 */
export const MEMBER_BADGE_PALETTE: readonly BadgeColor[] = [
  { bg: '#eff6ff', fg: '#1e40af', ring: '#bfdbfe', dot: '#3b82f6' }, // blue
  { bg: '#f0fdfa', fg: '#115e59', ring: '#99f6e4', dot: '#14b8a6' }, // teal
  { bg: '#f5f3ff', fg: '#5b21b6', ring: '#ddd6fe', dot: '#8b5cf6' }, // violet
  { bg: '#fffbeb', fg: '#92400e', ring: '#fde68a', dot: '#d97706' }, // amber
  { bg: '#fdf2f8', fg: '#9d174d', ring: '#fbcfe8', dot: '#ec4899' }, // blush pink
  { bg: '#f0f9ff', fg: '#075985', ring: '#bae6fd', dot: '#0284c7' }, // sky
  { bg: '#eef2ff', fg: '#3730a3', ring: '#c7d2fe', dot: '#6366f1' }, // indigo
  { bg: '#fff7ed', fg: '#9a3412', ring: '#fed7aa', dot: '#ea580c' }, // peach
  { bg: '#f0fdf4', fg: '#166534', ring: '#bbf7d0', dot: '#22c55e' }, // sage
  { bg: '#f1f5f9', fg: '#334155', ring: '#cbd5e1', dot: '#64748b' }, // slate
  { bg: '#ecfeff', fg: '#155e75', ring: '#a5f3fc', dot: '#06b6d4' }, // cyan
  { bg: '#fafaf9', fg: '#57534e', ring: '#d6d3d1', dot: '#78716c' }, // warm stone
];

function makeStyle(c: BadgeColor): string {
  return `--av-bg:${c.bg};--av-ink:${c.fg};--av-ring:${c.ring};--av-dot:${c.dot};--av-border:solid;`;
}

const FALLBACK_COLOR: BadgeColor = {
  bg: '#f3f4f6',
  fg: '#4b5563',
  ring: '#d1d5db',
  dot: '#9ca3af',
};

/**
 * Muted gray for unclaimed seats on invite surfaces only (header avatar stack,
 * members popover), paired there with a dashed ring. Everywhere else, unclaimed
 * members use their palette color.
 */
export const UNCLAIMED_BADGE_COLOR: BadgeColor = {
  bg: '#f3f4f6',
  fg: '#4b5563',
  ring: '#9ca3af',
  dot: '#6b7280',
};

export const FALLBACK_MEMBER_BADGE: MemberBadge = {
  initials: '?',
  ...FALLBACK_COLOR,
  unclaimed: false,
  style: makeStyle(FALLBACK_COLOR),
};

export function baseInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return '?';
  if (parts.length === 1) {
    return Array.from(parts[0]).slice(0, 2).join('').toUpperCase();
  }
  const first = Array.from(parts[0])[0] ?? '';
  const last = Array.from(parts[parts.length - 1])[0] ?? '';
  return `${first}${last}`.toUpperCase();
}

export function getFallbackBadge(name?: string | null): MemberBadge {
  const initials = name ? baseInitials(name) : '?';
  return {
    initials,
    ...FALLBACK_COLOR,
    unclaimed: false,
    style: makeStyle(FALLBACK_COLOR),
  };
}

function normalizedLetters(name: string): string[] {
  const stripped = name.trim().toUpperCase().replace(/[^A-Z0-9\p{L}\p{N}]/gu, '');
  return Array.from(stripped);
}

/**
 * Builds a deterministic per-group badge map with:
 * - Guaranteed unique colors for every member in groups up to 12 people
 *   (sorted by joined_at, id and assigned sequentially mod 12).
 * - Unclaimed seats get their palette color and a solid ring like anyone else, so
 *   claiming a seat never changes a color. `unclaimed` is still set on the badge;
 *   invite surfaces opt into the gray look with `UNCLAIMED_BADGE_COLOR`.
 * - Automatic 2-character initials disambiguation on collisions
 *   (e.g., Jacqueleine -> JA, Jay -> JY; identical "Sam"s -> S1, S2).
 */
export function buildMemberBadgeMap(members: GroupMember[]): Map<string, MemberBadge> {
  const sorted = [...members].sort((a, b) => {
    const ja = a.joined_at ?? '';
    const jb = b.joined_at ?? '';
    if (ja !== jb) return ja < jb ? -1 : 1;
    return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
  });

  // Group sorted members by their natural 2-char initials
  const byBase = new Map<string, GroupMember[]>();
  for (const m of sorted) {
    const base = baseInitials(m.display_name || '');
    const list = byBase.get(base);
    if (list) list.push(m);
    else byBase.set(base, [m]);
  }

  const assignedInitials = new Map<string, string>();
  const usedInitials = new Set<string>();

  // Pass 1: Assign all non-colliding members their natural initials first
  for (const [base, group] of byBase) {
    if (group.length === 1) {
      assignedInitials.set(group[0].id, base);
      usedInitials.add(base);
    }
  }

  // Pass 2: Resolve each colliding initials group deterministically
  for (const [base, group] of byBase) {
    if (group.length <= 1) continue;

    // Count exact normalized names within this colliding group
    const exactNameCounts = new Map<string, number>();
    for (const m of group) {
      const norm = normalizedLetters(m.display_name || '').join('');
      exactNameCounts.set(norm, (exactNameCounts.get(norm) ?? 0) + 1);
    }

    // Track exact-duplicate numbering per normalized name (e.g., two "Sam"s -> S1, S2)
    const exactNextNum = new Map<string, number>();
    const priorLetters: string[][] = [];

    for (let i = 0; i < group.length; i++) {
      const member = group[i];
      const letters = normalizedLetters(member.display_name || '');
      const norm = letters.join('');
      const firstChar = letters[0] ?? base[0] ?? '?';

      // Identical names (e.g. two "Sam"s) fall back to S1, S2, ...
      if ((exactNameCounts.get(norm) ?? 0) >= 2) {
        let num = exactNextNum.get(norm) ?? 1;
        let candidate = `${firstChar}${num}`;
        while (usedInitials.has(candidate)) {
          num += 1;
          candidate = `${firstChar}${num}`;
        }
        exactNextNum.set(norm, num + 1);
        assignedInitials.set(member.id, candidate);
        usedInitials.add(candidate);
        priorLetters.push(letters);
        continue;
      }

      // First non-duplicate member in a colliding group keeps the natural initials
      if (i === 0 && !usedInitials.has(base)) {
        assignedInitials.set(member.id, base);
        usedInitials.add(base);
        priorLetters.push(letters);
        continue;
      }

      // Subsequent colliding member: pick firstLetter + firstDifferentiatingLetter
      let chosen: string | null = null;

      // 1) First character position where this name differs from all prior colliding names
      for (let pos = 1; pos < letters.length; pos++) {
        const ch = letters[pos];
        const differsFromAllPrior =
          priorLetters.length > 0 && priorLetters.every((prev) => prev[pos] !== ch);
        if (differsFromAllPrior) {
          const cand = `${firstChar}${ch}`;
          if (!usedInitials.has(cand)) {
            chosen = cand;
            break;
          }
        }
      }

      // 2) Otherwise first position differing from at least one prior colliding name
      if (!chosen) {
        for (let pos = 1; pos < letters.length; pos++) {
          const ch = letters[pos];
          const differsFromAnyPrior =
            priorLetters.length > 0 && priorLetters.some((prev) => prev[pos] !== ch);
          if (differsFromAnyPrior) {
            const cand = `${firstChar}${ch}`;
            if (!usedInitials.has(cand)) {
              chosen = cand;
              break;
            }
          }
        }
      }

      // 3) Otherwise any unused letter from the name
      if (!chosen) {
        for (let pos = 1; pos < letters.length; pos++) {
          const cand = `${firstChar}${letters[pos]}`;
          if (!usedInitials.has(cand)) {
            chosen = cand;
            break;
          }
        }
      }

      // 4) Numeric fallback if all letter combinations are taken
      if (!chosen) {
        let num = 2;
        while (usedInitials.has(`${firstChar}${num}`)) {
          num += 1;
        }
        chosen = `${firstChar}${num}`;
      }

      assignedInitials.set(member.id, chosen);
      usedInitials.add(chosen);
      priorLetters.push(letters);
    }
  }

  const map = new Map<string, MemberBadge>();
  sorted.forEach((member, idx) => {
    const unclaimed = !(member.is_claimed ?? member.user_id);
    const color = MEMBER_BADGE_PALETTE[idx % MEMBER_BADGE_PALETTE.length];
    map.set(member.id, {
      initials: assignedInitials.get(member.id) ?? baseInitials(member.display_name || ''),
      bg: color.bg,
      fg: color.fg,
      ring: color.ring,
      dot: color.dot,
      unclaimed,
      style: makeStyle(color),
    });
  });

  return map;
}
