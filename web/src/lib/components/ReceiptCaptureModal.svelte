<script lang="ts">
  import { MediaQuery } from 'svelte/reactivity';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PhoneHandoffPanel from './PhoneHandoffPanel.svelte';
  import WebcamCapture, { requestWebcamStream } from './WebcamCapture.svelte';
  import { api } from '../api/client';
  import { compressReceiptImage } from '../imageCompress';
  import { extractErrorMessage } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';

  interface Props {
    open: boolean;
    title?: string;
    onClose: () => void;
    /**
     * The preview URL belongs to the receiver from here on. `choosing`: this sheet stays open as the `Receipt added`
     * step, so don't close it.
     */
    onUploaded: (result: {
      receiptId: string;
      previewUrl: string;
      file: File;
      choosing: boolean;
    }) => void | Promise<void>;
    autoOpenPicker?: boolean;
    /** Opt-in: on a phone, an uploaded photo is offered for splitting by item before this closes. */
    onSplitByItem?: () => void;
    /** `Just attach photo` on that step. Must close this sheet. */
    onJustAttach?: () => void;
  }

  let {
    open,
    title = 'Add receipt',
    onClose,
    onUploaded,
    autoOpenPicker = false,
    onSplitByItem,
    onJustAttach,
  }: Props = $props();

  const phoneLayout = new MediaQuery('max-width: 767px');

  let uploading = $state(false);
  let dragActive = $state(false);
  let uploadError = $state<string | null>(null);
  let pendingAttempt = $state<{ file: File; skipCompression: boolean } | null>(null);
  /** Shown on the `Receipt added` step. Owned by the receiver of `onUploaded`, so never revoked here. */
  let choicePreviewUrl = $state<string | null>(null);

  let captureMode = $state<'none' | 'phone' | 'webcam'>('none');
  let webcamStream = $state<MediaStream | null>(null);
  let cameraStarting = $state(false);
  let cameraError = $state<string | null>(null);

  let fileInputEl = $state<HTMLInputElement | null>(null);
  let cameraInputEl = $state<HTMLInputElement | null>(null);

  let uploadSeq = 0;
  let uploadAbortController: AbortController | null = null;
  let cameraRequestSeq = 0;

  function abortPendingUpload(): void {
    uploadSeq += 1;
    if (uploadAbortController) {
      uploadAbortController.abort();
      uploadAbortController = null;
    }
    uploading = false;
  }

  function stopCapture(): void {
    cameraRequestSeq += 1;
    if (webcamStream) {
      for (const track of webcamStream.getTracks()) {
        track.stop();
      }
      webcamStream = null;
    }
    captureMode = 'none';
    cameraStarting = false;
    cameraError = null;
  }

  function resetState(): void {
    abortPendingUpload();
    stopCapture();
    dragActive = false;
    uploadError = null;
    pendingAttempt = null;
    choicePreviewUrl = null;
  }

  function isMobileCameraDevice(): boolean {
    if (typeof window === 'undefined' || typeof navigator === 'undefined') return false;
    return (
      window.matchMedia('(pointer: coarse)').matches &&
      /Android|iPhone|iPad|iPod/i.test(navigator.userAgent)
    );
  }

  /**
   * Synchronously trigger the hidden file/camera picker inside a user tap gesture.
   * Inputs are mounted outside `<Modal>` so this works even before `open` becomes true.
   */
  export function triggerDirectPicker(mode: 'library' | 'camera' = 'library'): void {
    if (mode === 'camera') {
      cameraInputEl?.click();
      return;
    }
    fileInputEl?.click();
  }

  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      wasOpen = true;
      resetState();
      if (autoOpenPicker) {
        fileInputEl?.click();
      }
    } else if (!open && wasOpen) {
      wasOpen = false;
      abortPendingUpload();
      stopCapture();
      dragActive = false;
      choicePreviewUrl = null;
    }
  });

  $effect(() => {
    return () => {
      abortPendingUpload();
      stopCapture();
    };
  });

  // Clipboard image paste support while modal is open in dropzone state
  $effect(() => {
    if (!open || uploading || captureMode !== 'none' || choicePreviewUrl) return;

    const handlePaste = (e: ClipboardEvent) => {
      const data = e.clipboardData;
      if (!data) return;

      let imageFile: File | null = null;
      if (data.items && data.items.length > 0) {
        for (const item of Array.from(data.items)) {
          if (item.kind === 'file' && item.type.startsWith('image/')) {
            imageFile = item.getAsFile();
            if (imageFile) break;
          }
        }
      }
      if (!imageFile && data.files && data.files.length > 0) {
        for (const file of Array.from(data.files)) {
          if (file.type.startsWith('image/')) {
            imageFile = file;
            break;
          }
        }
      }

      if (imageFile) {
        e.preventDefault();
        void processImageFile(imageFile);
      }
    };

    window.addEventListener('paste', handlePaste);
    return () => {
      window.removeEventListener('paste', handlePaste);
    };
  });

  function handleTakePhotoClick(): void {
    cameraError = null;
    uploadError = null;
    if (isMobileCameraDevice() || phoneLayout.current) {
      cameraInputEl?.click();
      return;
    }
    captureMode = 'phone';
  }

  async function startDesktopWebcam(): Promise<void> {
    cameraError = null;
    uploadError = null;
    const seq = ++cameraRequestSeq;
    cameraStarting = true;

    try {
      const stream = await requestWebcamStream();
      if (!open || seq !== cameraRequestSeq) {
        for (const track of stream.getTracks()) {
          track.stop();
        }
        return;
      }
      if (webcamStream) {
        for (const track of webcamStream.getTracks()) {
          track.stop();
        }
      }
      webcamStream = stream;
      captureMode = 'webcam';
    } catch (err) {
      if (seq === cameraRequestSeq) {
        cameraError =
          err instanceof Error
            ? err.message
            : 'Camera unavailable or permission denied — try your phone or choose a photo instead';
      }
    } finally {
      if (seq === cameraRequestSeq) {
        cameraStarting = false;
      }
    }
  }

  function handleFileInputChange(e: Event): void {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    void processImageFile(file);
  }

  function handleDrop(e: DragEvent): void {
    e.preventDefault();
    dragActive = false;
    if (uploading) return;
    const files = e.dataTransfer?.files;
    const file = files?.[0];
    if (files && files.length > 1) {
      toast.info('Only one receipt photo per expense — using the first photo');
    }
    if (!file) return;
    void processImageFile(file);
  }

  async function processImageFile(
    file: File,
    opts?: { skipCompression?: boolean },
  ): Promise<void> {
    const skipCompression = Boolean(opts?.skipCompression);
    abortPendingUpload();
    stopCapture();

    const seq = ++uploadSeq;
    const controller = new AbortController();
    uploadAbortController = controller;

    uploading = true;
    uploadError = null;
    pendingAttempt = { file, skipCompression };

    let createdPreviewUrl: string | null = null;
    let handedOff = false;

    try {
      const prepared = skipCompression ? file : await compressReceiptImage(file);
      if (seq !== uploadSeq || controller.signal.aborted) return;

      const res = await api.receipts.upload(prepared, controller.signal);
      if (seq !== uploadSeq || controller.signal.aborted) return;

      createdPreviewUrl = URL.createObjectURL(prepared);
      handedOff = true;
      const choosing = Boolean(onSplitByItem && phoneLayout.current);
      await onUploaded({
        receiptId: res.receipt_id,
        previewUrl: createdPreviewUrl,
        file: prepared,
        choosing,
      });
      if (choosing && open && seq === uploadSeq) choicePreviewUrl = createdPreviewUrl;
    } catch (err) {
      if (handedOff && createdPreviewUrl) {
        URL.revokeObjectURL(createdPreviewUrl);
        createdPreviewUrl = null;
      }
      if (
        seq !== uploadSeq ||
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        return;
      }
      uploadError = extractErrorMessage(err, 'Could not upload receipt photo. Please try again.');
    } finally {
      if (uploadAbortController === controller) {
        uploadAbortController = null;
      }
      if (seq === uploadSeq) {
        uploading = false;
      }
    }
  }
