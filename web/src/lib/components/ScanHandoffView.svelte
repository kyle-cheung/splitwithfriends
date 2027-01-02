<script lang="ts">
  import BrandMark from './BrandMark.svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import { api, APIError } from '../api/client';
  import { compressReceiptImage } from '../imageCompress';
  import { extractErrorMessage } from '../stores/app.svelte';

  interface Props {
    token: string;
    onGoHome: () => void;
  }

  let { token, onGoHome }: Props = $props();

  type ViewPhase =
    | 'loading'
    | 'ready'
    | 'uploading'
    | 'sent'
    | 'already_used'
    | 'expired'
    | 'invalid'
    | 'network_error';

  let phase = $state<ViewPhase>('loading');
  let retryNonce = $state(0);
  let deadlineMs = $state<number | null>(null);
  let remainingSeconds = $state<number | null>(null);
  let uploadError = $state<string | null>(null);
  let previewUrl = $state<string | null>(null);

  let cameraInputEl = $state<HTMLInputElement | null>(null);
  let libraryInputEl = $state<HTMLInputElement | null>(null);

  function revokePreview(): void {
    if (previewUrl && previewUrl.startsWith('blob:')) {
      URL.revokeObjectURL(previewUrl);
    }
    previewUrl = null;
  }

  function formatCountdown(secs: number): string {
    const s = Math.max(0, Math.floor(secs));
    const mins = Math.floor(s / 60);
    const rem = s % 60;
    if (mins > 0) {
      return `${mins}m ${String(rem).padStart(2, '0')}s`;
    }
    return `${rem}s`;
  }

  $effect(() => {
    const currentToken = token;
    void retryNonce;
    const controller = new AbortController();
    phase = 'loading';
    uploadError = null;
    deadlineMs = null;
    remainingSeconds = null;

    api.receipts.handoff
      .publicStatus(currentToken, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return;
        if (typeof res.ttl_seconds === 'number' && Number.isFinite(res.ttl_seconds)) {
          deadlineMs = Date.now() + Math.max(0, res.ttl_seconds) * 1000;
        } else {
          const parsedExp = Date.parse(res.expires_at);
          deadlineMs = Number.isFinite(parsedExp) ? parsedExp : null;
        }
        if (res.status === 'uploaded') {
          phase = 'already_used';
        } else if (res.status === 'expired') {
          phase = 'expired';
        } else {
          phase = 'ready';
        }
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        if (err instanceof APIError) {
          if (err.code === 'HANDOFF_EXPIRED' || err.status === 410) {
            phase = 'expired';
            return;
          }
          if (err.code === 'HANDOFF_ALREADY_USED' || err.status === 409) {
            phase = 'already_used';
            return;
          }
          if (err.code === 'HANDOFF_NOT_FOUND' || err.status === 404) {
            phase = 'invalid';
            return;
          }
        }
        phase = 'network_error';
      });

    return () => {
      controller.abort();
    };
  });

  // Keep remaining countdown fresh while active on the ready state
  $effect(() => {
    if (phase !== 'ready' || deadlineMs === null) {
      remainingSeconds = null;
      return;
    }
    const target = deadlineMs;
    const tick = () => {
      const diff = Math.ceil((target - Date.now()) / 1000);
      if (diff <= 0) {
        remainingSeconds = 0;
        phase = 'expired';
      } else {
        remainingSeconds = diff;
      }
    };
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  });

  $effect(() => {
    return () => {
      revokePreview();
    };
  });

  async function handleFile(rawFile: File): Promise<void> {
    if (!rawFile || phase !== 'ready') return;
    uploadError = null;
    phase = 'uploading';

    revokePreview();
    previewUrl = URL.createObjectURL(rawFile);

    try {
      const compressed = await compressReceiptImage(rawFile);
      await api.receipts.handoff.publicUpload(token, compressed);
      phase = 'sent';
    } catch (err) {
      if (err instanceof APIError) {
        if (err.code === 'HANDOFF_EXPIRED' || err.status === 410) {
          phase = 'expired';
          return;
        }
        if (err.code === 'HANDOFF_ALREADY_USED' || err.status === 409) {
          phase = 'already_used';
          return;
        }
        if (err.code === 'HANDOFF_NOT_FOUND' || err.status === 404) {
          phase = 'invalid';
          return;
        }
      }
      uploadError = extractErrorMessage(
        err,
        'Could not send photo. Please try again with a JPEG, PNG, or WebP photo.',
      );
      phase = 'ready';
    }
  }

  function handleInputChange(e: Event): void {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (file) {
      void handleFile(file);
    }
  }
