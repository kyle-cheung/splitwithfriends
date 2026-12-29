<script lang="ts">
  import { formatMinor } from '../currency';
  import type {
    AllocationStatus,
    ExtraChargeMode,
    ItemizedMemberShareResponse,
  } from '../types';

  interface Props {
    currency: string;
    subtotalMinor: number;
    taxMinor: number;
    tipMinor: number;
    feeMinor: number;
    discountMinor: number;
    totalMinor: number;
    extraChargeMode: ExtraChargeMode;
    memberShares: ItemizedMemberShareResponse[];
    unallocatedTotalMinor: number;
    isComplete: boolean;
    allocationStatus: AllocationStatus;
    currentMemberId?: string | null;
    readonly?: boolean;
    busy?: boolean;
    onChangeExtraChargeMode?: (mode: ExtraChargeMode) => void | Promise<void>;
  }

  let {
    currency,
    subtotalMinor,
    taxMinor,
    tipMinor,
    feeMinor,
    discountMinor,
    totalMinor,
    extraChargeMode,
    memberShares,
    unallocatedTotalMinor,
    isComplete,
    allocationStatus,
    currentMemberId = null,
    readonly = false,
    busy = false,
    onChangeExtraChargeMode,
  }: Props = $props();

  let hasExtras = $derived(
    taxMinor > 0 || tipMinor > 0 || feeMinor > 0 || discountMinor > 0,
  );

  let canToggleMode = $derived(
    !readonly && typeof onChangeExtraChargeMode === 'function',
  );

  let shareRows = $derived.by(() => {
    const list = [...memberShares];
    list.sort((a, b) => {
      if (currentMemberId) {
        if (a.member_id === currentMemberId && b.member_id !== currentMemberId) return -1;
        if (b.member_id === currentMemberId && a.member_id !== currentMemberId) return 1;
      }
      if (b.total_minor !== a.total_minor) return b.total_minor - a.total_minor;
      return a.member_name.localeCompare(b.member_name);
    });
    return list.map((share) => ({
      share,
      isYou: currentMemberId !== null && share.member_id === currentMemberId,
      detailText: formatMemberExtrasDetail(share),
    }));
  });

  function formatMemberExtrasDetail(share: ItemizedMemberShareResponse): string {
    const extrasNet = share.tax_minor + share.tip_minor + share.fee_minor - share.discount_minor;
    if (extrasNet === 0) {
      return `Items ${formatMinor(share.subtotal_minor, currency)}`;
    }
    const parts: string[] = [];
    if (share.tax_minor > 0) parts.push('tax');
    if (share.tip_minor > 0) parts.push('tip');
    if (share.fee_minor > 0) parts.push('fee');
    if (share.discount_minor > 0) parts.push('disc');
    const label = parts.length > 0 ? parts.join('/') : 'extras';
    const sign = extrasNet > 0 ? '+' : '-';
    return `${formatMinor(share.subtotal_minor, currency)} ${sign} ${formatMinor(Math.abs(extrasNet), currency)} ${label}`;
  }
</script>

