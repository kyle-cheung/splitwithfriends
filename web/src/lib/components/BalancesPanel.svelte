<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import { formatMinor, getCurrencyInfo } from '../currency';
  import { buildMemberBadgeMap, FALLBACK_MEMBER_BADGE } from '../memberBadges';
  import { getInitials } from '../stores/app.svelte';
  import type {
    FXStatus,
    Group,
    GroupBalancesResponse,
    GroupMember,
    PaymentMethod,
    Settlement,
    SuggestedTransfer,
    UnifiedBalancesSummary,
    UnifiedCurrencyNet,
    UnifiedMemberSummary,
    UnifiedOwedByItem,
    UnifiedOwesItem,
    UnifiedTransferMode,
  } from '../types';

  interface Props {
    group: Group;
    members: GroupMember[];
    currentMemberId: string | null;
    currentUserId?: string | null;
    balances: GroupBalancesResponse | null;
    settlements: Settlement[];
    loading?: boolean;
    hidden?: boolean;
    forceMobile?: boolean;
    hideModeToggle?: boolean;
    hideSettle?: boolean;
    inertSettle?: boolean;
    hideSubAmounts?: boolean;
    compact?: boolean;
    onClose?: () => void;
    onOpenGroupSettings?: () => void;
    onOpenSettleTransfer: (transfer: SuggestedTransfer) => void;
    onVoidSettlement: (settlement: Settlement) => void | Promise<void>;
  }

  let {
    group,
    members,
    currentMemberId,
    currentUserId = null,
    balances,
    settlements,
    loading = false,
    hidden = false,
    forceMobile = false,
    hideModeToggle = false,
    hideSettle = false,
    inertSettle = false,
    hideSubAmounts = false,
    compact = false,
    onClose,
    onOpenGroupSettings,
    onOpenSettleTransfer,
    onVoidSettlement,
  }: Props = $props();

  const HOVER_CLOSE_DELAY_MS = 150;
  const AMT_TIP_CLOSE_DELAY_MS = 120;
  const HIGHER_OVERLAY_SELECTOR =
    '.modal-backdrop, [data-sheet-blocking], .cp-backdrop, .gh-popover, .ps-menu, .sp-popover';
  const SPEND_DRAWER_BLOCKING_OVERLAY_SELECTOR =
    `${HIGHER_OVERLAY_SELECTOR}, .bp-breakdown-popover, .bp-amt-breakdown-tip`;
  const instanceId = Math.random().toString(36).slice(2, 8);
  let memberBadgeMap = $derived(buildMemberBadgeMap(members));

  let isMobile = $state(
    typeof window !== 'undefined' ? window.innerWidth < 768 : false,
  );
  let effectiveMobile = $derived(forceMobile || isMobile);
  let disableSettleActions = $derived(hideSettle || inertSettle);
  let recentOpen = $state(false);
  let spendBreakdownOpen = $state(false);
  let voidingId = $state<string | null>(null);
  let spendBtnEl = $state<HTMLButtonElement | null>(null);

  // Desktop hover / focus / pin popover state & mobile inline accordion state
  let hoveredMemberId = $state<string | null>(null);
  let focusedMemberId = $state<string | null>(null);
  let pinnedMemberId = $state<string | null>(null);
  let mobileExpandedId = $state<string | null>(null);
  let popoverStyle = $state('');

  // Multi-currency breakdown sub-overlay & inline settle chooser state
  let hoveredTipPeerId = $state<string | null>(null);
  let pinnedTipPeerId = $state<string | null>(null);
  let amountTipStyle = $state('');
  let amountTipPlacement = $state<'below' | 'above'>('below');
  let openSettleStripKey = $state<string | null>(null);
  let mobileExpandedPeerKey = $state<string | null>(null);

  let panelEl = $state<HTMLDivElement | null>(null);
  let scrollEl = $state<HTMLDivElement | null>(null);
  let popoverEl = $state<HTMLDivElement | null>(null);
  let popoverScrollEl = $state<HTMLDivElement | null>(null);
  let amountTipEl = $state<HTMLDivElement | null>(null);

  const rowElements = new Map<string, HTMLButtonElement>();
  const amountTriggerEls = new Map<string, HTMLButtonElement>();
  const settleTriggerEls = new Map<string, HTMLButtonElement>();
  let closeTimer: ReturnType<typeof setTimeout> | null = null;
  let amtTipCloseTimer: ReturnType<typeof setTimeout> | null = null;
  let suppressFocusOpenId: string | null = null;
  let suppressHoverOpenId: string | null = null;
  let suppressAmtTipFocusPeerId: string | null = null;
  let suppressAmtTipHoverPeerId: string | null = null;

  let memberMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  let effectiveCurrentUserId = $derived.by<string | null>(() => {
    if (currentUserId) return currentUserId;
    if (!currentMemberId) return null;
    return memberMap.get(currentMemberId)?.user_id ?? null;
  });

  let defaultCurrency = $derived(
    balances?.unified_summary?.default_currency || group.default_currency || 'USD',
  );

  let simplifyEnabled = $derived(
    balances ? balances.simplify_debts : group.simplify_debts,
  );

  function isCurrentUserMember(member: {
    member_id: string;
    user_id?: string | null;
  }): boolean {
    if (currentMemberId && member.member_id === currentMemberId) return true;
    if (effectiveCurrentUserId && member.user_id && member.user_id === effectiveCurrentUserId) {
      return true;
    }
    return false;
  }

  function shouldShowYouTag(row: MemberRowView): boolean {
    return row.isYou && row.member.display_name.trim().toLowerCase() !== 'you';
  }

  function memberLabel(memberId: string, fallbackName?: string): string {
    if (memberId === currentMemberId) return 'You';
    const m = memberMap.get(memberId);
    if (m) {
      if (effectiveCurrentUserId && m.user_id === effectiveCurrentUserId) return 'You';
      return m.display_name;
    }
    return fallbackName ?? 'Member';
  }

  // Fallback synthesis if balances arrives without unified_summary (defensive)
  let unifiedSummary = $derived.by<UnifiedBalancesSummary | null>(() => {
    if (!balances) return null;
    if (balances.unified_summary) return balances.unified_summary;

    const defCur = group.default_currency || 'USD';
    const mode: UnifiedTransferMode = balances.simplify_debts ? 'simplified' : 'direct';
    const missingSet = new Set<string>();
    const currencyNetsByMember = new Map<string, UnifiedCurrencyNet[]>();
    const owesByMember = new Map<string, UnifiedOwesItem[]>();
    const owedByMember = new Map<string, UnifiedOwedByItem[]>();
    const netMinorByMember = new Map<string, number>();

    for (const curSection of balances.currencies ?? []) {
      const cur = curSection.currency;
      const isDef = cur === defCur;
      let anyNonZeroInCur = false;

      for (const mb of curSection.member_balances ?? []) {
        if (mb.net_minor === 0) continue;
        anyNonZeroInCur = true;
        const list = currencyNetsByMember.get(mb.member_id) ?? [];
        list.push({
          currency: cur,
          net_minor: mb.net_minor,
          formatted: formatMinor(mb.net_minor, cur),
          converted_minor: isDef ? mb.net_minor : null,
          converted_formatted: isDef ? formatMinor(mb.net_minor, defCur) : undefined,
          is_estimated: false,
        });
        currencyNetsByMember.set(mb.member_id, list);
        if (isDef) {
          netMinorByMember.set(mb.member_id, (netMinorByMember.get(mb.member_id) ?? 0) + mb.net_minor);
        }
      }

      if (anyNonZeroInCur && !isDef) {
        missingSet.add(cur);
      }

      const activeTransfers =
        curSection.transfers ??
        (balances.simplify_debts
          ? curSection.simplified_transfers
          : (curSection.direct_transfers ??
            curSection.pairwise_transfers ??
            curSection.simplified_transfers)) ??
        [];

      for (const tr of activeTransfers) {
        const owesList = owesByMember.get(tr.from_member_id) ?? [];
        owesList.push({
          to_member_id: tr.to_member_id,
          to_display_name: tr.to_name ?? memberMap.get(tr.to_member_id)?.display_name ?? 'Member',
          to_payment_method: tr.to_payment_method,
          to_payment_handle: tr.to_payment_handle,
          currency: tr.currency,
          amount_minor: tr.amount_minor,
          formatted: tr.formatted ?? formatMinor(tr.amount_minor, tr.currency),
          converted_minor: tr.currency === defCur ? tr.amount_minor : null,
          converted_formatted:
            tr.currency === defCur ? formatMinor(tr.amount_minor, defCur) : undefined,
          mode,
        });
        owesByMember.set(tr.from_member_id, owesList);

        const owedList = owedByMember.get(tr.to_member_id) ?? [];
        owedList.push({
          from_member_id: tr.from_member_id,
          from_display_name:
            tr.from_name ?? memberMap.get(tr.from_member_id)?.display_name ?? 'Member',
          currency: tr.currency,
          amount_minor: tr.amount_minor,
          formatted: tr.formatted ?? formatMinor(tr.amount_minor, tr.currency),
          converted_minor: tr.currency === defCur ? tr.amount_minor : null,
          converted_formatted:
            tr.currency === defCur ? formatMinor(tr.amount_minor, defCur) : undefined,
          mode,
        });
        owedByMember.set(tr.to_member_id, owedList);
      }
    }

    const synthesizedMembers: UnifiedMemberSummary[] = members.map((m) => {
      const cNets = currencyNetsByMember.get(m.id) ?? [];
      const netMinor = netMinorByMember.get(m.id) ?? 0;
      return {
        member_id: m.id,
        display_name: m.display_name,
        user_id: m.user_id,
        is_claimed: m.user_id !== null,
        payment_method: m.payment_method,
        payment_handle: m.payment_handle,
        net_minor: netMinor,
        formatted: formatMinor(netMinor, defCur),
        has_nonzero_balance: cNets.length > 0,
        currency_nets: cNets,
        owes: owesByMember.get(m.id) ?? [],
        owed_by: owedByMember.get(m.id) ?? [],
      };
    });

    const missingCurrencies = Array.from(missingSet).sort();
    return {
      default_currency: defCur,
      members: synthesizedMembers,
      fx_status: {
        all_converted: missingCurrencies.length === 0,
        has_stale_rates: false,
        missing_currencies: missingCurrencies,
        rates_applied: [],
      },
    };
  });

  interface CounterpartyTransferItem {
    key: string;
    direction: 'owed_by' | 'owes';
    currency: string;
    amount_minor: number;
    formatted: string;
    converted_minor: number | null;
    converted_formatted?: string;
    effectiveConvertedMinor: number | null;
    mode: UnifiedTransferMode;
    owesItem?: UnifiedOwesItem;
    owedByItem?: UnifiedOwedByItem;
  }

  interface CounterpartyGroup {
    peerId: string;
    displayName: string;
    rawDisplayName: string;
    avatarColor: string;
    unclaimed: boolean;
    initials: string;
    items: CounterpartyTransferItem[];
    convertedNetMinor: number;
    hasConverted: boolean;
    unconvertedItems: CounterpartyTransferItem[];
    hasBreakdown: boolean;
    isMultiCurrency: boolean;
    section: 'owed_by' | 'owes';
    tone: 'pos' | 'neg' | 'neutral';
  }

  interface GroupedMemberTransfers {
    owedByPeers: CounterpartyGroup[];
    owesPeers: CounterpartyGroup[];
    peersById: Map<string, CounterpartyGroup>;
  }

  interface MemberRowView {
    member: UnifiedMemberSummary;
    breakdownId: string;
    isYou: boolean;
    avatarColor: string;
    unclaimed: boolean;
    initials: string;
    primaryAmountText: string;
    primaryAmountPrefix: string;
    tone: 'pos' | 'neg' | 'muted' | 'neutral';
    sublabel: string | null;
    rightNote: string | null;
    rightNoteWarn: boolean;
    isDirectPassThrough: boolean;
    hasForeignOrMultiCurrency: boolean;
    unconvertedNets: UnifiedCurrencyNet[];
    owedByPeers: CounterpartyGroup[];
    owesPeers: CounterpartyGroup[];
    peersById: Map<string, CounterpartyGroup>;
  }

  function groupCounterpartyTransfers(
    member: UnifiedMemberSummary,
    defCur: string,
  ): GroupedMemberTransfers {
    const byPeer = new Map<
      string,
      {
        peerId: string;
        rawDisplayName: string;
        items: CounterpartyTransferItem[];
      }
    >();

    const getOrCreate = (peerId: string, fallbackName?: string) => {
      let bucket = byPeer.get(peerId);
      if (!bucket) {
        const rawDisplayName =
          memberMap.get(peerId)?.display_name ?? fallbackName ?? 'Member';
        bucket = { peerId, rawDisplayName, items: [] };
        byPeer.set(peerId, bucket);
      }
      return bucket;
    };

    member.owed_by.forEach((item, idx) => {
      const bucket = getOrCreate(item.from_member_id, item.from_display_name);
      const effectiveConvertedMinor =
        item.currency === defCur
          ? Math.abs(item.amount_minor)
          : item.converted_minor != null
            ? Math.abs(item.converted_minor)
            : null;
      bucket.items.push({
        key: `owed_by-${item.from_member_id}-${item.currency}-${idx}`,
        direction: 'owed_by',
        currency: item.currency,
        amount_minor: item.amount_minor,
        formatted: item.formatted || formatMinor(item.amount_minor, item.currency),
        converted_minor: item.converted_minor ?? null,
        converted_formatted: item.converted_formatted,
        effectiveConvertedMinor,
        mode: item.mode,
        owedByItem: item,
      });
    });

    member.owes.forEach((item, idx) => {
      const bucket = getOrCreate(item.to_member_id, item.to_display_name);
      const effectiveConvertedMinor =
        item.currency === defCur
          ? Math.abs(item.amount_minor)
          : item.converted_minor != null
            ? Math.abs(item.converted_minor)
            : null;
      bucket.items.push({
        key: `owes-${item.to_member_id}-${item.currency}-${idx}`,
        direction: 'owes',
        currency: item.currency,
        amount_minor: item.amount_minor,
        formatted: item.formatted || formatMinor(item.amount_minor, item.currency),
        converted_minor: item.converted_minor ?? null,
        converted_formatted: item.converted_formatted,
        effectiveConvertedMinor,
        mode: item.mode,
        owesItem: item,
      });
    });

    const owedByPeers: CounterpartyGroup[] = [];
    const owesPeers: CounterpartyGroup[] = [];
    const peersById = new Map<string, CounterpartyGroup>();

    for (const bucket of byPeer.values()) {
      const sortedItems = [...bucket.items].sort((a, b) => {
        const aDef = a.currency === defCur;
        const bDef = b.currency === defCur;
        if (aDef !== bDef) return aDef ? -1 : 1;

        const aMag = Math.abs(a.effectiveConvertedMinor ?? a.amount_minor);
        const bMag = Math.abs(b.effectiveConvertedMinor ?? b.amount_minor);
        if (bMag !== aMag) return bMag - aMag;

        return a.currency.localeCompare(b.currency);
      });

      let convertedNetMinor = 0;
      let hasConverted = false;
      const unconvertedItems: CounterpartyTransferItem[] = [];

      for (const it of sortedItems) {
        if (it.effectiveConvertedMinor != null) {
          hasConverted = true;
          convertedNetMinor +=
            it.direction === 'owed_by'
              ? it.effectiveConvertedMinor
              : -it.effectiveConvertedMinor;
        } else {
          unconvertedItems.push(it);
        }
      }

      let section: 'owed_by' | 'owes';
      let tone: 'pos' | 'neg' | 'neutral';

      if (hasConverted && convertedNetMinor > 0) {
        section = 'owed_by';
        tone = 'pos';
      } else if (hasConverted && convertedNetMinor < 0) {
        section = 'owes';
        tone = 'neg';
      } else if (unconvertedItems.length > 0) {
        const primaryUnconv = unconvertedItems[0];
        if (primaryUnconv.direction === 'owed_by') {
          section = 'owed_by';
          tone = 'pos';
        } else {
          section = 'owes';
          tone = 'neg';
        }
      } else {
        const allOwedBy = sortedItems.every((i) => i.direction === 'owed_by');
        const allOwes = sortedItems.every((i) => i.direction === 'owes');
        if (allOwedBy) {
          section = 'owed_by';
          tone = 'pos';
        } else if (allOwes) {
          section = 'owes';
          tone = 'neg';
        } else {
          section = sortedItems[0]?.direction ?? 'owed_by';
          tone = 'neutral';
        }
      }

      const hasBreakdown =
        sortedItems.length > 1 || sortedItems.some((i) => i.currency !== defCur);
      const isMultiCurrency = sortedItems.length > 1;
      const displayName = memberLabel(bucket.peerId, bucket.rawDisplayName);

      const badge = memberBadgeMap.get(bucket.peerId);
      const groupEntry: CounterpartyGroup = {
        peerId: bucket.peerId,
        displayName,
        rawDisplayName: bucket.rawDisplayName,
        avatarColor: badge?.dot ?? FALLBACK_MEMBER_BADGE.dot,
        unclaimed: badge?.unclaimed ?? false,
        initials: badge?.initials ?? getInitials(bucket.rawDisplayName),
        items: sortedItems,
        convertedNetMinor,
        hasConverted,
        unconvertedItems,
        hasBreakdown,
        isMultiCurrency,
        section,
        tone,
      };

      peersById.set(groupEntry.peerId, groupEntry);
      if (section === 'owed_by') {
        owedByPeers.push(groupEntry);
      } else {
        owesPeers.push(groupEntry);
      }
    }

    const sortPeers = (a: CounterpartyGroup, b: CounterpartyGroup): number => {
      const absDiff = Math.abs(b.convertedNetMinor) - Math.abs(a.convertedNetMinor);
      if (absDiff !== 0) return absDiff;
      const countDiff = b.items.length - a.items.length;
      if (countDiff !== 0) return countDiff;
      return a.displayName.localeCompare(b.displayName);
    };

    owedByPeers.sort(sortPeers);
    owesPeers.sort(sortPeers);

    return { owedByPeers, owesPeers, peersById };
  }

  let involvedMembers = $derived.by<MemberRowView[]>(() => {
    const raw = unifiedSummary?.members ?? [];
    const filtered = raw.filter(
      (m) => m.has_nonzero_balance || m.owes.length > 0 || m.owed_by.length > 0,
    );

    const sorted = [...filtered].sort((a, b) => {
      const aYou = isCurrentUserMember(a);
      const bYou = isCurrentUserMember(b);
      if (aYou !== bYou) return aYou ? -1 : 1;

      const absDiff = Math.abs(b.net_minor) - Math.abs(a.net_minor);
      if (absDiff !== 0) return absDiff;

      if (a.has_nonzero_balance !== b.has_nonzero_balance) {
        return a.has_nonzero_balance ? -1 : 1;
      }

      const transferDiff =
        b.owes.length + b.owed_by.length - (a.owes.length + a.owed_by.length);
      if (transferDiff !== 0) return transferDiff;

      return a.display_name.localeCompare(b.display_name);
    });

    return sorted.map((m) => buildMemberRowView(m, defaultCurrency));
  });

  let involvedById = $derived.by(() => {
    const map = new Map<string, MemberRowView>();
    for (const row of involvedMembers) {
      map.set(row.member.member_id, row);
    }
    return map;
  });

  let desktopActiveMemberId = $derived.by<string | null>(() => {
    if (effectiveMobile || hidden) return null;
    const candidate = pinnedMemberId ?? hoveredMemberId ?? focusedMemberId;
    if (!candidate || !involvedById.has(candidate)) return null;
    return candidate;
  });

  let desktopActiveRow = $derived<MemberRowView | null>(
    desktopActiveMemberId ? (involvedById.get(desktopActiveMemberId) ?? null) : null,
  );

  let activeTipPeerId = $derived.by<string | null>(() => {
    if (effectiveMobile || hidden || !desktopActiveRow) return null;
    const candidate = pinnedTipPeerId ?? hoveredTipPeerId;
    if (!candidate) return null;
    const peer = desktopActiveRow.peersById.get(candidate);
    if (!peer || !peer.hasBreakdown) return null;
    return candidate;
  });

  let activeTipPeer = $derived<CounterpartyGroup | null>(
    activeTipPeerId && desktopActiveRow
      ? (desktopActiveRow.peersById.get(activeTipPeerId) ?? null)
      : null,
  );

  let fxStatus = $derived<FXStatus | null>(unifiedSummary?.fx_status ?? null);

  let fxFootnote = $derived.by(() => {
    if (!fxStatus || involvedMembers.length === 0) return null;
    const tooltip = buildFXTooltip(fxStatus);

    if (!fxStatus.all_converted || fxStatus.missing_currencies.length > 0) {
      const missingList = fxStatus.missing_currencies.join(', ');
      return {
        kind: 'warn' as const,
        text: missingList
          ? `Offline FX: ${missingList} shown unconverted`
          : 'Some foreign balances could not be converted offline',
        tooltip,
      };
    }

    if (fxStatus.has_stale_rates) {
      return {
        kind: 'stale' as const,
        text: `Estimated in ${defaultCurrency} using cached FX rates`,
        tooltip,
      };
    }

    if (fxStatus.rates_applied.length > 0) {
      return {
        kind: 'info' as const,
        text: `Converted to ${defaultCurrency} · ${effectiveMobile ? 'tap' : 'hover'} for original`,
        tooltip,
      };
    }

    return null;
  });

  let headerSpendInfo = $derived.by(() => {
    const currencies = balances?.currencies ?? [];
    const breakdownMap = new Map<string, number>();

    for (const c of currencies) {
      if (c.total_spend_minor > 0) {
        breakdownMap.set(c.currency.toUpperCase(), c.total_spend_minor);
      }
    }

    if (breakdownMap.size === 0 && group.total_spend_by_currency) {
      for (const [code, amt] of Object.entries(group.total_spend_by_currency)) {
        if (amt > 0) {
          breakdownMap.set(code.toUpperCase(), amt);
        }
      }
    }

    const defUpper = defaultCurrency.toUpperCase();
    const breakdown = Array.from(breakdownMap.entries())
      .map(([currency, amount_minor]) => ({
        currency,
        amount_minor,
        formatted: formatMinor(amount_minor, currency),
        isDefault: currency === defUpper,
      }))
      .sort((a, b) => {
        if (a.isDefault !== b.isDefault) return a.isDefault ? -1 : 1;
        if (b.amount_minor !== a.amount_minor) return b.amount_minor - a.amount_minor;
        return a.currency.localeCompare(b.currency);
      });

    const primary = breakdown[0] ?? null;
    const displayAmount = primary?.amount_minor ?? 0;
    const displayCur = primary?.currency ?? defaultCurrency;

    const tooltip =
      breakdown.length > 0
        ? `Total spend: ${breakdown.map((c) => `${c.formatted} (${c.currency})`).join(' · ')}`
        : `Total spend in ${defaultCurrency}`;

    return {
      formatted: formatMinor(displayAmount, displayCur),
      extraCount: breakdown.length > 1 ? breakdown.length - 1 : 0,
      breakdown,
      tooltip,
      hasSpend: displayAmount > 0 || breakdown.length > 0,
    };
  });

  let activeSettlements = $derived.by(() =>
    settlements
      .filter((s) => !s.voided_at)
      .sort((a, b) => (b.created_at || '').localeCompare(a.created_at || ''))
      .slice(0, 10),
  );

  function buildMemberRowView(m: UnifiedMemberSummary, defCur: string): MemberRowView {
    const isYou = isCurrentUserMember(m);
    const convertedNets = m.currency_nets.filter((cn) => cn.converted_minor != null);
    const unconvertedNets = m.currency_nets.filter((cn) => cn.converted_minor == null);
    const totalTransfers = m.owes.length + m.owed_by.length;
    const isDirectPassThrough =
      !m.has_nonzero_balance && m.net_minor === 0 && totalTransfers > 0;
    const isTinyRoundedZero =
      m.has_nonzero_balance &&
      m.net_minor === 0 &&
      unconvertedNets.length === 0 &&
      convertedNets.length > 0;
    const isPurelyUnconverted =
      m.has_nonzero_balance && convertedNets.length === 0 && unconvertedNets.length > 0;
    const isEstimated = m.currency_nets.some((cn) => cn.is_estimated);
    const hasForeignOrMultiCurrency =
      m.currency_nets.length > 1 ||
      (m.currency_nets.length === 1 && m.currency_nets[0].currency !== defCur);

    let primaryAmountText = formatMinor(m.net_minor, defCur, { signed: m.net_minor !== 0 });
    let primaryAmountPrefix = '';
    let tone: 'pos' | 'neg' | 'muted' | 'neutral' =
      m.net_minor > 0 ? 'pos' : m.net_minor < 0 ? 'neg' : 'muted';
    let sublabel: string | null = null;
    let rightNote: string | null = null;
    let rightNoteWarn = false;

    if (isDirectPassThrough) {
      primaryAmountText = formatMinor(0, defCur);
      tone = 'muted';
      sublabel = hideModeToggle
        ? `${totalTransfers} transfer${totalTransfers === 1 ? '' : 's'}`
        : `Direct · ${totalTransfers} transfer${totalTransfers === 1 ? '' : 's'}`;
    } else if (isPurelyUnconverted) {
      const first = unconvertedNets[0];
      primaryAmountText = formatMinor(first.net_minor, first.currency, { signed: true });
      tone = first.net_minor > 0 ? 'pos' : first.net_minor < 0 ? 'neg' : 'neutral';
      rightNote =
        unconvertedNets.length > 1
          ? `+${unconvertedNets.length - 1} unconv.`
          : 'unconv.';
      rightNoteWarn = true;
      sublabel = unconvertedNets.map((cn) => cn.currency).join(' · ');
    } else if (isTinyRoundedZero) {
      primaryAmountPrefix = '~';
      primaryAmountText = formatMinor(0, defCur);
      const allPos = m.currency_nets.every((cn) => cn.net_minor > 0);
      const allNeg = m.currency_nets.every((cn) => cn.net_minor < 0);
      tone = allPos ? 'pos' : allNeg ? 'neg' : 'neutral';
      const first = m.currency_nets[0];
      sublabel = first
        ? `${formatMinor(first.net_minor, first.currency, { signed: true })}${m.currency_nets.length > 1 ? ` +${m.currency_nets.length - 1}` : ''}`
        : null;
    } else {
      if (isEstimated && m.net_minor !== 0) {
        primaryAmountPrefix = '≈';
      }
      if (unconvertedNets.length > 0) {
        rightNote =
          unconvertedNets.length === 1
            ? `+ ${unconvertedNets[0].currency}`
            : `+ ${unconvertedNets.length} unconv.`;
        rightNoteWarn = true;
      }
      if (hasForeignOrMultiCurrency) {
        const codes = m.currency_nets.map((cn) => cn.currency);
        sublabel =
          codes.length <= 3
            ? codes.join(' · ')
            : `${codes.slice(0, 2).join(' · ')} +${codes.length - 2}`;
      }
    }

    const grouped = groupCounterpartyTransfers(m, defCur);
    const badge = memberBadgeMap.get(m.member_id);

    return {
      member: m,
      breakdownId: breakdownDomId(m.member_id),
      isYou,
      avatarColor: badge?.dot ?? FALLBACK_MEMBER_BADGE.dot,
      unclaimed: badge?.unclaimed ?? false,
      initials: badge?.initials ?? getInitials(m.display_name),
      primaryAmountText,
      primaryAmountPrefix,
      tone,
      sublabel,
      rightNote,
      rightNoteWarn,
      isDirectPassThrough,
      hasForeignOrMultiCurrency,
      unconvertedNets,
      owedByPeers: grouped.owedByPeers,
      owesPeers: grouped.owesPeers,
      peersById: grouped.peersById,
    };
  }

  function buildFXTooltip(status: FXStatus): string {
    const lines: string[] = [];
    for (const r of status.rates_applied) {
      const dateStr = r.effective_date || r.rate_date;
      const stale = r.is_stale ? ', cached' : '';
      lines.push(
        `1 ${r.base_currency} = ${r.rate} ${r.quote_currency}${dateStr ? ` (${dateStr}${stale})` : ''}`,
      );
    }
    if (status.missing_currencies.length > 0) {
      lines.push(`Offline — no rate for: ${status.missing_currencies.join(', ')}`);
    }
    return lines.join('\n');
  }

  function formatCurrencyNetTooltip(cn: UnifiedCurrencyNet, defCur: string): string {
    if (cn.currency === defCur) {
      return `${cn.currency} · default currency`;
    }
    if (cn.converted_minor == null) {
      return `${cn.currency} · unconverted (rate unavailable)`;
    }
    const eq = formatMinor(cn.converted_minor, defCur, { signed: cn.converted_minor !== 0 });
    if (cn.rate_used) {
      const datePart = cn.rate_date ? `, ${cn.rate_date}` : '';
      return `≈ ${eq} · 1 ${cn.currency} = ${cn.rate_used} ${defCur}${datePart}`;
    }
    return `≈ ${eq}`;
  }

  function formatAmountWithCode(minor: number, currency: string): string {
    const formatted = formatMinor(minor, currency);
    const info = getCurrencyInfo(currency);
    if (info.symbol.trim().toUpperCase() === info.code.toUpperCase()) {
      return formatted;
    }
    return `${formatted} ${info.code}`;
  }

  function firstName(name: string): string {
    const trimmed = name.trim();
    if (!trimmed) return 'Member';
    return trimmed.split(/\s+/)[0] || trimmed;
  }

  function isPeerCurrentUser(peer: CounterpartyGroup): boolean {
    return isCurrentUserMember({
      member_id: peer.peerId,
      user_id: memberMap.get(peer.peerId)?.user_id,
    });
  }

  function formatSettleChipLabel(
    row: MemberRowView,
    peer: CounterpartyGroup,
    item: CounterpartyTransferItem,
  ): string {
    const isOpposite = item.direction !== peer.section;
    const isDefault = item.currency === defaultCurrency;

    if (isOpposite) {
      const amtStr =
        item.currency === 'USD' && defaultCurrency !== 'USD'
          ? `${formatMinor(item.amount_minor, item.currency)} USD`
          : formatMinor(item.amount_minor, item.currency);
      const peerIsYou = isPeerCurrentUser(peer);
      if (row.isYou) {
        return item.direction === 'owes' ? `You owe ${amtStr}` : `Owes you ${amtStr}`;
      }
      if (peerIsYou) {
        return item.direction === 'owes' ? `Owes you ${amtStr}` : `You owe ${amtStr}`;
      }
      return item.direction === 'owes'
        ? `${firstName(row.member.display_name)} owes ${amtStr}`
        : `${firstName(peer.rawDisplayName)} owes ${amtStr}`;
    }

    if (isDefault) {
      return formatMinor(item.amount_minor, item.currency);
    }

    return formatAmountWithCode(item.amount_minor, item.currency);
  }

  function formatSettleChipTooltip(item: CounterpartyTransferItem): string {
    if (item.currency === defaultCurrency) {
      return `Settle exact ${formatMinor(item.amount_minor, item.currency)}`;
    }
    if (item.converted_minor != null) {
      const signedConv =
        item.direction === 'owed_by'
          ? Math.abs(item.converted_minor)
          : -Math.abs(item.converted_minor);
      return `≈ ${formatMinor(signedConv, defaultCurrency, { signed: signedConv !== 0 })} · Click to settle ${item.currency}`;
    }
    return `Unconverted · Click to settle ${item.currency}`;
  }

  function formatItemSettleAriaLabel(
    member: UnifiedMemberSummary,
    peer: CounterpartyGroup,
    item: CounterpartyTransferItem,
  ): string {
    const amt = formatMinor(item.amount_minor, item.currency);
    if (item.direction === 'owes') {
      return `Settle ${amt} (${item.currency}) from ${member.display_name} to ${peer.rawDisplayName}`;
    }
    return `Settle ${amt} (${item.currency}) from ${peer.rawDisplayName} to ${member.display_name}`;
  }

  function formatPeerAmountAriaLabel(peer: CounterpartyGroup): string {
    if (peer.hasConverted) {
      const approx = formatMinor(Math.abs(peer.convertedNetMinor), defaultCurrency);
      const unconvPart =
        peer.unconvertedItems.length > 0
          ? `, plus ${peer.unconvertedItems.length} unconverted`
          : '';
      return `${peer.rawDisplayName}, approximately ${approx}${unconvPart}. Inspect ${peer.items.length} ${peer.items.length === 1 ? 'currency' : 'currencies'}.`;
    }
    const primary = peer.unconvertedItems[0] ?? peer.items[0];
    const amt = primary ? formatMinor(primary.amount_minor, primary.currency) : '';
    const morePart =
      peer.unconvertedItems.length > 1
        ? `, plus ${peer.unconvertedItems.length - 1} more unconverted`
        : '';
    return `${peer.rawDisplayName}, ${amt} unconverted${morePart}. Inspect currency breakdown.`;
  }

  function signedOriginalMinor(item: CounterpartyTransferItem): number {
    return item.direction === 'owed_by'
      ? Math.abs(item.amount_minor)
      : -Math.abs(item.amount_minor);
  }

  function signedConvertedMinor(item: CounterpartyTransferItem): number {
    const val = item.converted_minor ?? 0;
    return item.direction === 'owed_by' ? Math.abs(val) : -Math.abs(val);
  }

  function isPeerStripOpen(row: MemberRowView, peer: CounterpartyGroup): boolean {
    return (
      !disableSettleActions &&
      !effectiveMobile &&
      peer.isMultiCurrency &&
      openSettleStripKey === peerCompositeKey(row.member.member_id, peer.peerId)
    );
  }

  function isPeerMobileOpen(row: MemberRowView, peer: CounterpartyGroup): boolean {
    return (
      effectiveMobile &&
      peer.hasBreakdown &&
      mobileExpandedPeerKey === peerCompositeKey(row.member.member_id, peer.peerId)
    );
  }

  function isPeerTipOpen(peer: CounterpartyGroup): boolean {
    return !effectiveMobile && activeTipPeerId === peer.peerId;
  }

  function oppositeDirectionBadge(
    row: MemberRowView,
    peer: CounterpartyGroup,
    item: CounterpartyTransferItem,
  ): string {
    const peerIsYou = isPeerCurrentUser(peer);
    if (row.isYou) {
      return item.direction === 'owes' ? 'you owe' : 'owes you';
    }
    if (peerIsYou) {
      return item.direction === 'owes' ? 'owes you' : 'you owe';
    }
    return item.direction === 'owes'
      ? `${firstName(row.member.display_name)} owes`
      : `${firstName(peer.rawDisplayName)} owes`;
  }

  function peerCompositeKey(memberId: string, peerId: string): string {
    return `${memberId}:${peerId}`;
  }

  function amtTipDomId(memberId: string, peerId: string): string {
    return `bp-tip-${instanceId}-${memberId}-${peerId}`;
  }

  function settleStripDomId(memberId: string, peerId: string): string {
    return `bp-strip-${instanceId}-${memberId}-${peerId}`;
  }

  function mobilePeerDomId(memberId: string, peerId: string): string {
    return `bp-mpeer-${instanceId}-${memberId}-${peerId}`;
  }

  function formatMethodLabel(method: PaymentMethod): string {
    switch (method) {
      case 'etransfer':
        return 'e-Transfer';
      case 'venmo':
        return 'Venmo';
      case 'cashapp':
        return 'Cash App';
      case 'zelle':
        return 'Zelle';
      case 'cash':
        return 'Cash';
      default:
        return 'Paid';
    }
  }

  function formatShortTimestamp(iso: string): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  }

  function breakdownDomId(memberId: string): string {
    return `bp-bd-${instanceId}-${memberId}`;
  }

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function registerRow(memberId: string) {
    return (node: HTMLButtonElement) => {
      rowElements.set(memberId, node);
      return () => {
        if (rowElements.get(memberId) === node) {
          rowElements.delete(memberId);
        }
      };
    };
  }

  function registerAmountTrigger(peerId: string) {
    return (node: HTMLButtonElement) => {
      amountTriggerEls.set(peerId, node);
      return () => {
        if (amountTriggerEls.get(peerId) === node) {
          amountTriggerEls.delete(peerId);
        }
      };
    };
  }

  function registerSettleTrigger(key: string) {
    return (node: HTMLButtonElement) => {
      settleTriggerEls.set(key, node);
      return () => {
        if (settleTriggerEls.get(key) === node) {
          settleTriggerEls.delete(key);
        }
      };
    };
  }

  function clearCloseTimer(): void {
    if (closeTimer !== null) {
      clearTimeout(closeTimer);
      closeTimer = null;
    }
  }

  function clearAmtTipCloseTimer(): void {
    if (amtTipCloseTimer !== null) {
      clearTimeout(amtTipCloseTimer);
      amtTipCloseTimer = null;
    }
  }

  function closeAmountTip(returnFocus = false): void {
    clearAmtTipCloseTimer();
    const prevPeerId = activeTipPeerId;
    const wasHovered = prevPeerId !== null && hoveredTipPeerId === prevPeerId;
    pinnedTipPeerId = null;
    hoveredTipPeerId = null;

    if (returnFocus && prevPeerId) {
      suppressAmtTipFocusPeerId = prevPeerId;
      if (wasHovered) {
        suppressAmtTipHoverPeerId = prevPeerId;
      }
      amountTriggerEls.get(prevPeerId)?.focus({ preventScroll: true });
    }
  }

  function scheduleAmtTipClose(peerId: string): void {
    clearAmtTipCloseTimer();
    amtTipCloseTimer = setTimeout(() => {
      amtTipCloseTimer = null;
      if (hoveredTipPeerId === peerId) {
        hoveredTipPeerId = null;
      }
    }, AMT_TIP_CLOSE_DELAY_MS);
  }

  function closeDesktopPopover(returnFocus = false): void {
    clearCloseTimer();
    closeAmountTip(false);
    openSettleStripKey = null;
    const prevId = desktopActiveMemberId;
    const wasHovered = prevId !== null && hoveredMemberId === prevId;
    pinnedMemberId = null;
    hoveredMemberId = null;
    focusedMemberId = null;

    if (returnFocus && prevId) {
      suppressFocusOpenId = prevId;
      if (wasHovered) {
        suppressHoverOpenId = prevId;
      }
      rowElements.get(prevId)?.focus({ preventScroll: true });
    }
  }

  function scheduleHoverClose(memberId: string): void {
    clearCloseTimer();
    closeTimer = setTimeout(() => {
      closeTimer = null;
      if (hoveredMemberId === memberId) {
        closeAmountTip(false);
        openSettleStripKey = null;
        hoveredMemberId = null;
      }
    }, HOVER_CLOSE_DELAY_MS);
  }

  function updatePopoverPosition(targetId: string | null = desktopActiveMemberId): void {
    if (effectiveMobile || hidden || !targetId) return;
    const rowEl = rowElements.get(targetId);
    if (!rowEl) return;

    const rowRect = rowEl.getBoundingClientRect();

    if (scrollEl) {
      const scrollRect = scrollEl.getBoundingClientRect();
      if (rowRect.bottom < scrollRect.top + 4 || rowRect.top > scrollRect.bottom - 4) {
        closeDesktopPopover(false);
        return;
      }
    }

    const margin = 10;
    const gap = 10;
    const width = Math.min(336, window.innerWidth - margin * 2);
    const maxHeight = Math.max(180, window.innerHeight - margin * 2);
    const measuredHeight = popoverEl?.offsetHeight || 220;
    const clampedHeight = Math.min(measuredHeight, maxHeight);

    const panelLeft = panelEl ? panelEl.getBoundingClientRect().left : rowRect.left;
    const anchorLeft = Math.min(rowRect.left, panelLeft + 8);

    let left = anchorLeft - width - gap;
    if (left < margin) {
      left = Math.max(margin, window.innerWidth - width - margin);
    }

    let top = rowRect.top - 8;
    if (top + clampedHeight > window.innerHeight - margin) {
      top = window.innerHeight - clampedHeight - margin;
    }
    if (top < margin) {
      top = margin;
    }

    popoverStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;width:${Math.round(width)}px;max-height:${Math.round(maxHeight)}px;`;
  }

  function updateAmountTipPosition(targetPeerId: string | null = activeTipPeerId): void {
    if (effectiveMobile || hidden || !targetPeerId) return;
    const triggerEl = amountTriggerEls.get(targetPeerId);
    if (!triggerEl) return;

    const triggerRect = triggerEl.getBoundingClientRect();

    if (popoverScrollEl) {
      const scrollRect = popoverScrollEl.getBoundingClientRect();
      if (triggerRect.bottom < scrollRect.top + 2 || triggerRect.top > scrollRect.bottom - 2) {
        closeAmountTip(false);
        return;
      }
    }

    const margin = 10;
    const gap = 6;
    const width = Math.min(252, window.innerWidth - margin * 2);
    const maxHeight = Math.max(120, window.innerHeight - margin * 2);
    const tipPeer = desktopActiveRow?.peersById.get(targetPeerId);
    const estimatedHeight = tipPeer
      ? 42 + tipPeer.items.length * 44 + (tipPeer.items.length > 1 && tipPeer.hasConverted ? 32 : 0)
      : 140;
    const measuredHeight = amountTipEl?.offsetHeight || estimatedHeight;
    const clampedHeight = Math.min(measuredHeight, maxHeight);

    // Align cleanly right-aligned to the hovered amount without overhanging the Settle button
    let left = triggerRect.right + 6 - width;
    if (left < margin) {
      left = margin;
    }
    if (left + width > window.innerWidth - margin) {
      left = window.innerWidth - width - margin;
    }

    const spaceBelow = window.innerHeight - margin - (triggerRect.bottom + gap);
    const spaceAbove = triggerRect.top - gap - margin;

    let top: number;
    if (spaceBelow >= clampedHeight || spaceBelow >= spaceAbove) {
      amountTipPlacement = 'below';
      top = triggerRect.bottom + gap;
      if (top + clampedHeight > window.innerHeight - margin) {
        top = Math.max(margin, window.innerHeight - clampedHeight - margin);
      }
    } else {
      amountTipPlacement = 'above';
      top = triggerRect.top - gap - clampedHeight;
      if (top < margin) {
        top = margin;
      }
    }

    amountTipStyle = `left:${Math.round(left)}px;top:${Math.round(top)}px;width:${Math.round(width)}px;max-height:${Math.round(maxHeight)}px;`;
  }

  function handleRowPointerEnter(memberId: string, e: PointerEvent): void {
    if (hidden || effectiveMobile || e.pointerType === 'touch') return;
    if (suppressHoverOpenId === memberId) return;
    if (pinnedMemberId && pinnedMemberId !== memberId) return;
    clearCloseTimer();
    updatePopoverPosition(memberId);
    hoveredMemberId = memberId;
  }

  function handleRowPointerLeave(memberId: string, e: PointerEvent): void {
    if (effectiveMobile || e.pointerType === 'touch') return;
    if (suppressHoverOpenId === memberId) {
      suppressHoverOpenId = null;
    }
    if (pinnedMemberId === memberId) return;
    scheduleHoverClose(memberId);
  }

  function handleRowFocus(memberId: string): void {
    if (hidden || effectiveMobile) return;
    if (suppressFocusOpenId === memberId) {
      suppressFocusOpenId = null;
      return;
    }
    clearCloseTimer();
    if (!pinnedMemberId) {
      updatePopoverPosition(memberId);
    }
    focusedMemberId = memberId;
  }

  function handleRowFocusOut(memberId: string, e: FocusEvent): void {
    if (effectiveMobile) return;
    const nextTarget = e.relatedTarget as Node | null;
    if (nextTarget && (popoverEl?.contains(nextTarget) || amountTipEl?.contains(nextTarget))) {
      return;
    }
    if (focusedMemberId === memberId) {
      focusedMemberId = null;
    }
  }

  async function handleRowClick(memberId: string): Promise<void> {
    if (hidden) return;
    if (effectiveMobile) {
      mobileExpandedId = mobileExpandedId === memberId ? null : memberId;
      mobileExpandedPeerKey = null;
      return;
    }

    clearCloseTimer();
    suppressHoverOpenId = null;
    suppressFocusOpenId = null;

    if (pinnedMemberId === memberId) {
      closeAmountTip(false);
      openSettleStripKey = null;
      pinnedMemberId = null;
      hoveredMemberId = null;
      focusedMemberId = null;
      suppressHoverOpenId = memberId;
      return;
    }

    updatePopoverPosition(memberId);
    pinnedMemberId = memberId;
    hoveredMemberId = memberId;
    await tick();
    updatePopoverPosition(memberId);
  }

  async function focusPopoverFirstAction(): Promise<void> {
    await tick();
    if (!popoverEl) return;
    const firstBtn = popoverEl.querySelector<HTMLButtonElement>('button:not(:disabled)');
    if (firstBtn) {
      firstBtn.focus({ preventScroll: true });
    } else {
      popoverEl.focus({ preventScroll: true });
    }
  }

  async function focusAmountTipFirstAction(): Promise<void> {
    await tick();
    if (!amountTipEl) return;
    const firstBtn = amountTipEl.querySelector<HTMLButtonElement>('button:not(:disabled)');
    if (firstBtn) {
      firstBtn.focus({ preventScroll: true });
    } else {
      amountTipEl.focus({ preventScroll: true });
    }
  }

  function handleRowKeydown(memberId: string, index: number, e: KeyboardEvent): void {
    if (hidden) return;

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      if (involvedMembers.length <= 1) return;
      const next = involvedMembers[Math.min(involvedMembers.length - 1, index + 1)];
      if (next) {
        if (pinnedMemberId) pinnedMemberId = null;
        rowElements.get(next.member.member_id)?.focus({ preventScroll: true });
      }
      return;
    }

    if (e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      if (involvedMembers.length <= 1) return;
      const prev = involvedMembers[Math.max(0, index - 1)];
      if (prev) {
        if (pinnedMemberId) pinnedMemberId = null;
        rowElements.get(prev.member.member_id)?.focus({ preventScroll: true });
      }
      return;
    }

    if (!effectiveMobile && e.key === 'ArrowLeft') {
      e.preventDefault();
      e.stopPropagation();
      updatePopoverPosition(memberId);
      pinnedMemberId = memberId;
      hoveredMemberId = memberId;
      void tick().then(() => {
        updatePopoverPosition(memberId);
        return focusPopoverFirstAction();
      });
      return;
    }

    if (!effectiveMobile && (e.key === 'Enter' || e.key === ' ')) {
      e.preventDefault();
      e.stopPropagation();
      if (pinnedMemberId === memberId) {
        void focusPopoverFirstAction();
      } else {
        updatePopoverPosition(memberId);
        pinnedMemberId = memberId;
        hoveredMemberId = memberId;
        void tick().then(() => {
          updatePopoverPosition(memberId);
          return focusPopoverFirstAction();
        });
      }
    }
  }

  function handlePopoverPointerEnter(): void {
    clearCloseTimer();
  }

  function handlePopoverPointerLeave(): void {
    if (pinnedMemberId) return;
    if (hoveredMemberId) {
      scheduleHoverClose(hoveredMemberId);
    }
  }

  function handlePopoverFocusOut(e: FocusEvent): void {
    const nextTarget = e.relatedTarget as Node | null;
    if (nextTarget && (popoverEl?.contains(nextTarget) || amountTipEl?.contains(nextTarget))) {
      return;
    }
    const activeId = desktopActiveMemberId;
    if (activeId && nextTarget && rowElements.get(activeId)?.contains(nextTarget)) return;
    if (nextTarget) {
      closeDesktopPopover(false);
    } else if (!pinnedMemberId) {
      focusedMemberId = null;
    }
  }

  function handlePopoverKeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      if (!popoverEl) return;
      const actions = Array.from(
        popoverEl.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'),
      );
      if (actions.length === 0) return;
      const currentIdx = actions.indexOf(document.activeElement as HTMLButtonElement);
      const delta = e.key === 'ArrowDown' ? 1 : -1;
      const nextIdx =
        currentIdx < 0
          ? delta > 0
            ? 0
            : actions.length - 1
          : (currentIdx + delta + actions.length) % actions.length;
      actions[nextIdx]?.focus({ preventScroll: true });
      return;
    }

    if (e.key === 'ArrowRight') {
      e.preventDefault();
      e.stopPropagation();
      closeAmountTip(false);
      const targetId = desktopActiveMemberId;
      if (targetId) {
        rowElements.get(targetId)?.focus({ preventScroll: true });
      }
    }
  }

  function handleAmountTriggerPointerEnter(peerId: string, e: PointerEvent): void {
    if (hidden || effectiveMobile || e.pointerType === 'touch') return;
    if (suppressAmtTipHoverPeerId === peerId) return;
    clearCloseTimer();
    clearAmtTipCloseTimer();
    if (pinnedTipPeerId && pinnedTipPeerId !== peerId) return;
    updateAmountTipPosition(peerId);
    hoveredTipPeerId = peerId;
  }

  function handleAmountTriggerPointerLeave(peerId: string, e: PointerEvent): void {
    if (effectiveMobile || e.pointerType === 'touch') return;
    if (suppressAmtTipHoverPeerId === peerId) {
      suppressAmtTipHoverPeerId = null;
    }
    if (pinnedTipPeerId === peerId) return;
    scheduleAmtTipClose(peerId);
  }

  function handleAmountTriggerFocus(peerId: string): void {
    if (hidden || effectiveMobile) return;
    if (suppressAmtTipFocusPeerId === peerId) {
      suppressAmtTipFocusPeerId = null;
      return;
    }
    clearAmtTipCloseTimer();
    if (!pinnedTipPeerId) {
      updateAmountTipPosition(peerId);
      hoveredTipPeerId = peerId;
    }
  }

  function handleAmountTriggerFocusOut(peerId: string, e: FocusEvent): void {
    if (effectiveMobile) return;
    const nextTarget = e.relatedTarget as Node | null;
    if (nextTarget && amountTipEl?.contains(nextTarget)) return;
    if (pinnedTipPeerId !== peerId && hoveredTipPeerId === peerId) {
      hoveredTipPeerId = null;
    }
  }

  async function handleAmountTriggerClick(memberId: string, peerId: string): Promise<void> {
    const key = peerCompositeKey(memberId, peerId);
    if (effectiveMobile) {
      mobileExpandedPeerKey = mobileExpandedPeerKey === key ? null : key;
      return;
    }

    clearAmtTipCloseTimer();
    suppressAmtTipFocusPeerId = null;
    suppressAmtTipHoverPeerId = null;

    if (pinnedTipPeerId === peerId) {
      pinnedTipPeerId = null;
      hoveredTipPeerId = null;
      suppressAmtTipHoverPeerId = peerId;
      return;
    }

    openSettleStripKey = null;
    updateAmountTipPosition(peerId);
    pinnedTipPeerId = peerId;
    hoveredTipPeerId = peerId;
    await tick();
    updateAmountTipPosition(peerId);
  }

  function handleAmountTriggerKeydown(peerId: string, e: KeyboardEvent): void {
    if (effectiveMobile) return;
    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      e.stopPropagation();
      openSettleStripKey = null;
      updateAmountTipPosition(peerId);
      pinnedTipPeerId = peerId;
      hoveredTipPeerId = peerId;
      void tick().then(() => {
        updateAmountTipPosition(peerId);
        return focusAmountTipFirstAction();
      });
    }
  }

  function handleAmountTipPointerEnter(): void {
    clearCloseTimer();
    clearAmtTipCloseTimer();
  }

  function handleAmountTipPointerLeave(): void {
    if (!pinnedTipPeerId && hoveredTipPeerId) {
      scheduleAmtTipClose(hoveredTipPeerId);
    }
    if (!pinnedMemberId && hoveredMemberId) {
      scheduleHoverClose(hoveredMemberId);
    }
  }

  function handleAmountTipFocusOut(e: FocusEvent): void {
    const nextTarget = e.relatedTarget as Node | null;
    if (nextTarget && amountTipEl?.contains(nextTarget)) return;
    const tipPeer = activeTipPeerId;
    if (tipPeer && nextTarget && amountTriggerEls.get(tipPeer)?.contains(nextTarget)) return;
    if (nextTarget && popoverEl?.contains(nextTarget)) {
      closeAmountTip(false);
      return;
    }
    const activeId = desktopActiveMemberId;
    if (activeId && nextTarget && rowElements.get(activeId)?.contains(nextTarget)) {
      closeAmountTip(false);
      return;
    }
    if (nextTarget) {
      closeDesktopPopover(false);
    } else if (!pinnedTipPeerId) {
      hoveredTipPeerId = null;
    }
  }

  function handleAmountTipKeydown(e: KeyboardEvent): void {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      if (!amountTipEl) return;
      const actions = Array.from(
        amountTipEl.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'),
      );
      if (actions.length === 0) return;
      const currentIdx = actions.indexOf(document.activeElement as HTMLButtonElement);
      const delta = e.key === 'ArrowDown' ? 1 : -1;
      const nextIdx =
        currentIdx < 0
          ? delta > 0
            ? 0
            : actions.length - 1
          : (currentIdx + delta + actions.length) % actions.length;
      actions[nextIdx]?.focus({ preventScroll: true });
      return;
    }

    if (e.key === 'ArrowRight') {
      e.preventDefault();
      e.stopPropagation();
      closeAmountTip(true);
    }
  }

  function handlePeerSettleClick(row: MemberRowView, peer: CounterpartyGroup): void {
    if (disableSettleActions) return;
    if (!peer.isMultiCurrency) {
      const onlyItem = peer.items[0];
      if (onlyItem) {
        handleSettleTransferItem(row.member, onlyItem);
      }
      return;
    }

    const key = peerCompositeKey(row.member.member_id, peer.peerId);
    if (effectiveMobile) {
      mobileExpandedPeerKey = mobileExpandedPeerKey === key ? null : key;
      return;
    }

    closeAmountTip(false);
    openSettleStripKey = openSettleStripKey === key ? null : key;
    if (openSettleStripKey === key) {
      void tick().then(() => updatePopoverPosition(desktopActiveMemberId));
    }
  }

  function handleSettleTransferItem(
    member: UnifiedMemberSummary,
    item: CounterpartyTransferItem,
  ): void {
    if (disableSettleActions) return;
    if (item.direction === 'owes' && item.owesItem) {
      handleSettleOwes(member, item.owesItem);
    } else if (item.direction === 'owed_by' && item.owedByItem) {
      handleSettleOwedBy(member, item.owedByItem);
    }
  }

  function handleSettleOwes(member: UnifiedMemberSummary, item: UnifiedOwesItem): void {
    closeDesktopPopover(false);
    onOpenSettleTransfer({
      from_member_id: member.member_id,
      from_name: member.display_name,
      to_member_id: item.to_member_id,
      to_name: item.to_display_name,
      to_payment_method: item.to_payment_method,
      to_payment_handle: item.to_payment_handle,
      currency: item.currency,
      amount_minor: item.amount_minor,
      formatted: item.formatted,
      mode: item.mode,
    });
  }

  function handleSettleOwedBy(member: UnifiedMemberSummary, item: UnifiedOwedByItem): void {
    closeDesktopPopover(false);
    onOpenSettleTransfer({
      from_member_id: item.from_member_id,
      from_name: item.from_display_name,
      to_member_id: member.member_id,
      to_name: member.display_name,
      to_payment_method: member.payment_method,
      to_payment_handle: member.payment_handle,
      currency: item.currency,
      amount_minor: item.amount_minor,
      formatted: item.formatted,
      mode: item.mode,
    });
  }

  async function handleVoid(s: Settlement): Promise<void> {
    if (voidingId) return;
    voidingId = s.id;
    try {
      await onVoidSettlement(s);
    } finally {
      voidingId = null;
    }
  }

  // Sync mobile viewport breakpoint cleanly
  $effect(() => {
    if (typeof window === 'undefined') return;
    const mq = window.matchMedia('(max-width: 767px)');
    const sync = () => {
      isMobile = mq.matches;
    };
    sync();
    mq.addEventListener('change', sync);
    return () => {
      mq.removeEventListener('change', sync);
      clearCloseTimer();
      clearAmtTipCloseTimer();
    };
  });

  // Clear opposite mode's transient state whenever effectiveMobile flips
  $effect(() => {
    if (effectiveMobile) {
      closeDesktopPopover(false);
    } else {
      mobileExpandedId = null;
      mobileExpandedPeerKey = null;
    }
  });

  // Immediately close any open popover or mobile accordion whenever the panel is hidden/collapsed
  $effect(() => {
    if (hidden) {
      closeDesktopPopover(false);
      mobileExpandedId = null;
      mobileExpandedPeerKey = null;
      spendBreakdownOpen = false;
    }
  });

  // Clear inline settle strip when settle actions are hidden or inert
  $effect(() => {
    if (disableSettleActions && openSettleStripKey) {
      openSettleStripKey = null;
    }
  });

  // Reset transient expanded/popover state when switching groups or when a member settles out
  let lastGroupId = '';
  $effect(() => {
    const gid = group.id;
    if (gid !== lastGroupId) {
      lastGroupId = gid;
      closeDesktopPopover(false);
      mobileExpandedId = null;
      mobileExpandedPeerKey = null;
      spendBreakdownOpen = false;
    }
  });

  // Auto-collapse spend breakdown if group no longer has multi-currency spend
  $effect(() => {
    if (headerSpendInfo.extraCount === 0 && spendBreakdownOpen) {
      spendBreakdownOpen = false;
    }
  });

  // Capture Escape to collapse spend breakdown before dismissing the Balances panel
  $effect(() => {
    if (!spendBreakdownOpen || hidden) return;
    const handleEscape = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (document.querySelector(SPEND_DRAWER_BLOCKING_OVERLAY_SELECTOR)) {
        return;
      }
      e.preventDefault();
      e.stopPropagation();
      spendBreakdownOpen = false;
      spendBtnEl?.focus({ preventScroll: true });
    };
    window.addEventListener('keydown', handleEscape, true);
    return () => {
      window.removeEventListener('keydown', handleEscape, true);
    };
  });

  // Close amount tip & inline settle strip when switching active desktop member
  let lastDesktopMemberId: string | null = null;
  $effect(() => {
    const current = desktopActiveMemberId;
    if (current !== lastDesktopMemberId) {
      lastDesktopMemberId = current;
      closeAmountTip(false);
      openSettleStripKey = null;
    }
  });

  $effect(() => {
    const map = involvedById;
    if (pinnedMemberId && !map.has(pinnedMemberId)) pinnedMemberId = null;
    if (hoveredMemberId && !map.has(hoveredMemberId)) hoveredMemberId = null;
    if (focusedMemberId && !map.has(focusedMemberId)) focusedMemberId = null;
    if (mobileExpandedId && !map.has(mobileExpandedId)) {
      mobileExpandedId = null;
      mobileExpandedPeerKey = null;
    }
  });

  // Prune stale peer-level desktop tip and inline settle strip state on live balance refreshes
  $effect(() => {
    const activeRow = desktopActiveRow;
    if (pinnedTipPeerId && !activeRow?.peersById.get(pinnedTipPeerId)?.hasBreakdown) {
      pinnedTipPeerId = null;
    }
    if (hoveredTipPeerId && !activeRow?.peersById.get(hoveredTipPeerId)?.hasBreakdown) {
      hoveredTipPeerId = null;
    }
    if (openSettleStripKey) {
      const sepIdx = openSettleStripKey.indexOf(':');
      const memberId = sepIdx >= 0 ? openSettleStripKey.slice(0, sepIdx) : '';
      const peerId = sepIdx >= 0 ? openSettleStripKey.slice(sepIdx + 1) : '';
      const peer =
        activeRow && activeRow.member.member_id === memberId
          ? activeRow.peersById.get(peerId)
          : undefined;
      if (!peer || !peer.isMultiCurrency) {
        openSettleStripKey = null;
      }
    }
  });

  // Prune stale mobile inline peer breakdown state on live balance refreshes
  $effect(() => {
    if (!mobileExpandedPeerKey) return;
    const expandedRow = mobileExpandedId ? involvedById.get(mobileExpandedId) : undefined;
    const sepIdx = mobileExpandedPeerKey.indexOf(':');
    const memberId = sepIdx >= 0 ? mobileExpandedPeerKey.slice(0, sepIdx) : '';
    const peerId = sepIdx >= 0 ? mobileExpandedPeerKey.slice(sepIdx + 1) : '';
    const peer =
      expandedRow && expandedRow.member.member_id === memberId
        ? expandedRow.peersById.get(peerId)
        : undefined;
    if (!peer || !peer.hasBreakdown) {
      mobileExpandedPeerKey = null;
    }
  });

  // Position amount breakdown tip cleanly whenever opened or its contents change
  $effect(() => {
    const tipPeerId = activeTipPeerId;
    const tipPeer = activeTipPeer;
    if (!tipPeerId || !tipPeer || effectiveMobile || hidden) return;

    void tipPeer.items.length;
    updateAmountTipPosition(tipPeerId);
    void tick().then(() => updateAmountTipPosition(tipPeerId));
  });

  // Position popover & bind capture-phase Escape + outside-click + scroll/resize listeners
  $effect(() => {
    const activeId = desktopActiveMemberId;
    const activeRow = desktopActiveRow;
    if (!activeId || !activeRow || hidden) return;

    // Track breakdown list counts so live balance updates re-clamp height cleanly
    void activeRow.owedByPeers.length;
    void activeRow.owesPeers.length;
    void activeRow.member.currency_nets.length;
    void openSettleStripKey;

    // Synchronously compute initial position (avoiding any 1-frame unpositioned/stale flash),
    // then refine vertical clamping once DOM layout settles.
    updatePopoverPosition(activeId);
    void tick().then(() => updatePopoverPosition(activeId));

    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (amountTipEl?.contains(target)) return;
      if (popoverEl?.contains(target)) {
        if (pinnedTipPeerId) {
          const triggerEl = amountTriggerEls.get(pinnedTipPeerId);
          if (!triggerEl?.contains(target)) {
            closeAmountTip(false);
          }
        }
        return;
      }
      const activeRowEl = rowElements.get(activeId);
      if (activeRowEl?.contains(target)) return;
      closeDesktopPopover(false);
    };

    const handleEscapeCapture = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector(HIGHER_OVERLAY_SELECTOR)) return;
        e.preventDefault();
        e.stopPropagation();
        if (activeTipPeerId) {
          closeAmountTip(true);
          return;
        }
        if (openSettleStripKey) {
          const prevKey = openSettleStripKey;
          openSettleStripKey = null;
          settleTriggerEls.get(prevKey)?.focus({ preventScroll: true });
          return;
        }
        closeDesktopPopover(true);
      }
    };

    const handleResize = () => {
      updatePopoverPosition(activeId);
      if (activeTipPeerId) {
        updateAmountTipPosition(activeTipPeerId);
      }
    };

    const handleScroll = (e: Event) => {
      if (e.target instanceof Node && amountTipEl?.contains(e.target)) return;
      if (e.target instanceof Node && popoverEl?.contains(e.target)) {
        if (activeTipPeerId) {
          updateAmountTipPosition(activeTipPeerId);
        }
        return;
      }
      updatePopoverPosition(activeId);
      if (activeTipPeerId) {
        updateAmountTipPosition(activeTipPeerId);
      }
    };

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleEscapeCapture, true);
    window.addEventListener('resize', handleResize, { passive: true });
    window.addEventListener('scroll', handleScroll, { capture: true, passive: true });

    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleEscapeCapture, true);
      window.removeEventListener('resize', handleResize);
      window.removeEventListener('scroll', handleScroll, true);
    };
  });

  // On mobile, Escape collapses a peer breakdown first, then the member accordion before dismissing the sheet
  $effect(() => {
    const expandedId = effectiveMobile && !hidden ? mobileExpandedId : null;
    if (!expandedId) return;

    const handleEscapeCapture = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector(HIGHER_OVERLAY_SELECTOR)) return;
        e.preventDefault();
        e.stopPropagation();
        if (mobileExpandedPeerKey) {
          mobileExpandedPeerKey = null;
          return;
        }
        mobileExpandedId = null;
        rowElements.get(expandedId)?.focus({ preventScroll: true });
      }
    };

    window.addEventListener('keydown', handleEscapeCapture, true);
    return () => {
      window.removeEventListener('keydown', handleEscapeCapture, true);
    };
  });
</script>

{#snippet peerLedgerRow(row: MemberRowView, peer: CounterpartyGroup)}
  <div class="bp-ledger-row">
    <div class="bp-ledger-main">
      <span
        class={['bp-peer-avatar', peer.unclaimed && 'unclaimed']}
        style="--peer-color: {peer.avatarColor}"
        aria-hidden="true"
      >
        {peer.initials}
      </span>
      <span class="bp-peer-name" title={peer.rawDisplayName}>
        {peer.displayName}
      </span>

      <div class="bp-ledger-right">
        {#if !peer.hasBreakdown}
          <span
            class="bp-amt-static mono-num {peer.tone === 'pos'
              ? 'text-pos'
              : peer.tone === 'neg'
                ? 'text-neg'
                : 'text-secondary'}"
          >
            {formatMinor(peer.items[0].amount_minor, defaultCurrency)}
          </span>
        {:else}
          <button
            {@attach registerAmountTrigger(peer.peerId)}
            type="button"
            class="bp-amt-trigger mono-num {peer.tone === 'pos'
              ? 'text-pos'
              : peer.tone === 'neg'
                ? 'text-neg'
                : 'text-secondary'} {isPeerTipOpen(peer) || isPeerMobileOpen(row, peer)
              ? 'open'
              : ''}"
            aria-label={formatPeerAmountAriaLabel(peer)}
            aria-expanded={effectiveMobile ? isPeerMobileOpen(row, peer) : isPeerTipOpen(peer)}
            aria-controls={effectiveMobile
              ? isPeerMobileOpen(row, peer)
                ? mobilePeerDomId(row.member.member_id, peer.peerId)
                : undefined
              : isPeerTipOpen(peer)
                ? amtTipDomId(row.member.member_id, peer.peerId)
                : undefined}
            aria-haspopup={!effectiveMobile ? 'dialog' : undefined}
            onpointerenter={(e) => handleAmountTriggerPointerEnter(peer.peerId, e)}
            onpointerleave={(e) => handleAmountTriggerPointerLeave(peer.peerId, e)}
            onfocus={() => handleAmountTriggerFocus(peer.peerId)}
            onfocusout={(e) => handleAmountTriggerFocusOut(peer.peerId, e)}
            onkeydown={(e) => handleAmountTriggerKeydown(peer.peerId, e)}
            onclick={() => void handleAmountTriggerClick(row.member.member_id, peer.peerId)}
          >
            {#if peer.hasConverted}
              <span class="bp-amt-trigger-val">
                <span class="bp-amt-prefix">≈</span>{formatMinor(
                  Math.abs(peer.convertedNetMinor),
                  defaultCurrency,
                )}
              </span>
              {#if peer.unconvertedItems.length > 0}
                <span class="bp-amt-unconv-tag">
                  +{peer.unconvertedItems.length === 1
                    ? peer.unconvertedItems[0].currency
                    : `${peer.unconvertedItems.length} unconv.`}
                </span>
              {/if}
            {:else if peer.unconvertedItems[0] ?? peer.items[0]}
              <span class="bp-amt-trigger-val">
                {formatMinor(
                  (peer.unconvertedItems[0] ?? peer.items[0]).amount_minor,
                  (peer.unconvertedItems[0] ?? peer.items[0]).currency,
                )}
              </span>
              <span class="bp-amt-unconv-tag">
                {peer.unconvertedItems.length > 1
                  ? `+${peer.unconvertedItems.length - 1} unconv.`
                  : 'unconv.'}
              </span>
            {/if}
          </button>
        {/if}

        {#if !hideSettle}
          {#if inertSettle}
            <button
              type="button"
              data-demo="bp-settle-{peer.peerId}"
              class="bp-settle-btn bp-settle-inert"
              aria-disabled="true"
              tabindex={-1}
              onclick={(e) => {
                e.preventDefault();
              }}
            >
              Settle
            </button>
          {:else}
            <button
              {@attach registerSettleTrigger(peerCompositeKey(row.member.member_id, peer.peerId))}
              type="button"
              data-demo="bp-settle-{peer.peerId}"
              class="bp-settle-btn {isPeerStripOpen(row, peer) ||
              (isPeerMobileOpen(row, peer) && peer.isMultiCurrency)
                ? 'open'
                : ''}"
              aria-expanded={peer.isMultiCurrency
                ? effectiveMobile
                  ? isPeerMobileOpen(row, peer)
                  : isPeerStripOpen(row, peer)
                : undefined}
              aria-controls={peer.isMultiCurrency
                ? effectiveMobile
                  ? isPeerMobileOpen(row, peer)
                    ? mobilePeerDomId(row.member.member_id, peer.peerId)
                    : undefined
                  : isPeerStripOpen(row, peer)
                    ? settleStripDomId(row.member.member_id, peer.peerId)
                    : undefined
                : undefined}
              aria-label={peer.isMultiCurrency
                ? `Choose currency to settle with ${peer.rawDisplayName}`
                : formatItemSettleAriaLabel(row.member, peer, peer.items[0])}
              onclick={() => handlePeerSettleClick(row, peer)}
            >
              Settle
            </button>
          {/if}
        {/if}
      </div>
    </div>

    {#if !disableSettleActions && isPeerStripOpen(row, peer)}
      <div
        id={settleStripDomId(row.member.member_id, peer.peerId)}
        class="bp-settle-strip"
        role="group"
        aria-label="Settle with {peer.rawDisplayName} by currency"
      >
        <span class="bp-settle-strip-label">Settle in:</span>
        <div class="bp-settle-chips">
          {#each peer.items as item (item.key)}
            <button
              type="button"
              data-demo="bp-settle-chip-{item.currency}"
              class="bp-settle-chip mono-num {item.direction === 'owed_by' ? 'pos' : 'neg'}"
              title={formatSettleChipTooltip(item)}
              aria-label={formatItemSettleAriaLabel(row.member, peer, item)}
              onclick={() => handleSettleTransferItem(row.member, item)}
            >
              <span>{formatSettleChipLabel(row, peer, item)}</span>
              <span class="bp-chip-arrow" aria-hidden="true">↗</span>
            </button>
          {/each}
        </div>
      </div>
    {/if}

    {#if isPeerMobileOpen(row, peer)}
      <div
        id={mobilePeerDomId(row.member.member_id, peer.peerId)}
        class="bp-mobile-peer-bd"
        role="region"
        aria-label="{peer.rawDisplayName} currency breakdown"
      >
        {#each peer.items as item (item.key)}
          <div class="bp-mobile-cur-row">
            <div class="bp-mobile-cur-info">
              <div class="bp-mobile-cur-top">
                <span
                  class="bp-mobile-cur-amt mono-num {item.direction === 'owed_by'
                    ? 'text-pos'
                    : 'text-neg'}"
                >
                  {formatMinor(signedOriginalMinor(item), item.currency, { signed: true })}
                </span>
                <span class="bp-mobile-cur-code {item.currency === defaultCurrency ? 'def' : ''}">
                  {item.currency}
                </span>
                {#if item.direction !== peer.section}
                  <span
                    class="bp-dir-pill {item.direction === 'owes' ? 'neg' : 'pos'}"
                  >
                    {oppositeDirectionBadge(row, peer, item)}
                  </span>
                {/if}
              </div>
              {#if item.currency !== defaultCurrency}
                {#if item.converted_minor != null}
                  <span class="bp-mobile-cur-fx mono-num">
                    ≈ {formatMinor(signedConvertedMinor(item), defaultCurrency, {
                      signed: item.converted_minor !== 0,
                    })}
                  </span>
                {:else}
                  <span class="bp-mobile-cur-unconv">unconv.</span>
                {/if}
              {/if}
            </div>

            {#if !disableSettleActions}
              <button
                type="button"
                data-demo="bp-settle-chip-{item.currency}"
                class="bp-settle-btn bp-mobile-cur-settle"
                aria-label={formatItemSettleAriaLabel(row.member, peer, item)}
                onclick={() => handleSettleTransferItem(row.member, item)}
              >
                Settle
              </button>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </div>
{/snippet}

{#snippet breakdownContent(row: MemberRowView)}
  <div class="bp-bd-body">
    {#if row.isDirectPassThrough}
      <p class="bp-bd-hint">
        {hideModeToggle
          ? 'Net zero overall — transfers still open.'
          : 'Net zero overall — direct transfers still open.'}
      </p>
    {/if}

    {#if !hideSubAmounts && row.hasForeignOrMultiCurrency && row.member.currency_nets.length > 0}
      <div class="bp-bd-cur-inline" aria-label="Net by currency">
        {#each row.member.currency_nets as cn, i (cn.currency)}
          {#if i > 0}
            <span class="bp-bd-cur-sep" aria-hidden="true">·</span>
          {/if}
          <span
            class="bp-bd-cur-item mono-num {cn.currency !== defaultCurrency ? 'foreign' : ''} {cn.converted_minor == null ? 'unconv' : ''}"
            title={formatCurrencyNetTooltip(cn, defaultCurrency)}
          >
            {formatMinor(cn.net_minor, cn.currency, { signed: cn.net_minor !== 0 })}
          </span>
        {/each}
      </div>
    {/if}

    {#if row.owedByPeers.length > 0}
      <div class="bp-bd-group">
        <div class="bp-bd-group-header">
          <span class="bp-bd-section-label">Owed by</span>
          <span class="bp-bd-header-meta">
            {#if !simplifyEnabled && !hideModeToggle}
              <span class="bp-bd-mode-tag">direct</span>
            {/if}
            <span class="bp-bd-section-count mono-num">{row.owedByPeers.length}</span>
          </span>
        </div>
        <div class="bp-ledger-list">
          {#each row.owedByPeers as peer (peer.peerId)}
            {@render peerLedgerRow(row, peer)}
          {/each}
        </div>
      </div>
    {/if}

    {#if row.owesPeers.length > 0}
      <div class="bp-bd-group">
        <div class="bp-bd-group-header">
          <span class="bp-bd-section-label">Owes</span>
          <span class="bp-bd-header-meta">
            {#if !simplifyEnabled && !hideModeToggle && row.owedByPeers.length === 0}
              <span class="bp-bd-mode-tag">direct</span>
            {/if}
            <span class="bp-bd-section-count mono-num">{row.owesPeers.length}</span>
          </span>
        </div>
        <div class="bp-ledger-list">
          {#each row.owesPeers as peer (peer.peerId)}
            {@render peerLedgerRow(row, peer)}
          {/each}
        </div>
      </div>
    {/if}

    {#if row.owedByPeers.length === 0 && row.owesPeers.length === 0}
      <p class="bp-bd-empty">No pending transfers.</p>
    {/if}
  </div>
{/snippet}

<div
  bind:this={panelEl}
  class="bp-root {forceMobile ? 'bp-force-mobile' : ''} {compact ? 'bp-compact' : ''}"
>
  <!-- Panel Header -->
  <header class="bp-header" data-sheet-drag>
    <div class="bp-header-left">
      <span class="bp-title">Balances</span>
      {#if headerSpendInfo.hasSpend}
        {#if headerSpendInfo.extraCount > 0}
          <button
            bind:this={spendBtnEl}
            type="button"
            class="bp-total-spend-btn mono-num {spendBreakdownOpen ? 'open' : ''}"
            title={headerSpendInfo.tooltip}
            aria-expanded={spendBreakdownOpen}
            aria-controls="bp-spend-bd-{instanceId}"
            aria-label="Total spend {headerSpendInfo.formatted} plus {headerSpendInfo.extraCount} more {headerSpendInfo.extraCount === 1 ? 'currency' : 'currencies'}. Toggle breakdown."
            onclick={() => (spendBreakdownOpen = !spendBreakdownOpen)}
          >
            <span>{headerSpendInfo.formatted}</span>
            <span class="bp-spend-extra">+{headerSpendInfo.extraCount}</span>
            <Icon name={spendBreakdownOpen ? 'chevron-up' : 'chevron-down'} size={11} class="bp-spend-chev" />
          </button>
        {:else}
          <span class="bp-total-spend mono-num" title={headerSpendInfo.tooltip}>
            {headerSpendInfo.formatted}
          </span>
        {/if}
      {/if}
    </div>
    {#if onClose}
      <button
        type="button"
        class="bp-close-btn"
        aria-label={effectiveMobile ? 'Close balances panel' : 'Hide balances panel (B)'}
        title={effectiveMobile ? 'Close balances' : 'Hide balances (B)'}
        onclick={onClose}
      >
        {#if !effectiveMobile}
          <kbd>B</kbd>
        {/if}
        <Icon name="x" size={14} />
      </button>
    {/if}
  </header>

  {#if spendBreakdownOpen && headerSpendInfo.breakdown.length > 1}
    <div
      id="bp-spend-bd-{instanceId}"
      class="bp-spend-drawer"
      role="region"
      aria-label="Total spend by currency"
    >
      <div class="bp-spend-drawer-head">
        <span class="bp-spend-drawer-label">Total spend</span>
        <span class="bp-spend-drawer-count mono-num">
          {headerSpendInfo.breakdown.length} currencies
        </span>
      </div>
      <div class="bp-spend-drawer-list">
        {#each headerSpendInfo.breakdown as item (item.currency)}
          <div class="bp-spend-drawer-row">
            <span class="bp-spend-drawer-code {item.isDefault ? 'def' : ''}">
              {item.currency}
            </span>
            <span class="bp-spend-drawer-amt mono-num">{item.formatted}</span>
          </div>
        {/each}
      </div>
    </div>
  {/if}

  <div bind:this={scrollEl} class="bp-scroll" data-sheet-scroll>
    {#if loading && !balances}
      <div class="bp-loading" aria-label="Loading balances">
        <div class="bp-sk-row">
          <div class="bp-sk-avatar"></div>
          <div class="bp-sk-line"></div>
          <div class="bp-sk-amt"></div>
        </div>
        <div class="bp-sk-row">
          <div class="bp-sk-avatar"></div>
          <div class="bp-sk-line short"></div>
          <div class="bp-sk-amt"></div>
        </div>
        <div class="bp-sk-row">
          <div class="bp-sk-avatar"></div>
          <div class="bp-sk-line"></div>
          <div class="bp-sk-amt"></div>
        </div>
      </div>
    {:else if involvedMembers.length === 0}
      <div class="bp-settled-wrap">
        <div class="bp-settled-empty">
          <span class="bp-settled-icon" aria-hidden="true">
            <Icon name="check-circle" size={16} strokeWidth={1.9} />
          </span>
          <div class="bp-settled-copy">
            <span class="bp-settled-title">All settled up</span>
            <span class="bp-settled-sub">No open balances in this group.</span>
          </div>
        </div>

        {#if !hideModeToggle}
          <div class="bp-panel-meta">
            {#if onOpenGroupSettings}
              <button
                type="button"
                class="bp-routing-btn"
                title="Debt routing mode — open Group defaults"
                onclick={onOpenGroupSettings}
              >
                <Icon name="arrow-left-right" size={11} />
                <span>{simplifyEnabled ? 'Simplified debts' : 'Direct debts'}</span>
                <Icon name="chevron-right" size={11} class="bp-routing-chev" />
              </button>
            {:else}
              <div class="bp-routing-static">
                <Icon name="arrow-left-right" size={11} />
                <span>{simplifyEnabled ? 'Simplified debts' : 'Direct debts'}</span>
              </div>
            {/if}
          </div>
        {/if}
      </div>
    {:else}
      <section class="bp-unified-section" aria-label="Member balances">
        <div class="bp-member-list">
          {#each involvedMembers as row, idx (row.member.member_id)}
            <div class="bp-member-item">
              <button
                {@attach registerRow(row.member.member_id)}
                type="button"
                data-demo="bp-member-{row.member.member_id}"
                class="bp-member-btn {(effectiveMobile
                  ? mobileExpandedId === row.member.member_id
                  : desktopActiveMemberId === row.member.member_id)
                  ? 'active'
                  : ''} {!effectiveMobile && pinnedMemberId === row.member.member_id ? 'pinned' : ''}"
                aria-expanded={effectiveMobile
                  ? mobileExpandedId === row.member.member_id
                  : desktopActiveMemberId === row.member.member_id}
                aria-controls={(effectiveMobile
                  ? mobileExpandedId === row.member.member_id
                  : desktopActiveMemberId === row.member.member_id)
                  ? row.breakdownId
                  : undefined}
                aria-haspopup={!effectiveMobile ? 'dialog' : undefined}
                onpointerenter={(e) => handleRowPointerEnter(row.member.member_id, e)}
                onpointerleave={(e) => handleRowPointerLeave(row.member.member_id, e)}
                onfocus={() => handleRowFocus(row.member.member_id)}
                onfocusout={(e) => handleRowFocusOut(row.member.member_id, e)}
                onkeydown={(e) => handleRowKeydown(row.member.member_id, idx, e)}
                onclick={() => void handleRowClick(row.member.member_id)}
              >
                <span class="bp-member-left">
                  <span class={['bp-avatar', row.unclaimed && 'unclaimed']} aria-hidden="true">
                    <span class="bp-avatar-initials">{row.initials}</span>
                    {#if !row.unclaimed}
                      <span
                        class="bp-avatar-dot"
                        style="background: {row.avatarColor}"
                      ></span>
                    {/if}
                  </span>
                  <span class="bp-member-identity">
                    <span class="bp-member-name-row">
                      <span class="bp-member-name" title={row.member.display_name}>
                        {row.member.display_name}
                      </span>
                      {#if shouldShowYouTag(row)}
                        <span class="bp-you-tag">you</span>
                      {/if}
                    </span>
                    {#if row.sublabel}
                      <span class="bp-member-sub">{row.sublabel}</span>
                    {/if}
                  </span>
                </span>

                <span class="bp-member-right">
                  <span
                    class="bp-member-amt mono-num {row.tone === 'pos'
                      ? 'text-pos'
                      : row.tone === 'neg'
                        ? 'text-neg'
                        : row.tone === 'muted'
                          ? 'text-muted'
                          : 'text-secondary'}"
                  >
                    {#if row.primaryAmountPrefix}
                      <span class="bp-amt-prefix">{row.primaryAmountPrefix}</span>
                    {/if}{row.primaryAmountText}
                  </span>
                  {#if row.rightNote}
                    <span class="bp-member-right-note {row.rightNoteWarn ? 'warn' : ''}">
                      {row.rightNote}
                    </span>
                  {/if}
                </span>

                {#if effectiveMobile}
                  <span
                    class="bp-mobile-chevron {mobileExpandedId === row.member.member_id ? 'open' : ''}"
                    aria-hidden="true"
                  >
                    <Icon name="chevron-down" size={13} />
                  </span>
                {/if}
              </button>

              {#if effectiveMobile && mobileExpandedId === row.member.member_id}
                <div
                  id={row.breakdownId}
                  class="bp-inline-breakdown"
                  role="region"
                  aria-label="{row.member.display_name} balance breakdown"
                >
                  {@render breakdownContent(row)}
                </div>
              {/if}
            </div>
          {/each}
        </div>

        {#if fxFootnote || !hideModeToggle}
          <div class="bp-panel-meta">
            {#if fxFootnote}
              <div
                class="bp-fx-footnote {fxFootnote.kind}"
                title={fxFootnote.tooltip || undefined}
              >
                <Icon
                  name={fxFootnote.kind === 'warn' ? 'alert-circle' : 'info'}
                  size={12}
                />
                <span>{fxFootnote.text}</span>
              </div>
            {/if}

            {#if !hideModeToggle}
              {#if onOpenGroupSettings}
                <button
                  type="button"
                  class="bp-routing-btn"
                  title="Debt routing mode — open Group defaults"
                  onclick={onOpenGroupSettings}
                >
                  <Icon name="arrow-left-right" size={11} />
                  <span>{simplifyEnabled ? 'Simplified debts' : 'Direct debts'}</span>
                  <Icon name="chevron-right" size={11} class="bp-routing-chev" />
                </button>
              {:else}
                <div class="bp-routing-static">
                  <Icon name="arrow-left-right" size={11} />
                  <span>{simplifyEnabled ? 'Simplified debts' : 'Direct debts'}</span>
                </div>
              {/if}
            {/if}
          </div>
        {/if}
      </section>
    {/if}

    <!-- Recent Settlements Collapsible Section -->
    {#if !disableSettleActions}
      <section class="bp-recent-section">
        <button
          type="button"
          class="bp-recent-toggle"
          aria-expanded={recentOpen}
          onclick={() => (recentOpen = !recentOpen)}
        >
          <span class="bp-recent-label">
            <span>Recent settlements</span>
            {#if activeSettlements.length > 0}
              <span class="bp-sub-count mono-num">{activeSettlements.length}</span>
            {/if}
          </span>
          <Icon name={recentOpen ? 'chevron-up' : 'chevron-down'} size={13} />
        </button>

        {#if recentOpen}
          {#if activeSettlements.length === 0}
            <p class="bp-recent-empty">No settlements recorded yet.</p>
          {:else}
            <div class="bp-recent-list">
              {#each activeSettlements as s (s.id)}
                <div class="bp-recent-row">
                  <div class="bp-recent-main">
                    <div class="bp-recent-names">
                      <span>{memberLabel(s.from_member_id)}</span>
                      <span class="bp-t-arrow" aria-hidden="true">→</span>
                      <span>{memberLabel(s.to_member_id)}</span>
                    </div>
                    <div class="bp-recent-meta">
                      <span class="mono-num bp-recent-amt">
                        {formatMinor(s.amount_minor, s.currency)}
                      </span>
                      <span class="bp-meta-dot">·</span>
                      <span>{formatMethodLabel(s.payment_method)}</span>
                      {#if s.created_at}
                        <span class="bp-meta-dot">·</span>
                        <span>{formatShortTimestamp(s.created_at)}</span>
                      {/if}
                    </div>
                    {#if s.note?.trim()}
                      <p class="bp-recent-note" title={s.note.trim()}>
                        {s.note.trim()}
                      </p>
                    {/if}
                  </div>
                  <button
                    type="button"
                    class="bp-void-btn"
                    disabled={voidingId === s.id}
                    title="Void settlement"
                    aria-label="Void {formatMinor(s.amount_minor, s.currency)} settlement from {memberLabel(s.from_member_id)} to {memberLabel(s.to_member_id)}"
                    onclick={() => void handleVoid(s)}
                  >
                    <Icon name="undo" size={11} />
                    <span>{voidingId === s.id ? '...' : 'Void'}</span>
                  </button>
                </div>
              {/each}
            </div>
          {/if}
        {/if}
      </section>
    {/if}
  </div>
</div>

<!-- Desktop Portaled Hover/Focus Breakdown Popover -->
{#if desktopActiveRow && !effectiveMobile}
  <div
    {@attach portal}
    bind:this={popoverEl}
    id={desktopActiveRow.breakdownId}
    class="bp-breakdown-popover"
    style={popoverStyle}
    role="dialog"
    aria-modal="false"
    aria-label="{desktopActiveRow.member.display_name} balance breakdown"
    tabindex="-1"
    onpointerenter={handlePopoverPointerEnter}
    onpointerleave={handlePopoverPointerLeave}
    onfocusout={handlePopoverFocusOut}
    onkeydown={handlePopoverKeydown}
  >
    <div class="bp-pop-header">
      <div class="bp-pop-title-group">
        <span class="bp-pop-name" title={desktopActiveRow.member.display_name}>
          {desktopActiveRow.member.display_name}
        </span>
        {#if shouldShowYouTag(desktopActiveRow)}
          <span class="bp-you-tag">you</span>
        {/if}
      </div>
      <span
        class="bp-pop-net mono-num {desktopActiveRow.tone === 'pos'
          ? 'text-pos'
          : desktopActiveRow.tone === 'neg'
            ? 'text-neg'
            : desktopActiveRow.tone === 'muted'
              ? 'text-muted'
              : 'text-secondary'}"
      >
        {#if desktopActiveRow.primaryAmountPrefix}
          <span class="bp-amt-prefix">{desktopActiveRow.primaryAmountPrefix}</span>
        {/if}{desktopActiveRow.primaryAmountText}
      </span>
    </div>

    <div bind:this={popoverScrollEl} class="bp-pop-scroll">
      {@render breakdownContent(desktopActiveRow)}
    </div>
  </div>
{/if}

<!-- Desktop Portaled Per-Counterparty Currency Breakdown Card -->
{#if desktopActiveRow && activeTipPeer && !effectiveMobile}
  <div
    {@attach portal}
    bind:this={amountTipEl}
    id={amtTipDomId(desktopActiveRow.member.member_id, activeTipPeer.peerId)}
    class="bp-amt-breakdown-tip"
    data-placement={amountTipPlacement}
    style={amountTipStyle}
    role="dialog"
    aria-modal="false"
    aria-label="{activeTipPeer.rawDisplayName} currency breakdown"
    tabindex="-1"
    onpointerenter={handleAmountTipPointerEnter}
    onpointerleave={handleAmountTipPointerLeave}
    onfocusout={handleAmountTipFocusOut}
    onkeydown={handleAmountTipKeydown}
  >
    <div class="bp-tip-head">
      <span class="bp-tip-title" title={activeTipPeer.rawDisplayName}>
        {activeTipPeer.displayName}
      </span>
      <span class="bp-tip-meta">
        {activeTipPeer.items.length > 1
          ? `${activeTipPeer.items.length} currencies`
          : 'Foreign currency'}
      </span>
    </div>

    <div class="bp-tip-list">
      {#each activeTipPeer.items as item (item.key)}
        {#if disableSettleActions}
          <div class="bp-tip-row bp-tip-row-readonly">
            <span class="bp-tip-row-left">
              <span class="bp-tip-code {item.currency === defaultCurrency ? 'def' : ''}">
                {item.currency}
              </span>
              {#if item.direction !== activeTipPeer.section}
                <span class="bp-dir-pill {item.direction === 'owes' ? 'neg' : 'pos'}">
                  {oppositeDirectionBadge(desktopActiveRow, activeTipPeer, item)}
                </span>
              {/if}
            </span>

            <span class="bp-tip-row-right">
              <span class="bp-tip-amt-line">
                <span
                  class="bp-tip-amt mono-num {item.direction === 'owed_by'
                    ? 'text-pos'
                    : 'text-neg'}"
                >
                  {formatMinor(signedOriginalMinor(item), item.currency, { signed: true })}
                </span>
              </span>
              {#if item.currency !== defaultCurrency}
                {#if item.converted_minor != null}
                  <span class="bp-tip-fx mono-num">
                    ≈ {formatMinor(signedConvertedMinor(item), defaultCurrency, {
                      signed: item.converted_minor !== 0,
                    })}
                  </span>
                {:else}
                  <span class="bp-tip-unconv">unconv.</span>
                {/if}
              {/if}
            </span>
          </div>
        {:else}
          <button
            type="button"
            class="bp-tip-row"
            aria-label={formatItemSettleAriaLabel(desktopActiveRow.member, activeTipPeer, item)}
            onclick={() => handleSettleTransferItem(desktopActiveRow.member, item)}
          >
            <span class="bp-tip-row-left">
              <span class="bp-tip-code {item.currency === defaultCurrency ? 'def' : ''}">
                {item.currency}
              </span>
              {#if item.direction !== activeTipPeer.section}
                <span class="bp-dir-pill {item.direction === 'owes' ? 'neg' : 'pos'}">
                  {oppositeDirectionBadge(desktopActiveRow, activeTipPeer, item)}
                </span>
              {/if}
            </span>

            <span class="bp-tip-row-right">
              <span class="bp-tip-amt-line">
                <span
                  class="bp-tip-amt mono-num {item.direction === 'owed_by'
                    ? 'text-pos'
                    : 'text-neg'}"
                >
                  {formatMinor(signedOriginalMinor(item), item.currency, { signed: true })}
                </span>
                <span class="bp-tip-settle-arrow" aria-hidden="true">↗</span>
              </span>
              {#if item.currency !== defaultCurrency}
                {#if item.converted_minor != null}
                  <span class="bp-tip-fx mono-num">
                    ≈ {formatMinor(signedConvertedMinor(item), defaultCurrency, {
                      signed: item.converted_minor !== 0,
                    })}
                  </span>
                {:else}
                  <span class="bp-tip-unconv">unconv.</span>
                {/if}
              {/if}
            </span>
          </button>
        {/if}
      {/each}
    </div>

    {#if activeTipPeer.items.length > 1 && activeTipPeer.hasConverted}
      <div class="bp-tip-foot">
        <span class="bp-tip-foot-label">
          <span>Net</span>
          {#if activeTipPeer.unconvertedItems.length > 0}
            <span class="bp-tip-foot-unconv">
              (+{activeTipPeer.unconvertedItems.length} unconv.)
            </span>
          {/if}
        </span>
        <span
          class="bp-tip-foot-val mono-num {activeTipPeer.tone === 'pos'
            ? 'text-pos'
            : activeTipPeer.tone === 'neg'
              ? 'text-neg'
              : 'text-secondary'}"
        >
          ≈ {formatMinor(activeTipPeer.convertedNetMinor, defaultCurrency, {
            signed: activeTipPeer.convertedNetMinor !== 0,
          })}
        </span>
      </div>
    {/if}
  </div>
{/if}

<style>
  .bp-root {
    width: 100%;
    height: 100%;
    display: flex;
    flex-direction: column;
    background: #fafbfc;
    color: var(--ink-primary);
  }

  .bp-header {
    height: var(--header-height);
    padding: 0 14px 0 16px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-shrink: 0;
  }

  .bp-header-left {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .bp-title {
    font-size: 13px;
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--ink-primary);
    flex-shrink: 0;
  }

  .bp-total-spend {
    font-size: 11.5px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .bp-total-spend-btn {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 2px 6px;
    border-radius: var(--radius-xs);
    border: 1px solid transparent;
    font-size: 11.5px;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    white-space: nowrap;
    min-width: 0;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .bp-total-spend-btn:hover {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  .bp-total-spend-btn.open {
    background: var(--bg-selected);
    border-color: var(--border-selected);
    color: var(--ink-primary);
  }

  .bp-total-spend-btn:focus-visible {
    outline: none;
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  .bp-spend-extra {
    font-size: 10px;
    font-weight: 600;
    color: var(--ink-muted);
  }

  .bp-total-spend-btn.open .bp-spend-extra {
    color: var(--ink-secondary);
  }

  .bp-total-spend-btn :global(.bp-spend-chev) {
    color: var(--ink-muted);
    margin-left: 1px;
  }

  .bp-spend-drawer {
    padding: 8px 16px 10px;
    background: var(--bg-canvas);
    border-bottom: 1px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex-shrink: 0;
  }

  .bp-spend-drawer-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .bp-spend-drawer-label {
    font-size: 10.5px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--ink-muted);
  }

  .bp-spend-drawer-count {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .bp-spend-drawer-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .bp-spend-drawer-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 12px;
  }

  .bp-spend-drawer-code {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: 0.02em;
  }

  .bp-spend-drawer-code.def {
    color: var(--ink-secondary);
    font-weight: 600;
  }

  .bp-spend-drawer-amt {
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .bp-close-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    color: var(--ink-muted);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .bp-close-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .bp-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 10px 10px calc(20px + var(--panel-bottom-inset, 0px));
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  /* Loading Skeleton */
  .bp-loading {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 4px 4px;
  }

  .bp-sk-row {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 6px 4px;
  }

  .bp-sk-avatar {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--bg-subtle);
    flex-shrink: 0;
  }

  .bp-sk-line {
    height: 12px;
    flex: 1;
    border-radius: 4px;
    background: var(--bg-subtle);
  }

  .bp-sk-line.short {
    max-width: 55%;
  }

  .bp-sk-amt {
    width: 48px;
    height: 12px;
    border-radius: 4px;
    background: var(--bg-subtle);
    flex-shrink: 0;
  }

  /* All Settled Empty State */
  .bp-settled-wrap {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .bp-settled-empty {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 14px 12px;
    margin: 2px 2px 0;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .bp-settled-icon {
    width: 28px;
    height: 28px;
    border-radius: 50%;
    background: var(--pos-bg);
    color: var(--pos-ink);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .bp-settled-copy {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  .bp-settled-title {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
    line-height: 1.3;
  }

  .bp-settled-sub {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.3;
  }

  /* Unified Per-Person List */
  .bp-unified-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .bp-member-list {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .bp-member-item {
    display: flex;
    flex-direction: column;
  }

  .bp-member-btn {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 8px;
    border-radius: var(--radius-md);
    border: 1px solid transparent;
    background: transparent;
    text-align: left;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .bp-member-btn:hover {
    background: var(--bg-canvas);
    border-color: var(--border-hairline);
    box-shadow: var(--shadow-xs);
  }

  .bp-member-btn.active {
    background: var(--bg-canvas);
    border-color: var(--border-strong);
    box-shadow: var(--shadow-xs);
  }

  .bp-member-btn.pinned {
    background: var(--bg-selected);
    border-color: var(--border-selected);
  }

  .bp-member-btn:focus-visible {
    outline: none;
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
    background: var(--bg-canvas);
  }

  .bp-member-left {
    display: flex;
    align-items: center;
    gap: 9px;
    min-width: 0;
    flex: 1;
  }

  .bp-avatar {
    position: relative;
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .bp-avatar.unclaimed {
    border: 1px dashed #9ca3af;
  }

  .bp-avatar-initials {
    font-size: 9.5px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1;
  }

  .bp-avatar-dot {
    position: absolute;
    right: -1px;
    bottom: -1px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    border: 1.5px solid #fafbfc;
  }

  .bp-member-btn:hover .bp-avatar-dot,
  .bp-member-btn.active .bp-avatar-dot {
    border-color: var(--bg-canvas);
  }

  .bp-member-btn.pinned .bp-avatar-dot {
    border-color: var(--bg-selected);
  }

  .bp-member-identity {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 1px;
  }

  .bp-member-name-row {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }

  .bp-member-name {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    line-height: 1.3;
  }

  .bp-you-tag {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    border: 1px solid var(--border-subtle);
    padding: 0 4px;
    border-radius: 4px;
    line-height: 1.45;
    flex-shrink: 0;
  }

  .bp-member-sub {
    font-size: 10.5px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    line-height: 1.2;
  }

  .bp-member-right {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 1px;
    flex-shrink: 0;
  }

  .bp-member-amt {
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.3;
    white-space: nowrap;
  }

  .bp-amt-prefix {
    font-weight: 400;
    opacity: 0.72;
    margin-right: 1px;
  }

  .bp-member-right-note {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    line-height: 1.2;
  }

  .bp-member-right-note.warn {
    color: var(--warn-ink);
  }

  .bp-mobile-chevron {
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: transform var(--dur-fast) var(--ease-out);
  }

  .bp-mobile-chevron.open {
    transform: rotate(180deg);
    color: var(--ink-primary);
  }

  /* Mobile Inline Accordion Breakdown */
  .bp-inline-breakdown {
    margin: 4px 2px 6px;
    padding: 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    box-shadow: var(--shadow-xs);
  }

  /* Panel Meta Footer (FX Footnote & Debt Routing Mode) */
  .bp-panel-meta {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  /* FX Status Footnote */
  .bp-fx-footnote {
    display: flex;
    align-items: flex-start;
    gap: 5px;
    padding: 5px 8px;
    border-radius: var(--radius-sm);
    font-size: 11px;
    line-height: 1.35;
    color: var(--ink-muted);
  }

  .bp-fx-footnote :global(.ic) {
    margin-top: 1px;
  }

  .bp-fx-footnote.warn {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  .bp-fx-footnote.stale {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
  }

  .bp-routing-btn,
  .bp-routing-static {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 4px 8px;
    border-radius: var(--radius-sm);
    font-size: 11px;
    line-height: 1.35;
    color: var(--ink-muted);
    align-self: flex-start;
  }

  .bp-routing-btn {
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .bp-routing-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .bp-routing-btn:focus-visible {
    outline: none;
    box-shadow: 0 0 0 2px var(--focus-ring);
    color: var(--ink-primary);
  }

  .bp-routing-btn :global(.bp-routing-chev) {
    opacity: 0.55;
    transition:
      opacity var(--dur-fast) ease,
      transform var(--dur-fast) ease;
  }

  .bp-routing-btn:hover :global(.bp-routing-chev) {
    opacity: 1;
    transform: translateX(1px);
  }

  /* Desktop Portaled Breakdown Popover */
  :global(.bp-breakdown-popover) {
    position: fixed;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background-color: #ffffff;
    background: var(--bg-canvas, #ffffff);
    border: 1px solid var(--border-hairline);
    border-radius: 10px;
    box-shadow: var(--shadow-popover);
    color: var(--ink-primary);
    isolation: isolate;
    outline: none;
    animation: bpPopIn 95ms var(--ease-out);
  }

  /* Invisible hover bridge covering the gap between row and popover */
  :global(.bp-breakdown-popover::after) {
    content: '';
    position: absolute;
    top: 0;
    bottom: 0;
    right: -18px;
    width: 18px;
  }

  @keyframes bpPopIn {
    from {
      transform: translateX(3px) scale(0.985);
    }
    to {
      transform: translateX(0) scale(1);
    }
  }

  :global(.bp-pop-header) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 12px 14px 10px;
    background: var(--bg-canvas, #ffffff);
    border-radius: 10px 10px 0 0;
    border-bottom: 1px solid var(--border-subtle);
    flex-shrink: 0;
  }

  :global(.bp-pop-title-group) {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }

  :global(.bp-pop-name) {
    font-size: 13px;
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.bp-pop-net) {
    font-size: 12.5px;
    font-weight: 600;
    flex-shrink: 0;
  }

  :global(.bp-pop-scroll) {
    overflow-y: auto;
    overscroll-behavior: contain;
    background: var(--bg-canvas, #ffffff);
    border-radius: 0 0 10px 10px;
    padding: 10px 14px 12px;
  }

  /* Shared Breakdown Content (Option A Hairline Ledger inside Popover & Mobile Accordion) */
  :global(.bp-bd-body) {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  :global(.bp-bd-hint) {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.35;
  }

  /* Quiet Single-Line Inline Header Currency Summary */
  :global(.bp-bd-cur-inline) {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 3px 5px;
    font-size: 11px;
    line-height: 1.45;
    color: var(--ink-muted);
    padding-bottom: 2px;
  }

  :global(.bp-bd-cur-item) {
    color: var(--ink-secondary);
    font-weight: 500;
    white-space: nowrap;
  }

  :global(.bp-bd-cur-item.foreign) {
    border-bottom: 1px dotted var(--border-strong);
    cursor: help;
  }

  :global(.bp-bd-cur-item.unconv) {
    color: var(--warn-ink);
    border-bottom-color: color-mix(in srgb, var(--warn-ink) 55%, transparent);
  }

  :global(.bp-bd-cur-sep) {
    color: var(--ink-muted);
    opacity: 0.65;
  }

  :global(.bp-bd-group) {
    display: flex;
    flex-direction: column;
    gap: 0;
  }

  :global(.bp-bd-group-header) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 0 0 6px;
  }

  :global(.bp-bd-section-label) {
    font-size: 10.5px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--ink-muted);
  }

  :global(.bp-bd-header-meta) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  :global(.bp-bd-section-count) {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  :global(.bp-bd-mode-tag) {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    padding: 0 5px;
    border-radius: 4px;
  }

  /* Hairline-Separated Single-Row-Per-Person Ledger */
  :global(.bp-ledger-list) {
    display: flex;
    flex-direction: column;
  }

  :global(.bp-ledger-row) {
    border-top: 1px solid var(--border-subtle);
    padding: 8px 0;
  }

  :global(.bp-ledger-row:last-child) {
    padding-bottom: 2px;
  }

  :global(.bp-ledger-main) {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  :global(.bp-peer-avatar) {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 9.5px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1;
    background: var(--bg-subtle);
    background: color-mix(in srgb, var(--peer-color, #6b7280) 12%, #ffffff);
    color: var(--ink-secondary);
    color: color-mix(in srgb, var(--peer-color, #6b7280) 76%, #111827);
  }

  :global(.bp-peer-avatar.unclaimed) {
    background: var(--bg-subtle);
    border: 1px dashed #9ca3af;
    color: var(--ink-secondary);
  }

  :global(.bp-peer-name) {
    flex: 1;
    min-width: 0;
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    line-height: 1.25;
  }

  :global(.bp-ledger-right) {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
  }

  :global(.bp-amt-static) {
    display: inline-flex;
    align-items: center;
    padding: 2px 2px;
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.25;
    white-space: nowrap;
  }

  :global(.bp-amt-trigger) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 2px;
    border-radius: 4px;
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.25;
    white-space: nowrap;
    transition: background var(--dur-fast) ease;
  }

  :global(.bp-amt-trigger:hover),
  :global(.bp-amt-trigger.open) {
    background: var(--bg-subtle);
  }

  :global(.bp-amt-trigger:focus-visible) {
    outline: none;
    box-shadow: 0 0 0 2px var(--focus-ring);
  }

  :global(.bp-amt-trigger-val) {
    position: relative;
    display: inline-flex;
    align-items: center;
  }

  :global(.bp-amt-trigger-val::after) {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: -2px;
    border-bottom: 1px dotted currentColor;
    border-bottom-color: color-mix(in srgb, currentColor 50%, transparent);
    pointer-events: none;
    transition: border-color var(--dur-fast) ease;
  }

  :global(.bp-amt-trigger:hover .bp-amt-trigger-val::after),
  :global(.bp-amt-trigger.open .bp-amt-trigger-val::after) {
    border-bottom-color: currentColor;
  }

  :global(.bp-amt-unconv-tag) {
    font-family: var(--font-sans);
    font-size: 9.5px;
    font-weight: 500;
    color: var(--warn-ink);
    letter-spacing: 0;
  }

  :global(.bp-bd-empty) {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  :global(.bp-settle-btn) {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    height: 24px;
    padding: 0 8px;
    border-radius: 5px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
    line-height: 1;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  :global(.bp-settle-btn:hover) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  :global(.bp-settle-btn.bp-settle-inert) {
    cursor: default;
  }

  :global(.bp-settle-btn.bp-settle-inert:hover) {
    background: var(--bg-canvas);
    border-color: var(--border-hairline);
    color: var(--ink-secondary);
  }

  :global(.bp-settle-btn.open) {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  :global(.bp-settle-btn.open:hover) {
    background: var(--action-primary-hover);
    border-color: var(--action-primary-hover);
    color: var(--ink-inverse);
  }

  :global(.bp-settle-btn:focus-visible) {
    outline: none;
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  /* Inline Multi-Currency Settle Strip (Desktop) */
  :global(.bp-settle-strip) {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
    margin: 7px 0 1px 30px;
  }

  :global(.bp-settle-strip-label) {
    font-size: 10.5px;
    color: var(--ink-muted);
    margin-right: 1px;
    flex-shrink: 0;
  }

  :global(.bp-settle-chips) {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
  }

  :global(.bp-settle-chip) {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 3px 7px;
    border-radius: 5px;
    font-size: 11px;
    font-weight: 500;
    line-height: 1.25;
    white-space: nowrap;
    transition:
      background var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  :global(.bp-settle-chip.pos) {
    background: var(--pos-bg);
    color: var(--pos-ink);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--pos-border) 85%, transparent);
  }

  :global(.bp-settle-chip.pos:hover) {
    box-shadow: inset 0 0 0 1px var(--pos-ink);
  }

  :global(.bp-settle-chip.neg) {
    background: var(--neg-bg);
    color: var(--neg-ink);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--neg-border) 85%, transparent);
  }

  :global(.bp-settle-chip.neg:hover) {
    box-shadow: inset 0 0 0 1px var(--neg-ink);
  }

  :global(.bp-settle-chip:focus-visible) {
    outline: none;
    box-shadow: 0 0 0 2px var(--focus-ring);
  }

  :global(.bp-chip-arrow) {
    font-family: var(--font-sans);
    font-size: 10px;
    opacity: 0.65;
    transition: opacity var(--dur-fast) ease, transform var(--dur-fast) ease;
  }

  :global(.bp-settle-chip:hover .bp-chip-arrow),
  :global(.bp-settle-chip:focus-visible .bp-chip-arrow) {
    opacity: 1;
    transform: translate(1px, -1px);
  }

  /* Direction Pill (used for opposite-direction currencies) */
  :global(.bp-dir-pill) {
    font-family: var(--font-sans);
    font-size: 9.5px;
    font-weight: 500;
    padding: 0 4px;
    border-radius: 3px;
    line-height: 1.45;
    white-space: nowrap;
  }

  :global(.bp-dir-pill.neg) {
    color: var(--neg-ink);
    background: var(--neg-bg);
  }

  :global(.bp-dir-pill.pos) {
    color: var(--pos-ink);
    background: var(--pos-bg);
  }

  /* Mobile Inline Expanded Per-Peer Breakdown */
  :global(.bp-mobile-peer-bd) {
    margin: 7px 0 2px 30px;
    padding-left: 10px;
    border-left: 1.5px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
  }

  :global(.bp-mobile-cur-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 0;
  }

  :global(.bp-mobile-cur-row + .bp-mobile-cur-row) {
    border-top: 1px solid var(--border-subtle);
  }

  :global(.bp-mobile-cur-info) {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  :global(.bp-mobile-cur-top) {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
  }

  :global(.bp-mobile-cur-amt) {
    font-size: 12px;
    font-weight: 600;
    line-height: 1.25;
  }

  :global(.bp-mobile-cur-code) {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  :global(.bp-mobile-cur-code.def) {
    color: var(--ink-secondary);
    font-weight: 600;
  }

  :global(.bp-mobile-cur-fx) {
    font-size: 10.5px;
    color: var(--ink-muted);
    line-height: 1.25;
  }

  :global(.bp-mobile-cur-unconv) {
    font-size: 10px;
    font-weight: 500;
    color: var(--warn-ink);
    line-height: 1.25;
  }

  /* Desktop Portaled Per-Counterparty Currency Breakdown Card */
  :global(.bp-amt-breakdown-tip) {
    position: fixed;
    z-index: 120;
    display: flex;
    flex-direction: column;
    background-color: #ffffff;
    background: var(--bg-canvas, #ffffff);
    border: 1px solid var(--border-hairline);
    border-radius: 9px;
    box-shadow: var(--shadow-popover);
    color: var(--ink-primary);
    padding: 0;
    outline: none;
    isolation: isolate;
    animation: bpTipIn 95ms var(--ease-out);
  }

  /* Invisible hover bridge covering the exact 6px gap between trigger and tip */
  :global(.bp-amt-breakdown-tip[data-placement='below']::before) {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    top: -6px;
    height: 6px;
  }

  :global(.bp-amt-breakdown-tip[data-placement='above']::before) {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: -6px;
    height: 6px;
  }

  @keyframes bpTipIn {
    from {
      opacity: 0;
      transform: translateY(2px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.bp-tip-head) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 9px 12px 7px;
    border-bottom: 1px solid var(--border-subtle);
    font-size: 11px;
  }

  :global(.bp-tip-title) {
    font-weight: 600;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.bp-tip-meta) {
    font-size: 10.5px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  :global(.bp-tip-list) {
    display: flex;
    flex-direction: column;
    padding: 4px;
    overflow-y: auto;
  }

  :global(.bp-tip-row) {
    position: relative;
    width: 100%;
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 8px;
    border-radius: 5px;
    text-align: left;
    transition: background var(--dur-fast) ease;
  }

  :global(.bp-tip-row + .bp-tip-row::before) {
    content: '';
    position: absolute;
    left: 8px;
    right: 8px;
    top: 0;
    height: 1px;
    background: var(--border-subtle);
    pointer-events: none;
    transition: opacity var(--dur-fast) ease;
  }

  :global(.bp-tip-row:hover + .bp-tip-row::before),
  :global(.bp-tip-row:focus-visible + .bp-tip-row::before),
  :global(.bp-tip-row:hover::before),
  :global(.bp-tip-row:focus-visible::before) {
    opacity: 0;
  }

  :global(.bp-tip-row:hover),
  :global(.bp-tip-row:focus-visible) {
    background: var(--bg-subtle);
    outline: none;
  }

  :global(.bp-tip-row.bp-tip-row-readonly) {
    cursor: default;
  }

  :global(.bp-tip-row.bp-tip-row-readonly:hover) {
    background: transparent;
  }

  :global(.bp-tip-row:focus-visible) {
    box-shadow: inset 0 0 0 1.5px var(--focus-ring);
  }

  :global(.bp-tip-row-left) {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
    padding-top: 1px;
  }

  :global(.bp-tip-code) {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    letter-spacing: 0.02em;
  }

  :global(.bp-tip-code.def) {
    color: var(--ink-primary);
    font-weight: 600;
  }

  :global(.bp-tip-row-right) {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 1px;
    flex-shrink: 0;
  }

  :global(.bp-tip-amt-line) {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
  }

  :global(.bp-tip-amt) {
    font-size: 12px;
    font-weight: 600;
    line-height: 1.25;
    white-space: nowrap;
  }

  :global(.bp-tip-settle-arrow) {
    display: inline-flex;
    align-items: center;
    justify-content: flex-end;
    width: 0;
    margin-left: 0;
    overflow: hidden;
    font-size: 10.5px;
    line-height: 1;
    color: var(--ink-muted);
    opacity: 0;
    transform: translateX(-2px);
    transition:
      width 150ms var(--ease-out),
      margin-left 150ms var(--ease-out),
      opacity 150ms var(--ease-out),
      transform 150ms var(--ease-out),
      color 150ms var(--ease-out);
  }

  :global(.bp-tip-row:hover .bp-tip-settle-arrow),
  :global(.bp-tip-row:focus-visible .bp-tip-settle-arrow) {
    width: 11px;
    margin-left: 3px;
    opacity: 1;
    transform: translateX(0);
    color: var(--ink-primary);
  }

  :global(.bp-tip-fx) {
    font-size: 10.5px;
    color: var(--ink-muted);
    line-height: 1.2;
    white-space: nowrap;
  }

  :global(.bp-tip-unconv) {
    font-size: 10px;
    font-weight: 500;
    color: var(--warn-ink);
    line-height: 1.2;
  }

  :global(.bp-tip-foot) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 12px 9px;
    border-top: 1px solid var(--border-hairline);
    font-size: 11px;
  }

  :global(.bp-tip-foot-label) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--ink-muted);
    font-weight: 500;
  }

  :global(.bp-tip-foot-unconv) {
    font-size: 10px;
    color: var(--warn-ink);
  }

  :global(.bp-tip-foot-val) {
    font-size: 11.5px;
    font-weight: 600;
    white-space: nowrap;
  }

  @media (prefers-reduced-motion: reduce) {
    :global(.bp-breakdown-popover),
    :global(.bp-amt-breakdown-tip) {
      animation: none;
    }

    :global(.bp-tip-settle-arrow) {
      transition: none;
    }
  }

  /* Recent Settlements */
  .bp-recent-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 0 4px;
  }

  .bp-recent-toggle {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 2px;
    border-radius: var(--radius-xs);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
  }

  .bp-recent-toggle:hover {
    color: var(--ink-primary);
  }

  .bp-recent-label {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .bp-sub-count {
    font-size: 10.5px;
    padding: 0 5px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
  }

  .bp-recent-empty {
    font-size: 11.5px;
    color: var(--ink-muted);
    padding: 2px;
  }

  .bp-recent-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .bp-recent-row {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
  }

  .bp-recent-main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .bp-recent-names {
    display: flex;
    align-items: center;
    gap: 4px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .bp-t-arrow {
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .bp-recent-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px;
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .bp-recent-amt {
    color: var(--ink-secondary);
    font-weight: 500;
  }

  .bp-meta-dot {
    opacity: 0.6;
  }

  .bp-recent-note {
    margin-top: 2px;
    font-size: 11.5px;
    line-height: 1.35;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .bp-void-btn {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 22px;
    padding: 0 6px;
    border-radius: var(--radius-xs);
    font-size: 11px;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .bp-void-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .bp-void-btn:focus-visible {
    outline: none;
    box-shadow: 0 0 0 2px var(--focus-ring);
  }

  .bp-root.bp-force-mobile .bp-close-btn {
    min-width: 36px;
    min-height: 36px;
    padding: 0 8px;
    justify-content: center;
  }

  .bp-root.bp-force-mobile .bp-close-btn kbd {
    display: none;
  }

  .bp-root.bp-force-mobile .bp-total-spend-btn {
    min-height: 30px;
    padding: 3px 8px;
  }

  .bp-root.bp-force-mobile .bp-member-btn {
    min-height: 44px;
  }

  .bp-root.bp-force-mobile .bp-inline-breakdown {
    padding: 10px;
  }

  .bp-root.bp-force-mobile :global(.bp-ledger-main) {
    gap: 6px;
  }

  .bp-root.bp-force-mobile :global(.bp-ledger-right) {
    gap: 6px;
  }

  .bp-root.bp-force-mobile :global(.bp-amt-trigger) {
    min-height: 36px;
    padding: 4px 6px;
  }

  .bp-root.bp-force-mobile :global(.bp-settle-btn),
  .bp-root.bp-force-mobile :global(.bp-mobile-cur-settle) {
    min-height: 36px;
    height: auto;
    padding: 6px 12px;
    font-size: 12px;
  }

  .bp-root.bp-force-mobile :global(.bp-mobile-peer-bd) {
    margin: 7px 0 2px 14px;
    padding-left: 10px;
  }

  .bp-root.bp-force-mobile .bp-routing-btn {
    min-height: 32px;
    padding: 5px 8px;
  }

  .bp-root.bp-force-mobile .bp-recent-toggle {
    min-height: 36px;
  }

  .bp-root.bp-force-mobile .bp-void-btn {
    min-height: 32px;
    padding: 0 9px;
    font-size: 11.5px;
  }

  /* Touch targets in the mobile sheet. The landing phone is a scaled drawing and keeps its own sizes. */
  :global(.rp-sheet) .bp-scroll {
    overscroll-behavior: contain;
  }

  :global(.rp-sheet) .bp-header {
    padding-right: 6px;
  }

  :global(.rp-sheet) .bp-close-btn,
  :global(.rp-sheet) .bp-total-spend-btn {
    min-width: 44px;
    min-height: 44px;
  }

  :global(.rp-sheet) .bp-total-spend-btn {
    border-color: transparent;
    background: transparent;
  }

  /* Compact spacing for narrow embedded containers (e.g. 320px phone bezel) */
  .bp-root.bp-compact .bp-header {
    height: 40px;
    padding: 0 12px;
  }

  .bp-root.bp-compact .bp-scroll {
    padding: 8px 12px 14px;
    gap: 8px;
  }

  .bp-root.bp-compact .bp-unified-section {
    gap: 6px;
    padding-bottom: 8px;
  }

  .bp-root.bp-compact .bp-member-btn {
    min-height: 38px;
    padding: 6px 8px;
  }

  .bp-root.bp-compact .bp-member-name,
  .bp-root.bp-compact .bp-member-amt {
    font-size: 12px;
  }

  .bp-root.bp-compact .bp-inline-breakdown {
    margin: 3px 0 5px;
    padding: 8px 10px;
  }

  .bp-root.bp-compact :global(.bp-bd-body) {
    gap: 8px;
  }

  .bp-root.bp-compact :global(.bp-ledger-row) {
    padding: 6px 0;
  }

  .bp-root.bp-compact :global(.bp-peer-name) {
    font-size: 12px;
  }

  .bp-root.bp-compact :global(.bp-amt-static),
  .bp-root.bp-compact :global(.bp-amt-trigger) {
    font-size: 12px;
    min-height: 28px;
    padding: 2px 4px;
  }

  .bp-root.bp-compact :global(.bp-settle-btn),
  .bp-root.bp-compact :global(.bp-mobile-cur-settle) {
    min-height: 28px;
    padding: 4px 10px;
    font-size: 11.5px;
  }

  .bp-root.bp-compact :global(.bp-mobile-peer-bd) {
    margin: 5px 0 2px 10px;
    padding-left: 8px;
  }

  .bp-root.bp-compact .bp-recent-toggle {
    min-height: 30px;
    font-size: 11.5px;
  }

  @media (max-width: 767px) {
    .bp-close-btn {
      min-width: 36px;
      min-height: 36px;
      padding: 0 8px;
      justify-content: center;
    }

    .bp-close-btn kbd {
      display: none;
    }

    .bp-total-spend-btn {
      min-height: 44px;
      padding: 3px 8px;
    }

    .bp-member-btn {
      min-height: 44px;
    }

    .bp-inline-breakdown {
      padding: 10px;
    }

    :global(.bp-ledger-main) {
      gap: 6px;
    }

    :global(.bp-ledger-right) {
      gap: 6px;
    }

    :global(.bp-amt-trigger) {
      min-height: 44px;
      padding: 4px 6px;
    }

    :global(.bp-settle-btn),
    :global(.bp-mobile-cur-settle) {
      min-height: 36px;
      height: auto;
      padding: 6px 12px;
      font-size: 12px;
    }

    :global(.bp-mobile-peer-bd) {
      margin: 7px 0 2px 14px;
      padding-left: 10px;
    }

    .bp-routing-btn {
      min-height: 44px;
      padding: 5px 8px;
    }

    .bp-recent-toggle {
      min-height: 44px;
    }

    .bp-void-btn {
      min-height: 32px;
      padding: 0 9px;
      font-size: 11.5px;
    }
  }
</style>
