<script lang="ts">
  import type { DefaultSplitType } from '../../types';

  interface Props {
    value: DefaultSplitType;
    onSelect: (type: DefaultSplitType) => void;
    onSelectItemized?: () => void;
    activeEl?: HTMLButtonElement | null;
  }

  let { value, onSelect, onSelectItemized, activeEl = $bindable(null) }: Props = $props();

  const MODES: { type: DefaultSplitType; label: string }[] = [
    { type: 'equal', label: 'Equal' },
    { type: 'exact', label: 'Exact' },
    { type: 'percentage', label: '%' },
  ];

  let buttons = $state<Partial<Record<DefaultSplitType, HTMLButtonElement | null>>>({});
  $effect(() => {
    activeEl = buttons[value] ?? null;
  });
</script>

<div class="smt" role="group" aria-label="Split mode">
  {#each MODES as mode (mode.type)}
    <button
      bind:this={buttons[mode.type]}
      type="button"
      class="smt-btn {value === mode.type ? 'active' : ''}"
      aria-pressed={value === mode.type}
      aria-label={mode.type === 'percentage' ? 'Percentage' : undefined}
      onclick={() => onSelect(mode.type)}
    >
      <span>{mode.label}</span>
    </button>
  {/each}
  {#if onSelectItemized}
    <button type="button" class="smt-btn" onclick={onSelectItemized}><span>Items</span></button>
  {/if}
</div>

<style>
  .smt {
    display: flex;
    flex: none;
    border-radius: 10px;
    background: var(--border-hairline);
  }

  .smt-btn {
    flex: 1;
    min-width: 44px;
    height: 44px;
    padding: 3px;
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .smt-btn span {
    display: flex;
    align-items: center;
    justify-content: center;
    height: 100%;
    border-radius: 8px;
  }

  .smt-btn.active span {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-sm);
  }
</style>
