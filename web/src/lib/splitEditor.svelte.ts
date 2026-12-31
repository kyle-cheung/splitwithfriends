import { minorToInputString, parseToMinor } from './currency';
import {
  TOTAL_BPS,
  computeBpsShares,
  computeEqualShares,
  computeProportionalBpsPreview,
  distributeEvenBps,
  distributeEvenExact,
  formatBpsToPercentString,
  parsePercentToBps,
  sortIds,
} from './splitMath';
import type {
  DefaultSplitType,
  ExpenseSplitInput,
  GroupMember,
  SplitScope,
} from './types';

export interface SplitDraft {
  split_type: DefaultSplitType;
  split_scope: SplitScope;
  splits: ExpenseSplitInput[];
  isValid: boolean;
  selectedMemberIds: string[];
}

export interface SplitEditorConfig {
  members: GroupMember[];
  totalMinor: number;
  currency: string;
  splitType: DefaultSplitType;
  splitScope?: SplitScope;
  initialSplits?: ExpenseSplitInput[];
  resetKey?: string | number;
  hideBackfill?: boolean;
  /**
   * Composer rules (the mobile sheet): exact shares nobody has edited follow the total, and a
   * split someone has changed survives a member or group-default change until `resetKey` changes.
   */
  composer?: boolean;
}

/**
 * State behind every split editor. Whoever creates it owns the split, so it outlives the
 * component showing it. Create it during component initialisation: it registers an effect.
 */
export class SplitEditor {
  #getConfig: () => SplitEditorConfig;
  #lastSignature = '';
  #lastResetKey: string | number | undefined;
  #touched = false;

  #storedExact = $state.raw<Record<string, string>>({});
  #exactEdited = $state(false);

  activeType = $state<DefaultSplitType>('equal');
  selectedIds = $state.raw<string[]>([]);
  includeFutureMembers = $state(true);
  pctInputs = $state.raw<Record<string, string>>({});

