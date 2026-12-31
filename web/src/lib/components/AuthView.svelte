<script lang="ts">
  import { tick, untrack } from 'svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import GlassSurface from './glass/GlassSurface.svelte';
  import GoogleContinueButton from './GoogleContinueButton.svelte';
  import Icon from './Icon.svelte';
  import LegalLinks from './LegalLinks.svelte';
  import PopoverSelect from './PopoverSelect.svelte';
  import SignupCodeStep from './SignupCodeStep.svelte';
  import TurnstileCheck from './TurnstileCheck.svelte';
  import { CURRENCY_OPTIONS } from '../currency';
  import { detectHomeCurrency } from '../detectCurrency';
  import { attachPaperGrain } from '../landing/grain';
  import { readPendingSignup } from '../pendingSignup';
  import { signupErrorMessage } from '../signupErrors';
  import {
    appState,
    AUTH_PAYMENT_METHOD_OPTIONS,
    extractErrorMessage,
    getPaymentHandleLabel,
    getPaymentHandlePlaceholder,
  } from '../stores/app.svelte';
  import { TurnstileError } from '../turnstile';
  import type { PaymentMethod, PendingSignup } from '../types';

  interface Props {
    initialMode?: 'login' | 'register';
    subtitle?: string;
    /** Expense typed on the landing page, added once the visitor has an account */
    pendingExpense?: string;
    nextPath?: string;
    onAuthenticated?: () => void;
    onBackToLanding?: () => void;
    embedded?: boolean;
    frameless?: boolean;
  }

  let {
    initialMode = 'login',
    subtitle,
    pendingExpense = '',
    nextPath,
    onAuthenticated,
    onBackToLanding,
    embedded = false,
    frameless = false,
  }: Props = $props();

  let googleEnabled = $derived(appState.authProviders.google);
  let passwordEnabled = $derived(appState.authProviders.password);

  /** A signup waiting for its emailed code, including one from before a reload. */
  let pendingSignup = $state<PendingSignup | null>(readPendingSignup());
  let codeStepBusy = $state(false);

  // An unfinished signup opens on its code step, even at /login: the form may have been switched from there.
  let routeMode = untrack(() => initialMode);
  let mode = $state<'login' | 'register'>(untrack(() => (pendingSignup ? 'register' : initialMode)));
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
  let turnstile = $state<TurnstileCheck | null>(null);
  let formUsed = $state(false);

  $effect(() => {
    if (initialMode === routeMode) return;
    routeMode = initialMode;
    mode = initialMode;
  });

  let turnstileSiteKey = $derived(appState.authProviders.turnstile_site_key);
  let codeStepVisible = $derived(passwordEnabled && mode === 'register' && pendingSignup !== null);
  let emailFormVisible = $derived(passwordEnabled && (showEmailForm || !googleEnabled));

  /**
   * On an invite the form can be showing before anyone chooses it, and Cloudflare must not see that page until
   * they do. There the check waits for the first touch of the form.
   */
  let botCheckVisible = $derived(
    mode === 'register' && Boolean(turnstileSiteKey) && (!embedded || showEmailForm || formUsed),
  );

  let headingText = $derived(
    mode === 'register' ? 'Sign up for Receipt Club' : 'Log in to Receipt Club',
  );

  function switchMode(next: 'login' | 'register'): void {
    mode = next;
    errorMessage = '';
  }

  async function verifySignup(verificationId: string, code: string): Promise<void> {
    await appState.verifySignup(verificationId, code);
    onAuthenticated?.();
  }

  /** Back to the form with what was typed. After a reload, only the email is still known. */
  function restartSignup(reason = ''): void {
    email = email || (pendingSignup?.email ?? '');
    pendingSignup = null;
    showEmailForm = true;
    errorMessage = reason;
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

    const submittedMode = mode;
    submitting = true;
    try {
      if (submittedMode === 'login') {
        await appState.login({
          email: trimmedEmail,
          password,
        });
      } else {
        formUsed = true;
        await tick();
        const turnstileToken = await turnstile?.getToken();
        const pending = await appState.register({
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
          ...(turnstileToken ? { turnstile_token: turnstileToken } : {}),
        });
        if (pending) {
          pendingSignup = pending;
          return;
        }
      }
      onAuthenticated?.();
    } catch (err) {
      if (submittedMode === 'register') {
        turnstile?.reset();
        // Cancelled means they left the form while the check was running.
        if (err instanceof TurnstileError && err.reason === 'cancelled') return;
        errorMessage = signupErrorMessage(err, { googleEnabled, botCheck: Boolean(turnstileSiteKey) });
        return;
      }
      errorMessage = extractErrorMessage(err, 'Sign in failed. Please check your credentials.');
      if (googleEnabled && !errorMessage.toLowerCase().includes('google')) {
        errorMessage = `${errorMessage} Signed up or linked with Google? Use Continue with Google.`;
      }
    } finally {
      submitting = false;
    }
  }
</script>

