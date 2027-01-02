<script lang="ts" module>
  /** `form` is the composer itself; `shares` is the separate Exact / % view. */
  export type ComposerView = 'form' | 'shares';
</script>

<script lang="ts">
  import { tick, type Snippet } from 'svelte';
  import { amountPlaceholder, getCurrencyInfo } from '../../currency';
  import type { SplitEditor } from '../../splitEditor.svelte';
  import type { DefaultSplitType } from '../../types';
  import GlassButton from '../glass/GlassButton.svelte';
  import Icon from '../Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from '../PopoverSelect.svelte';
  import ComposerFxRow, { type ComposerFx } from './ComposerFxRow.svelte';
  import PayerList from './PayerList.svelte';
  import SharesView from './SharesView.svelte';
  import SplitPanel from './SplitPanel.svelte';
  import { splitButtonLabel } from './splitSummary';

  interface Props {
    title: string;
    amount: string;
    view: ComposerView;
    titleEl?: HTMLInputElement | null;
    amountEl?: HTMLInputElement | null;
    fxInputEl?: HTMLInputElement | null;
    amountError: string | null;
    hasAmount: boolean;
    currency: string;
    currencyOptions: PopoverSelectOption[];
    onSelectCurrency: (code: string) => void;
    payerId: string;
    payerOptions: PopoverSelectOption[];
    currentMemberId: string | null;
    onSelectPayer: (memberId: string) => void;
    /** Owned by the caller, so the split outlives this component. */
    editor: SplitEditor;
    /** Null when the expense is already in the group's default currency. */
    fx: ComposerFx | null;
    canSubmit: boolean;
    submitting: boolean;
    onTitleKeydown: (e: KeyboardEvent) => void;
    onAmountKeydown: (e: KeyboardEvent) => void;
    onSelectItemized?: () => void;
    /** The receipt photo button, beside Add. Without it Add takes the whole row. */
    receipt?: Snippet;
  }

  let {
    title = $bindable(),
    amount = $bindable(),
    view = $bindable(),
    titleEl = $bindable(null),
    amountEl = $bindable(null),
    fxInputEl = $bindable(null),
    amountError,
    hasAmount,
    currency,
    currencyOptions,
    onSelectCurrency,
    payerId,
    payerOptions,
    currentMemberId,
    onSelectPayer,
    editor,
    fx,
    canSubmit,
    submitting,
    onTitleKeydown,
    onAmountKeydown,
    onSelectItemized,
    receipt,
  }: Props = $props();

  type Choices = 'payer' | 'split';

  const uid = Math.random().toString(36).slice(2, 8);
  const choicesId = `cc-choices-${uid}`;
  const amountErrorId = `cc-amt-err-${uid}`;

  let choices = $state<Choices | null>(null);
  let payerBtnEl = $state<HTMLButtonElement | null>(null);
  let splitBtnEl = $state<HTMLButtonElement | null>(null);

  let payerName = $derived(
    payerId === currentMemberId
      ? 'You'
      : (payerOptions.find((o) => o.value === payerId)?.label ?? 'Choose'),
  );
  let splitLabel = $derived(splitButtonLabel(editor));

  function closeChoices(): void {
    choices = null;
  }

  // Focusing the button is what takes focus from the text field and drops the phone keyboard
  function toggleChoices(next: Choices): void {
    (next === 'payer' ? payerBtnEl : splitBtnEl)?.focus({ preventScroll: true });
    if (next === 'split' && editor.activeType !== 'equal') {
      closeChoices();
      view = 'shares';
      return;
    }
    choices = choices === next ? null : next;
  }

  function choosePayer(memberId: string): void {
    onSelectPayer(memberId);
    closeChoices();
    payerBtnEl?.focus({ preventScroll: true });
  }

  function chooseSplitType(type: DefaultSplitType): void {
    editor.switchType(type);
    if (type === 'equal') {
      choices = 'split';
      void returnToForm();
    } else {
      closeChoices();
      view = 'shares';
    }
  }

  /** Show the equal-split choices under the form, as when coming back from Items. */
  export function showSplitChoices(): void {
    choices = 'split';
  }

  /** Leave the Exact / % view, keeping its values. */
  export async function returnToForm(): Promise<void> {
    if (view === 'form') return;
    view = 'form';
    await tick();
    splitBtnEl?.focus({ preventScroll: true });
  }