  constructor(getConfig: () => SplitEditorConfig) {
    this.#getConfig = getConfig;

    // Re-hydrate when resetKey, members list, or initialSplits identity changes
    $effect(() => {
      const { resetKey, splitType, initialSplits } = this.#config;
      const memberSig = this.visibleMembers
        .map((m) => `${m.id}:${m.access_scope ?? 'group'}`)
        .join(',');
      const initSig = (initialSplits ?? [])
        .map((s) => `${s.member_id}:${s.share_minor ?? ''}:${s.input_value_minor ?? ''}`)
        .join('|');
      const sig = `${resetKey ?? ''}::${splitType}::${this.#splitScope}::${memberSig}::${initSig}`;
      if (sig === this.#lastSignature) return;
      const isSameDraft = this.#lastSignature !== '' && resetKey === this.#lastResetKey;
      this.#lastSignature = sig;
      this.#lastResetKey = resetKey;
      if (this.#config.composer && this.#touched && isSameDraft) {
        this.#dropMissingMembers();
      } else {
        this.#hydrate();
      }
    });
  }

  #config = $derived.by(() => this.#getConfig());
  #splitScope = $derived<SplitScope>(this.#config.splitScope ?? 'all_group');
  totalMinor = $derived(this.#config.totalMinor);
  currency = $derived(this.#config.currency);

  #initialMemberIds = $derived(
    new Set((this.#config.initialSplits ?? []).map((s) => s.member_id)),
  );
  fullGroupMembers = $derived(
    this.#config.members.filter((m) => m.access_scope !== 'expense_only'),
  );
  visibleMembers = $derived(
    this.#config.members.filter(
      (m) => m.access_scope !== 'expense_only' || this.#initialMemberIds.has(m.id),
    ),
  );

  selectedSet = $derived(new Set(this.selectedIds));
  allSelected = $derived(
    this.fullGroupMembers.length > 0 &&
      this.selectedIds.length === this.fullGroupMembers.length &&
      this.fullGroupMembers.every((m) => this.selectedSet.has(m.id)),
  );
  showFutureToggle = $derived(
    !this.#config.hideBackfill && this.activeType === 'equal' && this.allSelected,
  );
  #effectiveScope = $derived<SplitScope>(
    this.activeType === 'equal' && this.allSelected && this.includeFutureMembers
      ? 'all_group'
      : 'selected_members',
  );

  equalShares = $derived(computeEqualShares(this.totalMinor, this.selectedIds));

  exactInputs = $derived(
    this.#config.composer && !this.#exactEdited
      ? distributeEvenExact(this.totalMinor, this.selectedIds, this.currency)
      : this.#storedExact,
  );

  exactParsed = $derived.by(() => {
    const map = new Map<string, number>();
    let hasInvalidInput = false;
    let sum = 0;
    for (const id of this.selectedIds) {
      const raw = this.exactInputs[id] ?? '';
      if (raw.trim() === '') {
        map.set(id, 0);
        continue;
      }
      const minor = parseToMinor(raw, this.currency);
      if (minor === null || minor < 0) {
        hasInvalidInput = true;
        map.set(id, 0);
      } else {
        map.set(id, minor);
        sum += minor;
      }
    }
    return { map, sum, remaining: this.totalMinor - sum, hasInvalidInput };
  });

  pctParsed = $derived.by(() => {
    const bpsMap = new Map<string, number>();
    let hasInvalidInput = false;
    let sumBps = 0;
    for (const id of this.selectedIds) {
      const bps = parsePercentToBps(this.pctInputs[id] ?? '');
      if (bps === null) {
        hasInvalidInput = true;
        bpsMap.set(id, 0);
      } else {
        bpsMap.set(id, bps);
        sumBps += bps;
      }
    }
    const sharePreview =
      sumBps === TOTAL_BPS && this.totalMinor > 0
        ? computeBpsShares(this.totalMinor, bpsMap)
        : computeProportionalBpsPreview(this.totalMinor, bpsMap);
    return { bpsMap, sumBps, remainingBps: TOTAL_BPS - sumBps, hasInvalidInput, sharePreview };
  });

  draft = $derived.by<SplitDraft>(() => {
    const sortedIds = sortIds(this.selectedIds);

    if (sortedIds.length === 0) {
      return {
        split_type: this.activeType,
        split_scope: 'selected_members',
        splits: [],
        isValid: false,
        selectedMemberIds: [],
      };
    }

    if (this.activeType === 'equal') {
      return {
        split_type: 'equal',
        split_scope: this.#effectiveScope,
        splits: sortedIds.map((id) => ({
          member_id: id,
          share_minor: this.equalShares.get(id) ?? 0,
        })),
        isValid: true,
        selectedMemberIds: sortedIds,
      };
    }

    if (this.activeType === 'exact') {
      const { map, sum, remaining, hasInvalidInput } = this.exactParsed;
      return {
        split_type: 'exact',
        split_scope: 'selected_members',
        splits: sortedIds.map((id) => {
          const minor = map.get(id) ?? 0;
          return { member_id: id, share_minor: minor, input_value_minor: minor };
        }),
        isValid: !hasInvalidInput && (this.totalMinor <= 0 ? sum === 0 : remaining === 0),
        selectedMemberIds: sortedIds,
      };
    }

    const { bpsMap, sumBps, hasInvalidInput, sharePreview } = this.pctParsed;
    return {
      split_type: 'percentage',
      split_scope: 'selected_members',
      splits: sortedIds.map((id) => ({
        member_id: id,
        share_minor: sharePreview.get(id) ?? 0,
        input_value_minor: bpsMap.get(id) ?? 0,
      })),
      isValid: !hasInvalidInput && sumBps === TOTAL_BPS,
      selectedMemberIds: sortedIds,
    };
  });

  switchType(nextType: DefaultSplitType): void {
    if (this.activeType === nextType) return;
    this.#touched = true;
    this.activeType = nextType;

    if (nextType === 'exact') {
      const hasAnyExact = this.selectedIds.some((id) => (this.exactInputs[id] ?? '').trim() !== '');
      if (!hasAnyExact && this.selectedIds.length > 0 && this.totalMinor > 0) {
        this.#fillExactEvenly();
      }
    } else if (nextType === 'percentage') {
      const hasAnyPct = this.selectedIds.some((id) => (this.pctInputs[id] ?? '').trim() !== '');
      if (!hasAnyPct && this.selectedIds.length > 0) {
        this.pctInputs = distributeEvenBps(this.selectedIds);
      }
    }
  }

  toggleMember(memberId: string): void {
    this.#touched = true;
    this.selectedIds = this.selectedSet.has(memberId)
      ? this.selectedIds.filter((id) => id !== memberId)
      : [...this.selectedIds, memberId];
  }

  selectAll(): void {
    this.#touched = true;
    this.selectedIds = this.fullGroupMembers.map((m) => m.id);
    if (this.activeType === 'percentage' && this.pctParsed.sumBps === 0) {
      this.pctInputs = distributeEvenBps(this.selectedIds);
    }
  }

  clearAll(): void {
    this.#touched = true;
    this.selectedIds = [];
  }

  toggleFutureMembers(): void {
    this.#touched = true;
    this.includeFutureMembers = !this.includeFutureMembers;
  }

  setExactInput(memberId: string, value: string): void {
    this.#touched = true;
    this.#storedExact = { ...this.exactInputs, [memberId]: value };
    this.#exactEdited = true;
  }

  setPctInput(memberId: string, value: string): void {
    this.#touched = true;
    this.pctInputs = { ...this.pctInputs, [memberId]: value };
  }

  splitRemainderExact(): void {
    if (this.selectedIds.length === 0 || this.totalMinor <= 0) return;
    const { map, remaining } = this.exactParsed;
    if (remaining === 0) return;
    this.#touched = true;

    if (remaining < 0) {
      // Over-allocated: redistribute total evenly across all selected
      this.#fillExactEvenly();
      return;
    }

    // If some selected members currently have 0 / blank, split among those first
    const zeroMembers = this.selectedIds.filter((id) => (map.get(id) ?? 0) === 0);
    const targets = zeroMembers.length > 0 ? zeroMembers : this.selectedIds;
    const addShares = computeEqualShares(remaining, targets);
    const next = { ...this.exactInputs };
    for (const id of targets) {
      next[id] = minorToInputString((map.get(id) ?? 0) + (addShares.get(id) ?? 0), this.currency);
    }
    this.#storedExact = next;
  }

  splitRemainderPct(): void {
    if (this.selectedIds.length === 0) return;
    const { bpsMap, remainingBps } = this.pctParsed;
    if (remainingBps === 0) return;
    this.#touched = true;

    if (remainingBps < 0) {
      this.pctInputs = distributeEvenBps(this.selectedIds);
      return;
    }

    // Same rule as Exact: whoever has nothing yet comes first, otherwise it's added on top of what was typed.
    const zeroMembers = this.selectedIds.filter((id) => (bpsMap.get(id) ?? 0) === 0);
    const targets = zeroMembers.length > 0 ? zeroMembers : this.selectedIds;
    const shares = computeEqualShares(remainingBps, targets);
    const next = { ...this.pctInputs };
    for (const id of targets) {
      next[id] = formatBpsToPercentString((bpsMap.get(id) ?? 0) + (shares.get(id) ?? 0));
    }
    this.pctInputs = next;
  }

  #fillExactEvenly(): void {
    this.#storedExact = {
      ...this.#storedExact,
      ...distributeEvenExact(this.totalMinor, this.selectedIds, this.currency),
    };
    this.#exactEdited = false;
  }

