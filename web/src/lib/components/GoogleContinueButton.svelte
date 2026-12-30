<script lang="ts">
  import { onMount } from 'svelte';
  import { getGoogleAuthStartUrl } from '../api/client';
  import { detectHomeCurrency } from '../detectCurrency';

  interface Props {
    nextPath?: string;
    disabled?: boolean;
    compact?: boolean;
    variant?: 'primary' | 'outline';
    pill?: boolean;
    label?: string;
    /** Default currency for a new account; detected from the browser when omitted. */
    currency?: string;
  }

  let {
    nextPath,
    disabled = false,
    compact = false,
    variant = 'outline',
    pill = false,
    label = 'Continue with Google',
    currency,
  }: Props = $props();

  let redirecting = $state(false);

  onMount(() => {
    const handlePageShow = (e: PageTransitionEvent) => {
      if (e.persisted) {
        redirecting = false;
      }
    };
    window.addEventListener('pageshow', handlePageShow);
    return () => window.removeEventListener('pageshow', handlePageShow);
  });

  function resolveNextPath(): string {
    if (nextPath && nextPath.startsWith('/') && !nextPath.startsWith('//')) {
      return nextPath;
    }
    if (typeof window === 'undefined') return '/';
    const path = window.location.pathname || '/';
    if (
      !path.startsWith('/') ||
      path.startsWith('//') ||
      path.startsWith('/api/') ||
      /^\/(login|signup|register|terms|privacy)\/?$/i.test(path)
    ) {
      return '/';
    }
    return path;
  }

  function handleContinueWithGoogle(): void {
    if (disabled || redirecting) return;
    redirecting = true;
    const url = getGoogleAuthStartUrl(resolveNextPath(), currency ?? detectHomeCurrency());
    window.location.assign(url);
  }
</script>

<button
  type="button"
  class="google-btn {variant === 'primary' ? 'variant-primary' : 'variant-outline'} {compact ? 'compact' : ''} {pill ? 'pill' : ''}"
  disabled={disabled || redirecting}
  onclick={handleContinueWithGoogle}
>
  <span class="google-mark-wrap" aria-hidden="true">
    <svg
      class="google-mark"
      width="16"
      height="16"
      viewBox="0 0 18 18"
      fill="none"
    >
      <path
        d="M17.64 9.20455C17.64 8.56636 17.5827 7.95273 17.4764 7.36364H9V10.845H13.8436C13.635 11.97 13.0009 12.9232 12.0477 13.5614V15.8195H14.9564C16.6582 14.2527 17.64 11.9455 17.64 9.20455Z"
        fill="#4285F4"
      />
      <path
        d="M9 18C11.43 18 13.4673 17.1941 14.9564 15.8195L12.0477 13.5614C11.2418 14.1014 10.2109 14.4205 9 14.4205C6.65591 14.4205 4.67182 12.8373 3.96409 10.71H0.957275V13.0418C2.43818 15.9832 5.48182 18 9 18Z"
        fill="#34A853"
      />
      <path
        d="M3.96409 10.71C3.78409 10.17 3.68182 9.59318 3.68182 9C3.68182 8.40682 3.78409 7.83 3.96409 7.29V4.95818H0.957275C0.347727 6.17318 0 7.54773 0 9C0 10.4523 0.347727 11.8268 0.957275 13.0418L3.96409 10.71Z"
        fill="#FBBC05"
      />
      <path
        d="M9 3.57955C10.3214 3.57955 11.5077 4.03364 12.4405 4.92545L15.0218 2.34409C13.4632 0.891818 11.4259 0 9 0C5.48182 0 2.43818 2.01682 0.957275 4.95818L3.96409 7.29C4.67182 5.16273 6.65591 3.57955 9 3.57955Z"
        fill="#EA4335"
      />
    </svg>
  </span>
  <span>{redirecting ? 'Redirecting to Google…' : label}</span>
</button>

<style>
  .google-btn {
    width: 100%;
    height: 42px;
    padding: 0 16px;
    border-radius: var(--radius-md);
    font-size: 13.5px;
    font-weight: 500;
    letter-spacing: -0.01em;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease,
      transform var(--dur-fast) ease;
  }

  .google-btn.pill {
    height: 44px;
    border-radius: var(--radius-full);
  }

  .google-btn.compact {
    height: 36px;
    font-size: 12.5px;
  }

  .google-btn.variant-primary {
    border: 1px solid #0b111d;
    background: var(--action-primary);
    color: var(--ink-inverse);
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.14),
      0 2px 6px -2px rgba(17, 24, 39, 0.3);
  }

  .google-btn.variant-primary:hover:not(:disabled) {
    background: var(--action-primary-hover);
  }

  .google-btn.variant-primary .google-mark-wrap {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: #ffffff;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .google-btn.variant-primary .google-mark {
    width: 13px;
    height: 13px;
  }

  .google-btn.variant-outline {
    border: 1px solid var(--border-strong);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .google-btn.variant-outline:hover:not(:disabled) {
    background: var(--bg-sidebar);
    border-color: #9ca3af;
  }

  .google-btn:active:not(:disabled) {
    transform: scale(0.99);
  }

  .google-btn:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
  }

  .google-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
  }

  .google-mark-wrap {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .google-mark {
    flex-shrink: 0;
  }

  @media (max-width: 767px) {
    .google-btn,
    .google-btn.compact,
    .google-btn.pill {
      height: 46px;
      font-size: 14px;
    }
  }
</style>