<div class="auth-shell {embedded ? 'embedded' : ''} {frameless ? 'frameless' : ''}">
  {#if !embedded && !frameless}
    <!-- The landing page's paper, so the glass has something to catch -->
    <div class="auth-paper" aria-hidden="true">
      <canvas {@attach (canvas) => attachPaperGrain(canvas)}></canvas>
    </div>
  {/if}
  {#if !embedded && !frameless && onBackToLanding}
    <button
      type="button"
      class="auth-back-top"
      disabled={codeStepBusy}
      onclick={onBackToLanding}
    >
      <Icon name="chevron-left" size={14} />
      <span>Receipt Club</span>
    </button>
  {/if}

  <div class="auth-stack">
    {#if !embedded && !frameless}
      <div class={['auth-head', codeStepVisible && 'mark-only']}>
        <span class="auth-mark" aria-hidden="true">
          <Icon name="receipt" size={18} strokeWidth={2.05} />
        </span>
        {#if !codeStepVisible}
          <h1 class="auth-title">{headingText}</h1>
        {/if}
        {#if codeStepVisible}
          <!-- The code step has its own heading -->
        {:else if subtitle}
          <p class="auth-sub">{subtitle}</p>
        {:else if pendingExpense}
          <p class="auth-sub">
            {mode === 'register'
              ? `Create a free account to add “${pendingExpense}” and split it with friends.`
              : `Log in to add “${pendingExpense}”.`}
          </p>
        {/if}
      </div>
    {:else if subtitle && !codeStepVisible}
      <p class="auth-sub embedded-sub">{subtitle}</p>
    {/if}

    {#if !googleEnabled && !passwordEnabled}
      <div class="auth-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>No authentication provider is currently enabled on this server.</span>
      </div>
    {:else if codeStepVisible && pendingSignup}
      <SignupCodeStep
        bind:pending={pendingSignup}
        bind:busy={codeStepBusy}
        verify={verifySignup}
        onRestart={restartSignup}
        pageHeading={!embedded && !frameless}
      />

      <p class="auth-switch">
        Already have an account?
        <button
          type="button"
          class="auth-switch-btn"
          disabled={codeStepBusy}
          onclick={() => switchMode('login')}
        >
          Log in
        </button>
      </p>
    {:else if !emailFormVisible}
      <!-- Sleek Linear-style primary choice view -->
      <div class="choice-stack">
        {#if googleEnabled}
          <GoogleContinueButton
            variant="glass"
            {nextPath}
            currency={defaultCurrency}
            disabled={submitting}
          />
        {/if}

        {#if passwordEnabled}
          <div class="email-choice">
            <GlassSurface>
              <button
                type="button"
                onclick={() => {
                  showEmailForm = true;
                  errorMessage = '';
                }}
              >
                Continue with email
              </button>
            </GlassSurface>
          </div>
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

      <form class="auth-form" onsubmit={handleSubmit} onfocusin={() => (formUsed = true)} novalidate>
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

        <div class="auth-submit">
          {#if botCheckVisible && turnstileSiteKey}
            <TurnstileCheck bind:this={turnstile} siteKey={turnstileSiteKey} />
          {/if}
          <GlassButton type="submit" disabled={submitting}>
            {#if submitting}
              {mode === 'login' ? 'Logging in…' : 'Creating account…'}
            {:else}
              {mode === 'login' ? 'Log in' : 'Create account'}
            {/if}
          </GlassButton>
        </div>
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
    background: #eef0f3;
  }

  /* Landing page paper: its dinner tint and grain, both softened, with the glow behind the form */
  .auth-paper,
  .auth-paper canvas {
    position: fixed;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
  }

  .auth-paper::before {
    content: '';
    position: absolute;
    inset: 0;
    opacity: 0.6;
    background:
      radial-gradient(var(--glow-width, 54%) 68% at 50% 56%, #f4d3b0 0%, rgba(244, 211, 176, 0) 72%),
      radial-gradient(95% 110% at 50% 36%, #fdf9f3 0%, #f6eee4 54%, #ecdcc9 100%);
  }

  .auth-paper canvas {
    opacity: 0.6;
    image-rendering: pixelated;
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

  /* Every glass button here, including the ones inside the Google button and the code step */
  .auth-stack :global(.glass-button) {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    width: 100%;
    height: 48px;
    font-size: 15px;
  }

  .auth-stack {
    position: relative;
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

  /* The code step's heading follows straight on, in place of the usual one */
  .auth-head.mark-only {
    margin-bottom: 0;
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
    font-family: var(--font-serif);
    font-size: 40px;
    font-weight: 400;
    line-height: 1;
    letter-spacing: -0.024em;
    text-wrap: balance;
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

  /* Light glass: plainly the second choice next to the dark button */
  .email-choice {
    --glass-fill: 0.5;
    height: 48px;
    transition: transform 150ms var(--ease-out);
  }

  .email-choice:hover {
    --glass-fill: 0.75;
  }

  .email-choice:active {
    transform: scale(0.975);
  }

  .email-choice button {
    position: absolute;
    inset: 0;
    border-radius: inherit;
    color: var(--ink-primary);
    font-size: 15px;
    font-weight: 500;
    letter-spacing: -0.012em;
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
    color: var(--ink-secondary);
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

  .auth-submit {
    margin-top: 4px;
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

  @media (prefers-reduced-motion: reduce) {
    .email-choice {
      transition-duration: 0.01ms;
    }
  }

  @media (forced-colors: active) {
    .auth-paper {
      display: none;
    }
  }

  @media (max-width: 767px) {
    .auth-paper {
      --glow-width: 105%;
    }

    .auth-back-top {
      top: 14px;
      left: 12px;
    }

    .payout-toggle {
      min-height: 44px;
      margin: -10px 0;
    }

    .auth-input {
      height: 44px;
      font-size: 14px;
    }
  }
</style>
