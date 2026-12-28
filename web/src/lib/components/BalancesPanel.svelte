<script lang="ts">
  import Icon from './Icon.svelte';
  import { formatMinor } from '../currency';
  import type {
    CurrencyBalances,
    Group,
    GroupBalancesResponse,
    GroupMember,
    PaymentMethod,
    Settlement,
    SuggestedTransfer,
  } from '../types';

  interface Props {
    group: Group;
    members: GroupMember[];
    currentMemberId: string | null;
    balances: GroupBalancesResponse | null;
    settlements: Settlement[];
    loading?: boolean;
    onClose?: () => void;
    onToggleSimplifyDebts: (enabled: boolean) => void | Promise<void>;
    onOpenSettleTransfer: (transfer: SuggestedTransfer) => void;
    onVoidSettlement: (settlement: Settlement) => void | Promise<void>;
  }

  let {
    group,
    members,
    currentMemberId,
    balances,
    settlements,
    loading = false,
    onClose,
    onToggleSimplifyDebts,
    onOpenSettleTransfer,
    onVoidSettlement,
  }: Props = $props();

  let recentOpen = $state(false);
  let togglingSimplify = $state(false);
  let voidingId = $state<string | null>(null);

  let memberMap = $derived.by(() => {
    const map = new Map<string, GroupMember>();
    for (const m of members) map.set(m.id, m);
    return map;
  });

  function memberLabel(memberId: string, fallbackName?: string): string {
    if (memberId === currentMemberId) return 'You';
    return memberMap.get(memberId)?.display_name ?? fallbackName ?? 'Member';
  }

  let currencySections = $derived.by<CurrencyBalances[]>(() => {
    const list = balances?.currencies ?? [];
    if (list.length === 0) {
      return [
        {
          currency: group.default_currency || 'USD',
          total_spend_minor: group.total_spend_by_currency?.[group.default_currency] ?? 0,
          member_balances: members.map((m) => ({
            member_id: m.id,
            display_name: m.display_name,
            currency: group.default_currency || 'USD',
            net_minor: 0,
          })),
          simplified_transfers: [],
          pairwise_transfers: [],
        },
      ];
    }
    // Sort default_currency first, then alphabetical
    return [...list].sort((a, b) => {
      if (a.currency === group.default_currency) return -1;
      if (b.currency === group.default_currency) return 1;
      return a.currency.localeCompare(b.currency);
    });
  });

  let sectionViews = $derived.by(() =>
    currencySections.map((section) => {
      const yourNet = getYourNet(section);
      const maxAbs = getMaxAbsNet(section);
      const transfers = getTransfers(section);
      const memberRows = section.member_balances.map((mb) => ({
        ...mb,
        ratio: maxAbs > 0 ? Math.min(100, (Math.abs(mb.net_minor) / maxAbs) * 100) : 0,
        isYou: mb.member_id === currentMemberId,
      }));
      return { section, yourNet, transfers, memberRows };
    }),
  );

  let primarySection = $derived(
    currencySections.find((c) => c.currency === group.default_currency) ??
      currencySections[0] ??
      null,
  );

  let simplifyEnabled = $derived(
    balances ? balances.simplify_debts : group.simplify_debts,
  );

  let activeSettlements = $derived.by(() =>
    settlements
      .filter((s) => !s.voided_at)
      .sort((a, b) => (b.created_at || '').localeCompare(a.created_at || ''))
      .slice(0, 10),
  );

  function getYourNet(section: CurrencyBalances): number {
    if (!currentMemberId) return 0;
    const found = section.member_balances.find((mb) => mb.member_id === currentMemberId);
    return found?.net_minor ?? 0;
  }

  function getMaxAbsNet(section: CurrencyBalances): number {
    let max = 0;
    for (const mb of section.member_balances) {
      const a = Math.abs(mb.net_minor);
      if (a > max) max = a;
    }
    return max;
  }

  function getTransfers(section: CurrencyBalances): SuggestedTransfer[] {
    if (simplifyEnabled) {
      return section.simplified_transfers ?? [];
    }
    return section.pairwise_transfers ?? section.simplified_transfers ?? [];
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

  async function handleSimplifyToggle(): Promise<void> {
    if (togglingSimplify) return;
    togglingSimplify = true;
    try {
      await onToggleSimplifyDebts(!simplifyEnabled);
    } finally {
      togglingSimplify = false;
    }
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
</script>

<div class="bp-root">
  <!-- Panel Header -->
  <header class="bp-header">
    <div class="bp-header-left">
      <span class="bp-title">Balances</span>
      {#if primarySection}
        <span class="bp-total-spend mono-num" title="Total group spend in {primarySection.currency}">
          {formatMinor(primarySection.total_spend_minor, primarySection.currency)}
        </span>
      {/if}
    </div>
    {#if onClose}
      <button
        type="button"
        class="bp-close-btn"
        aria-label="Hide balances panel (B)"
        title="Hide balances (B)"
        onclick={onClose}
      >
        <kbd>B</kbd>
        <Icon name="x" size={14} />
      </button>
    {/if}
  </header>

  <div class="bp-scroll">
    <!-- Simplify Debts Toggle Bar -->
    <div class="bp-simplify-row">
      <div class="bp-simplify-copy">
        <span class="bp-simplify-label">Simplify debts</span>
        <span class="bp-simplify-sub">
          {simplifyEnabled ? 'Minimum transfers' : 'Direct pairwise'}
        </span>
      </div>
      <button
        type="button"
        role="switch"
        aria-checked={simplifyEnabled}
        aria-label="Toggle Simplify Debts"
        disabled={togglingSimplify}
        class="bp-switch {simplifyEnabled ? 'on' : ''}"
        onclick={handleSimplifyToggle}
      >
        <span class="bp-switch-thumb"></span>
        <span class="bp-switch-text">{simplifyEnabled ? 'ON' : 'OFF'}</span>
      </button>
    </div>

    {#if loading && !balances}
      <div class="bp-loading">
        <div class="bp-sk"></div>
        <div class="bp-sk short"></div>
      </div>
    {:else}
      <!-- Per-Currency Balance Sections -->
      {#each sectionViews as view (view.section.currency)}
        <section class="bp-currency-section">
          {#if sectionViews.length > 1}
            <div class="bp-cur-header">
              <span class="bp-cur-badge mono-num">{view.section.currency}</span>
              <span class="bp-cur-spend mono-num">
                {formatMinor(view.section.total_spend_minor, view.section.currency)} spent
              </span>
            </div>
          {/if}

          <!-- Your Net Headline -->
          <div class="bp-net-card">
            <span class="bp-net-kicker">Your balance</span>
            {#if view.yourNet > 0}
              <div class="bp-net-headline text-pos">
                <span>You are owed</span>
                <span class="bp-net-amt mono-num">
                  {formatMinor(view.yourNet, view.section.currency)}
                </span>
              </div>
            {:else if view.yourNet < 0}
              <div class="bp-net-headline text-neg">
                <span>You owe</span>
                <span class="bp-net-amt mono-num">
                  {formatMinor(Math.abs(view.yourNet), view.section.currency)}
                </span>
              </div>
            {:else}
              <div class="bp-net-headline settled">
                <span>All settled</span>
                <span class="bp-net-amt mono-num">
                  {formatMinor(0, view.section.currency)}
                </span>
              </div>
            {/if}
          </div>

          <!-- Per-Member Net Rows with Diverging Mini-Bars -->
          {#if view.memberRows.length > 0}
            <div class="bp-sub-heading">Member nets</div>
            <div class="bp-members-list">
              {#each view.memberRows as mb (mb.member_id)}
                <div class="bp-member-row">
                  <div class="bp-member-top">
                    <span class="bp-member-name" title={mb.display_name}>
                      {mb.display_name}
                      {#if mb.isYou}
                        <span class="bp-you-tag">you</span>
                      {/if}
                    </span>
                    <span
                      class="bp-member-amt mono-num {mb.net_minor > 0
                        ? 'text-pos'
                        : mb.net_minor < 0
                          ? 'text-neg'
                          : 'text-muted'}"
                    >
                      {formatMinor(mb.net_minor, view.section.currency, { signed: true })}
                    </span>
                  </div>

                  <!-- Light-mode Diverging Mini-Bar -->
                  <div class="bp-bar-track" aria-hidden="true">
                    <div class="bp-bar-half neg">
                      {#if mb.net_minor < 0}
                        <div class="bp-bar-fill neg" style="width: {mb.ratio}%"></div>
                      {/if}
                    </div>
                    <div class="bp-bar-axis"></div>
                    <div class="bp-bar-half pos">
                      {#if mb.net_minor > 0}
                        <div class="bp-bar-fill pos" style="width: {mb.ratio}%"></div>
                      {/if}
                    </div>
                  </div>
                </div>
              {/each}
            </div>
          {/if}

          <!-- Who Owes Whom Transfers -->
          <div class="bp-sub-heading">
            <span>Who owes whom</span>
            {#if view.transfers.length > 0}
              <span class="bp-sub-count mono-num">{view.transfers.length}</span>
            {/if}
          </div>

          {#if view.transfers.length === 0}
            <div class="bp-quiet-note">
              <Icon name="check-circle" size={13} />
              <span>All settled in {view.section.currency}</span>
            </div>
          {:else}
            <div class="bp-transfers">
              {#each view.transfers as transfer (`${transfer.from_member_id}-${transfer.to_member_id}-${transfer.currency}`)}
                <div class="bp-transfer-row">
                  <div class="bp-transfer-info">
                    <div class="bp-transfer-names">
                      <span class="bp-t-from">{memberLabel(transfer.from_member_id, transfer.from_name)}</span>
                      <span class="bp-t-arrow" aria-hidden="true">→</span>
                      <span class="bp-t-to">{memberLabel(transfer.to_member_id, transfer.to_name)}</span>
                    </div>
                    <span class="bp-transfer-amt mono-num">
                      {formatMinor(transfer.amount_minor, transfer.currency)}
                    </span>
                  </div>
                  <button
                    type="button"
                    class="bp-settle-btn"
                    onclick={() => onOpenSettleTransfer(transfer)}
                  >
                    Settle
                  </button>
                </div>
              {/each}
            </div>
          {/if}
        </section>
      {/each}
    {/if}

    <!-- Recent Settlements Collapsible Section -->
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
                </div>
                <button
                  type="button"
                  class="bp-undo-btn"
                  disabled={voidingId === s.id}
                  title="Undo settlement"
                  onclick={() => void handleVoid(s)}
                >
                  <Icon name="undo" size={11} />
                  <span>{voidingId === s.id ? '...' : 'Undo'}</span>
                </button>
              </div>
            {/each}
          </div>
        {/if}
      {/if}
    </section>
  </div>
</div>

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
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }

  .bp-title {
    font-size: 13px;
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--ink-primary);
  }

  .bp-total-spend {
    font-size: 11.5px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .bp-close-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    color: var(--ink-muted);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .bp-close-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .bp-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 12px 14px 20px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  /* Simplify Debts Toggle */
  .bp-simplify-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .bp-simplify-copy {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .bp-simplify-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1.25;
  }

  .bp-simplify-sub {
    font-size: 10.5px;
    color: var(--ink-muted);
    line-height: 1.25;
  }

  .bp-switch {
    position: relative;
    display: inline-flex;
    align-items: center;
    width: 48px;
    height: 22px;
    padding: 2px;
    border-radius: var(--radius-full);
    background: var(--bg-hover);
    border: 1px solid var(--border-hairline);
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease;
    flex-shrink: 0;
  }

  .bp-switch.on {
    background: var(--action-primary);
    border-color: var(--action-primary);
  }

  .bp-switch-thumb {
    width: 16px;
    height: 16px;
    border-radius: 50%;
    background: #ffffff;
    box-shadow: 0 1px 2px rgba(15, 23, 42, 0.16);
    transform: translateX(0);
    transition: transform var(--dur-fast) var(--ease-out);
  }

  .bp-switch.on .bp-switch-thumb {
    transform: translateX(26px);
  }

  .bp-switch-text {
    position: absolute;
    font-size: 9px;
    font-weight: 600;
    letter-spacing: 0.02em;
    pointer-events: none;
    right: 6px;
    color: var(--ink-secondary);
  }

  .bp-switch.on .bp-switch-text {
    left: 7px;
    right: auto;
    color: rgba(255, 255, 255, 0.9);
  }

  /* Loading */
  .bp-loading {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 0;
  }

  .bp-sk {
    height: 14px;
    border-radius: 4px;
    background: var(--bg-subtle);
  }

  .bp-sk.short {
    width: 65%;
  }

  /* Per-Currency Sections */
  .bp-currency-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding-bottom: 14px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .bp-currency-section:last-of-type {
    padding-bottom: 12px;
  }

  .bp-cur-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .bp-cur-badge {
    font-size: 11px;
    font-weight: 600;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    color: var(--ink-primary);
    border: 1px solid var(--border-hairline);
  }

  .bp-cur-spend {
    font-size: 11px;
    color: var(--ink-muted);
  }

  /* Your Net Card */
  .bp-net-card {
    padding: 10px 11px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .bp-net-kicker {
    display: block;
    font-size: 10.5px;
    color: var(--ink-muted);
    margin-bottom: 2px;
  }

  .bp-net-headline {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 8px;
    font-size: 12.5px;
    font-weight: 600;
  }

  .bp-net-headline.settled {
    color: var(--ink-secondary);
    font-weight: 500;
  }

  .bp-net-amt {
    font-size: 14.5px;
    font-weight: 600;
  }

  .bp-sub-heading {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    margin-top: 2px;
  }

  .bp-sub-count {
    font-size: 10.5px;
    padding: 0 5px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
  }

  /* Member Net Rows + Diverging Bars */
  .bp-members-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .bp-member-row {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .bp-member-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 12px;
  }

  .bp-member-name {
    color: var(--ink-primary);
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .bp-you-tag {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    padding: 0 4px;
    border-radius: 3px;
  }

  .bp-member-amt {
    font-size: 11.5px;
    font-weight: 500;
    flex-shrink: 0;
  }

  .bp-bar-track {
    display: flex;
    align-items: center;
    height: 4px;
    border-radius: 2px;
    background: var(--bg-subtle);
    overflow: hidden;
  }

  .bp-bar-half {
    flex: 1;
    height: 100%;
    display: flex;
  }

  .bp-bar-half.neg {
    justify-content: flex-end;
  }

  .bp-bar-half.pos {
    justify-content: flex-start;
  }

  .bp-bar-axis {
    width: 1px;
    height: 100%;
    background: var(--border-strong);
    flex-shrink: 0;
  }

  .bp-bar-fill {
    height: 100%;
    border-radius: 2px;
    transition: width 180ms var(--ease-out);
  }

  .bp-bar-fill.pos {
    background: var(--pos-ink);
  }

  .bp-bar-fill.neg {
    background: var(--neg-ink);
  }

  /* Transfers */
  .bp-quiet-note {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--ink-muted);
    padding: 6px 2px;
  }

  .bp-transfers {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .bp-transfer-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .bp-transfer-info {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  .bp-transfer-names {
    display: flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    white-space: nowrap;
  }

  .bp-t-from,
  .bp-t-to {
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .bp-t-arrow {
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .bp-transfer-amt {
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .bp-settle-btn {
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11.5px;
    font-weight: 500;
    flex-shrink: 0;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .bp-settle-btn:hover {
    background: var(--action-primary);
    border-color: var(--action-primary);
    color: var(--ink-inverse);
  }

  /* Recent Settlements */
  .bp-recent-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .bp-recent-toggle {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 2px;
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
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
  }

  .bp-recent-main {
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

  .bp-recent-meta {
    display: inline-flex;
    align-items: center;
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

  .bp-undo-btn {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 22px;
    padding: 0 6px;
    border-radius: var(--radius-xs);
    font-size: 11px;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .bp-undo-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
</style>
