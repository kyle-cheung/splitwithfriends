<script lang="ts">
  import { formatMinor } from '../currency';
  import type { MemberBadge } from '../memberBadges';
  import type { Expense } from '../types';
  import Icon from './Icon.svelte';
  import { expenseRowText, hasUnclaimedItems, ITEMS_UNCLAIMED } from './expenseRowText';

  interface Props {
    expense: Expense;
    currentMemberId: string | null;
    payerBadge: MemberBadge;
    payerFullName: string;
    /** First name, or the full name when someone else shares it. */
    payerName: string;
    dateLabel: string;
    inspected: boolean;
    /** Just added: flashes once. */
    born: boolean;
    onOpen: () => void;
  }

  let {
    expense,
    currentMemberId,
    payerBadge,
    payerFullName,
    payerName,
    dateLabel,
    inspected,
    born,
    onOpen,
  }: Props = $props();

  let text = $derived(expenseRowText(expense, currentMemberId, payerName));
  let saysUnclaimed = $derived(text.before === ITEMS_UNCLAIMED);
  let payerLabel = $derived(
    `Paid by ${expense.paid_by_member_id === currentMemberId ? 'you' : payerFullName}`,
  );

  const money = (minor: number) => formatMinor(minor, expense.settle_currency);
</script>

<!-- Screen readers get the content in this order as the button's name: title first, payer last. -->
<div
  role="button"
  tabindex="0"
  data-demo="expense-card-{expense.id}"
  class="erm {inspected ? 'inspected' : ''} {born ? 'born' : ''}"
  onclick={onOpen}
  onkeydown={(e) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      onOpen();
    }
  }}
>
  <span class="erm-title">{expense.title}</span>
  <span class="erm-total mono-num">{money(expense.settle_amount_minor)}</span>
  <span class="erm-line2">
    <span class="erm-detail">
      <span class="erm-sentence">
        {#if saysUnclaimed}
          {@render unclaimedNote()}
        {:else if text.before}
          <span>{text.before}</span>
        {/if}
        {#if text.name}<span class="erm-name {text.name.length > 5 ? 'long' : ''}">{text.name}</span>{/if}
        {#if text.after}<span>{text.after}</span>{/if}
        {#if text.amountMinor !== null}
          <span class="erm-amount mono-num {text.tone}">{money(text.amountMinor)}</span>
        {/if}
      </span>
      {#if text.paid}
        <span class="erm-paid">✓ Paid</span>
      {:else if text.partlyPaidMinor !== null}
        <span class="erm-paid"><span class="mono-num">{money(text.partlyPaidMinor)}</span> paid</span>
      {/if}
    </span>
    <span class="erm-date">{dateLabel}</span>
  </span>
  {#if hasUnclaimedItems(expense) && !saysUnclaimed}
    <span class="erm-note">{@render unclaimedNote()}</span>
  {/if}
  <span class="erm-payer" style={payerBadge.style} role="img" aria-label={payerLabel}>
    {payerBadge.initials}
  </span>
</div>

{#snippet unclaimedNote()}
  <span class="erm-unclaimed">
    <Icon name="alert-circle" size={13} />
    {ITEMS_UNCLAIMED}
  </span>
{/snippet}

<style>
  .erm {
    display: grid;
    grid-template-columns: 30px minmax(0, 1fr) auto;
    align-content: center;
    gap: 4px 10px;
    min-height: 68px;
    padding: 11px 15px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 13px;
    line-height: 18px;
    cursor: pointer;
  }

  .erm:active,
  .erm.inspected {
    background: var(--bg-sidebar);
  }

  .erm:focus-visible {
    outline-offset: -2px;
  }

  .erm.born {
    animation: ermBorn 1100ms ease-out;
  }

  @keyframes ermBorn {
    0% {
      background: var(--bg-selected);
    }
    100% {
      background: var(--bg-canvas);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .erm.born {
      animation: none;
    }
  }

  .erm-payer {
    grid-area: 1 / 1 / span 2;
    align-self: center;
    justify-self: center;
    box-sizing: border-box;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 30px;
    height: 30px;
    border: 1px var(--av-border) var(--av-ring);
    border-radius: 50%;
    background: var(--av-bg);
    color: var(--av-ink);
    font-size: 11px;
    font-weight: 600;
    line-height: 1;
  }

  .erm-title {
    grid-area: 1 / 2;
    overflow: hidden;
    color: var(--ink-primary);
    font-size: 15px;
    font-weight: 600;
    line-height: 20px;
    letter-spacing: -0.02em;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .erm-total {
    grid-area: 1 / 3;
    color: var(--ink-primary);
    font-size: 14px;
    font-weight: 600;
    line-height: 20px;
    white-space: nowrap;
  }

  /*
   * Money is never cut. When line 2 is tight, a long name shrinks first, then the payment mark drops to its own
   * line, then the date does. Items wrap by their smallest width (flex-basis 0, min-content floor).
   */
  .erm-line2 {
    grid-area: 2 / 2 / auto / span 2;
    display: flex;
    flex-wrap: wrap;
    gap: 0 10px;
    min-width: 0;
  }

  .erm-detail {
    flex: 1 1 0;
    display: flex;
    flex-wrap: wrap;
    gap: 0 8px;
    min-width: min-content;
  }

  .erm-sentence {
    flex: 1 1 0;
    display: grid;
    grid-auto-flow: column;
    justify-content: start;
    column-gap: 0.28em;
    min-width: min-content;
    max-width: max-content;
    white-space: nowrap;
  }

  .erm-name.long {
    min-width: 2.2em;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .erm-amount {
    font-weight: 500;
  }

  /* Darker than the status tokens, which are too faint for text this small. */
  .erm-amount.lent {
    color: #047857;
  }

  .erm-amount.borrowed {
    color: #be123c;
  }

  .erm-unclaimed {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--neg-ink);
  }

  .erm-paid {
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
  }

  .erm-date {
    margin-left: auto;
    font-size: 12px;
    white-space: nowrap;
  }

  .erm-note {
    grid-area: 3 / 2 / auto / span 2;
    font-size: 12px;
  }
</style>
