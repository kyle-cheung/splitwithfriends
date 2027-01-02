<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { api } from '../api/client';
  import { formatMinor } from '../currency';
  import {
    extractErrorMessage,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import {
    formatFullDateTime,
    formatRelativeTime,
    formatShortCalendarDate,
  } from '../time';
  import type {
    AuditMoneyDiff,
    AuditNumberDiff,
    AuditSplitDiff,
    AuditStringDiff,
    Expense,
    ExpenseAuditEvent,
    GroupMember,
    PaymentMethod,
  } from '../types';

  const PAGE_SIZE = 20;
  // An edit bumps expense.updated_at, then syncVersion shortly after; wait out
  // the pair so it costs one background refetch.
  const REFETCH_COALESCE_MS = 80;

  interface Props {
    groupId: string;
    expense: Expense;
    members: GroupMember[];
    currentMemberId: string | null;
    syncVersion?: number;
  }

  let {
    groupId,
    expense,
    members,
    currentMemberId,
    syncVersion = 0,
  }: Props = $props();

  const uid = $props.id();
  const panelId = `ech-panel-${uid}`;

  let expanded = $state(false);
  let hasLoaded = $state(false);
  let events = $state<ExpenseAuditEvent[]>([]);
  let total = $state(0);
  let hasMore = $state(false);
  let nextBeforeSeq = $state<number | null>(null);
  let loading = $state(true);
  let loadingMore = $state(false);
  let error = $state<string | null>(null);
  let loadMoreError = $state<string | null>(null);
  let retryNonce = $state(0);
  let nowTick = $state(Date.now());

  let initialSeq = 0;
  let expenseEpoch = 0;
  // Inputs behind the last successful head fetch; '' until one succeeds.
  let loadedVersion = '';
  let loadMoreController: AbortController | null = null;

  let expenseKey = $derived(`${groupId}:${expense.id}`);

  // Every expense starts collapsed. A pre-effect, so the reset lands before the
  // fetch effect or the DOM can see the previous expense's state.
  $effect.pre(() => {
    void expenseKey;
    untrack(() => {
      expenseEpoch += 1;
      loadedVersion = '';
      loadMoreController?.abort();
      loadMoreController = null;
      expanded = false;
      hasLoaded = false;
      events = [];
      total = 0;
      hasMore = false;
      nextBeforeSeq = null;
      loading = true;
      loadingMore = false;
      error = null;
      loadMoreError = null;
    });
  });

  // Keep relative timestamps ("just now", "2m ago") fresh while history is visible.
  $effect(() => {
    if (!expanded) return;
    nowTick = Date.now();
    const timer = window.setInterval(() => {
      nowTick = Date.now();
    }, 60_000);
    return () => window.clearInterval(timer);
  });

  // Abort any active pagination request on component unmount.
  $effect(() => {
    return () => {
      loadMoreController?.abort();
      loadMoreController = null;
    };
  });

  // Fetches only while expanded. Collapsing cancels a pending or in-flight head
  // fetch. The first load and Retry start at once; refreshes are coalesced.
  $effect(() => {
    if (!expanded) return;

    const gid = groupId;
    const eid = expense.id;
    if (!gid || !eid) return;

    const version = `${expenseKey}|${syncVersion}|${expense.updated_at}|${retryNonce}`;
    if (version === loadedVersion) return;

    const delayMs = untrack(() => hasLoaded && error === null)
      ? REFETCH_COALESCE_MS
      : 0;

    if (untrack(() => events.length === 0 && error !== null)) {
      loading = true;
      error = null;
    }

    const controller = new AbortController();
    const seq = ++initialSeq;
    const epoch = expenseEpoch;

    const fetchHead = async () => {
      try {
        const res = await api.expenses.history(
          gid,
          eid,
          { limit: PAGE_SIZE },
          controller.signal,
        );
        if (
          seq !== initialSeq ||
          epoch !== expenseEpoch ||
          controller.signal.aborted
        ) {
          return;
        }

        const incoming = res.events ?? [];
        const nextTotal =
          typeof res.total === 'number' ? res.total : incoming.length;
        const incomingHasMore =
          typeof res.has_more === 'boolean'
            ? res.has_more
            : incoming.length > 0 && incoming.length < nextTotal;
        const incomingNextBefore =
          res.next_before_seq !== undefined
            ? res.next_before_seq
            : incoming.length > 0
              ? incoming[incoming.length - 1].seq
              : null;

        const curEvents = untrack(() => events);
        const curTotal = untrack(() => total);

        if (curEvents.length === 0) {
          events = incoming;
          total = nextTotal;
          hasMore = incomingHasMore;
          nextBeforeSeq = incomingNextBefore;
        } else if (incoming.length === 0) {
          events = [];
          total = nextTotal;
          hasMore = false;
          nextBeforeSeq = null;
        } else {
          // Skip state churn when nothing changed at the head and total matches.
          if (
            nextTotal === curTotal &&
            incoming[0]?.seq === curEvents[0]?.seq &&
            incoming[0]?.id === curEvents[0]?.id
          ) {
            loadedVersion = version;
            error = null;
            loading = false;
            return;
          }

          const currentMaxSeq = curEvents.reduce(
            (max, e) => Math.max(max, e.seq ?? 0),
            0,
          );
          const oldestIncomingSeq = incoming[incoming.length - 1]?.seq ?? 0;

          if (oldestIncomingSeq > currentMaxSeq && currentMaxSeq > 0) {
            // More than a full page of new events arrived; replace cleanly from newest page.
            loadMoreController?.abort();
            loadMoreController = null;
            loadingMore = false;
            events = incoming;
            total = nextTotal;
            hasMore = incomingHasMore;
            nextBeforeSeq = incomingNextBefore;
          } else {
            // Merge/prepend newer events without truncating already-loaded older pages.
            const existingIds = new Set(curEvents.map((e) => e.id));
            const newer = incoming.filter(
              (e) =>
                !existingIds.has(e.id) &&
                (currentMaxSeq === 0 || (e.seq ?? 0) > currentMaxSeq),
            );
            if (newer.length > 0) {
              events = [...newer, ...curEvents];
            }
            total = nextTotal;
          }
        }

        loadedVersion = version;
        hasLoaded = true;
        error = null;
        loading = false;
      } catch (err) {
        if (
          seq !== initialSeq ||
          epoch !== expenseEpoch ||
          controller.signal.aborted ||
          (err instanceof DOMException && err.name === 'AbortError')
        ) {
          return;
        }
        if (untrack(() => events.length) === 0) {
          error = extractErrorMessage(err, 'Could not load change history');
          loading = false;
        }
      }
    };

    let timer: number | undefined;
    if (delayMs === 0) {
      void fetchHead();
    } else {
      timer = window.setTimeout(() => void fetchHead(), delayMs);
    }

    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  });

  async function handleLoadMore(): Promise<void> {
    if (loading || loadingMore || !hasMore) return;
    const cursor = nextBeforeSeq;
    if (cursor == null) {
      hasMore = false;
      return;
    }

    const gid = groupId;
    const eid = expense.id;
    const epoch = expenseEpoch;

    loadMoreController?.abort();
    const controller = new AbortController();
    loadMoreController = controller;
    loadingMore = true;
    loadMoreError = null;

    try {
      const res = await api.expenses.history(
        gid,
        eid,
        {
          limit: PAGE_SIZE,
          before_seq: cursor,
        },
        controller.signal,
      );
      if (
        epoch !== expenseEpoch ||
        controller.signal.aborted ||
        eid !== expense.id
      ) {
        return;
      }

      const incoming = res.events ?? [];
      const existingIds = new Set(events.map((e) => e.id));
      const appended = incoming.filter((e) => !existingIds.has(e.id));
      if (appended.length > 0) {
        events = [...events, ...appended];
      }
      if (typeof res.total === 'number') {
        total = res.total;
      }

      const nextCursor =
        res.next_before_seq !== undefined
          ? res.next_before_seq
          : incoming.length > 0
            ? incoming[incoming.length - 1].seq
            : null;
      nextBeforeSeq = nextCursor;

      hasMore =
        typeof res.has_more === 'boolean'
          ? res.has_more && nextCursor != null
          : incoming.length > 0 && appended.length > 0 && nextCursor != null;
    } catch (err) {
      if (
        epoch !== expenseEpoch ||
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        return;
      }
      loadMoreError = extractErrorMessage(
        err,
        'Could not load older history',
      );
    } finally {
      if (loadMoreController === controller) {
        loadMoreController = null;
        loadingMore = false;
      }
    }
  }

  function handleRetry(): void {
    retryNonce += 1;
  }

  let nowDate = $derived(new Date(nowTick));

  let memberMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  let memberByUserIdMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) {
      if (m.user_id) map.set(m.user_id, m);
    }
    return map;
  });

  type HeadlineSegment =
    | { kind: 'text'; text: string }
    | { kind: 'actor'; text: string }
    | { kind: 'mono'; text: string }
    | { kind: 'mono-pos'; text: string }
    | { kind: 'mono-neg'; text: string }
    | { kind: 'arrow' }
    | { kind: 'quote'; text: string };

  type DetailLine =
    | {
        kind: 'kv';
        label: string;
        from: string;
        fromMeta?: string;
        to: string;
        toMeta?: string;
        toSuffix?: string;
        mono: boolean;
      }
    | {
        kind: 'split-added';
        name: string;
        amount: string;
        pct?: string;
      }
    | {
        kind: 'split-removed';
        name: string;
      }
    | {
        kind: 'meta';
        parts: Array<Array<{ text: string; mono?: boolean }>>;
        hasMoney: boolean;
      }
    | {
        kind: 'note';
        text: string;
      };

  type DotTone = 'pos' | 'neg' | 'edit' | 'neutral' | 'legacy';

  interface TimelineEntry {
    id: string;
    dotTone: DotTone;
    headline: HeadlineSegment[];
    details: DetailLine[];
    createdAt: string;
    isApi: boolean;
  }

  function isStringDiff(val: unknown): val is AuditStringDiff {
    return (
      typeof val === 'object' &&
      val !== null &&
      typeof (val as AuditStringDiff).from === 'string' &&
      typeof (val as AuditStringDiff).to === 'string'
    );
  }

  function isNumberDiff(val: unknown): val is AuditNumberDiff {
    if (typeof val !== 'object' || val === null) return false;
    const obj = val as Record<string, unknown>;
    const validVal = (v: unknown) => v === null || typeof v === 'number';
    return (
      'from' in obj &&
      'to' in obj &&
      validVal(obj.from) &&
      validVal(obj.to)
    );
  }

  function isSplitDiffArray(val: unknown): val is AuditSplitDiff[] {
    if (!Array.isArray(val) || val.length === 0) return false;
    const first = val[0];
    return (
      typeof first === 'object' &&
      first !== null &&
      ('from_share_minor' in first || 'to_share_minor' in first)
    );
  }

  function formatPossessive(name: string): string {
    return `${name}'s`;
  }

  function resolveMemberName(
    memberId?: string | null,
    fallbackName?: string | null,
    opts?: { capitalize?: boolean },
  ): string {
    const capitalize = opts?.capitalize ?? true;
    if (memberId && currentMemberId && memberId === currentMemberId) {
      return capitalize ? 'You' : 'you';
    }
    if (memberId) {
      const m = memberMap.get(memberId);
      if (m?.display_name) return m.display_name;
    }
    return fallbackName?.trim() || (capitalize ? 'Someone' : 'someone');
  }

  function resolveActorMemberId(ev: ExpenseAuditEvent): string | null {
    if (ev.actor_member_id) return ev.actor_member_id;
    if (ev.actor_user_id) {
      return memberByUserIdMap.get(ev.actor_user_id)?.id ?? null;
    }
    return null;
  }

  function resolveActorName(ev: ExpenseAuditEvent): string {
    const actorMemberId = resolveActorMemberId(ev);
    if (actorMemberId && currentMemberId && actorMemberId === currentMemberId) {
      return 'You';
    }
    if (actorMemberId) {
      const m = memberMap.get(actorMemberId);
      if (m?.display_name) return m.display_name;
    }
    return ev.actor_name?.trim() || 'Someone';
  }

  function formatSplitTypeLabel(val: string): string {
    if (val === 'equal') return 'Equal';
    if (val === 'exact') return 'Exact';
    if (val === 'percentage') return 'Percentage';
    if (val === 'itemized') return 'Itemized';
    return val;
  }

  function formatSplitScopeLabel(val: string): string {
    if (val === 'all_group') return 'All group';
    if (val === 'selected_members') return 'Selected members';
    return val;
  }

  function formatReceiptChangeLabel(val: string): string {
    if (val === 'added') return 'Added receipt photo';
    if (val === 'replaced') return 'Replaced receipt photo';
    if (val === 'removed') return 'Removed receipt photo';
    return `Updated receipt photo (${val})`;
  }

  function formatFxSourceLabel(val: string): string {
    if (val === 'auto') return 'Auto FX';
    if (val === 'manual') return 'Manual FX';
    if (!val) return 'None';
    return val;
  }

  function formatFxRateMicros(val: number | null): string {
    if (val == null || !Number.isFinite(val) || val <= 0) return 'None';
    const rate = val / 1_000_000;
    if (rate < 0.01) {
      return rate.toFixed(6).replace(/0+$/, '').replace(/\.$/, '');
    }
    return rate.toFixed(4);
  }

  function formatBps(bps: number): string {
    const val = bps / 100;
    if (Number.isInteger(val)) return `${val}%`;
    return `${val.toFixed(2).replace(/0+$/, '').replace(/\.$/, '')}%`;
  }

  function formatMoneyDiffPair(diff: AuditMoneyDiff): { from: string; to: string } {
    const showCode = diff.from_currency !== diff.to_currency;
    return {
      from: formatMinor(diff.from_minor, diff.from_currency, { showCode }),
      to: formatMinor(diff.to_minor, diff.to_currency, { showCode }),
    };
  }

  // Events recorded before payments were tagged with their expense could cover several expenses.
  function buildSettlementModeMetaParts(
    c: ExpenseAuditEvent['changes'],
    curr: string,
  ): { parts: Array<Array<{ text: string; mono?: boolean }>>; hasMoney: boolean } {
    const parts: Array<Array<{ text: string; mono?: boolean }>> = [];
    let hasMoney = false;
    if (
      (c.settlement_mode === 'balance_total' ||
        c.settlement_mode === 'partial') &&
      c.settlement_total_minor != null &&
      c.amount_minor != null &&
      c.settlement_total_minor > c.amount_minor
    ) {
      parts.push([
        { text: 'Part of ' },
        { text: formatMinor(c.settlement_total_minor, curr), mono: true },
        { text: ' balance settlement' },
      ]);
      hasMoney = true;
    } else if (c.settlement_mode === 'balance_total') {
      parts.push([{ text: 'Via balance settlement' }]);
    } else if (c.settlement_mode === 'partial') {
      parts.push([{ text: 'Via partial settlement' }]);
    }
    return { parts, hasMoney };
  }

  function buildSplitDiffLines(
    diffs: AuditSplitDiff[],
    fromCurrency: string,
    toCurrency: string,
    options?: { compactAllSame?: boolean; splitTypeCurrent?: string },
  ): DetailLine[] {
    const compactAllSame = options?.compactAllSame ?? false;
    const isPct = options?.splitTypeCurrent === 'percentage';
    const currencyChanged = fromCurrency !== toCurrency;
    const changed = diffs.filter(
      (d) =>
        currencyChanged ||
        d.from_share_minor !== d.to_share_minor ||
        (d.from_input_value ?? null) !== (d.to_input_value ?? null),
    );
    if (changed.length === 0) return [];

    // Compact uniform share changes (e.g. equal split amount edit or backfill)
    const modified = changed.filter(
      (d) => d.from_share_minor !== null && d.to_share_minor !== null,
    );
    const added = changed.filter(
      (d) => d.from_share_minor === null && d.to_share_minor !== null,
    );
    const removed = changed.filter(
      (d) => d.from_share_minor !== null && d.to_share_minor === null,
    );

    if (modified.length > 0 && removed.length === 0) {
      const refFrom = modified[0].from_share_minor!;
      const refTo = modified[0].to_share_minor!;
      const refFromIn = modified[0].from_input_value ?? null;
      const refToIn = modified[0].to_input_value ?? null;
      const hasInputChange = modified.some(
        (d) => (d.from_input_value ?? null) !== (d.to_input_value ?? null),
      );
      const allModifiedIdentical =
        !hasInputChange &&
        modified.every(
          (d) =>
            d.from_share_minor === refFrom &&
            d.to_share_minor === refTo &&
            (d.from_input_value ?? null) === refFromIn &&
            (d.to_input_value ?? null) === refToIn,
        );
      const allAddedMatchTarget = added.every((d) => d.to_share_minor === refTo);

      if (
        allModifiedIdentical &&
        allAddedMatchTarget &&
        ((compactAllSame && modified.length >= 1) ||
          (added.length === 0 && modified.length >= 3))
      ) {
        return [
          {
            kind: 'kv',
            label: 'Shares',
            from: formatMinor(refFrom, fromCurrency, {
              showCode: currencyChanged,
            }),
            to: formatMinor(refTo, toCurrency, { showCode: currencyChanged }),
            toSuffix: ' each',
            mono: true,
          },
        ];
      }
    }

    const lines: DetailLine[] = [];
    for (const d of changed) {
      const name = resolveMemberName(d.member_id, d.member_name, {
        capitalize: true,
      });
      if (d.from_share_minor === null && d.to_share_minor !== null) {
        lines.push({
          kind: 'split-added',
          name,
          amount: formatMinor(d.to_share_minor, toCurrency, {
            showCode: currencyChanged,
          }),
          pct:
            isPct && d.to_input_value != null
              ? formatBps(d.to_input_value)
              : undefined,
        });
      } else if (d.from_share_minor !== null && d.to_share_minor === null) {
        lines.push({
          kind: 'split-removed',
          name,
        });
      } else if (d.from_share_minor !== null && d.to_share_minor !== null) {
        const shareChanged =
          currencyChanged || d.from_share_minor !== d.to_share_minor;
        const pctChanged =
          isPct &&
          d.from_input_value != null &&
          d.to_input_value != null &&
          d.from_input_value !== d.to_input_value;

        if (!shareChanged && pctChanged) {
          lines.push({
            kind: 'kv',
            label: name,
            from: formatBps(d.from_input_value!),
            to: formatBps(d.to_input_value!),
            mono: true,
          });
        } else {
          lines.push({
            kind: 'kv',
            label: name,
            from: formatMinor(d.from_share_minor, fromCurrency, {
              showCode: currencyChanged,
            }),
            fromMeta: pctChanged ? ` (${formatBps(d.from_input_value!)})` : undefined,
            to: formatMinor(d.to_share_minor, toCurrency, {
              showCode: currencyChanged,
            }),
            toMeta: pctChanged ? ` (${formatBps(d.to_input_value!)})` : undefined,
            mono: true,
          });
        }
      }
    }
    return lines;
  }

  function formatEvent(ev: ExpenseAuditEvent): TimelineEntry {
    const actor = resolveActorName(ev);
    const c = ev.changes ?? {};
    const isApi = ev.auth_method === 'bearer';
    const fallbackCurr = expense.settle_currency;

    switch (ev.action) {
      case 'created': {
        const metaParts: Array<Array<{ text: string; mono?: boolean }>> = [];
        let hasMoney = false;
        const settleCurr = c.settle_currency || c.paid_currency || fallbackCurr;
        const settleMinor = c.settle_amount_minor ?? c.paid_amount_minor;
        const hasFx =
          Boolean(c.paid_currency && c.settle_currency) &&
          c.paid_currency !== c.settle_currency &&
          c.paid_amount_minor != null &&
          c.settle_amount_minor != null;

        if (hasFx) {
          metaParts.push([
            {
              text: formatMinor(c.settle_amount_minor!, c.settle_currency!),
              mono: true,
            },
            { text: ' (paid ' },
            {
              text: formatMinor(c.paid_amount_minor!, c.paid_currency!, {
                showCode: true,
              }),
              mono: true,
            },
            { text: ')' },
          ]);
          hasMoney = true;
        } else if (settleMinor != null) {
          metaParts.push([
            {
              text: formatMinor(settleMinor, settleCurr),
              mono: true,
            },
          ]);
          hasMoney = true;
        }

        if (c.paid_by_member_id || c.paid_by_member_name) {
          const payerObj = resolveMemberName(
            c.paid_by_member_id,
            c.paid_by_member_name,
            { capitalize: false },
          );
          metaParts.push([{ text: `paid by ${payerObj}` }]);
        }

        const splitType = typeof c.split_type === 'string' ? c.split_type : null;
        const count =
          typeof c.participant_count === 'number'
            ? c.participant_count
            : Array.isArray(c.splits)
              ? c.splits.length
              : null;

        if (splitType === 'equal') {
          metaParts.push([
            {
              text: count ? `split equally among ${count}` : 'split equally',
            },
          ]);
        } else if (splitType === 'exact') {
          metaParts.push([
            {
              text: count ? `exact split among ${count}` : 'exact split',
            },
          ]);
        } else if (splitType === 'percentage') {
          metaParts.push([
            {
              text: count ? `% split among ${count}` : '% split',
            },
          ]);
        } else if (splitType === 'itemized') {
          metaParts.push([
            {
              text: count ? `itemized among ${count}` : 'itemized',
            },
          ]);
        } else if (count) {
          metaParts.push([
            {
              text: `${count} ${count === 1 ? 'person' : 'people'}`,
            },
          ]);
        }

        return {
          id: ev.id,
          dotTone: 'neutral',
          headline: [
            { kind: 'actor', text: actor },
            { kind: 'text', text: ' created this expense' },
          ],
          details:
            metaParts.length > 0
              ? [{ kind: 'meta', parts: metaParts, hasMoney }]
              : [],
          createdAt: ev.created_at,
          isApi,
        };
      }

      case 'updated':
      case 'bulk_updated': {
        if (c.item_claims?.length) {
          return {
            id: ev.id,
            dotTone: 'edit',
            headline: [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` updated claims on ${c.item_claims.map((item) => item.description).join(', ')}` },
            ],
            details: [],
            createdAt: ev.created_at,
            isApi,
          };
        }

        type FieldDiff = {
          key:
            | 'amount'
            | 'paid_amount'
            | 'converted_amount'
            | 'fx_source'
            | 'fx_rate'
            | 'title'
            | 'payer'
            | 'date'
            | 'split_type'
            | 'split_scope';
          label: string;
          from: string;
          to: string;
          fromObj?: string;
          toObj?: string;
          mono: boolean;
        };

        const fieldDiffs: FieldDiff[] = [];
        const paid = c.paid_amount;
        const settle = c.settle_amount;

        const sameMoneyDiff = Boolean(
          paid &&
            settle &&
            paid.from_currency === settle.from_currency &&
            paid.to_currency === settle.to_currency &&
            paid.from_minor === settle.from_minor &&
            paid.to_minor === settle.to_minor,
        );

        // Determine FX context strictly from this event's own payload, never live expense state.
        const isFxEvent = Boolean(
          c.is_fx ||
            c.fx_source !== undefined ||
            c.fx_rate_micros !== undefined ||
            (paid &&
              settle &&
              (paid.from_currency !== settle.from_currency ||
                paid.to_currency !== settle.to_currency)),
        );

        if (sameMoneyDiff && settle) {
          const pair = formatMoneyDiffPair(settle);
          fieldDiffs.push({
            key: 'amount',
            label: 'Amount',
            from: pair.from,
            to: pair.to,
            mono: true,
          });
        } else {
          if (paid) {
            const pair = formatMoneyDiffPair(paid);
            const labelAsPaid = Boolean(settle) || isFxEvent;
            fieldDiffs.push({
              key: labelAsPaid ? 'paid_amount' : 'amount',
              label: labelAsPaid ? 'Paid' : 'Amount',
              from: pair.from,
              to: pair.to,
              mono: true,
            });
          }
          if (settle) {
            const pair = formatMoneyDiffPair(settle);
            const labelAsConverted = Boolean(paid) || isFxEvent;
            fieldDiffs.push({
              key: labelAsConverted ? 'converted_amount' : 'amount',
              label: labelAsConverted ? 'Converted' : 'Amount',
              from: pair.from,
              to: pair.to,
              mono: true,
            });
          }
        }

        if (isStringDiff(c.fx_source)) {
          fieldDiffs.push({
            key: 'fx_source',
            label: 'FX rate source',
            from: formatFxSourceLabel(c.fx_source.from),
            to: formatFxSourceLabel(c.fx_source.to),
            mono: false,
          });
        }

        if (isNumberDiff(c.fx_rate_micros)) {
          fieldDiffs.push({
            key: 'fx_rate',
            label: 'FX rate',
            from: formatFxRateMicros(c.fx_rate_micros.from),
            to: formatFxRateMicros(c.fx_rate_micros.to),
            mono: true,
          });
        }

        if (isStringDiff(c.title)) {
          fieldDiffs.push({
            key: 'title',
            label: 'Title',
            from: c.title.from,
            to: c.title.to,
            mono: false,
          });
        }

        if (c.paid_by) {
          fieldDiffs.push({
            key: 'payer',
            label: 'Payer',
            from: resolveMemberName(
              c.paid_by.from_member_id,
              c.paid_by.from_member_name,
              { capitalize: true },
            ),
            to: resolveMemberName(
              c.paid_by.to_member_id,
              c.paid_by.to_member_name,
              { capitalize: true },
            ),
            fromObj: resolveMemberName(
              c.paid_by.from_member_id,
              c.paid_by.from_member_name,
              { capitalize: false },
            ),
            toObj: resolveMemberName(
              c.paid_by.to_member_id,
              c.paid_by.to_member_name,
              { capitalize: false },
            ),
            mono: false,
          });
        }

        if (isStringDiff(c.expense_date)) {
          fieldDiffs.push({
            key: 'date',
            label: 'Date',
            from: formatShortCalendarDate(c.expense_date.from),
            to: formatShortCalendarDate(c.expense_date.to),
            mono: false,
          });
        }

        if (isStringDiff(c.split_type)) {
          fieldDiffs.push({
            key: 'split_type',
            label: 'Split',
            from: formatSplitTypeLabel(c.split_type.from),
            to: formatSplitTypeLabel(c.split_type.to),
            mono: false,
          });
        }

        if (isStringDiff(c.split_scope)) {
          fieldDiffs.push({
            key: 'split_scope',
            label: 'Scope',
            from: formatSplitScopeLabel(c.split_scope.from),
            to: formatSplitScopeLabel(c.split_scope.to),
            mono: false,
          });
        }

        const splitCurr =
          settle?.to_currency || c.settle_currency || c.currency || fallbackCurr;
        const fromSplitCurr = settle?.from_currency || splitCurr;
        const toSplitCurr = settle?.to_currency || splitCurr;
        const splitTypeCurrent =
          c.split_type_current ??
          (isStringDiff(c.split_type)
            ? c.split_type.to
            : typeof c.split_type === 'string'
              ? c.split_type
              : undefined);
        const splitLines = isSplitDiffArray(c.splits)
          ? buildSplitDiffLines(c.splits, fromSplitCurr, toSplitCurr, {
              splitTypeCurrent,
            })
          : [];
        const receiptLabel =
          typeof c.receipt === 'string' && c.receipt.trim()
            ? formatReceiptChangeLabel(c.receipt.trim())
            : null;
        const receiptLines: DetailLine[] = receiptLabel
          ? [{ kind: 'meta', parts: [[{ text: receiptLabel }]], hasMoney: false }]
          : [];

        // Standalone receipt photo mutation
        if (
          ev.action === 'updated' &&
          fieldDiffs.length === 0 &&
          splitLines.length === 0 &&
          receiptLabel
        ) {
          const verb =
            receiptLabel.charAt(0).toLowerCase() + receiptLabel.slice(1);
          return {
            id: ev.id,
            dotTone: 'edit',
            headline: [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` ${verb}` },
            ],
            details: [],
            createdAt: ev.created_at,
            isApi,
          };
        }

        // Single-field inline headline for crisp scannability
        if (ev.action === 'updated' && fieldDiffs.length === 1 && !receiptLabel) {
          const f = fieldDiffs[0];
          let headline: HeadlineSegment[];

          if (
            f.key === 'amount' ||
            f.key === 'paid_amount' ||
            f.key === 'converted_amount'
          ) {
            const noun =
              f.key === 'paid_amount'
                ? 'paid amount'
                : f.key === 'converted_amount'
                  ? 'converted amount'
                  : 'amount';
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` changed ${noun} from ` },
              { kind: 'mono', text: f.from },
              { kind: 'arrow' },
              { kind: 'mono', text: f.to },
            ];
          } else if (f.key === 'fx_source') {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` changed FX rate source from ${f.from}` },
              { kind: 'arrow' },
              { kind: 'text', text: f.to },
            ];
          } else if (f.key === 'fx_rate') {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ' changed FX rate from ' },
              { kind: 'mono', text: f.from },
              { kind: 'arrow' },
              { kind: 'mono', text: f.to },
            ];
          } else if (f.key === 'title') {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ' renamed ' },
              { kind: 'quote', text: f.from },
              { kind: 'arrow' },
              { kind: 'quote', text: f.to },
            ];
          } else if (f.key === 'payer') {
            headline = [
              { kind: 'actor', text: actor },
              {
                kind: 'text',
                text: ` changed payer from ${f.fromObj ?? f.from}`,
              },
              { kind: 'arrow' },
              { kind: 'text', text: f.toObj ?? f.to },
            ];
          } else if (f.key === 'date') {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` changed date from ${f.from}` },
              { kind: 'arrow' },
              { kind: 'text', text: f.to },
            ];
          } else if (f.key === 'split_type') {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` changed split from ${f.from}` },
              { kind: 'arrow' },
              { kind: 'text', text: f.to },
            ];
          } else {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ` changed split scope to ${f.to}` },
            ];
          }

          return {
            id: ev.id,
            dotTone: 'edit',
            headline,
            details: splitLines,
            createdAt: ev.created_at,
            isApi,
          };
        }

        if (
          ev.action === 'updated' &&
          fieldDiffs.length === 0 &&
          splitLines.length > 0 &&
          !receiptLabel
        ) {
          return {
            id: ev.id,
            dotTone: 'edit',
            headline: [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ' updated split' },
            ],
            details: splitLines,
            createdAt: ev.created_at,
            isApi,
          };
        }

        const details: DetailLine[] = [
          ...fieldDiffs.map(
            (f): DetailLine => ({
              kind: 'kv',
              label: f.label,
              from: f.from,
              to: f.to,
              mono: f.mono,
            }),
          ),
          ...receiptLines,
          ...splitLines,
        ];

        return {
          id: ev.id,
          dotTone: 'edit',
          headline: [
            { kind: 'actor', text: actor },
            {
              kind: 'text',
              text:
                ev.action === 'bulk_updated'
                  ? ' bulk-edited this expense'
                  : ' edited this expense',
            },
          ],
          details,
          createdAt: ev.created_at,
          isApi,
        };
      }

      case 'split_settled': {
        const curr = c.currency || fallbackCurr;
        const amtStr =
          c.amount_minor != null ? formatMinor(c.amount_minor, curr) : '';
        const fromId = c.from_member_id;
        const toId = c.to_member_id;
        const actorMemberId = resolveActorMemberId(ev);
        const actorIsFrom = Boolean(
          actorMemberId && fromId && actorMemberId === fromId,
        );
        const actorIsTo = Boolean(
          actorMemberId && toId && actorMemberId === toId,
        );
        const fromIsCurrent = Boolean(
          fromId && currentMemberId && fromId === currentMemberId,
        );
        const toIsCurrent = Boolean(
          toId && currentMemberId && toId === currentMemberId,
        );
        const hasTo = Boolean(toId || c.to_member_name);
        const hasFrom = Boolean(fromId || c.from_member_name);
        const toObjName = hasTo
          ? resolveMemberName(toId, c.to_member_name, { capitalize: false })
          : '';

        let headline: HeadlineSegment[];
        if (actorIsFrom) {
          if (hasTo) {
            headline = [
              { kind: 'actor', text: actor },
              { kind: 'text', text: ' paid ' },
              ...(toIsCurrent
                ? [{ kind: 'text' as const, text: 'you' }]
                : [{ kind: 'actor' as const, text: toObjName }]),
              ...(amtStr
                ? [
                    { kind: 'text' as const, text: ' ' },
                    { kind: 'mono-pos' as const, text: amtStr },
                  ]
                : []),
            ];
          } else {
            headline = amtStr
              ? [
                  { kind: 'actor', text: actor },
                  { kind: 'text', text: ' settled ' },
                  { kind: 'mono-pos', text: amtStr },
                ]
              : [
                  { kind: 'actor', text: actor },
                  { kind: 'text', text: ' settled a share' },
                ];
          }
        } else {
          const base: HeadlineSegment[] = [{ kind: 'actor', text: actor }];
          if (fromIsCurrent) {
            base.push({ kind: 'text', text: ' recorded your ' });
          } else if (hasFrom) {
            const fromName = resolveMemberName(fromId, c.from_member_name, {
              capitalize: true,
            });
            base.push(
              { kind: 'text', text: ' recorded ' },
              { kind: 'actor', text: formatPossessive(fromName) },
              { kind: 'text', text: ' ' },
            );
          } else {
            base.push({ kind: 'text', text: ' recorded a ' });
          }

          if (amtStr) {
            base.push(
              { kind: 'mono-pos', text: amtStr },
              { kind: 'text', text: ' payment' },
            );
          } else {
            base.push({ kind: 'text', text: 'payment' });
          }

          if (hasTo && !actorIsTo) {
            if (toIsCurrent) {
              base.push({ kind: 'text', text: ' to you' });
            } else {
              base.push(
                { kind: 'text', text: ' to ' },
                { kind: 'actor', text: toObjName },
              );
            }
          }
          headline = base;
        }

        const modeMeta = buildSettlementModeMetaParts(c, curr);
        const metaParts = modeMeta.parts;
        let hasMoney = modeMeta.hasMoney;

        if (c.payment_method) {
          const pmLabel = getPaymentMethodLabel(
            c.payment_method as PaymentMethod,
          );
          if (pmLabel) metaParts.push([{ text: pmLabel }]);
        }

        if (
          !c.is_fully_settled &&
          c.split_share_minor != null &&
          c.split_settled_after_minor != null
        ) {
          metaParts.push([
            {
              text: formatMinor(c.split_settled_after_minor, curr),
              mono: true,
            },
            { text: ' of ' },
            { text: formatMinor(c.split_share_minor, curr), mono: true },
            { text: ' paid' },
          ]);
          hasMoney = true;
        }

        const details: DetailLine[] = [];
        if (metaParts.length > 0) {
          details.push({ kind: 'meta', parts: metaParts, hasMoney });
        }
        if (c.note && c.note.trim()) {
          details.push({ kind: 'note', text: c.note.trim() });
        }

        return {
          id: ev.id,
          dotTone: 'pos',
          headline,
          details,
          createdAt: ev.created_at,
          isApi,
        };
      }

      case 'settlement_voided': {
        const curr = c.currency || fallbackCurr;
        const amtStr =
          c.amount_minor != null ? formatMinor(c.amount_minor, curr) : '';
        const fromId = c.from_member_id;
        const toId = c.to_member_id;
        const actorMemberId = resolveActorMemberId(ev);
        const actorIsFrom = Boolean(
          actorMemberId && fromId && actorMemberId === fromId,
        );
        const actorIsTo = Boolean(
          actorMemberId && toId && actorMemberId === toId,
        );
        const fromIsCurrent = Boolean(
          fromId && currentMemberId && fromId === currentMemberId,
        );
        const toIsCurrent = Boolean(
          toId && currentMemberId && toId === currentMemberId,
        );
        const hasTo = Boolean(toId || c.to_member_name);
        const hasFrom = Boolean(fromId || c.from_member_name);
        const toObjName = hasTo
          ? resolveMemberName(toId, c.to_member_name, { capitalize: false })
          : '';

        const headline: HeadlineSegment[] = [{ kind: 'actor', text: actor }];

        if (actorIsFrom) {
          const pron = actor === 'You' ? 'your' : 'their';
          headline.push({ kind: 'text', text: ` voided ${pron} ` });
        } else if (fromIsCurrent) {
          headline.push({ kind: 'text', text: ' voided your ' });
        } else if (hasFrom) {
          const fromName = resolveMemberName(fromId, c.from_member_name, {
            capitalize: true,
          });
          headline.push(
            { kind: 'text', text: ' voided ' },
            { kind: 'actor', text: formatPossessive(fromName) },
            { kind: 'text', text: ' ' },
          );
        } else {
          headline.push({ kind: 'text', text: ' voided a ' });
        }

        if (amtStr) {
          headline.push(
            { kind: 'mono-neg', text: amtStr },
            { kind: 'text', text: ' payment' },
          );
        } else {
          headline.push({ kind: 'text', text: 'payment' });
        }

        if (hasTo && (actorIsFrom || !actorIsTo)) {
          if (toIsCurrent) {
            headline.push({ kind: 'text', text: ' to you' });
          } else {
            headline.push(
              { kind: 'text', text: ' to ' },
              { kind: 'actor', text: toObjName },
            );
          }
        }

        const modeMeta = buildSettlementModeMetaParts(c, curr);
        const metaParts = modeMeta.parts;
        const hasMoney = modeMeta.hasMoney;
        if (c.payment_method) {
          const pmLabel = getPaymentMethodLabel(
            c.payment_method as PaymentMethod,
          );
          if (pmLabel) metaParts.push([{ text: pmLabel }]);
        }

        return {
          id: ev.id,
          dotTone: 'neg',
          headline,
          details:
            metaParts.length > 0
              ? [{ kind: 'meta', parts: metaParts, hasMoney }]
              : [],
          createdAt: ev.created_at,
          isApi,
        };
      }

      case 'backfilled': {
        const addedIsCurrent = Boolean(
          c.added_member_id &&
            currentMemberId &&
            c.added_member_id === currentMemberId,
        );
        const addedSubject = resolveMemberName(
          c.added_member_id,
          c.added_member_name,
          { capitalize: true },
        );
        const addedObject = resolveMemberName(
          c.added_member_id,
          c.added_member_name,
          { capitalize: false },
        );
        const headline: HeadlineSegment[] =
          c.source === 'invite_join'
            ? [
                { kind: 'actor', text: addedSubject },
                {
                  kind: 'text',
                  text:
                    addedSubject === 'You'
                      ? ' joined and were added to this split'
                      : ' joined and was added to this split',
                },
              ]
            : [
                { kind: 'actor', text: actor },
                { kind: 'text', text: ' added ' },
                ...(addedIsCurrent
                  ? [{ kind: 'text' as const, text: addedObject }]
                  : [{ kind: 'actor' as const, text: addedObject }]),
                { kind: 'text', text: ' to this split' },
              ];

        const curr = c.settle_currency || c.currency || fallbackCurr;
        const details = isSplitDiffArray(c.splits)
          ? buildSplitDiffLines(c.splits, curr, curr, { compactAllSame: true })
          : [];

        return {
          id: ev.id,
          dotTone: 'edit',
          headline,
          details,
          createdAt: ev.created_at,
          isApi,
        };
      }

      case 'deleted':
        return {
          id: ev.id,
          dotTone: 'neg',
          headline: [
            { kind: 'actor', text: actor },
            {
              kind: 'text',
              text: c.bulk
                ? ' bulk-deleted this expense'
                : ' deleted this expense',
            },
          ],
          details: [],
          createdAt: ev.created_at,
          isApi,
        };

      case 'restored':
        return {
          id: ev.id,
          dotTone: 'neutral',
          headline: [
            { kind: 'actor', text: actor },
            { kind: 'text', text: ' restored this expense' },
          ],
          details: [],
          createdAt: ev.created_at,
          isApi,
        };

      default:
        return {
          id: ev.id,
          dotTone: 'neutral',
          headline: [
            { kind: 'actor', text: actor },
            { kind: 'text', text: ` updated this expense (${ev.action})` },
          ],
          details: [],
          createdAt: ev.created_at,
          isApi,
        };
    }
  }

  let timelineEntries = $derived<TimelineEntry[]>(
    events.map((ev) => formatEvent(ev)),
  );

  let showLegacyBaseline = $derived(
    !loading &&
      !error &&
      !hasMore &&
      !events.some((ev) => ev.action === 'created'),
  );

  let legacyCreatorName = $derived.by(() => {
    if (!expense.created_by) return null;
    const m = memberByUserIdMap.get(expense.created_by);
    if (!m) return null;
    return m.id === currentMemberId ? 'You' : m.display_name;
  });

  let remainingCount = $derived(Math.max(0, total - events.length));
