<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
    amountPlaceholder,
  } from '../currency';
  import type {
    DefaultSplitType,
    ExpenseSplitInput,
    GroupMember,
    SplitScope,
  } from '../types';

  export interface SplitDraft {
    split_type: DefaultSplitType;
    split_scope: SplitScope;
    splits: ExpenseSplitInput[];
    isValid: boolean;
    selectedMemberIds: string[];
  }

  interface Props {
    members: GroupMember[];
    totalMinor: number;
    currency: string;
    splitType: DefaultSplitType;
    splitScope?: SplitScope;
    initialSplits?: ExpenseSplitInput[];
    resetKey?: string | number;
    mode?: 'popover' | 'inline' | 'anchored';
    anchorEl?: HTMLElement | null;
    align?: 'left' | 'right';
    compact?: boolean;
    disabled?: boolean;
    saving?: boolean;
    hideBackfill?: boolean;
    paidByMember?: Record<string, number>;
    headerHint?: string;
    ariaLabel?: string;
    onChange?: (draft: SplitDraft) => void;
    onConfirm?: (draft: SplitDraft) => void | Promise<void>;
    onCancel?: () => void;
    onSelectItemized?: () => void;
  }

  const TOTAL_BPS = 10000;
  const MAX_PCT_BPS = 1_000_000;
  const SPLIT_MODES: DefaultSplitType[] = ['equal', 'exact', 'percentage'];
  const MODE_BY_HOTKEY: Partial<Record<string, DefaultSplitType>> = {
    e: 'equal',
    x: 'exact',
    p: 'percentage',
    '%': 'percentage',
  };
  const MAX_MEMBER_HOTKEYS = 9;
  const SPLIT_HOTKEY = /^[exp%iacf1-9]$/i;

  let {
    members,
    totalMinor,
    currency,
    splitType,
    splitScope = 'all_group',
    initialSplits,
    resetKey,
    mode = 'popover',
    anchorEl = null,
    align = 'right',
    compact = false,
    disabled = false,
    saving = false,
    hideBackfill = false,
    paidByMember,
    headerHint,
    ariaLabel = 'Edit expense split',
    onChange,
    onConfirm,
    onCancel,
    onSelectItemized,
  }: Props = $props();

  let open = $state(false);
  let placedAbove = $state(false);
  let menuStyle = $state('');
  let triggerEl = $state<HTMLButtonElement | null>(null);
  let panelEl = $state<HTMLDivElement | null>(null);
  let tabsEl = $state<HTMLDivElement | null>(null);

  let activeType = $state<DefaultSplitType>('equal');
  let selectedIds = $state<string[]>([]);
  let includeFutureMembers = $state(true);
  let exactInputs = $state<Record<string, string>>({});
  let pctInputs = $state<Record<string, string>>({});

  let lastHydrationSignature = '';

  function formatBpsToPercentString(bps: number): string {
    const val = bps / 100;
    if (Number.isInteger(val)) return String(val);
    return val.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
  }

  function parsePercentToBps(raw: string): number | null {
    const cleaned = raw.trim().replace(/%/g, '').replace(/,/g, '');
    if (!cleaned) return 0;
    if (!/^\d*(\.\d*)?$/.test(cleaned)) return null;
    const num = Number(cleaned);
    if (!Number.isFinite(num) || num < 0) return null;
    const bps = Math.round(num * 100);
    if (!Number.isSafeInteger(bps) || bps > MAX_PCT_BPS) return null;
    return bps;
  }

  function computeEqualShares(total: number, ids: string[]): Map<string, number> {
    const result = new Map<string, number>();
    if (ids.length === 0) return result;
    const sorted = [...ids].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    if (total <= 0) {
      for (const id of sorted) result.set(id, 0);
      return result;
    }
    const n = sorted.length;
    const base = Math.floor(total / n);
    const rem = total % n;
    for (let i = 0; i < n; i++) {
      result.set(sorted[i], base + (i < rem ? 1 : 0));
    }
    return result;
  }

  function computeBpsShares(total: number, bpsByMember: Map<string, number>): Map<string, number> {
    const result = new Map<string, number>();
    const ids = [...bpsByMember.keys()].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    if (ids.length === 0) return result;
    if (!Number.isSafeInteger(total) || total <= 0) {
      for (const id of ids) result.set(id, 0);
      return result;
    }

    const totalBig = BigInt(total);
    const denom = BigInt(TOTAL_BPS);
    const items = ids.map((id) => {
      const rawBps = Math.trunc(bpsByMember.get(id) ?? 0);
      const safeBps = Number.isSafeInteger(rawBps) && rawBps > 0 ? rawBps : 0;
      const prod = totalBig * BigInt(safeBps);
      const floor = Number(prod / denom);
      const rem = prod % denom;
      return { id, floor, rem };
    });

    const distributed = items.reduce((acc, it) => acc + it.floor, 0);
    const leftover = Math.max(0, total - distributed);

    const order = [...items].sort((a, b) => {
      if (a.rem !== b.rem) return a.rem > b.rem ? -1 : 1;
      return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
    });

    const bonus = new Set<string>();
    for (let i = 0; i < Math.min(leftover, order.length); i++) {
      bonus.add(order[i].id);
    }

    for (const item of items) {
      result.set(item.id, item.floor + (bonus.has(item.id) ? 1 : 0));
    }
    return result;
  }

  function computeProportionalBpsPreview(
    total: number,
    bpsByMember: Map<string, number>,
  ): Map<string, number> {
    const result = new Map<string, number>();
    const validTotal = Number.isSafeInteger(total) && total > 0;
    for (const [id, bps] of bpsByMember.entries()) {
      if (!validTotal) {
        result.set(id, 0);
      } else {
        const rawBps = Math.trunc(bps);
        const safeBps = Number.isSafeInteger(rawBps) && rawBps > 0 ? rawBps : 0;
        // Exact integer half-up rounding via BigInt: Math.round((total * bps) / 10000)
        const roundedBig = (BigInt(total) * BigInt(safeBps) + 5000n) / BigInt(TOTAL_BPS);
        const rounded =
          roundedBig > BigInt(Number.MAX_SAFE_INTEGER)
            ? Number.MAX_SAFE_INTEGER
            : Number(roundedBig);
        result.set(id, rounded);
      }
    }
    return result;
  }

  function distributeEvenBps(ids: string[]): Record<string, string> {
    const next: Record<string, string> = {};
    if (ids.length === 0) return next;
    const sorted = [...ids].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    const base = Math.floor(TOTAL_BPS / sorted.length);
    const rem = TOTAL_BPS % sorted.length;
    for (let i = 0; i < sorted.length; i++) {
      next[sorted[i]] = formatBpsToPercentString(base + (i < rem ? 1 : 0));
    }
    return next;
  }

  function distributeEvenExact(total: number, ids: string[]): Record<string, string> {
    const next: Record<string, string> = {};
    const shares = computeEqualShares(total, ids);
    for (const id of ids) {
      const val = shares.get(id) ?? 0;
      next[id] = total > 0 ? minorToInputString(val, currency) : '';
    }
    return next;
  }

  let initialSplitMemberIds = $derived(
    new Set((initialSplits ?? []).map((s) => s.member_id)),
  );
  let fullGroupMembers = $derived(
    members.filter((m) => m.access_scope !== 'expense_only'),
  );
  let visibleMembers = $derived(
    members.filter(
      (m) => m.access_scope !== 'expense_only' || initialSplitMemberIds.has(m.id),
    ),
  );

  function hydrateFromProps(): void {
    const visibleIdList = visibleMembers.map((m) => m.id);
    const defaultMemberIdList = fullGroupMembers.map((m) => m.id);
    activeType = splitType;
    includeFutureMembers = splitScope === 'all_group';

    if (initialSplits && initialSplits.length > 0) {
      const validSet = new Set(visibleIdList);
      const initIds = initialSplits
        .map((s) => s.member_id)
        .filter((id) => validSet.has(id));
      selectedIds = initIds.length > 0 ? initIds : [...defaultMemberIdList];

      const nextExact: Record<string, string> = {};
      const nextPct: Record<string, string> = {};
      for (const sp of initialSplits) {
        if (!validSet.has(sp.member_id)) continue;
        if (splitType === 'exact') {
          const v = sp.input_value_minor ?? sp.share_minor ?? 0;
          nextExact[sp.member_id] = minorToInputString(v, currency);
        } else if (splitType === 'percentage') {
          const bps = sp.input_value_minor ?? 0;
          nextPct[sp.member_id] = formatBpsToPercentString(bps);
        }
      }
      exactInputs = nextExact;
      pctInputs = nextPct;
    } else {
      selectedIds = [...defaultMemberIdList];
      exactInputs =
        splitType === 'exact' ? distributeEvenExact(totalMinor, defaultMemberIdList) : {};
      pctInputs =
        splitType === 'percentage' ? distributeEvenBps(defaultMemberIdList) : {};
    }
  }

  // Re-hydrate when resetKey, members list, or initialSplits identity changes
  $effect(() => {
    const memberSig = visibleMembers
      .map((m) => `${m.id}:${m.access_scope ?? 'group'}`)
      .join(',');
    const initSig = initialSplits
      ? initialSplits
          .map((s) => `${s.member_id}:${s.share_minor ?? ''}:${s.input_value_minor ?? ''}`)
          .join('|')
      : '';
    const sig = `${resetKey ?? ''}::${splitType}::${splitScope}::${memberSig}::${initSig}`;
    if (sig !== lastHydrationSignature) {
      lastHydrationSignature = sig;
      hydrateFromProps();
    }
  });

  let selectedSet = $derived(new Set(selectedIds));
  let allSelected = $derived(
    fullGroupMembers.length > 0 &&
      selectedIds.length === fullGroupMembers.length &&
      fullGroupMembers.every((m) => selectedSet.has(m.id)),
  );
  let showFutureToggle = $derived(!hideBackfill && activeType === 'equal' && allSelected);
  let effectiveScope = $derived<SplitScope>(
    activeType === 'equal' && allSelected && includeFutureMembers
      ? 'all_group'
      : 'selected_members',
  );

  // Equal shares preview
  let equalShares = $derived(computeEqualShares(totalMinor, selectedIds));

  // Exact parsing and math
  let exactParsed = $derived.by(() => {
    const map = new Map<string, number>();
    let hasInvalidInput = false;
    let sum = 0;
    for (const id of selectedIds) {
      const raw = exactInputs[id] ?? '';
      if (raw.trim() === '') {
        map.set(id, 0);
        continue;
      }
      const minor = parseToMinor(raw, currency);
      if (minor === null || minor < 0) {
        hasInvalidInput = true;
        map.set(id, 0);
      } else {
        map.set(id, minor);
        sum += minor;
      }
    }
    const remaining = totalMinor - sum;
    return { map, sum, remaining, hasInvalidInput };
  });

  // Percentage parsing and math
  let pctParsed = $derived.by(() => {
    const bpsMap = new Map<string, number>();
    let hasInvalidInput = false;
    let sumBps = 0;
    for (const id of selectedIds) {
      const raw = pctInputs[id] ?? '';
      const bps = parsePercentToBps(raw);
      if (bps === null) {
        hasInvalidInput = true;
        bpsMap.set(id, 0);
      } else {
        bpsMap.set(id, bps);
        sumBps += bps;
      }
    }
    const remainingBps = TOTAL_BPS - sumBps;
    const sharePreview =
      sumBps === TOTAL_BPS && totalMinor > 0
        ? computeBpsShares(totalMinor, bpsMap)
        : computeProportionalBpsPreview(totalMinor, bpsMap);
    return { bpsMap, sumBps, remainingBps, hasInvalidInput, sharePreview };
  });

  // Build current draft
  let currentDraft = $derived.by<SplitDraft>(() => {
    const sortedIds = [...selectedIds].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));

    if (sortedIds.length === 0) {
      return {
        split_type: activeType,
        split_scope: 'selected_members',
        splits: [],
        isValid: false,
        selectedMemberIds: [],
      };
    }

    if (activeType === 'equal') {
      const splits: ExpenseSplitInput[] = sortedIds.map((id) => ({
        member_id: id,
        share_minor: equalShares.get(id) ?? 0,
      }));
      return {
        split_type: 'equal',
        split_scope: effectiveScope,
        splits,
        isValid: true,
        selectedMemberIds: sortedIds,
      };
    }

    if (activeType === 'exact') {
      const splits: ExpenseSplitInput[] = sortedIds.map((id) => {
        const minor = exactParsed.map.get(id) ?? 0;
        return {
          member_id: id,
          share_minor: minor,
          input_value_minor: minor,
        };
      });
      const isValid =
        !exactParsed.hasInvalidInput &&
        (totalMinor <= 0 ? exactParsed.sum === 0 : exactParsed.remaining === 0);
      return {
        split_type: 'exact',
        split_scope: 'selected_members',
        splits,
        isValid,
        selectedMemberIds: sortedIds,
      };
    }

    // percentage
    const splits: ExpenseSplitInput[] = sortedIds.map((id) => {
      const bps = pctParsed.bpsMap.get(id) ?? 0;
      return {
        member_id: id,
        share_minor: pctParsed.sharePreview.get(id) ?? 0,
        input_value_minor: bps,
      };
    });
    const isValid = !pctParsed.hasInvalidInput && pctParsed.sumBps === TOTAL_BPS;
    return {
      split_type: 'percentage',
      split_scope: 'selected_members',
      splits,
      isValid,
      selectedMemberIds: sortedIds,
    };
  });

  // Emit draft whenever it actually changes
  let lastEmittedSig = '';
  $effect(() => {
    const d = currentDraft;
    const sig = `${d.split_type}:${d.split_scope}:${d.isValid}:${d.splits
      .map((s) => `${s.member_id}=${s.share_minor ?? ''}/${s.input_value_minor ?? ''}`)
      .join(',')}`;
    if (sig !== lastEmittedSig) {
      lastEmittedSig = sig;
      onChange?.(d);
    }
  });

  function switchType(nextType: DefaultSplitType): void {
    if (activeType === nextType) return;
    activeType = nextType;

    if (nextType === 'exact') {
      const hasAnyExact = selectedIds.some((id) => (exactInputs[id] ?? '').trim() !== '');
      if (!hasAnyExact && selectedIds.length > 0 && totalMinor > 0) {
        exactInputs = distributeEvenExact(totalMinor, selectedIds);
      }
    } else if (nextType === 'percentage') {
      const hasAnyPct = selectedIds.some((id) => (pctInputs[id] ?? '').trim() !== '');
      if (!hasAnyPct && selectedIds.length > 0) {
        pctInputs = distributeEvenBps(selectedIds);
      }
    }
  }

  function toggleMember(memberId: string): void {
    if (selectedSet.has(memberId)) {
      selectedIds = selectedIds.filter((id) => id !== memberId);
    } else {
      selectedIds = [...selectedIds, memberId];
    }
  }

  function selectAll(): void {
    selectedIds = fullGroupMembers.map((m) => m.id);
    if (activeType === 'percentage' && pctParsed.sumBps === 0) {
      pctInputs = distributeEvenBps(selectedIds);
    }
  }

  function clearAll(): void {
    selectedIds = [];
  }

  function splitRemainderExact(): void {
    if (selectedIds.length === 0 || totalMinor <= 0) return;
    const remaining = exactParsed.remaining;
    if (remaining === 0) return;

    // If remaining > 0 and some selected members currently have 0 / blank, split among those first
    const zeroMembers =
      remaining > 0
        ? selectedIds.filter((id) => (exactParsed.map.get(id) ?? 0) === 0)
        : [];
    const targets = zeroMembers.length > 0 ? zeroMembers : [...selectedIds];
    const sortedTargets = [...targets].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));

    const next = { ...exactInputs };
    if (remaining > 0) {
      const addShares = computeEqualShares(remaining, sortedTargets);
      for (const id of sortedTargets) {
        const cur = exactParsed.map.get(id) ?? 0;
        const added = addShares.get(id) ?? 0;
        next[id] = minorToInputString(cur + added, currency);
      }
    } else {
      // Over-allocated: redistribute total evenly across all selected
      Object.assign(next, distributeEvenExact(totalMinor, selectedIds));
    }
    exactInputs = next;
  }

  function splitRemainderPct(): void {
    if (selectedIds.length === 0) return;
    const remBps = pctParsed.remainingBps;
    if (remBps === 0) return;

    const zeroMembers =
      remBps > 0
        ? selectedIds.filter((id) => (pctParsed.bpsMap.get(id) ?? 0) === 0)
        : [];

    if (remBps > 0 && zeroMembers.length > 0) {
      const sorted = [...zeroMembers].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
      const base = Math.floor(remBps / sorted.length);
      const rem = remBps % sorted.length;
      const next = { ...pctInputs };
      for (let i = 0; i < sorted.length; i++) {
        next[sorted[i]] = formatBpsToPercentString(base + (i < rem ? 1 : 0));
      }
      pctInputs = next;
      return;
    }

    pctInputs = distributeEvenBps(selectedIds);
  }

  // Trigger summary label
  let triggerSummary = $derived.by(() => {
    const count = selectedIds.length;
    if (activeType === 'equal') {
      if (allSelected && fullGroupMembers.length > 0 && includeFutureMembers) {
        return `Equal · All (${count})`;
      }
      return `Equal · ${count}`;
    }
    if (activeType === 'exact') return `Exact · ${count}`;
    return `% · ${count}`;
  });

  // Popover portal & positioning
  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) node.parentNode.removeChild(node);
    };
  }

  function updatePosition(): void {
    const referenceEl = mode === 'anchored' ? anchorEl : triggerEl;
    if (!referenceEl || (mode === 'popover' && !open)) return;
    const rect = referenceEl.getBoundingClientRect();
    const margin = 10;
    const gap = 5;
    const width = Math.min(340, window.innerWidth - margin * 2);
    const estimatedHeight = panelEl?.offsetHeight ?? 360;

    const spaceBelow = window.innerHeight - rect.bottom - margin - gap;
    const spaceAbove = rect.top - margin - gap;
    const shouldFlip = spaceBelow < estimatedHeight && spaceAbove > spaceBelow;
    placedAbove = shouldFlip;

    const maxHeight = Math.max(220, Math.min(440, shouldFlip ? spaceAbove : spaceBelow));
    let left = align === 'right' ? rect.right - width : rect.left;
    left = Math.max(margin, Math.min(left, window.innerWidth - width - margin));

    if (shouldFlip) {
      const bottom = window.innerHeight - rect.top + gap;
      menuStyle = `left:${Math.round(left)}px;bottom:${Math.round(bottom)}px;width:${Math.round(width)}px;max-height:${Math.round(maxHeight)}px;`;
    } else {
      const top = rect.bottom + gap;
      menuStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;width:${Math.round(width)}px;max-height:${Math.round(maxHeight)}px;`;
    }
  }

  function focusFirstInteractive(): void {
    if (!panelEl) return;
    const activeTab = panelEl.querySelector<HTMLButtonElement>(
      '[role="tab"][aria-selected="true"]:not(:disabled)',
    );
    if (activeTab) {
      activeTab.focus({ preventScroll: true });
      return;
    }
    const fallback = panelEl.querySelector<HTMLElement>(
      'button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex="-1"])',
    );
    (fallback ?? panelEl).focus({ preventScroll: true });
  }

  function closePopover(returnFocus = true): void {
    open = false;
    if (returnFocus) {
      triggerEl?.focus({ preventScroll: true });
    }
  }

  function cancelAnchored(returnFocus = true): void {
    if (saving) return;
    const returnTarget = anchorEl;
    onCancel?.();
    if (returnFocus && returnTarget?.isConnected) {
      returnTarget.focus({ preventScroll: true });
    }
  }

  type SplitTabKey = DefaultSplitType | 'itemized';

  function handleSelectItemized(): void {
    if (!onSelectItemized) return;
    open = false;
    onSelectItemized();
  }

  function handleTabKeydown(e: KeyboardEvent, current: SplitTabKey): void {
    if (e.isComposing) return;
    const modes: readonly SplitTabKey[] = onSelectItemized
      ? ['equal', 'exact', 'percentage', 'itemized']
      : SPLIT_MODES;
    let next: SplitTabKey | null = null;
    const idx = modes.indexOf(current);
    if (e.key === 'ArrowRight') {
      next = modes[(idx + 1) % modes.length];
    } else if (e.key === 'ArrowLeft') {
      next = modes[(idx - 1 + modes.length) % modes.length];
    } else if (e.key === 'Home') {
      next = modes[0];
    } else if (e.key === 'End') {
      next = modes[modes.length - 1];
    }
    if (!next) return;
    e.preventDefault();
    e.stopPropagation();
    if (next === 'itemized') {
      tabsEl
        ?.querySelector<HTMLButtonElement>('[data-split-tab="itemized"]')
        ?.focus({ preventScroll: true });
      return;
    }
    switchType(next);
    void tick().then(focusActiveTab);
  }

  function focusActiveTab(): void {
    tabsEl
      ?.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]')
      ?.focus({ preventScroll: true });
  }

  function getHotkeyAction(key: string): (() => void) | null {
    const k = key.toLowerCase();
    const nextMode = MODE_BY_HOTKEY[k];
    if (nextMode) {
      return () => {
        switchType(nextMode);
        void tick().then(focusActiveTab);
      };
    }
    if (k === 'i' && onSelectItemized) return handleSelectItemized;
    if (k === 'a') return selectAll;
    if (k === 'c') return clearAll;
    if (k === 'f' && showFutureToggle) {
      return () => {
        includeFutureMembers = !includeFutureMembers;
      };
    }
    if (/^[1-9]$/.test(k)) {
      const index = Number(k) - 1;
      const member = visibleMembers[index];
      if (!member) return null;
      return () => {
        toggleMember(member.id);
        // Long groups scroll: never toggle someone the user cannot see
        panelEl?.querySelectorAll('.sp-member-row')[index]?.scrollIntoView({ block: 'nearest' });
      };
    }
    return null;
  }

  // Capture phase, so a handled key never also reaches the table/global hotkeys
  function handleHotkey(e: KeyboardEvent): void {
    if (mode === 'popover' && !open) return;
    if (e.isComposing || e.metaKey || e.ctrlKey || e.altKey) return;
    const target = e.target;
    if (target instanceof HTMLInputElement && target.type !== 'checkbox') return;
    const insideEditor = target instanceof Node && Boolean(panelEl?.contains(target));
    if (!insideEditor && (mode === 'inline' || target !== document.body)) return;

    // Swallow every split key, even one with nothing to act on, so it never triggers a global hotkey
    if (!SPLIT_HOTKEY.test(e.key)) return;
    e.preventDefault();
    e.stopPropagation();
    const action = getHotkeyAction(e.key);
    if (!action || e.repeat || disabled || saving) return;
    action();
    // The key may have removed the focused control (e.g. the future-members toggle)
    void tick().then(() => {
      if (document.activeElement === document.body) focusActiveTab();
    });
  }

  async function toggleOpen(): Promise<void> {
    if (disabled) return;
    if (open) {
      closePopover(true);
      return;
    }
    open = true;
    await tick();
    updatePosition();
    focusFirstInteractive();
  }

  $effect(() => {
    const isFloatingOpen = (mode === 'popover' && open) || mode === 'anchored';
    const referenceEl = mode === 'anchored' ? anchorEl : triggerEl;
    if (!isFloatingOpen) return;

    if (mode === 'anchored') {
      if (referenceEl) {
        updatePosition();
      }
      void tick().then(() => {
        updatePosition();
        focusFirstInteractive();
      });
    }

    const handlePointerDown = (e: PointerEvent) => {
      if (mode === 'anchored' && saving) return;
      const target = e.target as Node | null;
      if (!target) return;
      if (referenceEl?.contains(target) || panelEl?.contains(target)) return;
      if (mode === 'anchored') {
        onCancel?.();
      } else {
        open = false;
      }
    };

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      if (e.key === 'Escape') {
        // A save in flight may be waiting on a confirmation dialog, which owns Escape
        if (mode === 'anchored' && saving) return;
        e.preventDefault();
        e.stopPropagation();
        if (mode === 'anchored') {
          cancelAnchored(true);
        } else {
          closePopover(true);
        }
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
        if (!panelEl?.contains(e.target as Node | null) && e.target !== panelEl) {
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        if (!currentDraft.isValid || saving) return;
        if (mode === 'anchored') {
          void onConfirm?.(currentDraft);
        } else {
          void onConfirm?.(currentDraft);
          closePopover(true);
        }
      }
    };

    const handleReposition = () => updatePosition();

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeydown, true);
    window.addEventListener('resize', handleReposition, { passive: true });
    window.addEventListener('scroll', handleReposition, { capture: true, passive: true });

    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeydown, true);
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
    };
  });

  let currencyInfo = $derived(getCurrencyInfo(currency));
  let currencySymbol = $derived(currencyInfo.symbol.trim());
  let exactPlaceholder = $derived(amountPlaceholder(currencyInfo.code));

  let exactStatusClass = $derived(
    exactParsed.hasInvalidInput
      ? 'status-err'
      : exactParsed.remaining === 0
        ? 'status-ok'
        : exactParsed.remaining > 0
          ? 'status-warn'
          : 'status-err',
  );

  let pctStatusClass = $derived(
    pctParsed.hasInvalidInput
      ? 'status-err'
      : pctParsed.remainingBps === 0
        ? 'status-ok'
        : pctParsed.remainingBps > 0
          ? 'status-warn'
          : 'status-err',
  );

  let memberRows = $derived(
    visibleMembers.map((member) => ({
      member,
      checked: selectedSet.has(member.id),
      paidMinor: paidByMember?.[member.id] ?? 0,
    })),
  );

  function handleInputEnter(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey && currentDraft.isValid && !saving) {
      if (mode === 'anchored') {
        e.preventDefault();
        e.stopPropagation();
        void onConfirm?.(currentDraft);
      } else if (mode === 'popover') {
        e.preventDefault();
        e.stopPropagation();
        void onConfirm?.(currentDraft);
        closePopover(true);
      }
    }
  }

  function handleCheckboxKeydown(e: KeyboardEvent, onToggle: () => void): void {
    if (e.isComposing) return;
    if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey) {
      e.preventDefault();
      e.stopPropagation();
      onToggle();
    }
  }
</script>

<svelte:window onkeydowncapture={handleHotkey} />

{#snippet hint(key: string)}
  <kbd class="sp-kbd" aria-hidden="true">{key}</kbd>
{/snippet}

{#snippet editorBody()}
  <div class="sp-editor">
    {#if headerHint}
      <div class="sp-header-hint">
        <Icon name="info" size={12} />
        <span>{headerHint}</span>
      </div>
    {/if}

    <!-- Segmented Split Mode Tabs -->
    <div
      bind:this={tabsEl}
      class="sp-tabs {onSelectItemized ? 'has-itemized' : ''}"
      role="tablist"
      aria-label="Split mode"
    >
      <button
        type="button"
        role="tab"
        data-split-tab="equal"
        aria-selected={activeType === 'equal'}
        tabindex={activeType === 'equal' ? 0 : -1}
        class="sp-tab {activeType === 'equal' ? 'active' : ''}"
        onclick={() => switchType('equal')}
        onkeydown={(e) => handleTabKeydown(e, 'equal')}
        aria-keyshortcuts="E"
      >
        Equal{@render hint('E')}
      </button>
      <button
        type="button"
        role="tab"
        data-split-tab="exact"
        aria-selected={activeType === 'exact'}
        tabindex={activeType === 'exact' ? 0 : -1}
        class="sp-tab {activeType === 'exact' ? 'active' : ''}"
        onclick={() => switchType('exact')}
        onkeydown={(e) => handleTabKeydown(e, 'exact')}
        aria-keyshortcuts="X"
      >
        Exact{@render hint('X')}
      </button>
      <button
        type="button"
        role="tab"
        data-split-tab="percentage"
        aria-selected={activeType === 'percentage'}
        tabindex={activeType === 'percentage' ? 0 : -1}
        class="sp-tab {activeType === 'percentage' ? 'active' : ''}"
        onclick={() => switchType('percentage')}
        onkeydown={(e) => handleTabKeydown(e, 'percentage')}
        aria-keyshortcuts="P"
      >
        %{@render hint('P')}
      </button>
      {#if onSelectItemized}
        <button
          type="button"
          role="tab"
          data-split-tab="itemized"
          aria-selected="false"
          tabindex={-1}
          class="sp-tab sp-tab-itemized"
          onclick={handleSelectItemized}
          onkeydown={(e) => handleTabKeydown(e, 'itemized')}
          aria-keyshortcuts="I"
        >
          Itemized{@render hint('I')}
        </button>
      {/if}
    </div>

    <!-- Selection Header + All-Group Badge -->
    <div class="sp-subbar">
      <div class="sp-select-actions">
        <button type="button" class="sp-link-btn" onclick={selectAll} aria-keyshortcuts="A">
          Select all{@render hint('A')}
        </button>
        <span class="sp-sep" aria-hidden="true">·</span>
        <button type="button" class="sp-link-btn" onclick={clearAll} aria-keyshortcuts="C">
          Clear{@render hint('C')}
        </button>
      </div>
      {#if showFutureToggle && includeFutureMembers}
        <span class="sp-backfill-badge" title="New members who join later can optionally be added to this expense">
          <span class="sp-dot"></span>
          All group
        </span>
      {:else}
        <span class="sp-count-hint">
          {selectedIds.length} of {visibleMembers.length}
        </span>
      {/if}
    </div>

    <!-- Member Checklist -->
    <div class="sp-members">
      {#if visibleMembers.length === 0}
        <div class="sp-empty">No members in this group yet.</div>
      {:else}
        {#each memberRows as row, i (row.member.id)}
          <div class="sp-member-row {row.checked ? 'checked' : 'unchecked'}">
            <label class="sp-member-check">
              <input
                type="checkbox"
                checked={row.checked}
                onchange={() => toggleMember(row.member.id)}
                onkeydown={(e) => handleCheckboxKeydown(e, () => toggleMember(row.member.id))}
                aria-keyshortcuts={i < MAX_MEMBER_HOTKEYS ? String(i + 1) : undefined}
              />
              <span class="sp-member-name" title={row.member.display_name}>
                {row.member.display_name}
              </span>
              {#if i < MAX_MEMBER_HOTKEYS}
                {@render hint(String(i + 1))}
              {/if}
              {#if row.paidMinor > 0}
                <span class="sp-paid-hint mono-num" title="Already paid for this expense">
                  {formatMinor(row.paidMinor, currency)} paid
                </span>
              {/if}
            </label>

            <div class="sp-member-value">
              {#if activeType === 'equal'}
                <span class="sp-share-preview mono-num">
                  {#if row.checked && totalMinor > 0}
                    {formatMinor(equalShares.get(row.member.id) ?? 0, currency)}
                  {:else if row.checked}
                    —
                  {:else}
                    {formatMinor(0, currency)}
                  {/if}
                </span>
              {:else if activeType === 'exact'}
                <div class="sp-num-box {row.checked ? '' : 'muted'}">
                  <span class="sp-unit">{currencySymbol}</span>
                  <input
                    type="text"
                    inputmode={currencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                    class="sp-num-input mono-num"
                    placeholder={exactPlaceholder}
                    disabled={!row.checked}
                    aria-label="Exact share for {row.member.display_name}"
                    value={row.checked ? (exactInputs[row.member.id] ?? '') : ''}
                    oninput={(e) => {
                      exactInputs = {
                        ...exactInputs,
                        [row.member.id]: e.currentTarget.value,
                      };
                    }}
                    onkeydown={handleInputEnter}
                  />
                </div>
              {:else}
                <div class="sp-pct-wrap">
                  {#if row.checked && totalMinor > 0}
                    <span class="sp-pct-preview mono-num">
                      {formatMinor(pctParsed.sharePreview.get(row.member.id) ?? 0, currency)}
                    </span>
                  {/if}
                  <div class="sp-num-box sp-pct-box {row.checked ? '' : 'muted'}">
                    <input
                      type="text"
                      inputmode="decimal"
                      class="sp-num-input mono-num"
                      placeholder="0"
                      disabled={!row.checked}
                      aria-label="Percentage share for {row.member.display_name}"
                      value={row.checked ? (pctInputs[row.member.id] ?? '') : ''}
                      oninput={(e) => {
                        pctInputs = {
                          ...pctInputs,
                          [row.member.id]: e.currentTarget.value,
                        };
                      }}
                      onkeydown={handleInputEnter}
                    />
                    <span class="sp-unit">%</span>
                  </div>
                </div>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>

    {#if showFutureToggle}
      <label class="sp-backfill-toggle {includeFutureMembers ? 'active' : ''}">
        <input
          type="checkbox"
          bind:checked={includeFutureMembers}
          onkeydown={(e) =>
            handleCheckboxKeydown(e, () => {
              includeFutureMembers = !includeFutureMembers;
            })}
          aria-keyshortcuts="F"
        />
        <span>Include future members who join with backfill</span>
        {@render hint('F')}
      </label>
    {/if}

    <!-- Live Validation / Remaining Footer Bar -->
    {#if selectedIds.length === 0}
      <div class="sp-status status-err">
        <Icon name="alert-circle" size={13} />
        <span>Select at least one person</span>
      </div>
    {:else if activeType === 'exact'}
      <div class="sp-status {exactStatusClass}">
        <span class="sp-status-text mono-num">
          {#if exactParsed.hasInvalidInput}
            Invalid amount
          {:else if exactParsed.remaining === 0}
            {formatMinor(0, currency)} remaining
          {:else if exactParsed.remaining > 0}
            {formatMinor(exactParsed.remaining, currency)} remaining
          {:else}
            {formatMinor(Math.abs(exactParsed.remaining), currency)} over
          {/if}
        </span>
        {#if exactParsed.remaining !== 0 && totalMinor > 0}
          <button type="button" class="sp-helper-btn" onclick={splitRemainderExact}>
            Split remainder
          </button>
        {/if}
      </div>
    {:else if activeType === 'percentage'}
      <div class="sp-status {pctStatusClass}">
        <span class="sp-status-text mono-num">
          {#if pctParsed.hasInvalidInput}
            Invalid percentage
          {:else if pctParsed.remainingBps === 0}
            100% allocated
          {:else if pctParsed.remainingBps > 0}
            {formatBpsToPercentString(pctParsed.sumBps)}% allocated ({formatBpsToPercentString(pctParsed.remainingBps)}% left)
          {:else}
            {formatBpsToPercentString(pctParsed.sumBps)}% allocated ({formatBpsToPercentString(Math.abs(pctParsed.remainingBps))}% over)
          {/if}
        </span>
        {#if pctParsed.remainingBps !== 0}
          <button type="button" class="sp-helper-btn" onclick={splitRemainderPct}>
            {pctParsed.remainingBps > 0 ? 'Split remainder' : 'Distribute evenly'}
          </button>
        {/if}
      </div>
    {/if}
  </div>
{/snippet}

{#if mode === 'inline'}
  <div bind:this={panelEl} class="sp-inline-card" role="group" tabindex="-1" aria-label={ariaLabel}>
    {@render editorBody()}
  </div>
{:else if mode === 'anchored'}
  <div
    {@attach portal}
    bind:this={panelEl}
    class="sp-popover {placedAbove ? 'above' : 'below'} {saving ? 'is-saving' : ''}"
    style={menuStyle}
    role="dialog"
    tabindex="-1"
    aria-label={ariaLabel}
  >
    {@render editorBody()}
    <div class="sp-popover-footer sp-anchored-footer">
      <button
        type="button"
        class="btn btn-sm"
        disabled={saving}
        onclick={() => cancelAnchored(true)}
      >
        Cancel
      </button>
      <button
        type="button"
        class="btn btn-sm btn-primary"
        disabled={!currentDraft.isValid || saving}
        onclick={() => void onConfirm?.(currentDraft)}
      >
        {saving ? 'Saving...' : 'Save split'}
      </button>
    </div>
  </div>
{:else}
  <button
    bind:this={triggerEl}
    type="button"
    class="sp-trigger {compact ? 'compact' : ''} {open ? 'open' : ''} {!currentDraft.isValid ? 'invalid' : ''}"
    {disabled}
    aria-haspopup="dialog"
    aria-expanded={open}
    aria-label={ariaLabel}
    onclick={toggleOpen}
  >
    <Icon name="split" size={12} strokeWidth={1.85} />
    <span class="sp-trigger-label">{triggerSummary}</span>
    {#if !currentDraft.isValid}
      <span class="sp-invalid-dot" aria-label="Split incomplete"></span>
    {/if}
    <Icon name="chevron-down" size={12} strokeWidth={1.85} />
  </button>

  {#if open}
    <div
      {@attach portal}
      bind:this={panelEl}
      class="sp-popover {placedAbove ? 'above' : 'below'}"
      style={menuStyle}
      role="dialog"
      tabindex="-1"
      aria-label={ariaLabel}
    >
      {@render editorBody()}
      <div class="sp-popover-footer">
        <button
          type="button"
          class="btn btn-sm btn-primary"
          onclick={() => closePopover(true)}
        >
          Done
        </button>
      </div>
    </div>
  {/if}
{/if}

<style>
  .sp-trigger {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 30px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .sp-trigger.compact {
    height: 26px;
    padding: 0 8px;
    background: var(--bg-subtle);
    border-color: transparent;
  }

  .sp-trigger:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .sp-trigger.open {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }

  .sp-trigger.invalid {
    border-color: var(--warn-border);
    background: var(--warn-bg);
    color: var(--warn-ink);
  }

  .sp-invalid-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--warn-ink);
  }

  .sp-inline-card {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    padding: 10px;
    outline: none;
  }

  :global(.sp-popover) {
    position: fixed;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    padding: 10px;
    box-shadow: var(--shadow-popover);
    overflow-y: auto;
    outline: none;
    animation: spPopIn 115ms cubic-bezier(0.16, 1, 0.3, 1);
  }

  /* Let a save confirmation dialog cover the editor */
  :global(.sp-popover.is-saving) {
    z-index: calc(var(--z-modal) - 1);
  }

  @keyframes spPopIn {
    from {
      opacity: 0;
      transform: translateY(-2px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.sp-popover-footer) {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    margin-top: 10px;
    padding-top: 8px;
    border-top: 1px solid var(--border-subtle);
  }

  :global(.sp-paid-hint) {
    font-size: 10px;
    color: var(--pos-ink);
    background: var(--pos-bg);
    padding: 1px 5px;
    border-radius: var(--radius-full);
    white-space: nowrap;
    flex-shrink: 0;
  }

  :global(.sp-editor) {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  :global(.sp-header-hint) {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-selected);
    border: 1px solid var(--border-selected);
    color: var(--ink-primary);
    font-size: 11.5px;
    line-height: 1.35;
  }

  :global(.sp-tabs) {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    padding: 2px;
    background: var(--bg-subtle);
    border-radius: var(--radius-sm);
    gap: 2px;
  }

  :global(.sp-tabs.has-itemized) {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }

  :global(.sp-tab) {
    height: 25px;
    padding: 0 6px;
    border-radius: 5px;
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    color: var(--ink-secondary);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  :global(.sp-tabs.has-itemized .sp-tab) {
    padding: 0 4px;
    font-size: 11.5px;
  }

  :global(.sp-tab:hover) {
    color: var(--ink-primary);
  }

  :global(.sp-tab.active) {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  :global(.sp-tab:focus-visible) {
    outline: none;
    box-shadow:
      0 0 0 2px var(--focus-ring),
      var(--shadow-xs);
  }

  /* Hotkey hints: same keycap look as .et-kbd in ExpenseTable */
  :global(.sp-kbd) {
    min-width: 0;
    width: 14px;
    height: 14px;
    padding: 0;
    margin-left: 4px;
    font-size: 9px;
    line-height: 1;
    color: var(--ink-muted);
    border: none;
    border-radius: 3px;
    box-shadow: inset 0 0 0 1px var(--border-hairline);
    flex-shrink: 0;
    vertical-align: 1px;
    pointer-events: none;
    user-select: none;
    transition: opacity var(--dur-fast) ease;
  }

  :global(label .sp-kbd) {
    margin-left: 0;
  }

  /* Hotkeys are off while typing an amount, or when focus is outside an inline editor */
  :global(.sp-editor:has(.sp-num-input:focus) .sp-kbd),
  :global(.sp-inline-card:not(:focus-within) .sp-kbd) {
    opacity: 0.35;
  }

  @media (hover: none), (pointer: coarse) {
    :global(.sp-kbd) {
      display: none;
    }
  }

  :global(.sp-subbar) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 20px;
  }

  :global(.sp-select-actions) {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
  }

  :global(.sp-link-btn) {
    font-size: 11.5px;
    color: var(--ink-secondary);
    font-weight: 500;
  }

  :global(.sp-link-btn:hover) {
    color: var(--ink-primary);
    text-decoration: underline;
  }

  :global(.sp-sep) {
    color: var(--ink-muted);
  }

  :global(.sp-backfill-badge) {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 10.5px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    padding: 2px 6px;
    border-radius: var(--radius-full);
    white-space: nowrap;
  }

  :global(.sp-dot) {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: var(--pos-ink);
  }

  :global(.sp-count-hint) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.sp-members) {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 220px;
    overflow-y: auto;
  }

  :global(.sp-empty) {
    padding: 12px 6px;
    text-align: center;
    font-size: 12px;
    color: var(--ink-muted);
  }

  :global(.sp-member-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 5px 6px;
    border-radius: var(--radius-sm);
    transition: background var(--dur-fast) ease;
  }

  :global(.sp-member-row:hover) {
    background: var(--bg-sidebar);
  }

  :global(.sp-member-row.unchecked .sp-member-name) {
    color: var(--ink-muted);
  }

  :global(.sp-member-check) {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1;
    cursor: pointer;
  }

  :global(.sp-member-check input[type='checkbox']) {
    width: 14px;
    height: 14px;
    accent-color: var(--action-primary);
    cursor: pointer;
    flex-shrink: 0;
  }

  :global(.sp-member-name) {
    font-size: 12.5px;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.sp-member-value) {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
  }

  :global(.sp-share-preview) {
    font-size: 12px;
    color: var(--ink-secondary);
  }

  :global(.sp-member-row.unchecked .sp-share-preview) {
    color: var(--ink-muted);
  }

  :global(.sp-pct-wrap) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  :global(.sp-pct-preview) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.sp-num-box) {
    display: inline-flex;
    align-items: center;
    height: 26px;
    padding: 0 6px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-xs);
    background: var(--bg-canvas);
    gap: 3px;
    width: 88px;
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  :global(.sp-num-box.sp-pct-box) {
    width: 66px;
  }

  :global(.sp-num-box.muted) {
    background: var(--bg-subtle);
    border-color: transparent;
    opacity: 0.55;
  }

  :global(.sp-num-box:focus-within) {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  :global(.sp-unit) {
    font-size: 11px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  :global(.sp-num-input) {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 12px;
    color: var(--ink-primary);
  }

  :global(.sp-backfill-toggle) {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    font-size: 11.5px;
    line-height: 1.3;
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  :global(.sp-backfill-toggle.active) {
    background: var(--pos-bg);
    border-color: var(--pos-border);
    color: var(--pos-ink);
  }

  :global(.sp-backfill-toggle input[type='checkbox']) {
    width: 13px;
    height: 13px;
    accent-color: var(--action-primary);
    cursor: pointer;
    flex-shrink: 0;
  }

  :global(.sp-status) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    font-size: 11.5px;
    font-weight: 500;
    border: 1px solid transparent;
  }

  :global(.sp-status.status-ok) {
    background: var(--pos-bg);
    color: var(--pos-ink);
    border-color: var(--pos-border);
  }

  :global(.sp-status.status-warn) {
    background: var(--warn-bg);
    color: var(--warn-ink);
    border-color: var(--warn-border);
  }

  :global(.sp-status.status-err) {
    background: var(--neg-bg);
    color: var(--neg-ink);
    border-color: var(--neg-border);
  }

  :global(.sp-status-text) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.sp-helper-btn) {
    font-size: 11px;
    font-weight: 600;
    padding: 2px 6px;
    border-radius: var(--radius-xs);
    background: rgba(255, 255, 255, 0.75);
    border: 1px solid currentColor;
    color: inherit;
    white-space: nowrap;
    flex-shrink: 0;
  }

  :global(.sp-helper-btn:hover) {
    background: #ffffff;
  }
</style>