<section class="its-root" aria-label="Itemized breakdown summary">
  <!-- Receipt Totals Card -->
  <div class="its-card">
    <div class="its-lines">
      <div class="its-line">
        <span class="its-line-label">Items subtotal</span>
        <span class="its-line-val mono-num">{formatMinor(subtotalMinor, currency)}</span>
      </div>

      {#if taxMinor > 0}
        <div class="its-line">
          <span class="its-line-label">Tax</span>
          <span class="its-line-val mono-num">{formatMinor(taxMinor, currency)}</span>
        </div>
      {/if}

      {#if tipMinor > 0}
        <div class="its-line">
          <span class="its-line-label">Tip</span>
          <span class="its-line-val mono-num">{formatMinor(tipMinor, currency)}</span>
        </div>
      {/if}

      {#if feeMinor > 0}
        <div class="its-line">
          <span class="its-line-label">Fees</span>
          <span class="its-line-val mono-num">{formatMinor(feeMinor, currency)}</span>
        </div>
      {/if}

      {#if discountMinor > 0}
        <div class="its-line">
          <span class="its-line-label">Discount</span>
          <span class="its-line-val text-pos mono-num">
            -{formatMinor(discountMinor, currency)}
          </span>
        </div>
      {/if}

      <div class="its-divider"></div>

      <div class="its-line its-total-row">
        <span class="its-total-label">Total</span>
        <span class="its-total-val mono-num">{formatMinor(totalMinor, currency)}</span>
      </div>

      {#if !isComplete && unallocatedTotalMinor > 0}
        <div class="its-line its-unalloc-row">
          <span class="its-unalloc-label">Unclaimed remaining</span>
          <span class="its-unalloc-val mono-num">
            {formatMinor(unallocatedTotalMinor, currency)}
          </span>
        </div>
      {/if}
    </div>

    <!-- Extra Charge Split Mode Toggle -->
    {#if hasExtras || canToggleMode}
      <div class="its-mode-bar">
        <span class="its-mode-label">Tax &amp; tip split</span>
        {#if canToggleMode}
          <div class="its-seg" role="radiogroup" aria-label="Tax and tip distribution mode">
            <button
              type="button"
              role="radio"
              aria-checked={extraChargeMode === 'proportional'}
              class="its-seg-btn {extraChargeMode === 'proportional' ? 'active' : ''}"
              disabled={busy}
              onclick={() => {
                if (extraChargeMode !== 'proportional') {
                  void onChangeExtraChargeMode?.('proportional');
                }
              }}
            >
              Proportional
            </button>
            <button
              type="button"
              role="radio"
              aria-checked={extraChargeMode === 'equal'}
              class="its-seg-btn {extraChargeMode === 'equal' ? 'active' : ''}"
              disabled={busy}
              onclick={() => {
                if (extraChargeMode !== 'equal') {
                  void onChangeExtraChargeMode?.('equal');
                }
              }}
            >
              Equal
            </button>
          </div>
        {:else}
          <span class="its-mode-pill">
            {extraChargeMode === 'equal' ? 'Equal split' : 'Proportional'}
          </span>
        {/if}
      </div>
    {/if}
  </div>

  <!-- Per-Member Live Breakdown -->
  <div class="its-shares-block">
    <div class="its-shares-head">
      <span class="its-shares-title">
        {allocationStatus === 'finalized' ? 'Final shares' : 'Live shares'}
      </span>
      {#if !isComplete && shareRows.length > 0}
        <span class="its-shares-note">Provisional</span>
      {/if}
    </div>

    {#if shareRows.length === 0}
      <div class="its-empty">
        Claim items above to preview each person's share.
      </div>
    {:else}
      <div class="its-shares-list">
        {#each shareRows as row (row.share.member_id)}
          <div class="its-share-row {row.isYou ? 'is-you' : ''}">
            <div class="its-share-left">
              <div class="its-share-name-row">
                <span class="its-share-name" title={row.share.member_name}>
                  {row.share.member_name || 'Member'}
                </span>
                {#if row.isYou}
                  <span class="its-you-tag">You</span>
                {/if}
              </div>
              <span class="its-share-sub mono-num">
                {row.detailText}
              </span>
            </div>
            <span class="its-share-total mono-num">
              {formatMinor(row.share.total_minor, currency)}
            </span>
          </div>
        {/each}
      </div>
    {/if}
  </div>
</section>

<style>
  .its-root {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .its-card {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    overflow: hidden;
  }

  .its-lines {
    padding: 10px 11px;
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .its-line {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
    font-size: 12px;
  }

  .its-line-label {
    color: var(--ink-secondary);
  }

  .its-line-val {
    color: var(--ink-primary);
    font-weight: 500;
  }

  .its-divider {
    height: 1px;
    background: var(--border-subtle);
    margin: 2px 0;
  }

  .its-total-row {
    font-size: 12.5px;
  }

  .its-total-label {
    font-weight: 600;
    color: var(--ink-primary);
  }

  .its-total-val {
    font-weight: 600;
    color: var(--ink-primary);
  }

  .its-unalloc-row {
    margin-top: 2px;
    padding: 4px 7px;
    border-radius: var(--radius-xs);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    font-size: 11.5px;
  }

  .its-unalloc-label {
    color: var(--warn-ink);
    font-weight: 500;
  }

  .its-unalloc-val {
    color: var(--warn-ink);
    font-weight: 600;
  }

  .its-mode-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 11px;
    border-top: 1px solid var(--border-subtle);
    background: var(--bg-sidebar);
  }

  .its-mode-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .its-mode-pill {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-full);
    padding: 1px 8px;
  }

  .its-seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    gap: 2px;
  }

  .its-seg-btn {
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .its-seg-btn:hover:not(:disabled):not(.active) {
    color: var(--ink-primary);
  }

  .its-seg-btn.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .its-shares-block {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .its-shares-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .its-shares-title {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-secondary);
  }

  .its-shares-note {
    font-size: 10.5px;
    color: var(--warn-ink);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    border-radius: var(--radius-full);
    padding: 0 6px;
    line-height: 1.5;
  }

  .its-empty {
    padding: 10px 11px;
    border: 1px dashed var(--border-hairline);
    border-radius: var(--radius-md);
    font-size: 11.5px;
    color: var(--ink-muted);
    text-align: center;
    background: var(--bg-canvas);
  }

  .its-shares-list {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .its-share-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 10px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
  }

  .its-share-row.is-you {
    background: var(--bg-selected);
    border-color: var(--border-selected);
  }

  .its-share-left {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 1px;
  }

  .its-share-name-row {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }

  .its-share-name {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .its-you-tag {
    font-size: 10px;
    font-weight: 600;
    color: var(--focus-ring);
    background: var(--bg-canvas);
    border: 1px solid var(--border-selected);
    border-radius: var(--radius-full);
    padding: 0 5px;
    line-height: 1.45;
    flex-shrink: 0;
  }

  .its-share-sub {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .its-share-total {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
    flex-shrink: 0;
  }

  @media (max-width: 767px) {
    .its-seg-btn {
      height: 30px;
      padding: 0 10px;
      font-size: 12px;
    }
  }
</style>
