<script lang="ts">
  import Modal from './Modal.svelte';
  import { formatMinor } from '../currency';
  import type { GroupMember, Settlement } from '../types';

  export type PaymentWarningAction = 'save' | 'delete' | 'void';

  const COPY: Record<PaymentWarningAction, { title: string; confirm: string }> = {
    save: { title: 'Change a paid expense?', confirm: 'Save anyway' },
    delete: { title: 'Delete a paid expense?', confirm: 'Delete anyway' },
    void: { title: 'Void this payment?', confirm: 'Void payment' },
  };

  interface Props {
    open: boolean;
    action: PaymentWarningAction;
    payments: Settlement[];
    members: GroupMember[];
    onCancel: () => void;
    onConfirm: () => void;
  }

  let { open, action, payments, members, onCancel, onConfirm }: Props = $props();

  const MAX_LISTED = 4;

  let listed = $derived(payments.slice(0, MAX_LISTED));
  let hiddenCount = $derived(payments.length - listed.length);

  function nameOf(memberId: string): string {
    return members.find((m) => m.id === memberId)?.display_name ?? 'Someone';
  }

  // The split popover can still be open underneath and would swallow Escape, so handle it first.
  function handleKeydownCapture(e: KeyboardEvent): void {
    if (!open || e.key !== 'Escape' || e.isComposing) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    onCancel();
  }
</script>

<svelte:window onkeydowncapture={handleKeydownCapture} />

<Modal
  {open}
  onClose={onCancel}
  size="sm"
  mobile="sheet"
  title={COPY[action].title}
>
  <div class="pw-body">
    <ul class="pw-list">
      {#each listed as payment (payment.id)}
        <li>
          {nameOf(payment.from_member_id)} paid {nameOf(payment.to_member_id)}
          <span class="mono-num pw-amount">{formatMinor(payment.amount_minor, payment.currency)}</span>
        </li>
      {/each}
      {#if hiddenCount > 0}
        <li>and {hiddenCount} more</li>
      {/if}
    </ul>
    <p>
      {#if action === 'void'}
        It will stop counting toward the group's balances. This can't be undone.
      {:else}
        {payments.length === 1 ? 'This payment stays' : 'These payments stay'} in the group's balances,
        so what people owe each other will change. A payment can only be taken back from the group's page.
      {/if}
    </p>
  </div>

  {#snippet footer()}
    <button type="button" data-autofocus class="btn" onclick={onCancel}>Cancel</button>
    <button
      type="button"
      class="btn {action === 'save' ? 'btn-primary' : 'pw-delete'}"
      onclick={onConfirm}
    >
      {COPY[action].confirm}
    </button>
  {/snippet}
</Modal>

<style>
  .pw-body {
    display: flex;
    flex-direction: column;
    gap: 10px;
    font-size: 13px;
    line-height: 1.5;
    color: var(--ink-secondary);
  }

  .pw-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-primary);
    list-style: none;
  }

  .pw-amount {
    font-weight: 600;
  }

  .pw-delete {
    color: var(--neg-ink);
    border-color: var(--neg-border);
  }

  .pw-delete:hover:not(:disabled) {
    background: var(--neg-bg);
    border-color: var(--neg-border);
  }

  /* Sit above the split popover, which stays open while its save waits on this answer. */
  :global(.modal-backdrop.modal-backdrop:has(.pw-body)) {
    z-index: calc(var(--z-popover) + 1);
  }
</style>
