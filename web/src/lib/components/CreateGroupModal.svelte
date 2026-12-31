<script lang="ts">
  import { tick, untrack } from 'svelte';
  import EmojiPickerPopover from './EmojiPickerPopover.svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { CURRENCY_OPTIONS, getCurrencyInfo } from '../currency';
  import { inferGroupEmoji } from '../groupEmoji';
  import { appState, extractErrorMessage } from '../stores/app.svelte';
  import type { DefaultSplitType, Group } from '../types';
  import { focusInView } from '../focusInView';

  interface Props {
    open: boolean;
    /** Expense typed on the landing page, waiting for a group to go in */
    pendingExpense?: string;
    onClose: () => void;
    onCreated?: (group: Group) => void;
  }

  let { open, pendingExpense = '', onClose, onCreated }: Props = $props();

  const COMMON_CURRENCIES = ['USD', 'CAD', 'EUR', 'GBP', 'JPY', 'CHF', 'KRW', 'VND'];
  const SPLIT_MODES: Array<{ value: DefaultSplitType; label: string }> = [
    { value: 'equal', label: 'Equal' },
    { value: 'exact', label: 'Exact' },
    { value: 'percentage', label: 'Percentage' },
  ];

  let name = $state('');
  let nameInputEl = $state<HTMLInputElement | null>(null);
  let customEmoji = $state('');
  let emojiPickerOpen = $state(false);
  let emojiTriggerEl = $state<HTMLButtonElement | null>(null);
  // New groups start in the creator's home currency, which also leads the quick-pick tags.
  let userCurrency = $derived(appState.user?.default_currency || 'USD');
  let quickCurrencies = $derived([
    userCurrency,
    ...COMMON_CURRENCIES.filter((code) => code !== userCurrency),
  ]);
  let defaultCurrency = $state('USD');
  let availableCurrencies = $state<string[]>(['USD']);
  let extraCurrencyCodes = $state<string[]>([]);
  let defaultSplitType = $state<DefaultSplitType>('equal');
  let simplifyDebts = $state(true);
  let advancedOpen = $state(false);
  let friendInput = $state('');
  let friendInputEl = $state<HTMLInputElement | null>(null);
  let friends = $state<string[]>([]);
  let splitGroupEl = $state<HTMLDivElement | null>(null);
  let submitting = $state(false);
  let errorMessage = $state('');

  const allCurrencyOptions = CURRENCY_OPTIONS;

  let displayedCurrencyTags = $derived.by(() => {
    const extras = [defaultCurrency, ...extraCurrencyCodes].filter(
      (code) => !quickCurrencies.includes(code),
    );
    const codes = [...quickCurrencies, ...Array.from(new Set(extras))];
    return codes.map((code) => {
      const info = getCurrencyInfo(code);
      const sym = info.symbol.trim();
      return {
        code,
        symbol: sym && sym.toUpperCase() !== code.toUpperCase() ? sym : '',
        selected: availableCurrencies.includes(code),
        pinned: code === defaultCurrency,
        name: info.name,
      };
    });
  });

  let autoEmoji = $derived(inferGroupEmoji(name.trim() || 'New group'));
  let displayedEmoji = $derived(customEmoji || autoEmoji);

  let remainingCurrencyOptions = $derived<PopoverSelectOption[]>(
    allCurrencyOptions.filter((opt) => !availableCurrencies.includes(opt.value)),
  );

  let advancedSummary = $derived.by(() => {
    const parts: string[] = [];
    if (availableCurrencies.length > 1) {
      parts.push(`${availableCurrencies.length} currencies`);
    }
    if (defaultSplitType !== 'equal') {
      const mode = SPLIT_MODES.find((m) => m.value === defaultSplitType);
      parts.push(`${mode ? mode.label : defaultSplitType} split`);
    }
    if (!simplifyDebts) {
      parts.push('Simplify off');
    }
    return parts.join(' · ');
  });

  // Everything the form would send, to tell a part-filled form from an untouched one.
  let formContents = $derived(
    JSON.stringify([
      name.trim(),
      customEmoji,
      defaultCurrency,
      [...availableCurrencies].sort(),
      defaultSplitType,
      simplifyDebts,
      friendInput.trim(),
      friends,
    ]),
  );
  let openedWith = $state('');

  function resetForm(): void {
    name = '';
    customEmoji = '';
    emojiPickerOpen = false;
    defaultCurrency = userCurrency;
    availableCurrencies = [userCurrency];
    extraCurrencyCodes = [];
    defaultSplitType = 'equal';
    simplifyDebts = true;
    advancedOpen = false;
    friendInput = '';
    friends = [];
    errorMessage = '';
  }

  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      resetForm();
      openedWith = untrack(() => formContents);
    } else if (!open && wasOpen) {
      emojiPickerOpen = false;
    }
    wasOpen = open;
  });

  function handleDefaultCurrencySelect(code: string): void {
    const prevDefault = defaultCurrency;
    defaultCurrency = code;
    if (availableCurrencies.length === 1 && availableCurrencies[0] === prevDefault) {
      availableCurrencies = [code];
    } else if (!availableCurrencies.includes(code)) {
      availableCurrencies = [code, ...availableCurrencies];
    } else {
      // Keep default currency first for clarity.
      availableCurrencies = [code, ...availableCurrencies.filter((c) => c !== code)];
    }

    if (!quickCurrencies.includes(code) && !extraCurrencyCodes.includes(code)) {
      extraCurrencyCodes = [...extraCurrencyCodes, code];
    }
  }

  function toggleCurrency(code: string): void {
    if (code === defaultCurrency || submitting) return;
    if (availableCurrencies.includes(code)) {
      availableCurrencies = availableCurrencies.filter((c) => c !== code);
    } else {
      availableCurrencies = [...availableCurrencies, code];
    }
  }

  function addCurrencyFromSelect(code: string): void {
    if (!quickCurrencies.includes(code) && !extraCurrencyCodes.includes(code)) {
      extraCurrencyCodes = [...extraCurrencyCodes, code];
    }
    if (!availableCurrencies.includes(code)) {
      availableCurrencies = [...availableCurrencies, code];
    }
  }

  function handleSplitKeydown(e: KeyboardEvent): void {
    if (submitting) return;
    const step =
      e.key === 'ArrowRight' || e.key === 'ArrowDown'
        ? 1
        : e.key === 'ArrowLeft' || e.key === 'ArrowUp'
          ? -1
          : 0;
    if (!step) return;

    e.preventDefault();
    const idx = SPLIT_MODES.findIndex((m) => m.value === defaultSplitType);
    const nextIdx = (idx + step + SPLIT_MODES.length) % SPLIT_MODES.length;
    defaultSplitType = SPLIT_MODES[nextIdx].value;

    void tick().then(() => {
      splitGroupEl
        ?.querySelector<HTMLButtonElement>('[aria-checked="true"]')
        ?.focus({ preventScroll: true });
    });
  }

  function mergeUniqueFriends(existing: string[], incoming: string[]): string[] {
    const existingLower = new Set(existing.map((f) => f.toLowerCase()));
    const next = [...existing];
    for (const raw of incoming) {
      const part = raw.trim().slice(0, 60);
      if (!part) continue;
      const lower = part.toLowerCase();
      if (!existingLower.has(lower)) {
        existingLower.add(lower);
        next.push(part);
      }
    }
    return next;
  }

  function commitFriendText(raw: string, refocus = false): void {
    const parts = raw.split(/[,\r\n]+/);
    friends = mergeUniqueFriends(friends, parts);
    friendInput = '';
    if (refocus) {
      void tick().then(() => focusInView(friendInputEl));
    }
  }

  function handleFriendInput(e: Event & { currentTarget: HTMLInputElement }): void {
    if (submitting) return;
    const val = e.currentTarget.value;
    if (/[,\r\n]/.test(val)) {
      const parts = val.split(/[,\r\n]/);
      const trailing = parts.pop() ?? '';
      friends = mergeUniqueFriends(friends, parts);
      friendInput = trailing.trimStart();
    }
  }

  function handleFriendPaste(e: ClipboardEvent): void {
    if (submitting) {
      e.preventDefault();
      return;
    }
    const pasted = e.clipboardData?.getData('text') ?? '';
    if (!/[,\r\n]/.test(pasted)) return;

    e.preventDefault();
    const input = friendInputEl;
    const start = input?.selectionStart ?? friendInput.length;
    const end = input?.selectionEnd ?? friendInput.length;
    const combined = friendInput.slice(0, start) + pasted + friendInput.slice(end);
    friends = mergeUniqueFriends(friends, combined.split(/[,\r\n]+/));
    friendInput = '';
    focusInView(friendInputEl);
  }

  function handleFriendKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (submitting) {
      if (e.key === 'Enter') e.preventDefault();
      return;
    }
    if (e.key === ',') {
      e.preventDefault();
      commitFriendText(friendInput, true);
    } else if (e.key === 'Enter') {
      if (friendInput.trim() || e.shiftKey) {
        e.preventDefault();
        commitFriendText(friendInput, true);
      }
    } else if (e.key === 'Backspace' && !friendInput && friends.length > 0) {
      e.preventDefault();
      friends = friends.slice(0, -1);
    }
  }

  function removeFriend(index: number): void {
    if (submitting) return;
    friends = friends.filter((_, i) => i !== index);
    focusInView(friendInputEl);
  }

  async function handleSubmit(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (submitting) return;

    errorMessage = '';
    const trimmedName = name.trim();
    if (!trimmedName) {
      errorMessage = 'Please enter a group name.';
      focusInView(nameInputEl);
      return;
    }

    if (friendInput.trim()) {
      commitFriendText(friendInput);
    }

    const currencies = Array.from(new Set([defaultCurrency, ...availableCurrencies]));

    submitting = true;
    try {
      const created = await appState.createGroup({
        name: trimmedName,
        ...(customEmoji ? { emoji: customEmoji } : {}),
        default_currency: defaultCurrency,
        available_currencies: currencies,
        default_split_type: defaultSplitType,
        simplify_debts: simplifyDebts,
        ...(friends.length > 0 ? { initial_members: friends } : {}),
      });
      onCreated?.(created);
      onClose();
    } catch (err) {
      errorMessage = extractErrorMessage(err, 'Could not create group.');
    } finally {
      submitting = false;
    }
  }
