<script lang="ts">
  import LogoMark from './LogoMark.svelte';
  import { tick, untrack } from 'svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import GlassSurface from './glass/GlassSurface.svelte';
  import GoogleContinueButton from './GoogleContinueButton.svelte';
  import Icon from './Icon.svelte';
  import LegalLinks from './LegalLinks.svelte';
  import PaperBackdrop from './PaperBackdrop.svelte';
  import PopoverSelect from './PopoverSelect.svelte';
  import SignupCodeStep from './SignupCodeStep.svelte';
  import TurnstileCheck from './TurnstileCheck.svelte';
  import { CURRENCY_OPTIONS } from '../currency';
  import { detectHomeCurrency } from '../detectCurrency';
  import { readPendingSignup } from '../pendingSignup';
  import { signupErrorMessage } from '../signupErrors';
  import { appState, extractErrorMessage } from '../stores/app.svelte';
  import { TurnstileError } from '../turnstile';
  import type { PendingSignup } from '../types';

  interface Props {
    initialMode?: 'login' | 'register';
    subtitle?: string;
    /** Expense typed on the landing page, added once the visitor has an account */
    pendingExpense?: string;
    nextPath?: string;
    onAuthenticated?: () => void;
    onBackToLanding?: () => void;
    /** Inline on a link page's paper, with no card. Also set by AuthModal together with `frameless`. */
    embedded?: boolean;
    frameless?: boolean;
    /** The serif heading on paper, such as "Sign in to claim your items". Embedded only. */
    heading?: string;
    /** The heading while creating an account. Falls back to `heading`. */
    registerHeading?: string;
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
    heading,
    registerHeading,
  }: Props = $props();


  let stackEl = $state<HTMLDivElement | null>(null);
  let headingEl = $state<HTMLHeadingElement | null>(null);
  let codeStep = $state<SignupCodeStep | null>(null);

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

  /** On a link page's paper. AuthModal sets `embedded` too, but `frameless` keeps its own look. */
  let paper = $derived(embedded && !frameless);
  let paperHeading = $derived(mode === 'register' ? (registerHeading ?? heading) : heading);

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

  /** The first control someone would use next: the code field, the first form field, or the Google button. */
  export function focus(options?: FocusOptions): void {
    if (codeStepVisible) {
      codeStep?.focus();
      return;
    }
    stackEl
      ?.querySelector<HTMLElement>('input:not([disabled]), button:not([disabled])')
      ?.focus(options);
  }

  /** On paper, a step change moves focus to what changed. The standalone page and the modal keep theirs. */
  async function focusAfterStep(target: 'heading' | 'control'): Promise<void> {
    if (!paper) return;
    await tick();
    if (target === 'heading' && headingEl) {
      headingEl.focus();
    } else {
      focus();
    }
  }

  function switchMode(next: 'login' | 'register'): void {
    mode = next;
    errorMessage = '';
    void focusAfterStep('heading');
  }

  function showEmailStep(show: boolean): void {
    showEmailForm = show;
    errorMessage = '';
    void focusAfterStep('control');
  }

  async function verifySignup(verificationId: string, code: string): Promise<void> {
    // Read before awaiting: signing in can unmount this form (a shared bill hides it once someone is signed in)
    const done = onAuthenticated;
    await appState.verifySignup(verificationId, code);
    done?.();
  }

  /** Back to the form with what was typed. After a reload, only the email is still known. */
  function restartSignup(reason = ''): void {
    email = email || (pendingSignup?.email ?? '');
    pendingSignup = null;
    showEmailForm = true;
    errorMessage = reason;
  }

  async function handleSubmit(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (submitting) return;
    const done = onAuthenticated;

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
          ...(turnstileToken ? { turnstile_token: turnstileToken } : {}),
        });
        if (pending) {
          pendingSignup = pending;
          return;
        }
      }
      done?.();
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

