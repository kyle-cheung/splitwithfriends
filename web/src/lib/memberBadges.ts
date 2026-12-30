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

interface BadgeColor {
  bg: string;
  fg: string;
  ring: string;
  dot: string;
}

/**
 * 12-color distinct Linear Light pastel palette (amber, blue, emerald, violet,
 * rose, cyan, orange, indigo, pink, teal, lime, slate). High-contrast dark ink
 * on soft pastel fill with a crisp border ring.
 */
export const MEMBER_BADGE_PALETTE: readonly BadgeColor[] = [
  { bg: '#fffbeb', fg: '#b45309', ring: '#fde68a', dot: '#d97706' }, // amber
  { bg: '#eff6ff', fg: '#1d4ed8', ring: '#bfdbfe', dot: '#2563eb' }, // blue
  { bg: '#ecfdf5', fg: '#047857', ring: '#a7f3d0', dot: '#059669' }, // emerald
  { bg: '#f5f3ff', fg: '#6d28d9', ring: '#ddd6fe', dot: '#7c3aed' }, // violet
  { bg: '#fff1f2', fg: '#be123c', ring: '#fecdd3', dot: '#e11d48' }, // rose
  { bg: '#ecfeff', fg: '#0e7490', ring: '#a5f3fc', dot: '#0891b2' }, // cyan
  { bg: '#fff7ed', fg: '#c2410c', ring: '#fed7aa', dot: '#ea580c' }, // orange
  { bg: '#eef2ff', fg: '#4338ca', ring: '#c7d2fe', dot: '#4f46e5' }, // indigo
  { bg: '#fdf2f8', fg: '#be185d', ring: '#fbcfe8', dot: '#db2777' }, // pink
  { bg: '#f0fdfa', fg: '#0f766e', ring: '#99f6e4', dot: '#0d9488' }, // teal
  { bg: '#f7fee7', fg: '#4d7c0f', ring: '#d9f99d', dot: '#65a30d' }, // lime
  { bg: '#f1f5f9', fg: '#334155', ring: '#cbd5e1', dot: '#64748b' }, // slate
];

function makeStyle(c: BadgeColor, unclaimed = false): string {
  const border = unclaimed ? 'dashed' : 'solid';
  return `--av-bg:${c.bg};--av-ink:${c.fg};--av-ring:${c.ring};--av-dot:${c.dot};--av-border:${border};`;
}

const FALLBACK_COLOR: BadgeColor = {
  bg: '#f3f4f6',
  fg: '#4b5563',
  ring: '#d1d5db',
  dot: '#9ca3af',
};

/** Placeholder seats nobody has claimed: gray fill, muted ink, dashed ring. */
const UNCLAIMED_COLOR: BadgeColor = {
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
 * - Neutral, dashed styling for unclaimed seats. They still hold their palette
 *   slot, so claiming a seat never changes anyone else's color.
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
    const color = unclaimed
      ? UNCLAIMED_COLOR
      : MEMBER_BADGE_PALETTE[idx % MEMBER_BADGE_PALETTE.length];
    map.set(member.id, {
      initials: assignedInitials.get(member.id) ?? baseInitials(member.display_name || ''),
      bg: color.bg,
      fg: color.fg,
      ring: color.ring,
      dot: color.dot,
      unclaimed,
      style: makeStyle(color, unclaimed),
    });
  });

  return map;
}