</script>

<Modal
  {open}
  {onClose}
  title="Create group"
  subtitle={pendingExpense
    ? `Who’s splitting “${pendingExpense}”? Name the group and add your friends.`
    : 'Name your group, pick a currency, and add friends.'}
  size="md"
  mobile="sheet"
  dirty={formContents !== openedWith}
  busy={submitting}
>
  <form id="create-group-form" class="cg-form" onsubmit={handleSubmit} novalidate>
    {#if errorMessage}
      <div class="form-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>{errorMessage}</span>
      </div>
    {/if}

    <!-- Group Name + Default Currency paired row -->
    <div class="cg-pair">
      <div class="field">
        <label class="field-label" for="cg-name">Group name</label>
        <div class="cg-name-row">
          <button
            bind:this={emojiTriggerEl}
            type="button"
            class="cg-emoji-btn {emojiPickerOpen ? 'open' : ''}"
            title={customEmoji ? 'Change group emoji' : 'Auto emoji — click to customize'}
            aria-label="Choose group emoji"
            aria-haspopup="dialog"
            aria-expanded={emojiPickerOpen}
            disabled={submitting}
            onclick={() => (emojiPickerOpen = !emojiPickerOpen)}
          >
            <span class="cg-emoji-glyph" aria-hidden="true">{displayedEmoji}</span>
          </button>
          <input
            bind:this={nameInputEl}
            id="cg-name"
            data-autofocus
            class="input cg-input"
            type="text"
            bind:value={name}
            placeholder="e.g. Vietnam Trip"
            maxlength={80}
            autocomplete="off"
            required
            disabled={submitting}
            oninput={() => {
              if (errorMessage) errorMessage = '';
            }}
          />
        </div>
      </div>

      <div class="field">
        <span class="field-label">Default currency</span>
        <PopoverSelect
          options={allCurrencyOptions}
          value={defaultCurrency}
          onSelect={handleDefaultCurrencySelect}
          searchable
          align="right"
          title={getCurrencyInfo(defaultCurrency).name}
          ariaLabel="Default currency: {getCurrencyInfo(defaultCurrency).name}"
          disabled={submitting}
          minWidth={232}
          class="cg-currency-select"
        />
      </div>
    </div>

    <!-- Add Friends Now (Placeholder Seats) -->
    <div class="field">
      <label class="field-label" for="cg-friends">
        Add friends now <span class="field-opt">(optional)</span>
      </label>
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        class="friend-chip-box {submitting ? 'busy' : ''}"
        onclick={(e) => {
          if (!(e.target as HTMLElement | null)?.closest('button')) {
            focusInView(friendInputEl);
          }
        }}
      >
        <div class="friend-chips">
          {#each friends as friend, idx (friend)}
            <span class="friend-chip">
              <span>{friend}</span>
              <button
                type="button"
                class="friend-chip-remove"
                aria-label="Remove {friend}"
                disabled={submitting}
                onmousedown={(e) => e.preventDefault()}
                onclick={(e) => {
                  e.stopPropagation();
                  removeFriend(idx);
                }}
              >
                <Icon name="x" size={11} />
              </button>
            </span>
          {/each}
          <input
            bind:this={friendInputEl}
            id="cg-friends"
            class="friend-inline-input"
            type="text"
            bind:value={friendInput}
            placeholder={friends.length === 0 ? 'e.g. Rob, Eric' : 'Add another...'}
            maxlength={120}
            autocomplete="off"
            readonly={submitting}
            oninput={handleFriendInput}
            onpaste={handleFriendPaste}
            onkeydown={handleFriendKeydown}
          />
        </div>
        <button
          type="button"
          class="btn friend-box-action"
          disabled={submitting || !friendInput.trim()}
          onclick={() => commitFriendText(friendInput, true)}
        >
          <Icon name="plus" size={12} />
          <span>Add</span>
        </button>
      </div>

      <p class="field-help">
        Comma, Enter, or paste a list. They claim their seat from your invite link.
      </p>
    </div>

    <!-- Advanced Settings: Hairline-Ruled Linear Settings Rows -->
    <div class="adv">
      <button
        type="button"
        class="adv-trigger"
        aria-expanded={advancedOpen}
        aria-controls="cg-advanced-panel"
        disabled={submitting}
        onclick={() => (advancedOpen = !advancedOpen)}
      >
        <span class="adv-title">
          <span>Advanced settings</span>
          <span class="adv-chevron" aria-hidden="true">
            <Icon name="chevron-right" size={13} strokeWidth={2} />
          </span>
        </span>
        {#if advancedSummary}
          <span class="adv-summary" title={advancedSummary}>
            <span class="adv-dot" aria-hidden="true"></span>
            <span class="adv-summary-text">{advancedSummary}</span>
          </span>
        {/if}
      </button>

      <div
        id="cg-advanced-panel"
        class="adv-wrap {advancedOpen ? 'open' : ''}"
        inert={!advancedOpen}
      >
        <div class="adv-clip">
          <!-- Row 1: Available Currencies -->
          <div class="adv-row tall">
            <div class="adv-row-head">
              <div class="adv-row-copy">
                <span class="field-label">Available currencies</span>
                <span class="field-help">Currencies this group can settle in.</span>
              </div>
              <div class="adv-row-actions">
                <span class="adv-row-meta mono-num">{availableCurrencies.length} selected</span>
                {#if remainingCurrencyOptions.length > 0}
                  <PopoverSelect
                    options={remainingCurrencyOptions}
                    value=""
                    onSelect={addCurrencyFromSelect}
                    placeholder="+ Add"
                    searchable
                    compact
                    align="right"
                    ariaLabel="Add another currency"
                    disabled={submitting}
                    minWidth={220}
                    class="cg-add-currency-select"
                  />
                {/if}
              </div>
            </div>

            <div class="cur-tags" role="group" aria-label="Available currencies">
              {#each displayedCurrencyTags as tag (tag.code)}
                <button
                  type="button"
                  class="cur-tag {tag.pinned ? 'pinned' : ''}"
                  aria-pressed={tag.selected}
                  disabled={tag.pinned || submitting}
                  title={tag.pinned ? 'Default currency is always included' : tag.name}
                  onclick={() => toggleCurrency(tag.code)}
                >
                  <span class="mono-num">{tag.code}</span>
                  {#if tag.pinned}
                    <small class="pin-tag">default</small>
                  {:else if tag.symbol}
                    <span class="cur-sym" aria-hidden="true">{tag.symbol}</span>
                  {/if}
                </button>
              {/each}
            </div>
          </div>

          <!-- Row 2: Default Split Mode -->
          <div class="adv-row split">
            <div class="adv-row-copy">
              <span class="field-label">Default split mode</span>
              <span class="field-help">Preselected on new expenses.</span>
            </div>
            <div
              bind:this={splitGroupEl}
              class="seg"
              role="radiogroup"
              aria-label="Default split mode"
            >
              {#each SPLIT_MODES as option (option.value)}
                <button
                  type="button"
                  role="radio"
                  aria-checked={defaultSplitType === option.value}
                  tabindex={defaultSplitType === option.value ? 0 : -1}
                  class="seg-btn"
                  disabled={submitting}
                  onclick={() => (defaultSplitType = option.value)}
                  onkeydown={handleSplitKeydown}
                >
                  {option.label}
                </button>
              {/each}
            </div>
          </div>

          <!-- Row 3: Simplify Debts -->
          <div class="adv-row">
            <div class="adv-row-copy">
              <span class="field-label">Simplify debts</span>
              <span class="field-help">Minimize the number of transfers across members.</span>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={simplifyDebts}
              aria-label="Simplify debts"
              class="switch"
              disabled={submitting}
              onclick={() => (simplifyDebts = !simplifyDebts)}
            ></button>
          </div>
        </div>
      </div>
    </div>
  </form>

  {#snippet footer({ close })}
    <button type="button" class="btn" onclick={close} disabled={submitting}>
      Cancel
    </button>
    <button type="submit" form="create-group-form" class="btn btn-primary" disabled={submitting}>
      {submitting ? 'Creating...' : 'Create group'}
    </button>
  {/snippet}
</Modal>

<EmojiPickerPopover
  open={open && emojiPickerOpen}
  anchorEl={emojiTriggerEl}
  selectedEmoji={customEmoji}
  {autoEmoji}
  onSelect={(e) => {
    customEmoji = e;
    emojiPickerOpen = false;
  }}
  onClose={(returnFocus) => {
    emojiPickerOpen = false;
    if (returnFocus) {
      emojiTriggerEl?.focus({ preventScroll: true });
    }
  }}
  align="left"
/>

<style>
  .cg-form {
    --cg-control-h: 34px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .form-error {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
  }

  .cg-pair {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 132px;
    gap: 10px;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }

  .field-label {
    font-size: 12px;
    font-weight: 500;
    line-height: 17px;
    color: var(--ink-primary);
  }

  .field-opt {
    font-weight: 400;
    color: var(--ink-muted);
  }

  .field-help {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.45;
  }

  .cg-name-row {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }

  .cg-name-row .cg-input {
    flex: 1;
    min-width: 0;
  }

  .cg-emoji-btn {
    width: var(--cg-control-h);
    height: var(--cg-control-h);
    margin-left: -4px;
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--radius-sm);
    border: none;
    background: transparent;
    transition:
      background var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .cg-emoji-btn:hover:not(:disabled),
  .cg-emoji-btn.open {
    background: var(--bg-hover);
  }

  .cg-emoji-btn:focus-visible {
    outline: none;
    background: var(--bg-hover);
    box-shadow:
      inset 0 0 0 1px var(--focus-ring),
      0 0 0 3px var(--focus-ring-soft);
  }

  .cg-emoji-glyph {
    font-size: 18px;
    line-height: 1;
    user-select: none;
  }

  .cg-input {
    height: var(--cg-control-h);
    padding: 0 10px;
  }

  .cg-form :global(.cg-currency-select) {
    width: 100%;
    height: var(--cg-control-h);
    padding: 0 9px 0 10px;
  }

  /* Chip box with inline Add action */
  .friend-chip-box {
    display: flex;
    align-items: flex-end;
    gap: 6px;
    min-height: var(--cg-control-h);
    padding: 3px 3px 3px 9px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    cursor: text;
    transition:
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .friend-chip-box:hover:not(:focus-within) {
    border-color: var(--border-strong);
  }

  .friend-chip-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .friend-chip-box.busy {
    background: var(--bg-sidebar);
  }

  .friend-chips {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
    min-height: 26px;
  }

  .friend-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    max-width: 100%;
    padding: 0 3px 0 8px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1;
  }

  .friend-chip > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .friend-chip-remove {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .friend-chip-remove:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .friend-inline-input {
    flex: 1 1 110px;
    min-width: 84px;
    height: 24px;
    border: none;
    outline: none;
    background: transparent;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .friend-inline-input::placeholder {
    color: var(--ink-muted);
  }

  .friend-box-action {
    height: 26px;
    padding: 0 9px;
    font-size: 12px;
    border-radius: var(--radius-xs);
    flex-shrink: 0;
  }

  .friend-box-action:disabled {
    background: transparent;
    border-color: transparent;
    color: var(--ink-muted);
    opacity: 0.7;
    cursor: default;
  }

  /* Advanced settings: hairline-ruled Linear Settings Rows (zero nested cards) */
  .adv {
    border-top: 1px solid var(--border-subtle);
    margin-bottom: -6px;
  }

  .adv-trigger {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    width: 100%;
    height: 42px;
    border-radius: var(--radius-xs);
    color: var(--ink-secondary);
    transition: color var(--dur-fast) ease;
  }

  .adv-trigger:hover:not(:disabled),
  .adv-trigger[aria-expanded='true'] {
    color: var(--ink-primary);
  }

  .adv-trigger:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 1px;
  }

  .adv-title {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    font-weight: 500;
    flex-shrink: 0;
  }

  .adv-chevron {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--ink-muted);
    transition:
      transform var(--dur-normal) var(--ease-out),
      color var(--dur-fast) ease;
  }

  .adv-trigger:hover:not(:disabled) .adv-chevron,
  .adv-trigger[aria-expanded='true'] .adv-chevron {
    color: var(--ink-secondary);
  }

  .adv-trigger[aria-expanded='true'] .adv-chevron {
    transform: rotate(90deg);
  }

  .adv-summary {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .adv-dot {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: var(--focus-ring);
    flex-shrink: 0;
  }

  .adv-summary-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .adv-wrap {
    display: grid;
    grid-template-rows: 0fr;
    opacity: 0;
    visibility: hidden;
    transition:
      grid-template-rows 220ms var(--ease-out),
      opacity var(--dur-normal) ease,
      visibility 0s 220ms;
  }

  .adv-wrap.open {
    grid-template-rows: 1fr;
    opacity: 1;
    visibility: visible;
    transition:
      grid-template-rows 220ms var(--ease-out),
      opacity var(--dur-normal) ease,
      visibility 0s;
  }

  /* Side padding prevents flush-right focus rings from clipping inside overflow:hidden */
  .adv-clip {
    overflow: hidden;
    min-height: 0;
    margin: 0 -4px;
    padding: 0 4px;
  }

  .adv-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    min-height: 60px;
    padding: 11px 0;
    border-top: 1px solid var(--border-subtle);
  }

  .adv-row.tall {
    flex-direction: column;
    align-items: stretch;
    gap: 9px;
  }

  .adv-row-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 12px;
  }

  .adv-row-copy {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  .adv-row-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  .adv-row-meta {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 17px;
    white-space: nowrap;
  }

  /* Tidy 2-row 4-column currency grid */
  .cur-tags {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 6px;
  }

  .cur-tag {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 4px;
    height: 28px;
    min-width: 0;
    padding: 0 7px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    white-space: nowrap;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .cur-sym {
    font-size: 10.5px;
    font-weight: 400;
    color: var(--ink-muted);
    letter-spacing: -0.01em;
  }

  .cur-tag[aria-pressed='true'] .cur-sym {
    color: var(--focus-ring);
    opacity: 0.78;
  }

  .cur-tag:hover:not(:disabled) {
    color: var(--ink-primary);
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }

  .cur-tag[aria-pressed='true'] {
    background: var(--bg-selected);
    border-color: var(--border-selected);
    color: var(--focus-ring);
  }

  .cur-tag[aria-pressed='true']:hover:not(:disabled) {
    border-color: #93c5fd;
    background: var(--border-selected);
  }

  .cur-tag.pinned,
  .cur-tag.pinned[aria-pressed='true'] {
    background: var(--bg-subtle);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
    opacity: 1;
    cursor: default;
  }

  .pin-tag {
    font-family: var(--font-sans);
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: 0;
  }

  .cg-form :global(.cg-add-currency-select) {
    height: 24px;
    padding: 0 6px 0 8px;
    background: transparent;
    border-color: var(--border-hairline);
    color: var(--ink-secondary);
  }

  .cg-form :global(.cg-add-currency-select .ps-placeholder) {
    color: inherit;
    font-weight: 500;
  }

  .cg-form :global(.cg-add-currency-select:hover:not(:disabled)),
  .cg-form :global(.cg-add-currency-select.open) {
    background: var(--bg-hover);
    border-color: transparent;
    color: var(--ink-primary);
  }

  .cg-form :global(.cg-add-currency-select.open) {
    background: var(--bg-canvas);
    border-color: var(--focus-ring);
  }

  /* Compact segmented control */
  .seg {
    display: inline-flex;
    gap: 2px;
    padding: 2px;
    background: var(--bg-subtle);
    border-radius: var(--radius-sm);
    flex-shrink: 0;
  }

  .seg-btn {
    height: 26px;
    padding: 0 10px;
    border-radius: var(--radius-xs);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .seg-btn:hover:not(:disabled) {
    color: var(--ink-primary);
  }

  .seg-btn[aria-checked='true'] {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow:
      var(--shadow-xs),
      0 0 0 1px rgba(15, 23, 42, 0.04);
  }

  /* Crisp switch */
  .switch {
    position: relative;
    width: 36px;
    height: 20px;
    border-radius: var(--radius-full);
    background: var(--border-strong);
    flex-shrink: 0;
    transition: background var(--dur-fast) ease;
  }

  .switch::after {
    content: '';
    position: absolute;
    top: 2px;
    left: 2px;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    background: var(--bg-canvas);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.16);
    transition: transform var(--dur-fast) var(--ease-out);
  }

  .switch[aria-checked='true'] {
    background: var(--action-primary);
  }

  .switch[aria-checked='true']::after {
    transform: translateX(16px);
  }

  @media (max-width: 767px) {
    .cg-form {
      --cg-control-h: 44px;
    }

    .cg-pair {
      grid-template-columns: 1fr;
    }

    .cg-input,
    .friend-inline-input {
      font-size: 16px;
    }

    .friend-chip-box {
      min-height: 48px;
      padding: 1px 4px 1px 10px;
    }

    .friend-chips {
      row-gap: 0;
    }

    .friend-chip {
      height: 34px;
      margin: 5px 0;
      padding-right: 0;
      gap: 0;
    }

    .friend-chip-remove {
      width: 44px;
      height: 44px;
    }

    .friend-inline-input {
      height: 44px;
    }

    .friend-box-action {
      height: 36px;
      margin-bottom: 4px;
      padding: 0 12px;
    }

    .adv-trigger {
      min-height: 44px;
    }

    .adv-row.split {
      flex-direction: column;
      align-items: stretch;
      gap: 9px;
    }

    .seg {
      width: 100%;
    }

    .seg-btn {
      flex: 1;
      height: 44px;
    }

    .cur-tags {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 6px;
    }

    .cur-tag {
      min-height: 44px;
      height: auto;
      min-width: 0;
      padding: 0 8px;
    }

    .cg-form :global(.cg-add-currency-select) {
      height: 36px;
      padding: 0 10px;
      border-color: var(--border-hairline);
    }

    /* Expand switch hit area to 44px without inflating visual track */
    .switch::before {
      content: '';
      position: absolute;
      inset: -12px -4px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .adv-wrap,
    .adv-chevron,
    .switch,
    .switch::after,
    .cur-tag,
    .seg-btn,
    .friend-chip-box {
      transition: none;
    }
  }
</style>