</script>

<svelte:head>
  <title>Snap receipt — Receipt Club</title>
</svelte:head>

<input
  bind:this={cameraInputEl}
  type="file"
  accept="image/*"
  capture="environment"
  class="sr-only"
  tabindex="-1"
  aria-hidden="true"
  onchange={handleInputChange}
/>

<input
  bind:this={libraryInputEl}
  type="file"
  accept="image/*"
  class="sr-only"
  tabindex="-1"
  aria-hidden="true"
  onchange={handleInputChange}
/>

<div class="sh-page">
  <main class="sh-card">
    <header class="sh-header">
      <button type="button" class="sh-brand-btn" onclick={onGoHome} aria-label="Receipt Club home">
        <BrandMark size="sm" />
      </button>
    </header>

    {#if phase === 'loading'}
      <div class="sh-state" role="status">
        <span class="sh-icon-circle">
          <Icon name="smartphone" size={20} />
        </span>
        <h1 class="sh-title">Connecting…</h1>
        <p class="sh-copy">Checking your desktop scan session.</p>
      </div>
    {:else if phase === 'ready'}
      <div class="sh-body">
        <span class="sh-connected-pill">
          <span class="sh-dot" aria-hidden="true"></span>
          <span>Connected to your computer</span>
        </span>
        <h1 class="sh-title">Take a photo of your receipt</h1>
        <p class="sh-copy">
          Your photo goes straight to your computer so you can review and split the items there.
        </p>

        {#if uploadError}
          <div class="sh-error" role="alert">
            <Icon name="alert-circle" size={15} />
            <span>{uploadError}</span>
          </div>
        {/if}

        <div class="sh-actions">
          <div class="sh-take-photo">
            <GlassButton onclick={() => cameraInputEl?.click()}>
              <Icon name="camera" size={18} />
              <span>Take photo</span>
            </GlassButton>
          </div>

          <button
            type="button"
            class="btn sh-btn-lg"
            onclick={() => libraryInputEl?.click()}
          >
            <Icon name="image" size={18} />
            <span>Choose from library</span>
          </button>
        </div>

        <p class="sh-privacy">
          Photos are sent to an AI provider to read items. Cover card numbers and private details.
          <a href="/privacy#receipt-scanning" target="_blank" rel="noopener noreferrer">Learn more</a>
        </p>

        {#if remainingSeconds !== null}
          <p class="sh-ttl mono-num">Link expires in {formatCountdown(remainingSeconds)}</p>
        {/if}
      </div>
    {:else if phase === 'uploading'}
      <div class="sh-state" role="status">
        {#if previewUrl}
          <div class="sh-thumb-wrap">
            <img src={previewUrl} alt="Receipt preview" class="sh-thumb" />
          </div>
        {/if}
        <span class="sh-spin-badge">
          <Icon name="upload" size={18} />
        </span>
        <h1 class="sh-title">Sending to your computer…</h1>
        <p class="sh-copy">Keep this page open for a moment while the photo uploads.</p>
      </div>
    {:else if phase === 'sent'}
      <div class="sh-state" role="status">
        <span class="sh-icon-circle success">
          <Icon name="check-circle" size={22} />
        </span>
        <h1 class="sh-title">Sent to your computer</h1>
        <p class="sh-copy">
          Check your computer screen to review the extracted items. You can close this tab now.
        </p>
        {#if previewUrl}
          <div class="sh-thumb-wrap sent">
            <img src={previewUrl} alt="Uploaded receipt" class="sh-thumb" />
          </div>
        {/if}
      </div>
    {:else if phase === 'already_used'}
      <div class="sh-state">
        <span class="sh-icon-circle success">
          <Icon name="check-circle" size={22} />
        </span>
        <h1 class="sh-title">Photo already sent</h1>
        <p class="sh-copy">
          A receipt photo was already sent with this link. Check your computer to review it, or start a new scan there.
        </p>
      </div>
    {:else if phase === 'network_error'}
      <div class="sh-state">
        <span class="sh-icon-circle warn">
          <Icon name="alert-circle" size={20} />
        </span>
        <h1 class="sh-title">Couldn't connect</h1>
        <p class="sh-copy">
          Check your connection and try again to connect to your computer.
        </p>
        <div class="sh-actions">
          <button
            type="button"
            class="btn btn-primary sh-btn-lg"
            onclick={() => {
              retryNonce += 1;
            }}
          >
            <Icon name="refresh" size={16} />
            <span>Try again</span>
          </button>
        </div>
      </div>
    {:else}
      <div class="sh-state">
        <span class="sh-icon-circle warn">
          <Icon name="clock" size={20} />
        </span>
        <h1 class="sh-title">
          {phase === 'expired' ? 'This link has expired' : 'Scan link unavailable'}
        </h1>
        <p class="sh-copy">
          {phase === 'expired'
            ? 'Phone scan links stay active for 10 minutes. Generate a fresh QR code on your computer to try again.'
            : 'This scan link is no longer active or was cancelled on your computer.'}
        </p>
      </div>
    {/if}
  </main>
</div>

<style>
  .sh-page {
    min-height: 100dvh;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 20px 16px max(24px, env(safe-area-inset-bottom));
    background: var(--bg-sidebar);
  }

  .sh-card {
    width: 100%;
    max-width: 420px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-md);
    padding: 20px 22px 26px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }

  .sh-header {
    display: flex;
    align-items: center;
    justify-content: center;
    padding-bottom: 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .sh-brand-btn {
    background: none;
    border: none;
    padding: 4px;
    cursor: pointer;
    border-radius: var(--radius-md);
  }

  .sh-body,
  .sh-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 12px;
  }

  .sh-connected-pill {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    padding: 4px 10px;
    border-radius: var(--radius-full);
    background: var(--pos-bg);
    color: var(--pos-ink);
    font-size: 12px;
    font-weight: 500;
  }

  .sh-dot {
    width: 7px;
    height: 7px;
    border-radius: 999px;
    background: var(--pos-ink);
  }

  .sh-icon-circle {
    width: 44px;
    height: 44px;
    border-radius: 999px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-subtle);
    color: var(--ink-secondary);
  }

  .sh-icon-circle.success {
    background: var(--pos-bg);
    color: var(--pos-ink);
  }

  .sh-icon-circle.warn {
    background: var(--warn-bg);
    color: var(--warn-ink);
  }

  .sh-spin-badge {
    width: 42px;
    height: 42px;
    border-radius: 999px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-subtle);
    color: var(--ink-primary);
    animation: shPulse 1.3s ease-in-out infinite;
  }

  @keyframes shPulse {
    0%,
    100% {
      transform: scale(1);
      opacity: 1;
    }
    50% {
      transform: scale(0.94);
      opacity: 0.72;
    }
  }

  .sh-title {
    margin: 0;
    font-size: 19px;
    font-weight: 600;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
    line-height: 1.25;
  }

  .sh-copy {
    margin: 0;
    font-size: 13.5px;
    line-height: 1.5;
    color: var(--ink-secondary);
    max-width: 320px;
  }

  .sh-actions {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-top: 6px;
  }

  .sh-btn-lg {
    width: 100%;
    min-height: 50px;
    font-size: 15px;
    font-weight: 500;
    justify-content: center;
    gap: 9px;
    border-radius: 13px;
  }

  .sh-take-photo {
    --glass-button-radius: 13px;
    width: 100%;
    height: 50px;
  }

  .sh-take-photo :global(button) {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 9px;
    width: 100%;
    height: 100%;
    font-size: 15px;
  }

  .sh-error {
    width: 100%;
    display: flex;
    align-items: flex-start;
    gap: 8px;
    text-align: left;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 13px;
    line-height: 1.4;
  }

  .sh-privacy {
    margin: 4px 0 0;
    font-size: 12px;
    line-height: 1.45;
    color: var(--ink-muted);
    max-width: 320px;
  }

  .sh-privacy a {
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
  }

  .sh-ttl {
    margin: 0;
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .sh-thumb-wrap {
    width: 100%;
    max-width: 240px;
    max-height: 220px;
    overflow: hidden;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
  }

  .sh-thumb-wrap.sent {
    margin-top: 4px;
    max-height: 180px;
  }

  .sh-thumb {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  @media (max-width: 520px) {
    .sh-page {
      padding: 0;
      background: var(--bg-canvas);
      align-items: stretch;
    }

    .sh-card {
      max-width: none;
      border: none;
      border-radius: 0;
      box-shadow: none;
      padding: 18px 20px max(28px, env(safe-area-inset-bottom));
    }

    .sh-body,
    .sh-state {
      flex: 1;
      justify-content: center;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .sh-spin-badge {
      animation: none;
    }
  }
</style>