</script>

{#if view === 'shares'}
  <div class="cc-shares" inert={submitting}>
    <SharesView
      {editor}
      onSelectType={chooseSplitType}
      {onSelectItemized}
      onDone={() => void returnToForm()}
    />
  </div>
{:else}
  <div class={['cc', { tight: fx !== null }]}>
    <div class="cc-form">
      <!-- A successful save clears the draft, so nothing typed during it may be lost -->
      <div class="cc-fields" inert={submitting}>
        <input
          bind:this={titleEl}
          bind:value={title}
          data-demo="qa-title"
          type="text"
          enterkeyhint={hasAmount ? 'done' : 'next'}
          class="cc-title"
          placeholder="Dinner, flights, groceries..."
          aria-label="Description"
          autocomplete="off"
          onfocus={closeChoices}
          onkeydown={onTitleKeydown}
        />

        <div class="cc-amount {amountError ? 'has-error' : ''}">
          <PopoverSelect
            options={currencyOptions}
            value={currency}
            onSelect={onSelectCurrency}
            compact
            ariaLabel={`Expense currency (${currency})`}
            title={`${currency} — ${getCurrencyInfo(currency).name}`}
            minWidth={168}
            class="cc-currency"
          />
          <label class="cc-amount-stack">
            <input
              bind:this={amountEl}
              bind:value={amount}
              data-demo="qa-amount"
              type="text"
              inputmode={getCurrencyInfo(currency).decimals === 0 ? 'numeric' : 'decimal'}
              enterkeyhint={title.trim() ? 'done' : 'next'}
              class="cc-amount-input mono-num"
              placeholder={amountPlaceholder(currency)}
              aria-label="Amount"
              aria-invalid={amountError ? 'true' : undefined}
              aria-describedby={amountError ? amountErrorId : undefined}
              autocomplete="off"
              onfocus={closeChoices}
              onkeydown={onAmountKeydown}
            />
            {#if amountError}
              <span id={amountErrorId} class="cc-amount-error" role="alert">{amountError}</span>
            {/if}
          </label>
        </div>

        {#if fx}
          <ComposerFxRow {fx} bind:inputEl={fxInputEl} onFocus={closeChoices} />
        {/if}

        <div class="cc-sentence">
          <span class="cc-word">Paid by</span>
          <button
            bind:this={payerBtnEl}
            type="button"
            data-demo="qa-payer"
            class="cc-chip cc-chip-payer {choices === 'payer' ? 'open' : ''}"
            aria-label="Paid by {payerName}"
            aria-expanded={choices === 'payer'}
            aria-controls={choices === 'payer' ? choicesId : undefined}
            onclick={() => toggleChoices('payer')}
          >
            <span class="cc-pill">
              <span class="cc-pill-text">{payerName}</span>
              <Icon name="chevron-down" size={13} strokeWidth={2} />
            </span>
          </button>
          <span class="cc-word">split</span>
          <button
            bind:this={splitBtnEl}
            type="button"
            data-demo="qa-split"
            class="cc-chip cc-chip-split {choices === 'split' ? 'open' : ''} {editor.draft.isValid ? '' : 'invalid'}"
            aria-label="Split: {splitLabel}"
            aria-expanded={choices === 'split'}
            aria-controls={choices === 'split' ? choicesId : undefined}
            onclick={() => toggleChoices('split')}
          >
            <span class="cc-pill">
              <span class="cc-pill-text">{splitLabel}</span>
              <Icon name="chevron-down" size={13} strokeWidth={2} />
            </span>
          </button>
        </div>
      </div>

      <div class="cc-submit">
        <GlassButton type="submit" data-demo="qa-submit" disabled={!canSubmit}>
          {submitting ? 'Adding...' : 'Add expense'}
        </GlassButton>
        {@render receipt?.()}
      </div>
    </div>

    {#if choices}
      <div id={choicesId} class="cc-choices" inert={submitting}>
        {#if choices === 'payer'}
          <PayerList options={payerOptions} value={payerId} onSelect={choosePayer} />
        {:else}
          <SplitPanel {editor} onSelectType={chooseSplitType} {onSelectItemized} />
        {/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .cc-shares {
    flex: none;
  }

  .cc {
    display: flex;
    flex-direction: column;
    flex: 0 1 auto;
    min-height: 0;
  }

  .cc-form,
  .cc-fields {
    display: flex;
    flex-direction: column;
    gap: 8px;
    flex: none;
  }

  .cc-form {
    padding: 0 16px;
    background: var(--bg-canvas);
  }

  .cc-fields {
    container: cc-fields / inline-size;
  }

  /* The extra row still has to fit above the keyboard */
  .tight .cc-form,
  .tight .cc-fields {
    gap: 6px;
  }

  .cc-title,
  .cc-amount {
    width: 100%;
    border: 1px solid var(--border-strong);
    border-radius: 11px;
    background: var(--bg-canvas);
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .cc-title {
    height: 46px;
    padding: 0 13px;
    outline: none;
    font-size: 16px;
    text-overflow: ellipsis;
  }

  .cc-title::placeholder,
  .cc-amount-input::placeholder {
    color: var(--ink-muted);
  }

  .cc-title:focus,
  .cc-amount:has(input:focus) {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .cc-amount {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 54px;
    padding: 0 13px 0 6px;
  }

  .cc-amount.has-error {
    border-color: var(--neg-ink);
  }

  .cc-amount :global(.ps-trigger.compact.cc-currency) {
    flex: none;
    justify-content: center;
    min-width: 44px;
    height: 44px;
    padding: 0 10px;
    gap: 4px;
    border-radius: 8px;
  }

  .cc-amount :global(.cc-currency .ps-label) {
    display: none;
  }

  .cc-amount :global(.cc-currency .ps-trigger-badge) {
    font-family: var(--font-sans);
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .cc-amount-stack {
    display: flex;
    flex-direction: column;
    justify-content: center;
    flex: 1;
    min-width: 0;
    height: 100%;
  }

  .cc-amount-input {
    width: 100%;
    border: none;
    outline: none;
    background: transparent;
    --touch-input-size: 25px;
    font-size: 25px;
    font-weight: 600;
    line-height: 34px;
  }

  .cc-amount.has-error .cc-amount-input {
    color: var(--neg-ink);
  }

  .cc-amount-error {
    font-size: 12px;
    font-weight: 500;
    line-height: 15px;
    color: var(--neg-ink);
  }

  .cc-sentence {
    display: flex;
    align-items: center;
    gap: 7px;
    height: 44px;
    font-size: 14.5px;
    color: var(--ink-secondary);
  }

  .cc-word {
    flex: none;
  }

  /* 44px to hit, 38px to look at */
  .cc-chip {
    display: flex;
    align-items: center;
    height: 44px;
  }

  /* A long name gives way before the split does */
  .cc-chip-payer {
    flex: 0 1 auto;
    min-width: 76px;
  }

  .cc-chip-split {
    flex: none;
    max-width: calc(100% - 180px);
  }

  .cc-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    max-width: 100%;
    min-width: 44px;
    height: 38px;
    padding: 0 12px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-full);
    font-weight: 600;
    color: var(--ink-primary);
  }

  .cc-pill-text {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .cc-pill :global(svg) {
    flex: none;
  }

  /* 320px phones, including the landing page's demo phone: tighten so "Joe split Equally, 5 of 6" fits whole */
  @container cc-fields (max-width: 330px) {
    .cc-sentence {
      gap: 5px;
      font-size: 13px;
    }

    .cc-pill {
      gap: 3px;
      padding: 0 9px;
    }

    .cc-chip-payer {
      min-width: 44px;
    }

    .cc-chip-split {
      flex: 0 1 auto;
      max-width: none;
    }
  }

  .cc-chip:focus-visible {
    outline: none;
  }

  .cc-chip:focus-visible .cc-pill {
    outline: 2px solid var(--focus-ring);
    outline-offset: 1px;
  }

  .cc-chip.invalid .cc-pill {
    border-color: var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .cc-chip.open .cc-pill {
    border-color: var(--action-primary);
    background: var(--action-primary);
    color: var(--ink-inverse);
  }

  .cc-submit {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 48px;
  }

  .cc-submit :global(.glass-button) {
    flex: 1;
    min-width: 0;
    height: 100%;
    font-size: 16px;
  }

  .cc-choices {
    flex: 0 1 auto;
    min-height: 96px;
    margin-top: 10px;
    padding: 8px 16px 0;
    border-top: 1px solid var(--border-hairline);
    overflow-y: auto;
    overscroll-behavior: contain;
  }
</style>
