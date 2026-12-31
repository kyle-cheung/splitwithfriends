<script lang="ts" module>
  export interface ComposerFx {
    paidCurrency: string;
    settleCurrency: string;
    isOpen: boolean;
    input: string;
    error: string | null;
    /** Estimate from the cached rate, in the settle currency. */
    suggestedMinor: number | null;
    /** The input still holds that estimate. */
    isEstimate: boolean;
    onOpen: () => void;
    onClear: () => void;
    onInput: (value: string) => void;
  }
</script>

<script lang="ts">
  import { amountPlaceholder, formatMinor, getCurrencyInfo } from '../../currency';
  import Icon from '../Icon.svelte';

  interface Props {
    fx: ComposerFx;
    inputEl?: HTMLInputElement | null;
    onFocus?: () => void;
  }

  let { fx, inputEl = $bindable(null), onFocus }: Props = $props();

  const errorId = `cfx-err-${Math.random().toString(36).slice(2, 8)}`;
  let settleInfo = $derived(getCurrencyInfo(fx.settleCurrency));
</script>

{#if !fx.isOpen}
  <button type="button" class="cfx cfx-closed" data-demo="qa-fx" onclick={fx.onOpen}>
    <Icon name="arrow-left-right" size={14} />
    <span class="cfx-label">Settle in {fx.settleCurrency}?</span>
    {#if fx.suggestedMinor !== null && fx.suggestedMinor > 0}
      <span class="cfx-estimate mono-num">
        ≈ {formatMinor(fx.suggestedMinor, fx.settleCurrency)} est.
      </span>
    {/if}
  </button>
{:else}
  <div class="cfx">
    <label class="cfx-field {fx.error ? 'has-error' : ''}">
      <span class="cfx-unit">{settleInfo.symbol.trim()}</span>
      <span class="cfx-stack">
        <input
          bind:this={inputEl}
          value={fx.input}
          type="text"
          inputmode={settleInfo.decimals === 0 ? 'numeric' : 'decimal'}
          enterkeyhint="done"
          class="cfx-input mono-num"
          placeholder={amountPlaceholder(fx.settleCurrency)}
          autocomplete="off"
          aria-label="Settled amount in {fx.settleCurrency}"
          aria-invalid={fx.error ? 'true' : undefined}
          aria-describedby={fx.error ? errorId : undefined}
          onfocus={onFocus}
          oninput={(e) => fx.onInput(e.currentTarget.value)}
        />
        {#if fx.error}
          <span id={errorId} class="cfx-error" role="alert">{fx.error}</span>
        {/if}
      </span>
      {#if fx.isEstimate}
        <span class="cfx-unit" title="Estimated from cached FX rate, edit freely">est.</span>
      {/if}
    </label>
    <button type="button" class="cfx-keep" onclick={fx.onClear}>Keep {fx.paidCurrency}</button>
  </div>
{/if}

<style>
  .cfx {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: none;
    width: 100%;
    height: 44px;
  }

  .cfx-closed {
    gap: 7px;
    padding: 0 12px;
    border-radius: 10px;
    background: var(--bg-subtle);
    font-size: 14px;
    color: var(--ink-secondary);
    text-align: left;
  }

  .cfx-label {
    flex: none;
    font-weight: 500;
  }

  .cfx-estimate {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    text-align: right;
  }

  .cfx-field {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: 1;
    min-width: 0;
    height: 44px;
    padding: 0 12px;
    border: 1px solid var(--border-strong);
    border-radius: 10px;
    background: var(--bg-canvas);
  }

  .cfx-field:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .cfx-field.has-error {
    border-color: var(--neg-ink);
  }

  .cfx-stack {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
  }

  .cfx-input {
    width: 100%;
    border: none;
    outline: none;
    background: transparent;
    font-size: 16px;
    line-height: 22px;
  }

  .cfx-error {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 11.5px;
    line-height: 14px;
    color: var(--neg-ink);
  }

  .cfx-unit {
    flex: none;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .cfx-keep {
    flex: none;
    height: 44px;
    padding: 0 4px;
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-secondary);
  }
</style>