<div class={['auth-shell', embedded && 'embedded', frameless && 'frameless', paper && 'paper']}>
  {#if !embedded && !frameless}
    <PaperBackdrop />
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

  <div class="auth-stack" bind:this={stackEl}>
    {#if !embedded && !frameless}
      <div class={['auth-head', codeStepVisible && 'mark-only']}>
        <span class="auth-mark" aria-hidden="true">
          <LogoMark />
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
    {:else if paper}
      {#if !codeStepVisible && (paperHeading || subtitle)}
        <div class="paper-head">
          {#if paperHeading}
            <h2 bind:this={headingEl} class="paper-title" tabindex="-1">{paperHeading}</h2>
          {/if}
          {#if subtitle}
            <p class="paper-lead">{subtitle}</p>
          {/if}
        </div>
      {/if}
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
        bind:this={codeStep}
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
              <button type="button" onclick={() => showEmailStep(true)}>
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
        <!-- Labels show on paper; elsewhere the placeholder says it and the label is for screen readers -->
        {#if mode === 'register'}
          <label class="auth-field">
            <span class={paper ? 'field-label' : 'sr-only'}>Your name</span>
            <input
              id="auth-name"
              class="input auth-input"
              type="text"
              bind:value={name}
              placeholder={paper ? undefined : 'Your name'}
              autocomplete="name"
              required
              disabled={submitting}
            />
          </label>
        {/if}

        <label class="auth-field">
          <span class={paper ? 'field-label' : 'sr-only'}>Email address</span>
          <input
            id="auth-email"
            class="input auth-input"
            type="email"
            bind:value={email}
            placeholder={paper ? undefined : 'Email address'}
            autocomplete="email"
            required
            disabled={submitting}
          />
        </label>

        <label class="auth-field">
          <span class={paper ? 'field-label' : 'sr-only'}>Password</span>
          <input
            id="auth-password"
            class="input auth-input"
            type="password"
            bind:value={password}
            placeholder={paper
              ? mode === 'register'
                ? '6+ characters'
                : undefined
              : mode === 'register'
                ? 'Password (6+ characters)'
                : 'Password'}
            minlength={mode === 'register' ? 6 : undefined}
            autocomplete={mode === 'register' ? 'new-password' : 'current-password'}
            required
            disabled={submitting}
          />
        </label>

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
            <!-- Payout methods wait for settlement providers; until then they're set in Settings -->
            <div class="adv-row">
              <div class="adv-copy">
                <span class="adv-label">Default currency</span>
                <span class="adv-help">Used for new groups you create.</span>
              </div>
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
            onclick={() => showEmailStep(false)}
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
        <LegalLinks variant="consent" newTab compact={(embedded || frameless) && !paper} />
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
    background: var(--bg-cream);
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
    display: inline-flex;
    margin-bottom: 18px;
    font-size: 46px;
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

  .adv-copy {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .adv-label {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .adv-help {
    font-size: 12px;
    line-height: 1.4;
    color: var(--ink-secondary);
  }

  .adv-row :global(.ps-trigger) {
    flex-shrink: 0;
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

  /* A form field and its label. Off paper the label is for screen readers only */
  .auth-field {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  /* On a link page's paper: no card, a serif heading, visible labels */
  .auth-shell.paper {
    min-height: auto;
    padding: 0;
    background: transparent;
    border: none;
    border-radius: 0;
    box-shadow: none;
  }

  .paper-head {
    margin-bottom: var(--link-block-gap, 16px);
    text-align: var(--link-align, center);
  }

  .paper-title {
    margin: 0;
    font-family: var(--font-serif);
    font-size: var(--link-heading-size, 27px);
    font-weight: 400;
    line-height: 1.12;
    letter-spacing: -0.015em;
    text-wrap: balance;
    color: var(--ink-primary);
  }

  .paper-title:focus {
    outline: none;
  }

  .paper-title:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 4px;
    border-radius: 2px;
  }

  .paper-lead {
    margin: 4px 0 0;
    font-size: var(--link-lead-size, 13.5px);
    line-height: 1.45;
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .field-label {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    text-align: left;
  }

  .auth-shell.paper .auth-input {
    height: 46px;
    font-size: 16px;
    border-color: var(--border-strong);
    background: var(--bg-canvas);
  }

  .auth-shell.paper .auth-error {
    padding: 0;
    border: none;
    background: none;
    font-size: 13px;
  }

  .auth-shell.paper .auth-switch {
    margin-top: 6px;
  }

  .auth-shell.paper .email-step-links {
    flex-direction: row;
    flex-wrap: wrap;
    justify-content: center;
    column-gap: 20px;
    row-gap: 0;
    margin-top: 6px;
  }

  .auth-shell.paper .auth-switch-btn,
  .auth-shell.paper .auth-back-options {
    min-height: 44px;
  }

  .auth-shell.paper .auth-legal-wrap {
    align-self: stretch;
    width: auto;
    margin-top: 6px;
  }

  /* The code step's heading takes the paper heading's place */
  .auth-shell.paper :global(.code-head) {
    margin-bottom: var(--link-block-gap, 16px);
    text-align: var(--link-align, center);
  }

  .auth-shell.paper :global(.code-title) {
    font-family: var(--font-serif);
    font-size: var(--link-heading-size, 27px);
    font-weight: 400;
    line-height: 1.12;
    letter-spacing: -0.015em;
  }

  @media (prefers-reduced-motion: reduce) {
    .email-choice {
      transition-duration: 0.01ms;
    }
  }

  @media (max-width: 767px) {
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
