<script lang="ts">
  import GoogleContinueButton from './GoogleContinueButton.svelte';
  import Icon from './Icon.svelte';
  import LegalLinks from './LegalLinks.svelte';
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
    initialMode?: 'login' | 'register';
    subtitle?: string;
    nextPath?: string;
    onAuthenticated?: () => void;
    embedded?: boolean;
    frameless?: boolean;
  }

  let {
    initialMode = 'login',
    subtitle,
    nextPath,
    onAuthenticated,
    embedded = false,
    frameless = false,
  }: Props = $props();

  let googleEnabled = $derived(appState.authProviders.google);
  let passwordEnabled = $derived(appState.authProviders.password);

  let mode = $state<'login' | 'register'>('login');
  let name = $state('');
  let email = $state('');
  let password = $state('');
  let paymentMethod = $state<PaymentMethod>('');
  let paymentHandle = $state('');
  let submitting = $state(false);
  let errorMessage = $state('');

  $effect(() => {
    mode = initialMode;
  });

  function switchMode(next: 'login' | 'register'): void {
    mode = next;
    errorMessage = '';
  }

  function handlePaymentMethodSelect(val: string): void {
    paymentMethod = val as PaymentMethod;
    if (!val) {
      paymentHandle = '';
    }
  }

  async function handleSubmit(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (submitting) return;

    errorMessage = '';
    const trimmedEmail = email.trim();
    const trimmedName = name.trim();

    if (mode === 'register' && !trimmedName) {
      errorMessage = 'Please enter your name.';
      return;
    }
    if (!trimmedEmail) {
      errorMessage = 'Please enter your email address.';
      return;
    }
    if (!password) {
      errorMessage = 'Please enter a password.';
      return;
    }
    if (mode === 'register' && password.length < 6) {
      errorMessage = 'Password must be at least 6 characters.';
      return;
    }

    const trimmedHandle = paymentHandle.trim();
    const effectivePaymentMethod: PaymentMethod =
      mode === 'register' && paymentMethod && trimmedHandle ? paymentMethod : '';
    if (mode === 'register' && paymentMethod && !trimmedHandle) {
      paymentMethod = '';
    }

    submitting = true;
    try {
      if (mode === 'login') {
        await appState.login({
          email: trimmedEmail,
          password,
        });
      } else {
        await appState.register({
          name: trimmedName,
          email: trimmedEmail,
          password,
          ...(effectivePaymentMethod
            ? {
                payment_method: effectivePaymentMethod,
                payment_handle: trimmedHandle,
              }
            : {}),
        });
      }
      onAuthenticated?.();
    } catch (err) {
      errorMessage = extractErrorMessage(
        err,
        mode === 'login' ? 'Sign in failed. Please check your credentials.' : 'Could not create account.',
      );
      if (mode === 'login' && googleEnabled && !errorMessage.toLowerCase().includes('google')) {
        errorMessage = `${errorMessage} Signed up or linked with Google? Use Continue with Google.`;
      }
    } finally {
      submitting = false;
    }
  }
</script>