</script>

<!-- Hidden file inputs kept outside Modal so synchronous mobile taps work before opening -->
<input
  bind:this={fileInputEl}
  type="file"
  accept="image/*"
  class="sr-only"
  tabindex="-1"
  aria-hidden="true"
  onchange={handleFileInputChange}
/>
<input
  bind:this={cameraInputEl}
  type="file"
  accept="image/*"
  capture="environment"
  class="sr-only"
  tabindex="-1"
  aria-hidden="true"
  onchange={handleFileInputChange}
/>

<Modal
  {open}
  {onClose}
  title={choicePreviewUrl ? 'Receipt added' : title}
  size="sm"
  mobile="sheet"
  busy={uploading}
>
  <div class="rcm-root">
    {#if uploading}
      <div class="rcm-uploading" role="status" aria-live="polite">
        <span class="rcm-spinner" aria-hidden="true"></span>
        <p class="rcm-uploading-title">Uploading…</p>
      </div>
    {:else if choicePreviewUrl}
      <div class="rcm-choice">
        <img class="rcm-choice-photo" src={choicePreviewUrl} alt="Receipt" />
        <div class="rcm-take-photo">
          <GlassButton onclick={onSplitByItem}>
            <Icon name="receipt" size={18} />
            <span>Split by item</span>
          </GlassButton>
        </div>
        <button type="button" class="btn rcm-phone-btn" onclick={onJustAttach ?? onClose}>
          Just attach photo
        </button>
        <p class="rcm-ai-note">
          Split by item sends the photo to an AI provider to read items. Cover card numbers and private details.
          <a href="/privacy#receipt-scanning" target="_blank" rel="noopener noreferrer">Learn more</a>
        </p>
      </div>
    {:else if captureMode === 'phone'}
      <div class="rcm-phone-wrap">
        <PhoneHandoffPanel
          onPhoto={(file) => void processImageFile(file, { skipCompression: true })}
          onBack={() => stopCapture()}
          onUseComputerCamera={() => void startDesktopWebcam()}
          {cameraError}
          {cameraStarting}
        />
      </div>
    {:else if captureMode === 'webcam' && webcamStream}
      <WebcamCapture
        stream={webcamStream}
        onPhoto={(file) => void processImageFile(file)}
        onBack={() => {
          stopCapture();
          captureMode = 'phone';
        }}
        onError={(msg) => {
          stopCapture();
          uploadError = msg;
        }}
      />
    {:else if phoneLayout.current}
      <div class="rcm-phone-actions">
        <div class="rcm-take-photo">
          <GlassButton disabled={cameraStarting} onclick={handleTakePhotoClick}>
            <Icon name="camera" size={18} />
            <span>{cameraStarting ? 'Opening camera…' : 'Take photo'}</span>
          </GlassButton>
        </div>
        <button
          type="button"
          class="btn rcm-phone-btn"
          onclick={() => {
            cameraError = null;
            uploadError = null;
            fileInputEl?.click();
          }}
        >
          <Icon name="image" size={18} />
          <span>Choose from library</span>
        </button>
      </div>
    {:else}
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        class={['rcm-dropzone', dragActive && 'drag-active']}
        ondragover={(e) => {
          e.preventDefault();
          dragActive = true;
        }}
        ondragleave={() => (dragActive = false)}
        ondrop={handleDrop}
      >
        <span class="rcm-upload-icon" aria-hidden="true">
          <Icon name="camera" size={19} />
        </span>
        <p class="rcm-drop-title">Drop a receipt here</p>
        <p class="rcm-drop-sub">JPEG, PNG, WebP · or paste an image</p>
        <div class="rcm-upload-actions">
          <button
            type="button"
            class="btn btn-primary"
            onclick={() => {
              cameraError = null;
              uploadError = null;
              fileInputEl?.click();
            }}
          >
            <Icon name="image" size={13} />
            <span>Choose photo</span>
          </button>
          <button
            type="button"
            class="btn"
            onclick={handleTakePhotoClick}
          >
            <Icon name="smartphone" size={13} />
            <span>Take photo</span>
          </button>
        </div>
      </div>
    {/if}

    {#if uploadError && !uploading}
      <div class="rcm-error" role="alert">
        <div class="rcm-error-head">
          <Icon name="alert-circle" size={14} />
          <span>{uploadError}</span>
        </div>
        <div class="rcm-error-actions">
          {#if pendingAttempt}
            <button
              type="button"
              class="btn btn-sm btn-primary"
              onclick={() => {
                if (pendingAttempt) {
                  void processImageFile(pendingAttempt.file, {
                    skipCompression: pendingAttempt.skipCompression,
                  });
                }
              }}
            >
              Retry
            </button>
          {/if}
          <button
            type="button"
            class="btn btn-sm"
            onclick={() => {
              uploadError = null;
              fileInputEl?.click();
            }}
          >
            Choose another photo
          </button>
        </div>
      </div>
    {/if}
  </div>
</Modal>

<style>
  .rcm-root {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .rcm-uploading {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 36px 16px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    background: var(--bg-sidebar);
  }

  .rcm-spinner {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    border: 2px solid var(--border-strong);
    border-top-color: var(--ink-primary);
    animation: rcmSpin 0.8s linear infinite;
  }

  .rcm-uploading-title {
    margin: 0;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  @keyframes rcmSpin {
    to {
      transform: rotate(360deg);
    }
  }

  .rcm-dropzone {
    border: 1.5px dashed var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--bg-sidebar);
    padding: 26px 16px;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    text-align: center;
    gap: 6px;
    transition:
      border-color var(--dur-fast) ease,
      background var(--dur-fast) ease;
  }

  .rcm-dropzone.drag-active {
    border-color: var(--focus-ring);
    background: var(--bg-selected);
  }

  .rcm-upload-icon {
    width: 40px;
    height: 40px;
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    color: var(--ink-primary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 2px;
  }

  .rcm-drop-title {
    margin: 0;
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .rcm-drop-sub {
    margin: 0;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .rcm-upload-actions {
    margin-top: 8px;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .rcm-phone-actions {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 4px 0;
  }

  .rcm-phone-btn {
    width: 100%;
    min-height: 48px;
    font-size: 14.5px;
    gap: 8px;
    border-radius: 13px;
  }

  .rcm-take-photo {
    --glass-button-radius: 13px;
    width: 100%;
    height: 48px;
  }

  .rcm-take-photo :global(button) {
    width: 100%;
    height: 100%;
    font-size: 14.5px;
  }

  .rcm-choice {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 4px 0;
  }

  .rcm-choice-photo {
    display: block;
    align-self: center;
    max-width: 100%;
    max-height: 240px;
    border-radius: var(--radius-lg);
    border: 1px solid var(--border-hairline);
    object-fit: contain;
  }

  .rcm-ai-note {
    margin: 2px 0 0;
    font-size: 11.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
    text-align: center;
  }

  .rcm-ai-note a {
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
  }

  /* Stack PhoneHandoffPanel vertically inside size="sm" modal width */
  .rcm-phone-wrap :global(.php-body) {
    flex-direction: column;
    align-items: stretch;
  }

  .rcm-phone-wrap :global(.php-qr-frame) {
    align-self: center;
  }

  .rcm-error {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
    font-size: 12.5px;
  }

  .rcm-error-head {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    line-height: 1.4;
  }

  .rcm-error-head :global(.ic) {
    flex-shrink: 0;
    margin-top: 2px;
  }

  .rcm-error-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  @media (prefers-reduced-motion: reduce) {
    .rcm-spinner {
      animation: none;
    }
  }
</style>
