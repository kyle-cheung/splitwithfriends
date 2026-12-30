<script lang="ts">
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PopoverSelect from './PopoverSelect.svelte';
  import {
    appState,
    AUTH_PAYMENT_METHOD_OPTIONS,
    extractErrorMessage,
    getPaymentHandleLabel,
    getPaymentHandlePlaceholder,
  } from '../stores/app.svelte';
  import type { PaymentMethod } from '../types';

  interface Props {
    open: boolean;
    onClose: () => void;
  }

  let { open, onClose }: Props = $props();

  let paymentMethod = $state<PaymentMethod>('');
  let paymentHandle = $state('');
  let saving = $state(false);
  let errorMessage = $state('');

  $effect(() => {
    if (open) {
      paymentMethod = appState.user?.payment_method ?? '';
      paymentHandle = appState.user?.payment_handle ?? '';
      errorMessage = '';
      saving = false;
    }
  });

  function handleMethodSelect(val: string): void {
    paymentMethod = val as PaymentMethod;
    errorMessage = '';
    if (!val) {
      paymentHandle = '';
    }
  }

  async function handleSave(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (saving || !appState.user) return;

    const trimmedHandle = paymentHandle.trim();
    if (!paymentMethod) {
      onClose();
      return;
    }
    if (!trimmedHandle) {
      errorMessage = `Please enter your ${getPaymentHandleLabel(paymentMethod).toLowerCase()}, or skip for now.`;
      return;
    }

    saving = true;
    errorMessage = '';
    try {
      await appState.updateProfile({
        name: appState.user.name,
        payment_method: paymentMethod,
        payment_handle: trimmedHandle,
      });
      onClose();
    } catch (err) {
      errorMessage = extractErrorMessage(err, 'Could not save your payment info.');
    } finally {
      saving = false;
    }
  }

  let firstName = $derived.by(() => {
    const raw = (appState.user?.name ?? '').trim();
    if (!raw) return '';
    return raw.split(/\s+/)[0];
  });
</script>

<Modal
  {open}
  {onClose}
  title={firstName ? `Welcome, ${firstName}` : 'Welcome to Receipt Club'}
  subtitle="Add how friends should pay you back — totally optional and editable anytime in Settings."
  size="sm"
  mobile="sheet"
  dirty={paymentMethod !== (appState.user?.payment_method ?? '') ||
    paymentHandle.trim() !== (appState.user?.payment_handle ?? '')}
  busy={saving}
>
  <form id="onboarding-payout-form" class="ob-form" onsubmit={handleSave} novalidate>
    {#if errorMessage}
      <div class="ob-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>{errorMessage}</span>
      </div>
    {/if}

    <div class="ob-field">
      <span class="ob-label">Default payment method</span>
      <PopoverSelect
        options={AUTH_PAYMENT_METHOD_OPTIONS}
        value={paymentMethod}
        onSelect={handleMethodSelect}
        placeholder="Choose a payment method"
        ariaLabel="Default payment method"
        disabled={saving}
        class="ob-select-full"
      />
    </div>

    {#if paymentMethod}
      <div class="ob-field">
        <label class="ob-label" for="ob-payment-handle">
          {getPaymentHandleLabel(paymentMethod)}
        </label>
        <input
          id="ob-payment-handle"
          class="input ob-input"
          type="text"
          bind:value={paymentHandle}
          placeholder={getPaymentHandlePlaceholder(paymentMethod)}
          disabled={saving}
          data-autofocus
        />
        <span class="ob-hint">
          Shown to group members when settling up with you.
        </span>
      </div>
    {:else}
      <p class="ob-note">
        Supports Interac e-Transfer, Venmo, Zelle, and Cash App so settling up takes one tap.
      </p>
    {/if}
  </form>

  {#snippet footer({ close })}
    <button
      type="button"
      class="btn btn-ghost"
      disabled={saving}
      onclick={close}
    >
      Skip for now
    </button>
    <button
      type="submit"
      form="onboarding-payout-form"
      class="btn btn-primary"
      disabled={saving || !paymentMethod}
    >
      {saving ? 'Saving…' : 'Save payment info'}
    </button>
  {/snippet}
</Modal>

<style>
  .ob-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .ob-error {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
    line-height: 1.4;
  }

  .ob-field {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .ob-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .ob-input {
    height: 36px;
  }

  .ob-form :global(.ob-select-full) {
    width: 100%;
    height: 36px;
  }

  .ob-hint,
  .ob-note {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.45;
    margin: 0;
  }

  @media (max-width: 767px) {
    .ob-input,
    .ob-form :global(.ob-select-full) {
      height: 44px;
      font-size: 14px;
    }
  }
</style>
