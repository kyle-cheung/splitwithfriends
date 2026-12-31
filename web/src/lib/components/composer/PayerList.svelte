<script lang="ts">
  import Icon from '../Icon.svelte';
  import type { PopoverSelectOption } from '../PopoverSelect.svelte';

  interface Props {
    options: PopoverSelectOption[];
    value: string;
    onSelect: (memberId: string) => void;
  }

  let { options, value, onSelect }: Props = $props();
</script>

<div role="group" aria-label="Paid by">
  {#each options as opt (opt.value)}
    <button
      type="button"
      class="pl-row"
      data-demo="qa-payer-{opt.value}"
      aria-pressed={opt.value === value}
      onclick={() => onSelect(opt.value)}
    >
      <span class="pl-dot {opt.value === value ? 'on' : ''}" aria-hidden="true">
        {#if opt.value === value}
          <Icon name="check" size={14} strokeWidth={2.4} />
        {/if}
      </span>
      <span class="pl-name">{opt.label}</span>
      {#if opt.sublabel}
        <span class="pl-note">{opt.sublabel}</span>
      {/if}
    </button>
  {/each}
</div>

<style>
  .pl-row {
    display: flex;
    align-items: center;
    gap: 11px;
    width: 100%;
    height: 44px;
    border-bottom: 1px solid var(--border-hairline);
    text-align: left;
  }

  .pl-row:last-child {
    border-bottom: none;
  }

  .pl-dot {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex: none;
    width: 22px;
    height: 22px;
    border: 1.5px solid var(--ink-muted);
    border-radius: 50%;
    background: var(--bg-canvas);
    color: var(--ink-inverse);
  }

  .pl-dot.on {
    border-color: var(--action-primary);
    background: var(--action-primary);
  }

  .pl-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 15.5px;
  }

  .pl-note {
    flex: none;
    font-size: 12.5px;
    color: var(--ink-secondary);
  }
</style>
