<script lang="ts">
  import Icon from './Icon.svelte';
  import { api, APIError } from '../api/client';
  import { qrToSvgPath } from '../qr';
  import { extractErrorMessage } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type { CreateReceiptHandoffResponse, ReceiptHandoffStatus } from '../types';

  interface Props {
    onPhoto: (file: File) => void;
    onBack: () => void;
    onUseComputerCamera: () => void;
    cameraError?: string | null;
    cameraStarting?: boolean;
  }

  let {
    onPhoto,
    onBack,
    onUseComputerCamera,
    cameraError = null,
    cameraStarting = false,
  }: Props = $props();

  let sessionNonce = $state(0);
  let loading = $state(true);
  let status = $state<ReceiptHandoffStatus | 'downloading'>('waiting');
  let handoffUrl = $state('');
  let errorMsg = $state<string | null>(null);
  let remainingSecs = $state<number | null>(null);
  let copied = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let qrData = $derived.by(() => {
    if (!handoffUrl) return null;
    try {
      return qrToSvgPath(handoffUrl, 3);
    } catch {
      return null;
    }
  });

  function formatCountdown(secs: number): string {
    const s = Math.max(0, Math.floor(secs));
    const mins = Math.floor(s / 60);
    const rem = s % 60;
    return `${mins}:${String(rem).padStart(2, '0')}`;
  }

  function resolveHandoffUrl(res: CreateReceiptHandoffResponse): string {
    const raw = (res.handoff_url || '').trim();
    if (typeof window !== 'undefined' && res.handoff_path) {
      try {
        const parsed = new URL(raw, window.location.origin);
        const isLocal =
          parsed.hostname === 'localhost' || parsed.hostname === '127.0.0.1';
        if (
          !raw.startsWith('http') ||
          (isLocal && window.location.origin !== parsed.origin)
        ) {
          return `${window.location.origin}${res.handoff_path}`;
        }
      } catch {
        return `${window.location.origin}${res.handoff_path}`;
      }
    }
    if (raw) return raw;
    if (typeof window !== 'undefined') {
      return `${window.location.origin}${res.handoff_path}`;
    }
    return res.handoff_path;
  }

  async function copyLink(): Promise<void> {
    if (!handoffUrl) return;
    try {
      await navigator.clipboard.writeText(handoffUrl);
      copied = true;
      if (copyTimer !== null) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copied = false;
        copyTimer = null;
      }, 2200);
      toast.success('Scan link copied');
    } catch {
      toast.error('Could not copy link');
    }
  }

  $effect(() => {
    void sessionNonce;
    const controller = new AbortController();
    let disposed = false;
    let activeId: string | null = null;
    let consumed = false;
    let pollTimer: ReturnType<typeof setTimeout> | null = null;
    let countdownTimer: ReturnType<typeof setInterval> | null = null;
    let pollInFlight = false;

    loading = true;
    status = 'waiting';
    handoffUrl = '';
    errorMsg = null;
    remainingSecs = null;

    const clearTimers = () => {
      if (pollTimer !== null) {
        clearTimeout(pollTimer);
        pollTimer = null;
      }
      if (countdownTimer !== null) {
        clearInterval(countdownTimer);
        countdownTimer = null;
      }
    };

    const scheduleNextPoll = () => {
      if (disposed || consumed || !activeId) return;
      if (pollTimer !== null) clearTimeout(pollTimer);
      pollTimer = setTimeout(() => {
        pollTimer = null;
        void pollOnce();
      }, 1500);
    };

    const pollOnce = async () => {
      if (disposed || consumed || !activeId || pollInFlight) return;
      pollInFlight = true;
      const id = activeId;
      try {
        const snap = await api.receipts.handoff.get(id, controller.signal);
        if (disposed || consumed) return;

        if (snap.status === 'expired') {
          status = 'expired';
          remainingSecs = 0;
          clearTimers();
          return;
        }

        if (snap.status === 'uploaded') {
          consumed = true;
          clearTimers();
          status = 'downloading';
          try {
            const file = await api.receipts.handoff.fetchFile(id, controller.signal);
            if (disposed) return;
            void api.receipts.handoff.cancel(id).catch(() => {});
            activeId = null;
            onPhoto(file);
            return;
          } catch (fetchErr) {
            if (disposed) return;
            consumed = false;
            if (fetchErr instanceof APIError && (fetchErr.status === 404 || fetchErr.status === 410)) {
              status = 'expired';
              return;
            }
            errorMsg = extractErrorMessage(
              fetchErr,
              'Could not download the photo from your phone. Try again.',
            );
            return;
          }
        }

        status = snap.status;
        scheduleNextPoll();
      } catch (err) {
        if (disposed || consumed) return;
        if (err instanceof APIError && (err.status === 404 || err.status === 410)) {
          status = 'expired';
          remainingSecs = 0;
          clearTimers();
          return;
        }
        // Transient network hiccup — keep polling gently
        scheduleNextPoll();
      } finally {
        pollInFlight = false;
      }
    };

    const onVisibilityChange = () => {
      if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
        if (pollTimer !== null) {
          clearTimeout(pollTimer);
          pollTimer = null;
        }
        void pollOnce();
      }
    };

    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }

    api.receipts.handoff
      .create()
      .then((res) => {
        if (disposed) {
          void api.receipts.handoff.cancel(res.id).catch(() => {});
          return;
        }
        activeId = res.id;
        handoffUrl = resolveHandoffUrl(res);
        status = res.status;
        loading = false;

        const deadlineMs =
          typeof res.ttl_seconds === 'number' && Number.isFinite(res.ttl_seconds)
            ? Date.now() + Math.max(0, res.ttl_seconds) * 1000
            : Date.parse(res.expires_at);

        if (Number.isFinite(deadlineMs)) {
          const tick = () => {
            if (disposed || consumed) return;
            const diff = Math.ceil((deadlineMs - Date.now()) / 1000);
            if (diff <= 0) {
              remainingSecs = 0;
              status = 'expired';
              clearTimers();
            } else {
              remainingSecs = diff;
            }
          };
          tick();
          countdownTimer = setInterval(tick, 1000);
        }

        scheduleNextPoll();
      })
      .catch((err) => {
        if (disposed) return;
        loading = false;
        errorMsg = extractErrorMessage(
          err,
          'Could not start phone handoff. Try choosing a photo from your computer.',
        );
      });

    return () => {
      disposed = true;
      controller.abort();
      clearTimers();
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
      if (copyTimer !== null) {
        clearTimeout(copyTimer);
        copyTimer = null;
      }
      if (activeId) {
        const idToCancel = activeId;
        activeId = null;
        void api.receipts.handoff.cancel(idToCancel).catch(() => {});
      }
    };
  });