</script>

<section class="ech-section" aria-label="Change History">
  <button
    type="button"
    class="ech-toggle"
    aria-expanded={expanded}
    aria-controls={panelId}
    onclick={() => (expanded = !expanded)}
  >
    <span class="ech-section-title">
      <Icon name="clock" size={12} class="ech-head-ic" />
      <span>Change History</span>
    </span>
    <Icon name="chevron-right" size={13} class="ech-chevron" />
    {#if expanded && !loading && !error && hasLoaded && total > 0}
      <span class="ech-section-sub mono-num">{total}</span>
    {/if}
  </button>

  <div class="ech-card" id={panelId} hidden={!expanded}>
    {#if !expanded}
      <!-- Nothing rendered while collapsed. -->
    {:else if loading}
      <div
        class="ech-skeleton-list"
        role="status"
        aria-busy="true"
        aria-label="Loading change history"
      >
        <div class="ech-skeleton-row">
          <span class="ech-skeleton-dot"></span>
          <div class="ech-skeleton-lines">
            <span class="ech-skeleton-bar w-82"></span>
            <span class="ech-skeleton-bar w-48"></span>
          </div>
        </div>
        <div class="ech-skeleton-row">
          <span class="ech-skeleton-dot"></span>
          <div class="ech-skeleton-lines">
            <span class="ech-skeleton-bar w-70"></span>
            <span class="ech-skeleton-bar w-38"></span>
          </div>
        </div>
      </div>
    {:else if error}
      <div class="ech-error" role="alert">
        <div class="ech-error-text">
          <Icon name="alert-circle" size={12} />
          <span>{error}</span>
        </div>
        <button type="button" class="ech-retry-btn" onclick={handleRetry}>
          Retry
        </button>
      </div>
    {:else}
      <ol class="ech-timeline">
        {#each timelineEntries as entry (entry.id)}
          <li class="ech-item">
            <span class="ech-dot dot-{entry.dotTone}" aria-hidden="true"></span>
            <div class="ech-content">
              <p class="ech-headline">
                {#each entry.headline as seg, idx (idx)}
                  {#if seg.kind === 'actor'}
                    <strong class="ech-actor">{seg.text}</strong>
                  {:else if seg.kind === 'mono'}
                    <span class="ech-mono mono-num">{seg.text}</span>
                  {:else if seg.kind === 'mono-pos'}
                    <span class="ech-amt-pos mono-num">{seg.text}</span>
                  {:else if seg.kind === 'mono-neg'}
                    <span class="ech-amt-neg mono-num">{seg.text}</span>
                  {:else if seg.kind === 'arrow'}
                    <span class="ech-arrow" aria-hidden="true">→</span><span class="sr-only"> to </span>
                  {:else if seg.kind === 'quote'}
                    <span class="ech-quote">“{seg.text}”</span>
                  {:else}
                    {seg.text}
                  {/if}
                {/each}
                <span class="ech-sep" aria-hidden="true"> · </span>
                <time
                  class="ech-time"
                  datetime={entry.createdAt}
                  title={formatFullDateTime(entry.createdAt)}
                >
                  {formatRelativeTime(entry.createdAt, nowDate)}
                </time>
                {#if entry.isApi}
                  <span
                    class="ech-api-pill"
                    title="Performed via API Bearer token"
                  >
                    API
                  </span>
                {/if}
              </p>

              {#if entry.details.length > 0}
                <div class="ech-details">
                  {#each entry.details as line, idx (idx)}
                    {#if line.kind === 'kv'}
                      <div class="ech-detail-row">
                        <span class="ech-detail-label">{line.label}:</span>
                        <span class="ech-detail-val">
                          <span class={line.mono ? 'mono-num' : ''}>{line.from}</span>{#if line.fromMeta}<span class="ech-detail-sub mono-num">{line.fromMeta}</span>{/if}<span class="ech-arrow" aria-hidden="true">→</span><span class="sr-only"> to </span><span class={line.mono ? 'mono-num' : ''}>{line.to}</span>{#if line.toMeta}<span class="ech-detail-sub mono-num">{line.toMeta}</span>{/if}{#if line.toSuffix}{line.toSuffix}{/if}
                        </span>
                      </div>
                    {:else if line.kind === 'split-added'}
                      <div class="ech-detail-row">
                        <span class="ech-detail-label">{line.name}:</span>
                        <span class="ech-detail-val">
                          added to split (<span class="mono-num">{line.amount}</span>{#if line.pct}<span class="ech-sep" aria-hidden="true"> · </span><span class="mono-num">{line.pct}</span>{/if})
                        </span>
                      </div>
                    {:else if line.kind === 'split-removed'}
                      <div class="ech-detail-row">
                        <span class="ech-detail-label">{line.name}:</span>
                        <span class="ech-detail-val">removed from split</span>
                      </div>
                    {:else if line.kind === 'meta'}
                      <div
                        class="ech-meta-line {line.hasMoney ? 'ech-meta-money' : ''}"
                      >
                        {#each line.parts as part, pIdx (pIdx)}
                          {#if pIdx > 0}
                            <span class="ech-sep" aria-hidden="true">·</span>
                          {/if}
                          <span>
                            {#each part as run, rIdx (rIdx)}
                              {#if run.mono}
                                <span class="mono-num">{run.text}</span>
                              {:else}
                                {run.text}
                              {/if}
                            {/each}
                          </span>
                        {/each}
                      </div>
                    {:else if line.kind === 'note'}
                      <div class="ech-note-line">“{line.text}”</div>
                    {/if}
                  {/each}
                </div>
              {/if}
            </div>
          </li>
        {/each}

        {#if showLegacyBaseline}
          <li class="ech-item ech-item-legacy">
            <span class="ech-dot dot-legacy" aria-hidden="true"></span>
            <div class="ech-content">
              <p class="ech-headline ech-headline-muted">
                {#if legacyCreatorName}
                  <strong class="ech-actor-muted">{legacyCreatorName}</strong>
                  {' created this expense'}
                {:else}
                  Created
                {/if}
                <span class="ech-sep" aria-hidden="true"> · </span>
                <time
                  class="ech-time"
                  datetime={expense.created_at}
                  title={formatFullDateTime(expense.created_at)}
                >
                  {formatRelativeTime(expense.created_at, nowDate)}
                </time>
              </p>
              <div class="ech-details">
                <div class="ech-meta-line">
                  Earlier changes and settlements not tracked
                </div>
              </div>
            </div>
          </li>
        {/if}
      </ol>

      {#if loadMoreError}
        <p class="ech-more-error" role="alert">
          <Icon name="alert-circle" size={11} />
          <span>{loadMoreError}</span>
        </p>
      {/if}

      {#if hasMore}
        <button
          type="button"
          class="ech-more-btn"
          disabled={loadingMore}
          onclick={() => void handleLoadMore()}
        >
          {#if loadingMore}
            Loading…
          {:else if remainingCount > 0}
            Show older ({remainingCount})
          {:else}
            Show older
          {/if}
        </button>
      {/if}
    {/if}
  </div>
</section>

<style>
  .ech-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ech-toggle {
    display: flex;
    align-items: center;
    gap: 5px;
    width: calc(100% + 12px);
    min-height: 28px;
    margin: 0 -6px;
    padding: 0 6px;
    border-radius: var(--radius-xs);
    text-align: left;
    cursor: pointer;
    transition: background var(--dur-fast) ease;
  }

  .ech-toggle:hover {
    background: var(--bg-hover);
  }

  .ech-toggle:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: -1px;
  }

  .ech-toggle :global(.ech-chevron) {
    flex-shrink: 0;
    color: var(--ink-muted);
    transition:
      transform var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .ech-toggle:hover :global(.ech-chevron),
  .ech-toggle:focus-visible :global(.ech-chevron) {
    color: var(--ink-primary);
  }

  .ech-toggle[aria-expanded='true'] :global(.ech-chevron) {
    transform: rotate(90deg);
  }

  @media (max-width: 767px) {
    .ech-toggle {
      min-height: 44px;
    }
  }

  .ech-section-title {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .ech-section-title :global(.ech-head-ic) {
    color: var(--ink-muted);
  }

  .ech-section-sub {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .ech-card {
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    padding: 10px 11px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ech-card[hidden] {
    display: none;
  }

  /* Timeline */
  .ech-timeline {
    list-style: none;
    display: flex;
    flex-direction: column;
  }

  .ech-item {
    position: relative;
    padding-left: 17px;
    padding-bottom: 11px;
  }

  .ech-item:last-child {
    padding-bottom: 0;
  }

  .ech-item:not(:last-child)::before {
    content: '';
    position: absolute;
    left: 3px;
    top: 13px;
    bottom: -2px;
    width: 1px;
    background: var(--border-hairline);
  }

  .ech-dot {
    position: absolute;
    left: 0;
    top: 5px;
    width: 7px;
    height: 7px;
    border-radius: 50%;
  }

  .ech-dot.dot-pos {
    background: var(--pos-ink);
    box-shadow: 0 0 0 2px var(--pos-bg);
  }

  .ech-dot.dot-neg {
    background: var(--neg-ink);
    box-shadow: 0 0 0 2px var(--neg-bg);
  }

  .ech-dot.dot-edit {
    background: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  .ech-dot.dot-neutral {
    background: var(--ink-secondary);
    box-shadow: 0 0 0 2px var(--bg-subtle);
  }

  .ech-dot.dot-legacy {
    background: var(--bg-canvas);
    border: 1.5px solid var(--border-strong);
  }

  .ech-content {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }

  .ech-headline {
    font-size: 11.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
    word-break: break-word;
    overflow-wrap: anywhere;
  }

  .ech-headline-muted {
    color: var(--ink-muted);
  }

  .ech-actor {
    font-weight: 600;
    color: var(--ink-primary);
  }

  .ech-actor-muted {
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .ech-mono {
    font-weight: 500;
    color: var(--ink-primary);
  }

  .ech-amt-pos {
    font-weight: 600;
    color: var(--pos-ink);
  }

  .ech-amt-neg {
    font-weight: 600;
    color: var(--neg-ink);
  }

  .ech-arrow {
    padding: 0 3.5px;
    color: var(--ink-muted);
  }

  .ech-quote {
    color: var(--ink-primary);
    font-weight: 500;
  }

  .ech-sep {
    color: var(--ink-muted);
    opacity: 0.7;
  }

  .ech-time {
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .ech-api-pill {
    display: inline-flex;
    align-items: center;
    vertical-align: 1px;
    margin-left: 4px;
    padding: 1px 4px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-family: var(--font-mono);
    font-size: 9.5px;
    font-weight: 500;
    line-height: 1.2;
    letter-spacing: 0.02em;
  }

  /* Sub-lines */
  .ech-details {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .ech-detail-row {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 4px;
    font-size: 11px;
    line-height: 1.4;
    color: var(--ink-muted);
  }

  .ech-detail-label {
    color: var(--ink-muted);
    word-break: break-word;
    overflow-wrap: anywhere;
  }

  .ech-detail-val {
    color: var(--ink-secondary);
    word-break: break-word;
    overflow-wrap: anywhere;
  }

  .ech-detail-sub {
    color: var(--ink-muted);
  }

  .ech-meta-line {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 4px;
    font-size: 11px;
    line-height: 1.38;
    color: var(--ink-muted);
    word-break: break-word;
    overflow-wrap: anywhere;
  }

  .ech-meta-line.ech-meta-money {
    color: var(--ink-secondary);
  }

  .ech-note-line {
    font-size: 11px;
    line-height: 1.38;
    color: var(--ink-secondary);
    word-break: break-word;
    overflow-wrap: anywhere;
  }

  /* Pagination */
  .ech-more-error {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11px;
    line-height: 1.35;
    color: var(--neg-ink);
    word-break: break-word;
    overflow-wrap: anywhere;
  }

  .ech-more-error :global(.ic) {
    flex-shrink: 0;
  }

  .ech-more-btn {
    width: 100%;
    height: 26px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .ech-more-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  /* Skeleton */
  .ech-skeleton-list {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .ech-skeleton-row {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }

  .ech-skeleton-dot {
    width: 7px;
    height: 7px;
    margin-top: 4px;
    border-radius: 50%;
    background: var(--bg-hover);
    flex-shrink: 0;
  }

  .ech-skeleton-lines {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .ech-skeleton-bar {
    height: 9px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    animation: ech-pulse 1.3s ease-in-out infinite;
  }

  .ech-skeleton-bar.w-82 {
    width: 82%;
  }

  .ech-skeleton-bar.w-70 {
    width: 70%;
  }

  .ech-skeleton-bar.w-48 {
    width: 48%;
  }

  .ech-skeleton-bar.w-38 {
    width: 38%;
  }

  @keyframes ech-pulse {
    0%,
    100% {
      opacity: 0.55;
    }
    50% {
      opacity: 1;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .ech-skeleton-bar {
      animation: none;
    }

    .ech-toggle,
    .ech-toggle :global(.ech-chevron) {
      transition: none;
    }
  }

  /* Error state */
  .ech-error {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .ech-error-text {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11px;
    color: var(--ink-secondary);
    min-width: 0;
  }

  .ech-error-text :global(.ic) {
    color: var(--neg-ink);
    flex-shrink: 0;
  }

  .ech-retry-btn {
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 500;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease;
  }

  .ech-retry-btn:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }
</style>
