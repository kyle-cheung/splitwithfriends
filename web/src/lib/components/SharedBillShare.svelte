<!--
  The share area on a shared bill once someone has a seat: their share, one blue button, and paying as a second
  choice. Pinned to the bottom on phones; the page's right-hand column from 900px.
  Unsaved claims: blue Save with Discard. Otherwise the blue button opens the group. Paying is a light capsule that
  opens the payer's details, or a small copy control beside the amount when the payer has no payout info.
-->
<script lang="ts">
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import { formatMinor, minorToInputString } from '../currency';
  import { getPaymentMethodLabel } from '../stores/app.svelte';
  import type { GroupMember, ItemizedSummary, SharedExpenseResponse } from '../types';

  interface Props {
    shared: SharedExpenseResponse;
    viewerMemberId: string;
    /** The bill with unsaved claims applied, while there are any. */
    draftSummary: ItemizedSummary | null;
    unsavedCount: number;
    saving: boolean;
    /** A claim was saved and the amount to pay hasn't been re-read yet. */
    payStale: boolean;
    /** Re-reading it failed. */
    updateFailed: boolean;
    goingToGroup: boolean;
    groupError: string;
    onSave: () => void;
    onDiscard: () => void;
    onRetry: () => void;
    onGoToGroup: () => void;
    /** The bar's height, so the page can keep room for it on phones. */
    height?: number;
  }

  let {
    shared,
    viewerMemberId,
    draftSummary,
    unsavedCount,
    saving,
    payStale,
    updateFailed,
    goingToGroup,
    groupError,
    onSave,
    onDiscard,
    onRetry,
    onGoToGroup,
    height = $bindable(0),
  }: Props = $props();

  let primaryEl = $state<HTMLDivElement | null>(null);
  let drawerOpen = $state(false);
  let copiedField = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  $effect(() => () => {
    if (copyTimer) clearTimeout(copyTimer);
  });

  /** After Save or Discard the button under focus goes away: put focus on the one that replaced it. */
  export function focusPrimary(): void {
    primaryEl?.querySelector<HTMLButtonElement>('button')?.focus();
  }

  function firstName(name: string): string {
    return name.trim().split(/\s+/)[0] || 'them';
  }

  function sanitizePaymentHandle(raw: string, kind: 'venmo' | 'cashapp'): string | null {
    const trimmed = raw.trim();
    const stripped = kind === 'venmo' ? trimmed.replace(/^@+/, '') : trimmed.replace(/^\$+/, '');
    if (!stripped) return null;
    if (
      stripped.includes('://') ||
      /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(stripped) ||
      /[\s/\\:?#&%<>'"`\u0000-\u001f\u007f]/.test(stripped)
    ) {
      return null;
    }
    if (kind === 'cashapp' && !/^[A-Za-z0-9_-]+$/.test(stripped)) {
      return null;
    }
    return stripped;
  }

  let dirty = $derived(unsavedCount > 0);
  let payer = $derived<GroupMember | null>(
    shared.members.find((m) => m.id === shared.expense.paid_by_member_id) ?? null,
  );
  let paidCurrency = $derived(shared.expense.paid_currency || shared.expense.settle_currency || 'USD');
  let settleCurrency = $derived(shared.expense.settle_currency || paidCurrency);
  let isUsdCurrency = $derived(settleCurrency.trim().toUpperCase() === 'USD');

  let isViewerPayer = $derived(shared.expense.paid_by_member_id === viewerMemberId);
  let summary = $derived(dirty && draftSummary ? draftSummary : shared.summary);
  let myBreakdown = $derived(summary.members.find((m) => m.member_id === viewerMemberId) ?? null);
  /** Unclaimed items sit with the payer in the ledger. Their share here is what they claimed, as in Breakdown. */
  let unclaimedOnMeMinor = $derived(isViewerPayer ? summary.unclaimed_with_extras_minor : 0);
  let mySplit = $derived(
    shared.expense.splits.find((s) => s.member_id === viewerMemberId) ??
      shared.summary.splits.find((s) => s.member_id === viewerMemberId) ??
      null,
  );
  let myLedgerMinor = $derived(myBreakdown?.total_minor ?? 0);
  let myClaimedMinor = $derived(myLedgerMinor - unclaimedOnMeMinor);
  let myExtrasMinor = $derived(myClaimedMinor - (myBreakdown?.item_subtotal_minor ?? 0));
  let mySettleMinor = $derived(mySplit?.share_minor ?? myBreakdown?.settle_minor ?? myLedgerMinor);
  let myPaidMinor = $derived(mySplit?.paid_minor ?? 0);
  let myRemainingMinor = $derived(Math.max(0, shared.viewer_payable_minor ?? 0));
  let formattedRemaining = $derived(formatMinor(myRemainingMinor, settleCurrency));
  let hasPaidShare = $derived(!isViewerPayer && mySettleMinor > 0 && myPaidMinor >= mySettleMinor);
  // The viewer's net in the settle currency: positive when the group owes them.
  let myNetMinor = $derived(shared.viewer_net_minor ?? 0);
  let formattedNet = $derived(formatMinor(Math.abs(myNetMinor), settleCurrency));
  let canPay = $derived(!isViewerPayer && !payStale && myRemainingMinor > 0);

  let payerMethod = $derived(payer?.payment_method ?? '');
  let payerHandle = $derived((payer?.payment_handle ?? '').trim());
  let payerMethodLabel = $derived(getPaymentMethodLabel(payerMethod));
  let hasPayerPaymentInfo = $derived(Boolean(payerMethod && (payerHandle || payerMethod === 'cash')));
  let safeVenmoHandle = $derived(payerMethod === 'venmo' ? sanitizePaymentHandle(payerHandle, 'venmo') : null);
  let safeCashTag = $derived(payerMethod === 'cashapp' ? sanitizePaymentHandle(payerHandle, 'cashapp') : null);
  let majorRemainingForDeepLink = $derived(minorToInputString(myRemainingMinor, settleCurrency));
  let paymentMemo = $derived(
    shared.group_name ? `${shared.group_name}: ${shared.expense.title}` : shared.expense.title,
  );

  let venmoUrl = $derived.by<string | null>(() => {
    if (!safeVenmoHandle || myRemainingMinor <= 0) return null;
    const base = `venmo://paycharge?txn=pay&recipients=${encodeURIComponent(safeVenmoHandle)}`;
    // Strictly pass numeric amount ONLY when currency === "USD"
    const amountPart = isUsdCurrency ? `&amount=${encodeURIComponent(majorRemainingForDeepLink)}` : '';
    return `${base}${amountPart}&note=${encodeURIComponent(paymentMemo)}`;
  });

  let cashAppUrl = $derived.by<string | null>(() => {
    if (!safeCashTag || myRemainingMinor <= 0) return null;
    const base = `https://cash.app/$${encodeURIComponent(safeCashTag)}`;
    // Strictly pass numeric amount ONLY when currency === "USD"
    return isUsdCurrency ? `${base}/${encodeURIComponent(majorRemainingForDeepLink)}` : base;
  });

  let showDrawer = $derived(!dirty && drawerOpen && Boolean(payer) && hasPayerPaymentInfo && canPay);

  let shareNote = $derived.by(() => {
    if (dirty) return '';
    if (!isViewerPayer && !hasPaidShare && myPaidMinor > 0) return `${formatMinor(myPaidMinor, settleCurrency)} paid`;
    // Paid, and the group owes them on top: say so beside the Paid badge.
    if (hasPaidShare && !payStale && myNetMinor > 0) return `You're owed ${formattedNet}`;
    return '';
  });

  let shareSub = $derived.by(() => {
    const unsaved = `${unsavedCount} unsaved ${unsavedCount === 1 ? 'change' : 'changes'}`;
    const unclaimed = `${formatMinor(unclaimedOnMeMinor, paidCurrency)} unclaimed is on you`;
    if (dirty) return unclaimedOnMeMinor > 0 ? `${unsaved} · ${unclaimed}` : unsaved;
    if (unclaimedOnMeMinor > 0) return unclaimed;
    if (myClaimedMinor <= 0) return 'nothing claimed yet';
    if (myExtrasMinor > 0) return `incl. ${formatMinor(myExtrasMinor, paidCurrency)} tax & tip`;
    if (myExtrasMinor < 0) return `incl. ${formatMinor(myExtrasMinor, paidCurrency)} discount`;
    return 'incl. tax & tip';
  });

  async function copyText(text: string, field: string): Promise<void> {
    let copied = false;
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      try {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        copied = document.execCommand('copy');
        document.body.removeChild(ta);
      } catch {
        copied = false;
      }
    }
    if (!copied) return;
    copiedField = field;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copiedField = null;
      copyTimer = null;
    }, 1800);
  }
