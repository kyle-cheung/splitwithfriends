<script lang="ts">
  import { tick } from 'svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import GlassSurface from './glass/GlassSurface.svelte';
  import Icon from './Icon.svelte';
  import LinkPage from './link/LinkPage.svelte';
  import ReceiptSlip from './link/ReceiptSlip.svelte';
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
  let slipEl = $state<ReturnType<typeof ReceiptSlip> | null>(null);

  /** A dead link: torn at both ends, with what to do next. */
  let dead = $derived(phase === 'expired' || phase === 'invalid');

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

  // A step change after the page first loads moves focus to the new title, so a screen reader hears it
  let lastPhase: ViewPhase = 'loading';
  $effect(() => {
    const current = phase;
    const previous = lastPhase;
    lastPhase = current;
    if (previous === 'loading' || previous === current) return;
    void tick().then(() => slipEl?.focusTitle());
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

  /** The slip's title and the line under it, for each step. */
  const SLIP: Record<ViewPhase, { title: string; say: string }> = {
    loading: { title: 'Connecting…', say: 'Checking your scan link.' },
    ready: {
      title: 'Take a photo of your receipt',
      say: 'It goes straight to your computer, where you can review and split the items.',
    },
    uploading: { title: 'Sending to your computer…', say: 'Keep this page open for a moment.' },
    sent: { title: 'Sent to your computer', say: 'Review the items there. You can close this page.' },
    already_used: {
      title: 'Photo already sent',
      say: 'A photo was already sent with this link. Check your computer to review it, or start a new scan there.',
    },
    network_error: { title: 'Couldn’t connect', say: 'Check your connection and try again.' },
    expired: {
      title: 'This scan link has expired',
      say: 'Scan links last 10 minutes. Make a new QR code on your computer to try again.',
    },
    invalid: {
      title: 'This scan link is no longer active',
      say: 'It was used or cancelled on your computer. Make a new QR code there to try again.',
    },
  };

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


<LinkPage layout="stack" {onGoHome}>
  {#snippet slip()}
    <ReceiptSlip bind:this={slipEl} torn={dead ? 'both' : 'bottom'} title={SLIP[phase].title} titleSize="sentence">
      {#snippet headerTop()}
        {#if phase === 'ready'}
          <p class="sh-connected">Connected to your computer</p>
        {/if}
      {/snippet}
      {#snippet headerExtra()}
        <p class="sh-say" role={phase === 'loading' || phase === 'uploading' || phase === 'sent' ? 'status' : undefined}>
          {SLIP[phase].say}
        </p>
        {#if (phase === 'uploading' || phase === 'sent') && previewUrl}
          <div class="sh-photo">
            <img
              src={previewUrl}
              alt={phase === 'sent' ? 'The receipt photo you sent' : 'The receipt photo being sent'}
            />
          </div>
        {/if}
      {/snippet}
    </ReceiptSlip>
  {/snippet}

  {#snippet actions()}
    {#if phase === 'ready'}
      {#if uploadError}
        <p class="sh-error" role="alert">{uploadError}</p>
      {/if}

      <div class="sh-buttons">
        <div class="sh-main">
          <GlassButton onclick={() => cameraInputEl?.click()}>
            <Icon name="camera" size={19} />
            <span>Take photo</span>
          </GlassButton>
        </div>

        <div class="sh-second">
          <GlassSurface>
            <button type="button" onclick={() => libraryInputEl?.click()}>
              <Icon name="image" size={18} />
              <span>Choose from library</span>
            </button>
          </GlassSurface>
        </div>
      </div>

      <p class="sh-fine">
        Photos are sent to an AI provider to read items. Cover card numbers and private details.
        <a href="/privacy#receipt-scanning" target="_blank" rel="noopener noreferrer">Learn more</a>
      </p>

      {#if remainingSeconds !== null}
        <p class="sh-fine sh-ttl mono-num">Link expires in {formatCountdown(remainingSeconds)}</p>
      {/if}
    {:else if phase === 'network_error'}
      <div class="sh-main">
        <GlassButton
          onclick={() => {
            retryNonce += 1;
          }}
        >
          <Icon name="refresh" size={16} />
          <span>Try again</span>
        </GlassButton>
      </div>
    {/if}
  {/snippet}
</LinkPage>

<style>
  .sh-connected {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    margin: 0 0 12px;
    font-size: 13px;
    font-weight: 500;
    color: var(--pos-ink);
  }

  .sh-connected::before {
    content: '';
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: currentColor;
  }

  .sh-say {
    max-width: 32ch;
    margin: 8px auto 0;
    font-size: 14px;
    line-height: 1.45;
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .sh-photo {
    width: 120px;
    height: 156px;
    margin: 18px auto 4px;
    overflow: hidden;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
  }

  .sh-photo img {
    display: block;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .sh-error {
    margin: 0 0 12px;
    font-size: 13px;
    line-height: 1.45;
    color: var(--neg-ink);
    text-align: var(--link-align, center);
    text-wrap: balance;
  }

  .sh-buttons {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .sh-main {
    height: 48px;
  }

  .sh-main :global(.glass-button) {
    width: 100%;
    height: 100%;
    gap: 10px;
    font-size: 15px;
  }

  /* The light capsule: plainly the second choice, as on the sign-in step */
  .sh-second {
    --glass-fill: 0.5;
    height: 48px;
    transition: transform 150ms var(--ease-out);
  }

  @media (hover: hover) {
    .sh-second:hover {
      --glass-fill: 0.75;
    }
  }

  .sh-second:active {
    transform: scale(0.975);
  }

  .sh-second button {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    border-radius: inherit;
    color: var(--ink-primary);
    font-size: 15px;
    font-weight: 500;
    letter-spacing: -0.012em;
  }

  .sh-second button:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
  }

  .sh-fine {
    margin: 16px 0 0;
    font-size: 12px;
    line-height: 1.5;
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .sh-fine a {
    color: inherit;
    text-underline-offset: 2px;
  }

  .sh-ttl {
    margin-top: 8px;
  }

  @media (prefers-reduced-motion: reduce) {
    .sh-second {
      transition-duration: 0.01ms;
    }
  }
</style>
