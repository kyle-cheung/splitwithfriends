<script lang="ts">
  import GoogleContinueButton from './GoogleContinueButton.svelte';
  import Icon from './Icon.svelte';
  import LegalLinks from './LegalLinks.svelte';
  import PopoverSelect from './PopoverSelect.svelte';
  import { CURRENCY_OPTIONS } from '../currency';
  import { detectHomeCurrency } from '../detectCurrency';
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
    pendingGroupName?: string;
    nextPath?: string;
    onAuthenticated?: () => void;
    onBackToLanding?: () => void;
    embedded?: boolean;
    frameless?: boolean;
  }

  let {
    initialMode = 'login',
    subtitle,
    pendingGroupName = '',
    nextPath,
    onAuthenticated,
    onBackToLanding,
    embedded = false,
    frameless = false,
  }: Props = $props();

  let googleEnabled = $derived(appState.authProviders.google);
  let passwordEnabled = $derived(appState.authProviders.password);
  let trimmedPendingGroupName = $derived(pendingGroupName.trim());

  let mode = $state<'login' | 'register'>('login');
  let showEmailForm = $state(false);
  let showAdvanced = $state(false);
  let name = $state('');
  let email = $state('');
  let password = $state('');
  let paymentMethod = $state<PaymentMethod>('');
  let paymentHandle = $state('');
  let defaultCurrency = $state(detectHomeCurrency());
  let submitting = $state(false);
  let errorMessage = $state('');

  $effect(() => {
    mode = initialMode;
  });

  let emailFormVisible = $derived(passwordEnabled && (showEmailForm || !googleEnabled));

  let headingText = $derived.by(() => {
    if (trimmedPendingGroupName) {
      return mode === 'register'
        ? `Save “${trimmedPendingGroupName}”`
        : 'Log in to Receipt Club';
    }
    return mode === 'register' ? 'Sign up for Receipt Club' : 'Log in to Receipt Club';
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
          default_currency: defaultCurrency,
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
  {#if !embedded && !frameless && onBackToLanding}
    <button
      type="button"
      class="auth-back-top"
      onclick={onBackToLanding}
    >
      <Icon name="chevron-left" size={14} />
      <span>Receipt Club</span>
    </button>
  {/if}

  <div class="auth-stack">
    {#if !embedded && !frameless}
      <div class="auth-head">
        <span class="auth-mark" aria-hidden="true">
          <Icon name="receipt" size={18} strokeWidth={2.05} />
        </span>
        <h1 class="auth-title">{headingText}</h1>
        {#if subtitle}
          <p class="auth-sub">{subtitle}</p>
        {:else if trimmedPendingGroupName}
          <p class="auth-sub">
            {mode === 'register'
              ? 'Create an account to save your club and invite friends.'
              : `Log in to create “${trimmedPendingGroupName}”.`}
          </p>
        {/if}
      </div>
    {:else if subtitle}
      <p class="auth-sub embedded-sub">{subtitle}</p>
    {/if}

    {#if !googleEnabled && !passwordEnabled}
      <div class="auth-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>No authentication provider is currently enabled on this server.</span>
      </div>
    {:else if !emailFormVisible}
      <!-- Sleek Linear-style primary choice view -->
      <div class="choice-stack">
        {#if googleEnabled}
          <GoogleContinueButton
            variant="primary"
            pill
            {nextPath}
            currency={defaultCurrency}
            disabled={submitting}
          />
        {/if}

        {#if passwordEnabled}
          <button
            type="button"
            class="email-choice-btn"
            onclick={() => {
              showEmailForm = true;
              errorMessage = '';
            }}
          >
            Continue with email
          </button>
        {/if}
      </div>

      {#if passwordEnabled}
        <p class="auth-switch">
          {#if mode === 'login'}
            Don’t have an account?
            <button type="button" class="auth-switch-btn" onclick={() => switchMode('register')}>
              Sign up
            </button>
          {:else}
            Already have an account?
            <button type="button" class="auth-switch-btn" onclick={() => switchMode('login')}>
              Log in
            </button>
          {/if}
        </p>
      {/if}
    {:else}
      <!-- Progressive email & password step -->
      {#if errorMessage}
        <div class="auth-error" role="alert">
          <Icon name="alert-circle" size={14} />
          <span>{errorMessage}</span>
        </div>
      {/if}

      <form class="auth-form" onsubmit={handleSubmit} novalidate>
        {#if mode === 'register'}
          <input
            id="auth-name"
            class="input auth-input"
            type="text"
            bind:value={name}
            placeholder="Your name"
            aria-label="Your name"
            autocomplete="name"
            required
            disabled={submitting}
          />
        {/if}

        <input
          id="auth-email"
          class="input auth-input"
          type="email"
          bind:value={email}
          placeholder="Email address"
          aria-label="Email address"
          autocomplete="email"
          required
          disabled={submitting}
        />

        <input
          id="auth-password"
          class="input auth-input"
          type="password"
          bind:value={password}
          placeholder={mode === 'register' ? 'Password (6+ characters)' : 'Password'}
          aria-label="Password"
          minlength={mode === 'register' ? 6 : undefined}
          autocomplete={mode === 'register' ? 'new-password' : 'current-password'}
          required
          disabled={submitting}
        />

        {#if mode === 'register'}
          {#if !showAdvanced}
            <button
              type="button"
              class="payout-toggle"
              onclick={() => (showAdvanced = true)}
            >
              + Advanced settings
              <span class="adv-summary">{defaultCurrency}</span>
            </button>
          {:else}
            <div class="payment-section">
              <div class="adv-row">
                <span class="adv-label">Default currency</span>
                <PopoverSelect
                  options={CURRENCY_OPTIONS}
                  value={defaultCurrency}
                  onSelect={(code) => (defaultCurrency = code)}
                  searchable
                  align="right"
                  ariaLabel="Default currency"
                  disabled={submitting}
                  minWidth={232}
                />
              </div>

              <div class="adv-row">
                <span class="adv-label">Payout method <span class="adv-opt">(optional)</span></span>
                <PopoverSelect
                  options={AUTH_PAYMENT_METHOD_OPTIONS}
                  value={paymentMethod}
                  onSelect={handlePaymentMethodSelect}
                  align="right"
                  ariaLabel="Default payment method"
                  disabled={submitting}
                />
              </div>

              {#if paymentMethod}
                <input
                  id="auth-payment-handle"
                  class="input auth-input"
                  type="text"
                  bind:value={paymentHandle}
                  placeholder={getPaymentHandlePlaceholder(paymentMethod)}
                  aria-label={getPaymentHandleLabel(paymentMethod)}
                  disabled={submitting}
                />
              {/if}
            </div>
          {/if}
        {/if}

        <button type="submit" class="auth-submit-pill" disabled={submitting}>
          {#if submitting}
            {mode === 'login' ? 'Logging in…' : 'Creating account…'}
          {:else}
            {mode === 'login' ? 'Log in' : 'Create account'}
          {/if}
        </button>
      </form>

      <div class="email-step-links">
        {#if googleEnabled}
          <button
            type="button"
            class="auth-back-options"
            onclick={() => {
              showEmailForm = false;
              errorMessage = '';
            }}
          >
            <Icon name="chevron-left" size={13} />
            <span>Other sign-in options</span>
          </button>
        {/if}

        <p class="auth-switch">
          {#if mode === 'login'}
            Don’t have an account?
            <button type="button" class="auth-switch-btn" onclick={() => switchMode('register')}>
              Sign up
            </button>
          {:else}
            Already have an account?
            <button type="button" class="auth-switch-btn" onclick={() => switchMode('login')}>
              Log in
            </button>
          {/if}
        </p>
      </div>
    {/if}

    {#if googleEnabled || passwordEnabled}
      <div class="auth-legal-wrap">
        <LegalLinks variant="consent" newTab compact={embedded || frameless} />
      </div>
    {/if}
  </div>
</div>

<style>
  .auth-shell {
    position: relative;
    min-height: 100dvh;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    padding: 40px 20px;
    background: var(--bg-canvas);
  }

  .auth-shell.embedded {
    min-height: auto;
    padding: 20px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-xs);
  }

  .auth-shell.frameless {
    min-height: auto;
    padding: 4px 0 0;
    background: transparent;
    border: none;
    border-radius: 0;
    box-shadow: none;
  }

  .auth-back-top {
    position: absolute;
    top: 22px;
    left: 24px;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 6px 10px;
    border-radius: var(--radius-full);
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .auth-back-top:hover {
    background: var(--bg-subtle);
    color: var(--ink-primary);
  }

  .auth-stack {
    width: 100%;
    max-width: 332px;
    display: flex;
    flex-direction: column;
    align-items: stretch;
  }

  .auth-shell.embedded .auth-stack,
  .auth-shell.frameless .auth-stack {
    max-width: none;
  }

  .auth-head {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    margin-bottom: 26px;
  }

  .auth-mark {
    width: 42px;
    height: 42px;
    border-radius: 11px;
    background: var(--action-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 18px;
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.16),
      0 6px 16px -6px rgba(17, 24, 39, 0.35);
  }

  .auth-title {
    margin: 0;
    font-size: 22px;
    font-weight: 600;
    letter-spacing: -0.025em;
    line-height: 1.25;
    color: var(--ink-primary);
  }

  .auth-sub {
    margin: 8px 0 0;
    font-size: 13.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
  }

  .embedded-sub {
    margin: 0 0 16px;
    text-align: center;
    font-size: 13px;
  }

  .choice-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .email-choice-btn {
    width: 100%;
    height: 44px;
    padding: 0 16px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-strong);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 13.5px;
    font-weight: 500;
    letter-spacing: -0.01em;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    box-shadow: var(--shadow-xs);
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      transform var(--dur-fast) ease;
  }

  .email-choice-btn:hover {
    background: var(--bg-sidebar);
    border-color: #9ca3af;
  }

  .email-choice-btn:active {
    transform: scale(0.99);
  }

  .email-choice-btn:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
  }

  .auth-error {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 11px;
    margin-bottom: 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
    line-height: 1.45;
  }

  .auth-error :global(.ic) {
    margin-top: 1px;
    flex-shrink: 0;
  }

  .auth-form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .auth-input {
    height: 42px;
    padding: 0 14px;
    border-radius: 10px;
    font-size: 13.5px;
  }

  .payout-toggle {
    align-self: flex-start;
    padding: 2px 0;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition: color var(--dur-fast) ease;
  }

  .payout-toggle:hover {
    color: var(--ink-primary);
  }

  .adv-summary {
    margin-left: 6px;
    color: var(--ink-muted);
    font-variant-numeric: tabular-nums;
  }

  .adv-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 42px;
  }

  .adv-label {
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .adv-opt {
    color: var(--ink-muted);
  }

  .payment-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .auth-submit-pill {
    width: 100%;
    height: 44px;
    margin-top: 4px;
    border-radius: var(--radius-full);
    border: 1px solid #0b111d;
    background: var(--action-primary);
    color: var(--ink-inverse);
    font-size: 13.5px;
    font-weight: 500;
    letter-spacing: -0.01em;
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.14),
      0 2px 6px -2px rgba(17, 24, 39, 0.3);
    transition:
      background var(--dur-fast) ease,
      transform var(--dur-fast) ease;
  }

  .auth-submit-pill:hover:not(:disabled) {
    background: var(--action-primary-hover);
  }

  .auth-submit-pill:active:not(:disabled) {
    transform: scale(0.99);
  }

  .auth-submit-pill:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }

  .email-step-links {
    margin-top: 16px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
  }

  .auth-back-options {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition: color var(--dur-fast) ease;
  }

  .auth-back-options:hover {
    color: var(--ink-primary);
  }

  .auth-switch {
    margin: 18px 0 0;
    text-align: center;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .email-step-links .auth-switch {
    margin-top: 0;
  }

  .auth-switch-btn {
    color: var(--ink-primary);
    font-weight: 500;
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
    transition: text-decoration-color var(--dur-fast) ease;
  }

  .auth-switch-btn:hover {
    text-decoration-color: var(--ink-primary);
  }

  /* Wider than the 332px button stack so the consent line settles on two balanced lines */
  .auth-legal-wrap {
    align-self: center;
    width: min(372px, calc(100vw - 40px));
    margin-top: 26px;
  }

  .auth-shell.embedded .auth-legal-wrap,
  .auth-shell.frameless .auth-legal-wrap {
    align-self: stretch;
    width: auto;
    margin-top: 18px;
  }

  @media (max-width: 767px) {
    .auth-back-top {
      top: 14px;
      left: 12px;
    }

    .email-choice-btn,
    .auth-submit-pill {
      height: 46px;
      font-size: 14px;
    }

    .auth-input {
      height: 44px;
      font-size: 14px;
    }
  }
</style>