</script>

<section class="share-area" aria-label="Your share" bind:offsetHeight={height}>
  {#if showDrawer && payer}
    <div class="pay-drawer" id="pay-details">
      <div class="pay-head">
        <span class="pay-title">Pay {payer.display_name} via {payerMethodLabel}</span>
        <button type="button" class="pay-close" aria-label="Close payment details" onclick={() => (drawerOpen = false)}>
          <Icon name="x" size={14} />
        </button>
      </div>

      <div class="pay-row">
        {#if payerHandle}
          <span class="pay-handle mono-num">{payerHandle}</span>
          <button type="button" class="btn btn-sm" onclick={() => copyText(payerHandle, 'handle')}>
            <Icon name={copiedField === 'handle' ? 'check' : 'copy'} size={12} />
            <span>{copiedField === 'handle' ? 'Copied' : 'Copy'}</span>
          </button>
        {/if}
        {#if payerMethod === 'venmo' && venmoUrl}
          <a href={venmoUrl} class="btn btn-sm" rel="noopener noreferrer">
            <span>Open Venmo</span>
            <Icon name="arrow-right" size={12} />
          </a>
        {:else if payerMethod === 'cashapp' && cashAppUrl}
          <a href={cashAppUrl} target="_blank" class="btn btn-sm" rel="noopener noreferrer">
            <span>Open Cash App</span>
            <Icon name="arrow-right" size={12} />
          </a>
        {:else if payerMethod === 'etransfer'}
          <button type="button" class="btn btn-sm" onclick={() => copyText(paymentMemo, 'memo')}>
            <Icon name={copiedField === 'memo' ? 'check' : 'copy'} size={12} />
            <span>{copiedField === 'memo' ? 'Memo copied' : 'Copy memo'}</span>
          </button>
        {/if}
      </div>

      {#if !isUsdCurrency && (payerMethod === 'venmo' || payerMethod === 'cashapp')}
        <p class="pay-note">Enter {formattedRemaining} manually in {payerMethodLabel}</p>
      {/if}
    </div>
  {/if}

  <div class="share-grid">
    <div class="share-sum">
      <p class="share-lbl">
        Your share
        {#if shareNote}<span class="share-note">· {shareNote}</span>{/if}
      </p>
      <p class="share-amt mono-num">{formatMinor(myClaimedMinor, paidCurrency)}</p>
      <p class="share-sub" aria-live="polite">{shareSub}</p>
    </div>

    <div class="share-main" bind:this={primaryEl}>
      {#if dirty}
        <button type="button" class="soft discard" disabled={saving} onclick={onDiscard}>Discard</button>
        <GlassButton disabled={saving} onclick={onSave}>{saving ? 'Saving…' : 'Save'}</GlassButton>
      {:else}
        <GlassButton disabled={goingToGroup} onclick={onGoToGroup} aria-label="Go to {shared.group_name}">
          <span class="go-label">{goingToGroup ? 'Opening…' : `Go to ${shared.group_name}`}</span>
        </GlassButton>
      {/if}
    </div>

    {#if !dirty}
      <div class="share-second">
        {#if isViewerPayer}
          <span class="share-tag">You paid this bill</span>
        {:else if payStale && updateFailed}
          <button type="button" class="soft" onclick={onRetry}>Couldn't update. Retry</button>
        {:else if payStale}
          <span class="share-tag" role="status">Updating…</span>
        {:else if canPay && payer && hasPayerPaymentInfo}
          <button
            type="button"
            class="soft pay"
            aria-expanded={showDrawer}
            aria-controls={showDrawer ? 'pay-details' : undefined}
            onclick={() => (drawerOpen = !drawerOpen)}
          >
            <span class="pay-name">Pay {firstName(payer.display_name)}</span>
            <span class="mono-num">{formattedRemaining}</span>
            <Icon name={showDrawer ? 'chevron-down' : 'chevron-right'} size={14} />
          </button>
        {:else if canPay && payer}
          <span class="pay-copy">
            <span class="pay-copy-text">
              <span class="pay-name">Pay {firstName(payer.display_name)}</span>
              <span class="mono-num">{formattedRemaining}</span>
            </span>
            <button
              type="button"
              class="copy-btn"
              aria-label={copiedField === 'amount' ? 'Copied' : `Copy ${formattedRemaining}`}
              title={copiedField === 'amount' ? 'Copied' : `Copy ${formattedRemaining}`}
              onclick={() => copyText(formattedRemaining, 'amount')}
            >
              <Icon name={copiedField === 'amount' ? 'check' : 'copy'} size={14} />
            </button>
          </span>
        {:else if hasPaidShare}
          {@render settledBadge('Paid')}
        {:else if myNetMinor > 0}
          {@render settledBadge(`You're owed ${formattedNet}`)}
        {:else if myNetMinor < 0}
          <span class="share-tag">You owe {formattedNet} in the group overall</span>
        {:else if mySettleMinor > 0}
          {@render settledBadge("You're settled up")}
        {/if}
      </div>
    {/if}

    {#if groupError && !dirty}
      <p class="share-error" role="alert">{groupError}</p>
    {/if}
  </div>
</section>

{#snippet settledBadge(label: string)}
  <span class="settled">
    <Icon name="check" size={13} strokeWidth={2.4} />
    <span>{label}</span>
  </span>
{/snippet}

<style>
  /* Phones: a bar pinned over the paper */
  .share-area {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: var(--z-sticky);
    padding: 12px max(18px, env(safe-area-inset-right, 0px)) calc(14px + env(safe-area-inset-bottom, 0px))
      max(18px, env(safe-area-inset-left, 0px));
    background: var(--bg-paper-bar);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    border-top: 1px solid var(--border-paper);
    text-align: left;
  }

  /* The share amount keeps its width; what sits beside it shrinks, wraps or trims the payer's name instead. */
  .share-grid {
    display: grid;
    grid-template-columns: minmax(min-content, 1fr) minmax(0, auto);
    grid-template-areas:
      'sum second'
      'main main'
      'error error';
    align-items: center;
    column-gap: 12px;
    width: 100%;
    max-width: 400px;
    margin: 0 auto;
  }

  .share-sum {
    grid-area: sum;
    min-width: 0;
  }

  .share-second {
    grid-area: second;
    display: flex;
    justify-content: flex-end;
    min-width: 0;
  }

  .share-second:empty {
    display: none;
  }

  /* Spans both columns: its long group name mustn't widen them. */
  .share-main {
    grid-area: main;
    contain: inline-size;
    display: flex;
    gap: 10px;
    margin-top: 10px;
    min-width: 0;
  }

  .share-main :global(.glass-button) {
    flex: 1;
    min-width: 0;
    height: 48px;
    font-size: 15px;
  }

  .go-label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .share-error {
    grid-area: error;
    contain: inline-size;
    margin: 8px 0 0;
    font-size: 13px;
    color: var(--neg-ink);
    text-align: center;
  }

  .share-lbl,
  .share-sub {
    contain: inline-size;
    margin: 0;
    font-size: 12.5px;
    color: var(--ink-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .share-amt {
    margin: 0;
    white-space: nowrap;
    font-size: 21px;
    font-weight: 600;
    line-height: 1.25;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
  }

  /* The second choice: a light capsule on the paper */
  .soft {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-height: 44px;
    padding: 0 16px;
    border-radius: var(--radius-full);
    border: 1px solid var(--bg-canvas);
    background: color-mix(in srgb, var(--bg-canvas) 62%, transparent);
    box-shadow:
      0 0 0 0.5px var(--border-paper),
      0 6px 14px -6px rgba(120, 80, 40, 0.28);
    color: var(--ink-primary);
    font-size: 14px;
    font-weight: 500;
    white-space: nowrap;
    transition:
      background var(--dur-fast) var(--ease-out),
      transform 150ms var(--ease-out);
  }

  @media (hover: hover) {
    .soft:hover:not(:disabled) {
      background: var(--bg-canvas);
    }
  }

  .soft:active:not(:disabled) {
    transform: scale(0.975);
  }

  .soft:disabled {
    opacity: 0.6;
  }

  .discard {
    height: 48px;
    padding: 0 20px;
    font-size: 15px;
  }

  .soft.pay {
    min-width: 0;
    max-width: 100%;
  }

  .pay-name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .pay-copy {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    min-width: 0;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  /* Name over amount when the two don't fit on one line */
  .pay-copy-text {
    display: inline-flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    column-gap: 4px;
    min-width: 0;
    text-align: right;
  }

  .pay-copy-text .mono-num {
    white-space: nowrap;
  }

  .copy-btn {
    flex: none;
  }

  .copy-btn {
    position: relative;
    display: inline-grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border-radius: var(--radius-full);
    color: var(--ink-secondary);
  }

  /* A 44px tap area around the small control */
  .copy-btn::before {
    content: '';
    position: absolute;
    inset: -6px;
  }

  @media (hover: hover) {
    .copy-btn:hover {
      background: var(--bg-hover);
      color: var(--ink-primary);
    }
  }

  .share-tag {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    text-align: right;
  }

  .settled {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-height: 36px;
    padding: 0 12px;
    border-radius: var(--radius-full);
    border: 1px solid var(--pos-border);
    background: var(--pos-bg);
    color: var(--pos-ink);
    min-width: 0;
    font-size: 13px;
    font-weight: 500;
  }

  .pay-drawer {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-width: 400px;
    margin: 0 auto 10px;
    padding: 4px 10px 10px 12px;
    border-radius: var(--radius-lg);
    background: var(--bg-canvas);
    box-shadow: var(--shadow-sm);
  }

  .pay-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .pay-title {
    font-size: 13px;
    font-weight: 600;
  }

  .pay-close {
    display: inline-grid;
    place-items: center;
    width: 44px;
    height: 44px;
    margin-right: -8px;
    border-radius: var(--radius-full);
    color: var(--ink-secondary);
  }

  .pay-row {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .pay-handle {
    flex: 1;
    min-width: 0;
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .pay-row :global(.btn) {
    flex-shrink: 0;
    min-height: 44px;
  }

  .pay-note {
    margin: 0;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  /* Desktop: the page's right-hand column, beside the slip */
  @media (min-width: 900px) {
    .share-area {
      position: static;
      padding: 0;
      background: none;
      backdrop-filter: none;
      -webkit-backdrop-filter: none;
      border: 0;
    }

    .share-grid {
      grid-template-columns: minmax(0, 1fr);
      grid-template-areas:
        'sum'
        'main'
        'second'
        'error';
      max-width: none;
    }

    .share-lbl {
      font-size: 14px;
    }

    .share-sub {
      font-size: 13.5px;
    }

    .share-amt {
      font-size: 38px;
      letter-spacing: -0.04em;
      line-height: 1.15;
    }

    .share-main {
      margin-top: 22px;
    }

    .share-second {
      justify-content: stretch;
      margin-top: 12px;
    }

    .share-second > .soft {
      width: 100%;
      height: 48px;
      font-size: 15px;
    }

    .share-tag {
      text-align: left;
    }

    .pay-drawer {
      order: 2;
      max-width: none;
      margin: 12px 0 0;
    }

    .share-area {
      display: flex;
      flex-direction: column;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .soft {
      transition: none;
    }
  }

  @media (forced-colors: active) {
    .share-area,
    .soft,
    .settled {
      border: 1px solid CanvasText;
    }
  }
</style>
