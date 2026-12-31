<script module lang="ts">
  /**
   * Requests a desktop webcam MediaStream before tearing down any fallback UI
   * (such as an active phone handoff QR code).
   */
  export async function requestWebcamStream(): Promise<MediaStream> {
    if (
      typeof navigator === 'undefined' ||
      !navigator.mediaDevices ||
      typeof navigator.mediaDevices.getUserMedia !== 'function'
    ) {
      throw new Error(
        'Camera unavailable or permission denied — try your phone or choose a photo instead',
      );
    }

    try {
      return await navigator.mediaDevices.getUserMedia({
        video: {
          facingMode: 'environment',
          width: { ideal: 1920 },
          height: { ideal: 1080 },
        },
        audio: false,
      });
    } catch (err) {
      if (err instanceof DOMException && err.name === 'OverconstrainedError') {
        return await navigator.mediaDevices.getUserMedia({
          video: true,
          audio: false,
        });
      }
      throw new Error(
        'Camera unavailable or permission denied — try your phone or choose a photo instead',
      );
    }
  }
</script>

<script lang="ts">
  import Icon from './Icon.svelte';

  interface Props {
    stream: MediaStream;
    onPhoto: (file: File) => void;
    onBack: () => void;
    onError?: (message: string) => void;
  }

  let { stream, onPhoto, onBack, onError }: Props = $props();

  let videoEl = $state<HTMLVideoElement | null>(null);
  let ready = $state(false);

  $effect(() => {
    const s = stream;
    const el = videoEl;
    if (el) {
      el.srcObject = s;
      void el.play().catch(() => {});
    }
    return () => {
      if (el) {
        el.srcObject = null;
      }
      for (const track of s.getTracks()) {
        track.stop();
      }
    };
  });

  async function snap(): Promise<void> {
    if (!videoEl || !ready) return;
    const width = videoEl.videoWidth;
    const height = videoEl.videoHeight;
    if (!width || !height) return;

    const canvas = document.createElement('canvas');
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.drawImage(videoEl, 0, 0, width, height);

    const blob = await new Promise<Blob | null>((resolve) => {
      canvas.toBlob(resolve, 'image/jpeg', 0.92);
    });

    if (!blob) {
      onError?.('Could not capture photo — choose a photo instead');
      return;
    }

    const file = new File([blob], `receipt-${Date.now()}.jpg`, {
      type: 'image/jpeg',
    });
    onPhoto(file);
  }
</script>

<div class="wc-viewfinder">
  <div class="wc-video-wrap">
    <!-- svelte-ignore a11y_media_has_caption -->
    <video
      bind:this={videoEl}
      class="wc-video"
      autoplay
      playsinline
      muted
      onloadedmetadata={() => {
        ready = true;
      }}
    ></video>
    {#if !ready}
      <div class="wc-loading">Starting camera…</div>
    {/if}
  </div>
  <div class="wc-actions">
    <button
      type="button"
      class="btn btn-primary"
      disabled={!ready}
      onclick={() => void snap()}
    >
      <Icon name="camera" size={14} />
      <span>Capture photo</span>
    </button>
    <button type="button" class="btn" onclick={onBack}>Back</button>
  </div>
</div>

<style>
  .wc-viewfinder {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 14px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    background: var(--bg-sidebar);
  }

  .wc-video-wrap {
    position: relative;
    width: 100%;
    aspect-ratio: 4 / 3;
    border-radius: var(--radius-md);
    overflow: hidden;
    background: #111827;
  }

  .wc-video {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .wc-loading {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 13px;
    color: #e5e7eb;
  }

  .wc-actions {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
  }
</style>
