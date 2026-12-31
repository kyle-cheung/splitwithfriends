<script lang="ts">
  import { onMount } from 'svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import { api, APIError } from '../api/client';
  import { clearPendingSignup, writePendingSignup } from '../pendingSignup';
  import { codeErrorMessage, retryAfterSeconds } from '../signupErrors';
  import type { PendingSignup } from '../types';

  interface Props {
    pending: PendingSignup;
    /** A request is in flight. Leaving now could let its answer replace another account's session. */
    busy?: boolean;
    /** Checks the code and signs the person in. */
    verify: (verificationId: string, code: string) => Promise<void>;
    /** Back to the signup form, with a reason when the person didn't ask for it. */
    onRestart: (reason?: string) => void;
    /** The page's own heading rather than one inside a card. */
    pageHeading?: boolean;
    /** Tighter and left-aligned, for the shared expense card. */
    compact?: boolean;
  }

  let {
    pending = $bindable(),
    busy = $bindable(false),
    verify,
    onRestart,
    pageHeading = false,
    compact = false,
  }: Props = $props();

  const CODE_LENGTH = 6;
  const uid = $props.id();

  let inputEl: HTMLInputElement;
  let code = $state('');
  let verifying = $state(false);
  let resending = $state(false);
  let errorMessage = $state('');
  let statusMessage = $state('');
  let now = $state(Date.now());

  let resendAt = $derived(Date.parse(pending.resend_at));
  let waitSeconds = $derived(Math.max(0, Math.ceil((resendAt - now) / 1000)));
  let countdown = $derived(
    `${Math.floor(waitSeconds / 60)}:${String(waitSeconds % 60).padStart(2, '0')}`,
  );

  onMount(() => focus());

  $effect(() => {
    const until = resendAt;
    now = Date.now();
    const timer = setInterval(() => {
      now = Date.now();
      if (now >= until) clearInterval(timer);
    }, 1000);
    return () => clearInterval(timer);
  });

  export function focus(): void {
    inputEl?.focus();
  }

  /** Accepts "123 456" and "123-456". No maxlength, which would cut a pasted code short. */
  function handleInput(e: Event & { currentTarget: HTMLInputElement }): void {
    const field = e.currentTarget;
    code = field.value.replace(/\D/g, '').slice(0, CODE_LENGTH);
    if (field.value !== code) field.value = code;
    errorMessage = '';
  }

  function restart(reason?: string): void {
    clearPendingSignup();
    onRestart(reason);
  }

  function wrongCodeMessage(err: APIError): string {
    const left = Number(err.details?.attempts_remaining);
    if (!Number.isInteger(left)) return 'That code isn’t right. Check the email and try again.';
    if (left <= 0) return 'That code isn’t right, and it can’t be tried again. Resend it to get a new one.';
    return `That code isn’t right. You have ${left} ${left === 1 ? 'try' : 'tries'} left.`;
  }

  /** The same handling for both requests, since either can find that the signup is gone. */
  function handleFailure(err: unknown): void {
    const errorCode = err instanceof APIError ? err.code : '';
    if (errorCode === 'VERIFICATION_NOT_FOUND') {
      restart('That signup timed out or was already used. Please sign up again.');
      return;
    }
    if (errorCode === 'EMAIL_TAKEN') {
      restart('An account with this email already exists. Log in, or use a different email.');
      return;
    }
    if (errorCode === 'INVALID_CODE') {
      errorMessage = wrongCodeMessage(err as APIError);
    } else if (errorCode === 'CODE_EXPIRED') {
      code = '';
      errorMessage = 'That code has expired or was tried too many times. Resend it to get a new one.';
    } else {
      errorMessage = codeErrorMessage(err);
    }
  }

  async function handleSubmit(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (busy) return;
    statusMessage = '';
    if (code.length !== CODE_LENGTH) {
      errorMessage = 'Enter the 6-digit code from the email.';
      focus();
      return;
    }

    verifying = true;
    busy = true;
    errorMessage = '';
    try {
      await verify(pending.verification_id, code);
    } catch (err) {
      handleFailure(err);
      inputEl?.select();
    } finally {
      verifying = false;
      busy = false;
    }
  }

  async function handleResend(): Promise<void> {
    if (busy || waitSeconds > 0) return;
    resending = true;
    busy = true;
    errorMessage = '';
    statusMessage = '';
    try {
      pending = await api.auth.resendSignupCode(pending.verification_id);
      code = '';
      statusMessage = 'We sent a new code. The old one no longer works.';
      focus();
    } catch (err) {
      const wait = err instanceof APIError ? retryAfterSeconds(err) : null;
      if (wait !== null) {
        pending = { ...pending, resend_at: new Date(Date.now() + wait * 1000).toISOString() };
        writePendingSignup(pending);
      }
      handleFailure(err);
    } finally {
      resending = false;
      busy = false;
    }
  }
