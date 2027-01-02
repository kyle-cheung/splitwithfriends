<script lang="ts">
  import Icon from './Icon.svelte';
  import GlassSurface from './glass/GlassSurface.svelte';
  import { getReceiptImageUrl } from '../api/client';

  interface Props {
    receiptId?: string | null;
    previewUrl?: string | null;
    uploading?: boolean;
    disabled?: boolean;
    variant?: 'bar' | 'glass' | 'inspector';
    ariaLabel?: string;
    title?: string;
    onclick: () => void;
  }

  let {
    receiptId = null,
    previewUrl = null,
    uploading = false,
    disabled = false,
    variant = 'bar',
    ariaLabel,
    title,
    onclick,
  }: Props = $props();

  let imgSrc = $derived(previewUrl || (receiptId ? getReceiptImageUrl(receiptId) : null));
  let imgFailed = $state(false);

  $effect(() => {
    void imgSrc;
    imgFailed = false;
  });

  let hasImage = $derived(Boolean(imgSrc) && !imgFailed);
  let isFilled = $derived(Boolean(imgSrc));

  let defaultLabel = $derived(
    uploading
      ? 'Uploading receipt photo'
      : isFilled
        ? 'View receipt photo'
        : 'Add receipt photo',
  );

  let resolvedAriaLabel = $derived(ariaLabel ?? defaultLabel);
  let resolvedTitle = $derived(title ?? defaultLabel);
  let iconSize = $derived(variant === 'glass' ? 21 : variant === 'inspector' ? 15 : 14);
</script>

{#snippet slot()}
  <button
    type="button"
    class={[
      'rs-btn',
      `rs-${variant}`,
      isFilled && 'rs-filled',
      uploading && 'rs-uploading',
    ]}
    disabled={disabled || uploading}
    aria-label={resolvedAriaLabel}
    aria-busy={uploading ? 'true' : undefined}
    title={resolvedTitle}
    {onclick}
  >
    <span class="rs-frame">
      {#if hasImage && imgSrc}
        <img
          src={imgSrc}
          alt=""
          class={['rs-thumb', uploading && 'rs-thumb-dim']}
          loading="lazy"
          decoding="async"
          onerror={() => {
            imgFailed = true;
          }}
        />
      {/if}

      {#if uploading}
        <span
          class={['rs-upload-overlay', !hasImage && (variant === 'glass' ? 'rs-clear' : 'rs-shimmer')]}
          aria-hidden="true"
        >
          <span class="rs-spinner"></span>
        </span>
      {:else if !hasImage}
        <span class="rs-icon" aria-hidden="true">
          <Icon
            name={isFilled ? 'receipt' : 'camera'}
            size={iconSize}
            strokeWidth={variant === 'glass' ? 1.9 : undefined}
          />
        </span>
      {/if}
    </span>
  </button>
{/snippet}

{#if variant === 'glass'}
  <span class="rs-glass-wrap">
    <GlassSurface>{@render slot()}</GlassSurface>
  </span>
{:else}
  {@render slot()}
{/if}

<style>
  .rs-btn {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 0;
    border: none;
    background: transparent;
    color: var(--ink-muted);
    flex-shrink: 0;
    border-radius: var(--radius-sm);
    cursor: pointer;
    transition: color var(--dur-fast) ease;
  }

  .rs-btn:focus-visible {
    outline: none;
  }

  .rs-btn:focus-visible .rs-frame {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .rs-btn:disabled {
    cursor: not-allowed;
    opacity: 0.6;
  }

  .rs-btn.rs-uploading:disabled {
    cursor: progress;
    opacity: 1;
  }

  .rs-frame {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--radius-sm);
    overflow: hidden;
    transition:
      border-color var(--dur-fast) ease,
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  /* Variant: bar (desktop QuickAddBar) */
  .rs-bar {
    width: 30px;
    height: 30px;
  }

  .rs-bar .rs-frame {
    width: 30px;
    height: 30px;
    border: 1px solid var(--border-hairline);
    background: transparent;
  }

  .rs-bar:hover:not(:disabled) {
    color: var(--ink-primary);
  }

  .rs-bar:hover:not(:disabled) .rs-frame {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .rs-bar.rs-filled .rs-frame {
    border: 1px solid var(--border-strong);
    background: var(--bg-subtle);
    box-shadow: var(--shadow-xs);
  }

  .rs-bar.rs-filled:hover:not(:disabled) .rs-frame {
    border-color: var(--ink-secondary);
  }

  /* Variant: glass (phone add-expense sheet, beside Add): a 48px white glass circle, as in the phone bar */
  .rs-glass-wrap {
    --glass-fill: 0.84;
    display: block;
    flex: none;
    width: 48px;
    height: 48px;
  }

  .rs-glass {
    position: absolute;
    inset: 0;
    border-radius: inherit;
    color: var(--ink-primary);
  }

  .rs-glass:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
  }

  .rs-glass .rs-frame {
    width: 40px;
    height: 40px;
    border-radius: 50%;
  }

  .rs-glass .rs-spinner {
    width: 18px;
    height: 18px;
    border-width: 2px;
  }

  .rs-clear {
    background: none;
  }

  /* Variant: inspector (ExpenseInspector top-right header slot) */
  .rs-inspector {
    width: 44px;
    height: 52px;
  }

  .rs-inspector .rs-frame {
    width: 44px;
    height: 52px;
    border: 1px dashed var(--border-strong);
    background: var(--bg-sidebar);
  }

  .rs-inspector:hover:not(:disabled) {
    color: var(--ink-primary);
  }

  .rs-inspector:hover:not(:disabled) .rs-frame {
    border-color: var(--ink-secondary);
    background: var(--bg-hover);
  }

  .rs-inspector.rs-filled .rs-frame {
    border: 1px solid var(--border-strong);
    background: var(--bg-subtle);
    box-shadow: var(--shadow-xs);
  }

  .rs-inspector.rs-filled:hover:not(:disabled) .rs-frame {
    border-color: var(--ink-secondary);
  }

  /* Thumbnail & Icon */
  .rs-thumb {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .rs-thumb-dim {
    opacity: 0.45;
  }

  .rs-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    line-height: 1;
  }

  /* Uploading shimmer & spinner */
  .rs-upload-overlay {
    position: absolute;
    inset: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: rgba(255, 255, 255, 0.55);
  }

  .rs-shimmer {
    background: linear-gradient(
      110deg,
      var(--bg-sidebar) 25%,
      var(--bg-hover) 50%,
      var(--bg-sidebar) 75%
    );
    background-size: 200% 100%;
    animation: rsShimmer 1.2s ease-in-out infinite;
  }

  .rs-spinner {
    width: 13px;
    height: 13px;
    border-radius: 50%;
    border: 1.75px solid var(--border-strong);
    border-top-color: var(--ink-primary);
    animation: rsSpin 0.75s linear infinite;
  }

  @keyframes rsShimmer {
    0% {
      background-position: 200% 0;
    }
    100% {
      background-position: -200% 0;
    }
  }

  @keyframes rsSpin {
    to {
      transform: rotate(360deg);
    }
  }

  /* Keep bar variant touch-friendly if rendered below 768px */
  @media (max-width: 767px) {
    .rs-bar::before {
      content: '';
      position: absolute;
      top: 50%;
      left: 50%;
      width: max(100%, 44px);
      height: max(100%, 44px);
      transform: translate(-50%, -50%);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .rs-shimmer,
    .rs-spinner {
      animation: none;
    }
  }
</style>