</script>

<div class="php-card">
  <div class="php-head">
    <div>
      <p class="php-title">Take a photo with your phone</p>
      <p class="php-sub">
        Scan the QR code with your phone camera, or copy the link to open it on your phone.
      </p>
    </div>
    <button type="button" class="btn btn-sm" onclick={onBack}>Back</button>
  </div>

  {#if loading}
    <div class="php-loading" role="status">
      <span class="php-spinner" aria-hidden="true"></span>
      <span>Preparing QR code…</span>
    </div>
  {:else if errorMsg}
    <div class="php-error" role="alert">
      <Icon name="alert-circle" size={14} />
      <span>{errorMsg}</span>
    </div>
    <div class="php-actions">
      <button
        type="button"
        class="btn btn-primary btn-sm"
        onclick={() => {
          sessionNonce += 1;
        }}
      >
        <Icon name="refresh" size={13} />
        <span>Try again</span>
      </button>
      <button type="button" class="btn btn-sm" onclick={onBack}>Cancel</button>
    </div>
  {:else if status === 'expired'}
    <div class="php-expired" role="status">
      <Icon name="clock" size={16} />
      <span>This QR code expired. Generate a fresh one to continue.</span>
    </div>
    <div class="php-actions">
      <button
        type="button"
        class="btn btn-primary btn-sm"
        onclick={() => {
          sessionNonce += 1;
        }}
      >
        <Icon name="refresh" size={13} />
        <span>Generate new QR code</span>
      </button>
      <button type="button" class="btn btn-sm" onclick={onBack}>Back</button>
    </div>
  {:else}
    <div class="php-body">
      {#if qrData}
        <div class="php-qr-frame" aria-label="QR code to open phone camera handoff">
          <svg
            class="php-qr-svg"
            viewBox={`0 0 ${qrData.size} ${qrData.size}`}
            shape-rendering="crispEdges"
            role="img"
            aria-label="Scan with your phone camera"
          >
            <rect width={qrData.size} height={qrData.size} fill="#ffffff" />
            <path d={qrData.path} fill="#111827" />
          </svg>
        </div>
      {/if}

      <div class="php-meta">
        <div
          class={[
            'php-status',
            status === 'connected' && 'connected',
            (status === 'uploaded' || status === 'downloading') && 'received',
          ]}
          role="status"
        >
          <span class="php-dot" aria-hidden="true"></span>
          <span>
            {#if status === 'connected'}
              Phone connected — snap a photo
            {:else if status === 'uploaded' || status === 'downloading'}
              Photo received — importing…
            {:else}
              Waiting for phone…
            {/if}
          </span>
        </div>

        <div class="php-link-row">
          <input
            type="text"
            class="input php-link-input"
            value={handoffUrl}
            readonly
            aria-label="Phone camera handoff link"
            onclick={(e) => (e.currentTarget as HTMLInputElement).select()}
          />
          <button type="button" class="btn btn-sm" onclick={() => void copyLink()}>
            <Icon name={copied ? 'check' : 'copy'} size={13} />
            <span>{copied ? 'Copied' : 'Copy link'}</span>
          </button>
        </div>

        <div class="php-foot">
          {#if remainingSecs !== null}
            <span class="php-ttl mono-num">
              Expires in {formatCountdown(remainingSecs)}
            </span>
          {/if}
          <button
            type="button"
            class="php-alt-link"
            disabled={cameraStarting}
            onclick={onUseComputerCamera}
          >
            {cameraStarting ? 'Opening camera…' : 'Use computer camera instead'}
          </button>
        </div>

        {#if cameraError}
          <p class="php-cam-err" role="alert">{cameraError}</p>
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .php-card {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 18px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    background: var(--bg-sidebar);
  }

  .php-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
  }

  .php-title {
    margin: 0;
    font-size: 14px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .php-sub {
    margin: 3px 0 0;
    font-size: 12.5px;
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .php-loading {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 28px 12px;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .php-spinner {
    width: 16px;
    height: 16px;
    border-radius: 50%;
    border: 2px solid var(--border-strong);
    border-top-color: var(--ink-primary);
    animation: php-spin 0.8s linear infinite;
  }

  @keyframes php-spin {
    to {
      transform: rotate(360deg);
    }
  }

  .php-body {
    display: flex;
    align-items: center;
    gap: 18px;
  }

  .php-qr-frame {
    flex-shrink: 0;
    padding: 8px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: #ffffff;
    box-shadow: var(--shadow-xs);
  }

  .php-qr-svg {
    display: block;
    width: 152px;
    height: 152px;
  }

  .php-meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .php-status {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    align-self: flex-start;
    padding: 4px 10px;
    border-radius: var(--radius-full);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
  }

  .php-status.connected,
  .php-status.received {
    color: var(--pos-ink);
    background: var(--pos-bg);
  }

  .php-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--ink-muted);
  }

  .php-status.connected .php-dot,
  .php-status.received .php-dot {
    background: var(--pos-ink);
  }

  .php-link-row {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .php-link-input {
    flex: 1;
    min-width: 0;
    height: 30px;
    font-size: 11.5px;
    font-family: var(--font-mono);
    color: var(--ink-secondary);
    background: var(--bg-canvas);
  }

  .php-foot {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .php-ttl {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .php-alt-link {
    border: none;
    background: none;
    padding: 0;
    font-size: 12px;
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
    cursor: pointer;
  }

  .php-alt-link:hover:not(:disabled) {
    color: var(--ink-primary);
  }

  .php-alt-link:disabled {
    opacity: 0.6;
    cursor: default;
  }

  .php-error,
  .php-expired {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    font-size: 12.5px;
    color: var(--neg-ink);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
  }

  .php-expired {
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    border-color: var(--border-hairline);
  }

  .php-actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .php-cam-err {
    margin: 0;
    font-size: 12px;
    color: var(--warn-ink);
  }

  @media (max-width: 600px) {
    .php-body {
      flex-direction: column;
      align-items: stretch;
    }
    .php-qr-frame {
      align-self: center;
    }
  }
</style>