  #dropMissingMembers(): void {
    const visible = new Set(this.visibleMembers.map((m) => m.id));
    this.selectedIds = this.selectedIds.filter((id) => visible.has(id));
  }

  #hydrate(): void {
    const { splitType, initialSplits, totalMinor, currency } = this.#config;
    const defaultIds = this.fullGroupMembers.map((m) => m.id);
    this.#touched = false;
    this.activeType = splitType;
    this.includeFutureMembers = this.#splitScope === 'all_group';

    if (!initialSplits || initialSplits.length === 0) {
      this.selectedIds = defaultIds;
      this.#exactEdited = false;
      this.#storedExact =
        splitType === 'exact' ? distributeEvenExact(totalMinor, defaultIds, currency) : {};
      this.pctInputs = splitType === 'percentage' ? distributeEvenBps(defaultIds) : {};
      return;
    }

    const visible = new Set(this.visibleMembers.map((m) => m.id));
    const saved = initialSplits.filter((s) => visible.has(s.member_id));
    this.selectedIds = saved.length > 0 ? saved.map((s) => s.member_id) : defaultIds;
    this.#exactEdited = true;
    this.#storedExact =
      splitType === 'exact'
        ? Object.fromEntries(
            saved.map((s) => [
              s.member_id,
              minorToInputString(s.input_value_minor ?? s.share_minor ?? 0, currency),
            ]),
          )
        : {};
    this.pctInputs =
      splitType === 'percentage'
        ? Object.fromEntries(
            saved.map((s) => [s.member_id, formatBpsToPercentString(s.input_value_minor ?? 0)]),
          )
        : {};
  }
}
