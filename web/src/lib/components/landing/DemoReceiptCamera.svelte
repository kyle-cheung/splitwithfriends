<!--
  The demo phone's camera. It shows a bundled sample receipt, never the visitor's camera or files, and makes no
  network calls: see "Don't use ScanReceiptModal" in kata p3j3. Its parent must be positioned.
-->
<script lang="ts">
  import { onDestroy } from 'svelte';
  import { fade } from 'svelte/transition';
  import Icon from '../Icon.svelte';
  import { DINNER_RECEIPT } from '../../landing/demoStore.svelte';
  import { prefersReducedMotion } from '../../landing/maps';
  import { minorToInputString } from '../../currency';

  interface Props {
    open: boolean;
    /** The shutter was pressed and the light sweep has passed over the receipt. */
    onCapture: () => void;
    onClose: () => void;
  }

  let { open, onCapture, onClose }: Props = $props();

  /** How long the light sweep takes to pass over the receipt. */
  const SWEEP_MS = 1050;

  const receipt = DINNER_RECEIPT;
  const subtotal = receipt.items.reduce((sum, item) => sum + item.amount_minor, 0);
  const total = subtotal + receipt.tax_minor + receipt.tip_minor;
  /** Printed beside Tax and Tip, as a real receipt does. Whole percents of the subtotal. */
  const percentOf = (minor: number) => `${Math.round((minor * 100) / subtotal)}%`;
  const money = (minor: number) => minorToInputString(minor, receipt.currency);

  let reading = $state(false);
  let timer: ReturnType<typeof setTimeout> | null = null;

  function cancel(): void {
    if (timer !== null) clearTimeout(timer);
    timer = null;
    reading = false;
  }

  function capture(): void {
    if (reading) return;
    reading = true;
    timer = setTimeout(
      () => {
        timer = null;
        reading = false;
        onCapture();
      },
      prefersReducedMotion() ? 0 : SWEEP_MS,
    );
  }

  // Closing mid-sweep, or switching scenarios, drops the capture
  $effect(() => {
    if (!open) cancel();
  });

  onDestroy(cancel);
</script>

{#if open}
  <div class="drc" role="dialog" aria-label="Scan receipt" transition:fade={{ duration: prefersReducedMotion() ? 0 : 180 }}>
    <span class="drc-badge">Sample receipt</span>
    <button type="button" class="drc-close" aria-label="Close camera" onclick={onClose}>
      <Icon name="x" size={18} strokeWidth={2.2} />
    </button>

    <div class={['drc-paper', reading && 'is-reading']}>
      <h3>{receipt.merchant}</h3>
      {#each receipt.items as item (item.description)}
        <div class="drc-line"><span>{item.description}</span><span>{money(item.amount_minor)}</span></div>
      {/each}
      <hr />
      <div class="drc-line"><span>Subtotal</span><span>{money(subtotal)}</span></div>
      <div class="drc-line"><span>Tax {percentOf(receipt.tax_minor)}</span><span>{money(receipt.tax_minor)}</span></div>
      <div class="drc-line"><span>Tip {percentOf(receipt.tip_minor)}</span><span>{money(receipt.tip_minor)}</span></div>
      <hr />
      <div class="drc-line drc-total"><span>Total</span><span>{money(total)}</span></div>
      <span class="drc-beam" aria-hidden="true"></span>
    </div>

    <button
      type="button"
      class={['drc-shutter', reading && 'is-reading']}
      aria-label="Take photo"
      data-demo="cam-shutter"
      disabled={reading}
      onclick={capture}
    ></button>
    <div class={['drc-flash', reading && 'is-reading']} aria-hidden="true"></div>
  </div>
{/if}

<style>
  .drc {
    position: absolute;
    inset: 0;
    z-index: var(--z-modal);
    overflow: hidden;
    border-radius: inherit;
    background: repeating-linear-gradient(94deg, #4a3b30 0 46px, #43352b 46px 92px);
  }

  .drc-badge {
    position: absolute;
    top: 58px;
    left: 50%;
    transform: translateX(-50%);
    padding: 4px 10px;
    border-radius: 999px;
    background: rgba(17, 24, 39, 0.62);
    color: #fff;
    font-size: 12px;
    font-weight: 600;
    letter-spacing: 0.01em;
    white-space: nowrap;
  }

  .drc-close {
    position: absolute;
    top: 50px;
    right: 16px;
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    border: 0;
    border-radius: 50%;
    background: rgba(17, 24, 39, 0.5);
    color: #fff;
    cursor: pointer;
  }

  .drc-paper {
    position: absolute;
    left: 50%;
    top: 108px;
    width: 206px;
    margin-left: -103px;
    padding: 20px 17px 24px;
    overflow: hidden;
    background: #fbfaf6;
    color: #292524;
    transform: rotate(-2.4deg);
    box-shadow: 0 14px 34px rgba(0, 0, 0, 0.45);
    font: 500 11.5px/2 var(--font-mono);
  }

  .drc-paper h3 {
    margin: 0 0 9px;
    font: 400 22px/1.2 var(--font-serif);
    text-align: center;
  }

  .drc-line {
    display: flex;
    justify-content: space-between;
  }

  .drc-total {
    font-weight: 700;
  }

  .drc-paper hr {
    margin: 7px 0;
    border: 0;
    border-top: 1px dashed #a8a29e;
  }

  .drc-beam {
    position: absolute;
    left: 0;
    right: 0;
    top: -54px;
    height: 54px;
    border-bottom: 2px solid #60a5fa;
    background: linear-gradient(transparent, rgba(96, 165, 250, 0.42));
    opacity: 0;
  }

  .is-reading .drc-beam {
    animation: drc-beam 1.05s ease-in-out forwards;
  }

  @keyframes drc-beam {
    0% {
      opacity: 1;
      top: -54px;
    }
    100% {
      opacity: 1;
      top: calc(100% - 54px);
    }
  }

  .drc-shutter {
    position: absolute;
    left: 50%;
    bottom: 44px;
    width: 62px;
    height: 62px;
    margin-left: -31px;
    padding: 0;
    border: 0;
    border-radius: 50%;
    background: #fff;
    box-shadow:
      0 0 0 4px #3a3029,
      0 0 0 7px #fff;
    cursor: pointer;
    transition: opacity 0.2s;
  }

  .drc-shutter.is-reading {
    opacity: 0;
  }

  .drc-flash {
    position: absolute;
    inset: 0;
    background: #fff;
    opacity: 0;
    pointer-events: none;
  }

  .drc-flash.is-reading {
    animation: drc-flash 0.32s;
  }

  @keyframes drc-flash {
    0% {
      opacity: 0.9;
    }
    100% {
      opacity: 0;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .is-reading .drc-beam,
    .drc-flash.is-reading {
      animation: none;
    }
  }
</style>