</script>

<form class={['code-step', compact && 'compact']} onsubmit={handleSubmit} novalidate>
  <div class="code-head">
    <svelte:element this={pageHeading ? 'h1' : 'h2'} class={['code-title', pageHeading && 'page']}>
      Check your email
    </svelte:element>
    <p class="code-sub">We sent a 6-digit code to <strong>{pending.email}</strong></p>
  </div>

  {#if errorMessage}
    <div class="code-note error" role="alert" id="{uid}-error">
      <Icon name="alert-circle" size={14} />
      <span>{errorMessage}</span>
    </div>
  {/if}
  <div role="status">
    {#if statusMessage}
      <div class="code-note">
        <Icon name="check-circle" size={14} />
        <span>{statusMessage}</span>
      </div>
    {/if}
  </div>

  <!-- Never disabled: that would drop focus, and the phone's keyboard with it. -->
  <input
    bind:this={inputEl}
    class="input code-input"
    type="text"
    inputmode="numeric"
    autocomplete="one-time-code"
    name="one-time-code"
    aria-label="6-digit code"
    aria-invalid={errorMessage ? 'true' : undefined}
    aria-describedby={errorMessage ? `${uid}-error` : undefined}
    value={code}
    oninput={handleInput}
    readonly={verifying}
  />

  <div class="code-submit">
    {#if compact}
      <button type="submit" class="btn btn-primary" disabled={busy}>
        {verifying ? 'Checking…' : 'Continue'}
      </button>
    {:else}
      <GlassButton type="submit" disabled={busy}>{verifying ? 'Checking…' : 'Continue'}</GlassButton>
    {/if}
  </div>

  <div class="code-links">
    <button type="button" class="code-link" disabled={busy || waitSeconds > 0} onclick={handleResend}>
      {#if resending}
        Sending…
      {:else if waitSeconds > 0}
        Resend code <span class="code-countdown">({countdown})</span>
      {:else}
        Resend code
      {/if}
    </button>
    <span class="code-dot" aria-hidden="true">·</span>
    <button type="button" class="code-link" disabled={busy} onclick={() => restart()}>
      Use a different email
    </button>
  </div>
</form>

<style>
  .code-step {
    display: flex;
    flex-direction: column;
  }

  .code-head {
    margin-bottom: 18px;
    text-align: center;
  }

  .code-title {
    margin: 0;
    font-size: 16px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1.25;
    color: var(--ink-primary);
  }

  .code-title.page {
    font-family: var(--font-serif);
    font-size: 40px;
    font-weight: 400;
    line-height: 1;
    letter-spacing: -0.024em;
  }

  .code-sub {
    margin: 6px 0 0;
    font-size: 13.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
    overflow-wrap: anywhere;
  }

  .page + .code-sub {
    margin-top: 10px;
  }

  .code-sub strong {
    font-weight: 500;
    color: var(--ink-primary);
  }

  .code-note {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 11px;
    margin-bottom: 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
    line-height: 1.45;
  }

  .code-note.error {
    border-color: var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .code-note :global(.ic) {
    margin-top: 1px;
    flex-shrink: 0;
  }

  .code-input {
    --touch-input-size: 20px;
    height: 48px;
    border-radius: 10px;
    font-size: 20px;
    font-variant-numeric: tabular-nums;
    letter-spacing: 0.3em;
    /* The last digit's letter-spacing would push the code off centre. */
    text-indent: 0.3em;
    text-align: center;
  }

  .code-submit {
    margin-top: 14px;
  }

  .code-links {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    column-gap: 8px;
    margin-top: 10px;
    font-size: 12.5px;
    color: var(--ink-muted);
  }

  .code-link {
    min-height: 32px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition: color var(--dur-fast) ease;
  }

  .code-link:hover:not(:disabled) {
    color: var(--ink-primary);
  }

  .code-link:disabled {
    opacity: 0.75;
    cursor: default;
  }

  .code-countdown {
    font-variant-numeric: tabular-nums;
  }

  .compact {
    margin-top: 10px;
  }

  .compact .code-head {
    margin-bottom: 10px;
    text-align: left;
  }

  .compact .code-title {
    font-size: 13px;
    letter-spacing: normal;
  }

  .compact .code-sub {
    margin-top: 2px;
    font-size: 12px;
  }

  .compact .code-input {
    height: 44px;
  }

  .compact .code-submit {
    margin-top: 8px;
  }

  .compact .btn {
    width: 100%;
    height: 36px;
  }

  .compact .code-links {
    margin-top: 4px;
  }

  @media (max-width: 767px) {
    .compact .btn {
      height: 46px;
      font-size: 14px;
    }

    .code-link {
      min-height: 44px;
    }
  }
</style>
