<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { CURRENCY_LIST, getCurrencyInfo } from '../currency';
  import { appState, extractErrorMessage } from '../stores/app.svelte';
  import type { Group, SplitType } from '../types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onCreated?: (group: Group) => void;
  }

  let { open, onClose, onCreated }: Props = $props();

  const QUICK_CURRENCIES = ['USD', 'CAD', 'VND', 'EUR', 'GBP', 'JPY'];
  const SPLIT_MODES: Array<{ value: SplitType; label: string }> = [
    { value: 'equal', label: 'Equal' },
    { value: 'exact', label: 'Exact' },
    { value: 'percentage', label: 'Percentage' },
  ];

  let name = $state('');
  let defaultCurrency = $state('USD');
  let availableCurrencies = $state<string[]>(['USD']);
  let defaultSplitType = $state<SplitType>('equal');
  let simplifyDebts = $state(true);
  let friendInput = $state('');
  let friendInputEl = $state<HTMLInputElement | null>(null);
  let friends = $state<string[]>([]);
  let submitting = $state(false);
  let errorMessage = $state('');

  const allCurrencyOptions: PopoverSelectOption[] = CURRENCY_LIST.map((c) => ({
    value: c.code,
    label: c.code,
    sublabel: c.name,
    badge: c.symbol.trim(),
  }));

  let quickUnselectedCurrencies = $derived(
    QUICK_CURRENCIES.filter((code) => !availableCurrencies.includes(code)),
  );

  let remainingCurrencyOptions = $derived<PopoverSelectOption[]>(
    allCurrencyOptions.filter((opt) => !availableCurrencies.includes(opt.value)),
  );

  function resetForm(): void {
    name = '';
    defaultCurrency = 'USD';
    availableCurrencies = ['USD'];
    defaultSplitType = 'equal';
    simplifyDebts = true;
    friendInput = '';
    friends = [];
    errorMessage = '';
  }

  $effect(() => {
    if (open) {
      resetForm();
    }
  });

  function handleDefaultCurrencySelect(code: string): void {
    defaultCurrency = code;
    if (!availableCurrencies.includes(code)) {
      availableCurrencies = [code, ...availableCurrencies];
    } else {
      // Keep default currency first for clarity.
      availableCurrencies = [code, ...availableCurrencies.filter((c) => c !== code)];
    }
  }

  function toggleCurrency(code: string): void {
    if (code === defaultCurrency) return;
    if (availableCurrencies.includes(code)) {
      availableCurrencies = availableCurrencies.filter((c) => c !== code);
    } else {
      availableCurrencies = [...availableCurrencies, code];
    }
  }

  function addCurrencyFromSelect(code: string): void {
    if (!availableCurrencies.includes(code)) {
      availableCurrencies = [...availableCurrencies, code];
    }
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
      void tick().then(() => friendInputEl?.focus());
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
    friendInputEl?.focus();
  }

  function handleFriendKeydown(e: KeyboardEvent): void {
    if (submitting) {
      if (e.key === 'Enter') e.preventDefault();
      return;
    }
    if (e.key === 'Enter' || e.key === ',') {
      e.preventDefault();
      commitFriendText(friendInput, true);
    } else if (e.key === 'Backspace' && !friendInput && friends.length > 0) {
      e.preventDefault();
      friends = friends.slice(0, -1);
    }
  }

  function removeFriend(index: number): void {
    if (submitting) return;
    friends = friends.filter((_, i) => i !== index);
    friendInputEl?.focus();
  }

  async function handleSubmit(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (submitting) return;

    errorMessage = '';
    const trimmedName = name.trim();
    if (!trimmedName) {
      errorMessage = 'Please enter a group name.';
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
  subtitle="Set default currency, split mode, and optional friends."
  size="md"
>
  <form id="create-group-form" class="cg-form" onsubmit={handleSubmit} novalidate>
    {#if errorMessage}
      <div class="form-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>{errorMessage}</span>
      </div>
    {/if}

    <!-- Group Name -->
    <div class="field">
      <label class="field-label" for="cg-name">Group name</label>
      <input
        id="cg-name"
        data-autofocus
        class="input"
        type="text"
        bind:value={name}
        placeholder="e.g. Vietnam Trip"
        maxlength={80}
        required
        disabled={submitting}
      />
    </div>

    <!-- Default Currency -->
    <div class="field">
      <span class="field-label">Default currency</span>
      <div class="currency-row">
        <PopoverSelect
          options={allCurrencyOptions}
          value={defaultCurrency}
          onSelect={handleDefaultCurrencySelect}
          searchable
          ariaLabel="Default currency"
          disabled={submitting}
          minWidth={230}
          class="cg-currency-select"
        />
        <span class="currency-hint text-muted">
          {getCurrencyInfo(defaultCurrency).name}
        </span>
      </div>
    </div>

    <!-- Available Currencies -->
    <div class="field">
      <div class="field-header">
        <span class="field-label">Available currencies</span>
        <span class="field-meta mono-num">{availableCurrencies.length} selected</span>
      </div>

      <div class="chip-grid" role="group" aria-label="Selected currencies">
        {#each availableCurrencies as code (code)}
          <button
            type="button"
            class="cur-chip active {code === defaultCurrency ? 'pinned' : ''}"
            disabled={code === defaultCurrency || submitting}
            title={code === defaultCurrency ? 'Default currency is always included' : `Remove ${code}`}
            onclick={() => toggleCurrency(code)}
          >
            <span class="mono-num">{code}</span>
            {#if code === defaultCurrency}
              <span class="pin-tag">Default</span>
            {:else}
              <Icon name="x" size={11} />
            {/if}
          </button>
        {/each}
      </div>

      <div class="quick-cur-row">
        {#each quickUnselectedCurrencies as code (code)}
          <button
            type="button"
            class="cur-chip suggestion"
            disabled={submitting}
            onclick={() => toggleCurrency(code)}
          >
            <Icon name="plus" size={10} />
            <span class="mono-num">{code}</span>
          </button>
        {/each}

        {#if remainingCurrencyOptions.length > 0}
          <PopoverSelect
            options={remainingCurrencyOptions}
            value=""
            onSelect={addCurrencyFromSelect}
            placeholder="+ Other"
            searchable
            compact
            ariaLabel="Add another currency"
            disabled={submitting}
            minWidth={210}
          />
        {/if}
      </div>
    </div>

    <!-- Default Split Mode -->
    <div class="field">
      <span class="field-label">Default split mode</span>
      <div class="segmented" role="radiogroup" aria-label="Default split mode">
        {#each SPLIT_MODES as option (option.value)}
          <button
            type="button"
            role="radio"
            aria-checked={defaultSplitType === option.value}
            class="seg-btn {defaultSplitType === option.value ? 'active' : ''}"
            disabled={submitting}
            onclick={() => (defaultSplitType = option.value)}
          >
            {option.label}
          </button>
        {/each}
      </div>
    </div>

    <!-- Simplify Debts Toggle -->
    <div class="toggle-row">
      <div class="toggle-copy">
        <span class="field-label">Simplify debts</span>
        <span class="field-help">Minimize the number of transfers across members.</span>
      </div>
      <button
        type="button"
        role="switch"
        aria-checked={simplifyDebts}
        aria-label="Simplify debts"
        class="switch {simplifyDebts ? 'on' : ''}"
        disabled={submitting}
        onclick={() => (simplifyDebts = !simplifyDebts)}
      >
        <span class="switch-thumb"></span>
      </button>
    </div>

    <!-- Add Friends Now (Placeholder Seats) -->
    <div class="field">
      <label class="field-label" for="cg-friends">Add friends now (optional)</label>
      <div class="friend-input-row">
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="friend-chip-box {submitting ? 'busy' : ''}"
          onclick={() => friendInputEl?.focus()}
        >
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
            placeholder={friends.length === 0 ? 'e.g. Rob, Eric (comma or Enter)' : 'Add another...'}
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
          class="btn friend-add-btn"
          disabled={submitting || !friendInput.trim()}
          onclick={() => commitFriendText(friendInput, true)}
        >
          <Icon name="plus" size={13} />
          <span>Add</span>
        </button>
      </div>

      <p class="field-help">
        Separate names with commas or paste a list—they can claim their seat when they open your invite link.
      </p>
    </div>
  </form>

  {#snippet footer()}
    <button type="button" class="btn" onclick={onClose} disabled={submitting}>
      Cancel
    </button>
    <button type="submit" form="create-group-form" class="btn btn-primary" disabled={submitting}>
      {submitting ? 'Creating...' : 'Create group'}
    </button>
  {/snippet}
</Modal>

<style>
  .cg-form {
    display: flex;
    flex-direction: column;
    gap: 15px;
  }

  .form-error {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .field-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .field-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .field-meta {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .field-help {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.45;
  }

  .currency-row {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }

  .cg-form :global(.cg-currency-select) {
    min-width: 140px;
    height: 32px;
  }

  .currency-hint {
    font-size: 12px;
  }

  .chip-grid,
  .quick-cur-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }

  .cur-chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-full);
    font-size: 11.5px;
    font-weight: 500;
    border: 1px solid var(--border-hairline);
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .cur-chip.active {
    background: var(--bg-selected);
    border-color: var(--border-selected);
    color: var(--focus-ring);
  }

  .cur-chip.active:hover:not(:disabled) {
    border-color: #93c5fd;
    background: #dbeafe;
  }

  .cur-chip.active.pinned {
    background: var(--bg-subtle);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
    opacity: 1;
    cursor: default;
  }

  .pin-tag {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  .cur-chip.suggestion {
    background: var(--bg-canvas);
    border-style: dashed;
    color: var(--ink-secondary);
  }

  .cur-chip.suggestion:hover:not(:disabled) {
    background: var(--bg-hover);
    border-style: solid;
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .segmented {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 3px;
    padding: 3px;
    background: var(--bg-subtle);
    border-radius: var(--radius-sm);
  }

  .seg-btn {
    height: 28px;
    border-radius: 4px;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .seg-btn:hover:not(.active) {
    color: var(--ink-primary);
  }

  .seg-btn.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .toggle-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
  }

  .toggle-copy {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .switch {
    position: relative;
    width: 36px;
    height: 20px;
    border-radius: var(--radius-full);
    background: var(--border-strong);
    flex-shrink: 0;
    transition: background var(--dur-fast) ease;
  }

  .switch.on {
    background: var(--action-primary);
  }

  .switch-thumb {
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

  .switch.on .switch-thumb {
    transform: translateX(16px);
  }

  .friend-input-row {
    display: flex;
    align-items: flex-start;
    gap: 6px;
  }

  .friend-chip-box {
    flex: 1;
    min-width: 0;
    min-height: 34px;
    padding: 4px 8px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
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

  .friend-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 4px 0 8px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1;
    max-width: 100%;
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
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .friend-chip-remove:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .friend-inline-input {
    flex: 1 1 90px;
    min-width: 72px;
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

  .friend-add-btn {
    height: 34px;
    flex-shrink: 0;
  }

  @media (max-width: 767px) {
    .cg-form :global(.input),
    .cg-form :global(.cg-currency-select),
    .friend-add-btn {
      height: 44px;
    }

    .friend-chip-box {
      min-height: 44px;
      padding: 6px 10px;
    }

    .friend-inline-input {
      height: 30px;
      font-size: 14px;
    }

    .seg-btn {
      height: 36px;
    }

    .cur-chip {
      height: 32px;
      padding: 0 11px;
    }
  }
</style>
