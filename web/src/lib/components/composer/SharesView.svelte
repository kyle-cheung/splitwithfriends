<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { amountPlaceholder, formatMinor, getCurrencyInfo } from '../../currency';
  import { focusInView } from '../../focusInView';
  import type { SplitEditor } from '../../splitEditor.svelte';
  import type { DefaultSplitType } from '../../types';
  import EveryoneRow from './EveryoneRow.svelte';
  import MemberCheckRow from './MemberCheckRow.svelte';
  import SplitModeTabs from './SplitModeTabs.svelte';

  interface Props {
    editor: SplitEditor;
    onSelectType: (type: DefaultSplitType) => void;
    onSelectItemized?: () => void;
    onDone: () => void;
  }

  let { editor, onSelectType, onSelectItemized, onDone }: Props = $props();

  let listEl = $state<HTMLDivElement | null>(null);
  let activeTabEl = $state<HTMLButtonElement | null>(null);

  let rows = $derived(
    editor.visibleMembers.map((member) => ({
      member,
      checked: editor.selectedSet.has(member.id),
    })),
  );
  let isExact = $derived(editor.activeType === 'exact');
  let currencyInfo = $derived(getCurrencyInfo(editor.currency));

  onMount(() => {
    void tick().then(() => activeTabEl?.focus({ preventScroll: true }));
  });

  function handleShareInput(memberId: string, value: string): void {
    if (isExact) editor.setExactInput(memberId, value);
    else editor.setPctInput(memberId, value);
  }

  // Enter walks down the list, then finishes. It never submits the expense from here.
  function handleShareKeydown(e: KeyboardEvent): void {
    if (e.key !== 'Enter' || e.isComposing || e.metaKey || e.ctrlKey) return;
    e.preventDefault();
    e.stopPropagation();
    const inputs = [...(listEl?.querySelectorAll('input') ?? [])];
    const next = inputs[inputs.indexOf(e.currentTarget as HTMLInputElement) + 1];
    if (!next) {
      onDone();
      return;
    }
    focusInView(next);
  }
</script>

<div class="sv">
  <div class="sv-tabs">
    <SplitModeTabs
      bind:activeEl={activeTabEl}
      value={editor.activeType}
      onSelect={onSelectType}
      {onSelectItemized}
    />
  </div>

  <div bind:this={listEl} class="sv-list">
    <EveryoneRow {editor} />
    {#each rows as { member, checked } (member.id)}
      <MemberCheckRow
        label={member.display_name}
        {checked}
        onToggle={() => editor.toggleMember(member.id)}
      >
        {#snippet trailing()}
          {#if !checked}
            <span class="sv-none">–</span>
          {:else}
            {#if !isExact && editor.totalMinor > 0}
              <span class="sv-preview mono-num">
                {formatMinor(editor.pctParsed.sharePreview.get(member.id) ?? 0, editor.currency)}
              </span>
            {/if}
            <label class="sv-field {isExact ? '' : 'pct'}">
              {#if isExact}<span class="sv-unit">{currencyInfo.symbol.trim()}</span>{/if}
              <input
                type="text"
                inputmode={isExact && currencyInfo.decimals === 0 ? 'numeric' : 'decimal'}
                enterkeyhint="next"
                class="sv-input mono-num"
                placeholder={isExact ? amountPlaceholder(currencyInfo.code) : '0'}
                autocomplete="off"
                aria-label="{isExact ? 'Exact' : 'Percentage'} share for {member.display_name}"
                value={(isExact ? editor.exactInputs : editor.pctInputs)[member.id] ?? ''}
                onfocus={(e) => e.currentTarget.select()}
                oninput={(e) => handleShareInput(member.id, e.currentTarget.value)}
                onkeydown={handleShareKeydown}
              />
              {#if !isExact}<span class="sv-unit">%</span>{/if}
            </label>
          {/if}
        {/snippet}
      </MemberCheckRow>
    {/each}
  </div>
</div>

<style>
  .sv {
    flex: none;
  }

  .sv-tabs {
    padding: 0 16px 4px;
  }

  .sv-list {
    padding: 0 16px;
  }

  .sv-none {
    flex: none;
    padding-right: 12px;
    color: var(--ink-muted);
  }

  .sv-preview {
    flex: none;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .sv-field {
    display: flex;
    align-items: center;
    gap: 4px;
    flex: none;
    width: 148px;
    height: 44px;
    padding: 0 10px;
    border: 1px solid var(--border-strong);
    border-radius: 10px;
    background: var(--bg-canvas);
    margin: 3px 0;
  }

  .sv-field.pct {
    width: 92px;
  }

  .sv-field:focus-within {
    border-color: var(--focus-ring);
    box-shadow: inset 0 0 0 1px var(--focus-ring);
  }

  .sv-unit {
    flex: none;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .sv-input {
    flex: 1;
    width: 0;
    min-width: 0;
    height: 100%;
    border: none;
    outline: none;
    background: transparent;
    font-size: 16px;
    text-align: right;
  }
</style>