<div class="auth-shell {embedded ? 'embedded' : ''} {frameless ? 'frameless' : ''}">
  <div class="auth-card">
    {#if !embedded && !frameless}
      <div class="auth-brand">
        <span class="brand-mark" aria-hidden="true">
          <Icon name="scale" size={14} strokeWidth={2.1} />
        </span>
        <span class="brand-name">SplitWithFriends</span>
      </div>
    {/if}

    {#if subtitle}
      <p class="auth-subtitle">{subtitle}</p>
    {:else if !embedded && !frameless}
      <p class="auth-subtitle">
        Split bills with friends, scan receipts into line items, and keep live group balances across currencies.
      </p>
      <ul class="auth-highlights" aria-label="What you can do">
        <li>Scan any receipt photo into claimable line items with AI</li>
        <li>Share a bill link so friends can claim what they ordered</li>
        <li>Track multi-currency group balances and settle up cleanly</li>
      </ul>
    {/if}

    {#if googleEnabled || passwordEnabled}
      <LegalLinks variant="consent" newTab compact={embedded || frameless} />
    {/if}

    {#if googleEnabled}
      <div class="oauth-block">
        <GoogleContinueButton {nextPath} disabled={submitting} />
      </div>

      {#if passwordEnabled}
        <div class="oauth-divider" aria-hidden="true">
          <span>or continue with email</span>
        </div>
      {/if}
    {/if}

    {#if passwordEnabled}
      <div class="mode-tabs" role="tablist" aria-label="Authentication mode">
        <button
          type="button"
          role="tab"
          aria-selected={mode === 'login'}
          class="mode-tab {mode === 'login' ? 'active' : ''}"
          onclick={() => switchMode('login')}
        >
          Sign in
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={mode === 'register'}
          class="mode-tab {mode === 'register' ? 'active' : ''}"
          onclick={() => switchMode('register')}
        >
          Create account
        </button>
      </div>

      {#if errorMessage}
        <div class="auth-error" role="alert">
          <Icon name="alert-circle" size={14} />
          <span>{errorMessage}</span>
        </div>
      {/if}

      <form class="auth-form" onsubmit={handleSubmit} novalidate>
        {#if mode === 'register'}
          <div class="field">
            <label class="field-label" for="auth-name">Name</label>
            <input
              id="auth-name"
              class="input auth-input"
              type="text"
              bind:value={name}
              placeholder="Alex Chen"
              autocomplete="name"
              required
              disabled={submitting}
            />
          </div>
        {/if}

        <div class="field">
          <label class="field-label" for="auth-email">Email</label>
          <input
            id="auth-email"
            class="input auth-input"
            type="email"
            bind:value={email}
            placeholder="you@example.com"
            autocomplete="email"
            required
            disabled={submitting}
          />
        </div>

        <div class="field">
          <label class="field-label" for="auth-password">Password</label>
          <input
            id="auth-password"
            class="input auth-input"
            type="password"
            bind:value={password}
            placeholder={mode === 'register' ? 'At least 6 characters' : 'Enter password'}
            minlength={mode === 'register' ? 6 : undefined}
            autocomplete={mode === 'register' ? 'new-password' : 'current-password'}
            required
            disabled={submitting}
          />
        </div>

        {#if mode === 'register'}
          <div class="payment-section">
            <div class="payment-section-header">
              <span class="field-label">Default payment method</span>
              <span class="optional-tag">Optional</span>
            </div>

            <PopoverSelect
              options={AUTH_PAYMENT_METHOD_OPTIONS}
              value={paymentMethod}
              onSelect={handlePaymentMethodSelect}
              placeholder="None"
              ariaLabel="Default payment method"
              disabled={submitting}
              class="auth-select-full"
            />

            {#if paymentMethod}
              <div class="field handle-field">
                <label class="field-label" for="auth-payment-handle">
                  {getPaymentHandleLabel(paymentMethod)}
                </label>
                <input
                  id="auth-payment-handle"
                  class="input auth-input"
                  type="text"
                  bind:value={paymentHandle}
                  placeholder={getPaymentHandlePlaceholder(paymentMethod)}
                  aria-describedby={!paymentHandle.trim() ? 'auth-payment-handle-hint' : undefined}
                  disabled={submitting}
                />
                {#if !paymentHandle.trim()}
                  <span id="auth-payment-handle-hint" class="field-hint">
                    Leave blank to skip for now — you can add it later in Settings.
                  </span>
                {/if}
              </div>
            {/if}
          </div>
        {/if}

        <button type="submit" class="btn btn-primary auth-submit" disabled={submitting}>
          {#if submitting}
            {mode === 'login' ? 'Signing in...' : 'Creating account...'}
          {:else}
            {mode === 'login' ? 'Sign in' : 'Create account'}
          {/if}
        </button>
      </form>
    {:else if !googleEnabled}
      <div class="auth-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>No authentication provider is currently enabled on this server.</span>
      </div>
    {/if}
  </div>

  {#if !embedded && !frameless}
    <div class="auth-legal-foot">
      <LegalLinks variant="footer" />
    </div>
  {/if}
</div>

<style>
  .auth-shell {
    min-height: 100%;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 14px;
    padding: 24px 16px;
    background: var(--bg-sidebar);
  }

  .auth-highlights {
    margin: -8px 0 14px;
    padding-left: 17px;
    font-size: 12px;
    line-height: 1.5;
    color: var(--ink-secondary);
  }

  .auth-highlights li {
    margin-bottom: 3px;
  }

  .auth-highlights li:last-child {
    margin-bottom: 0;
  }

  .auth-legal-foot {
    width: 100%;
    max-width: 396px;
  }

  .auth-shell.embedded {
    min-height: auto;
    padding: 0;
    background: transparent;
  }

  .auth-card {
    width: 100%;
    max-width: 396px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    padding: 24px;
    box-shadow: var(--shadow-sm);
  }

  .auth-shell.embedded .auth-card {
    max-width: none;
    box-shadow: none;
    padding: 20px;
  }

  .auth-shell.frameless .auth-card {
    max-width: none;
    border: none;
    border-radius: 0;
    box-shadow: none;
    padding: 0;
    background: transparent;
  }

  .oauth-block {
    margin-bottom: 14px;
  }

  .oauth-divider {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 14px;
    color: var(--ink-muted);
    font-size: 11.5px;
  }

  .oauth-divider::before,
  .oauth-divider::after {
    content: '';
    flex: 1;
    height: 1px;
    background: var(--border-hairline);
  }

  .auth-brand {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
  }

  .brand-mark {
    width: 24px;
    height: 24px;
    border-radius: var(--radius-sm);
    background: var(--action-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .brand-name {
    font-size: 14.5px;
    font-weight: 600;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
  }

  .auth-subtitle {
    font-size: 12.5px;
    color: var(--ink-secondary);
    margin-bottom: 16px;
    line-height: 1.45;
  }

  .mode-tabs {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 3px;
    padding: 3px;
    background: var(--bg-subtle);
    border-radius: var(--radius-md);
    margin-bottom: 16px;
  }

  .mode-tab {
    height: 30px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .mode-tab:hover:not(.active) {
    color: var(--ink-primary);
  }

  .mode-tab.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .auth-error {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 10px;
    margin-bottom: 14px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
    line-height: 1.4;
  }

  .auth-error :global(.ic) {
    margin-top: 1px;
  }

  .auth-form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .field-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .auth-input {
    height: 34px;
  }

  .payment-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 10px;
    margin-top: 2px;
    border-top: 1px solid var(--border-subtle);
  }

  .payment-section-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .optional-tag {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .handle-field {
    margin-top: 2px;
  }

  .field-hint {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.35;
  }

  .auth-form :global(.auth-select-full) {
    width: 100%;
    height: 34px;
  }

  .auth-submit {
    width: 100%;
    height: 36px;
    margin-top: 4px;
    font-size: 13px;
  }

  @media (max-width: 767px) {
    .auth-card {
      padding: 20px 18px;
    }

    .mode-tab {
      height: 38px;
    }

    .auth-input,
    .auth-submit,
    .auth-form :global(.auth-select-full) {
      height: 44px;
      font-size: 14px;
    }
  }
</style>
