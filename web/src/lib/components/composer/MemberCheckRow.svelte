<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';

  interface Props {
    label: string;
    checked: boolean;
    /** Some but not all of the people this row stands for. */
    mixed?: boolean;
    quiet?: boolean;
    onToggle: () => void;
    trailing?: Snippet;
    /** `data-demo` hook for the landing page's scripted demo. */
    demoId?: string;
  }

  let { label, checked, mixed = false, quiet = false, onToggle, trailing, demoId }: Props = $props();
</script>

<div class="mcr">
  <button
    type="button"
    class="mcr-toggle"
    role="checkbox"
    data-demo={demoId}
    aria-checked={mixed ? 'mixed' : checked}
    onclick={onToggle}
  >
    <span class="mcr-box {checked || mixed ? 'on' : ''}" aria-hidden="true">
      {#if mixed}
        <Icon name="minus" size={14} strokeWidth={2.4} />
      {:else if checked}
        <Icon name="check" size={14} strokeWidth={2.4} />
      {/if}
    </span>
    <span class="mcr-name {quiet ? 'quiet' : ''}">{label}</span>
  </button>
  {@render trailing?.()}
</div>

<style>
  .mcr {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 44px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .mcr:last-child {
    border-bottom: none;
  }

  .mcr-toggle {
    display: flex;
    align-items: center;
    gap: 11px;
    flex: 1;
    min-width: 0;
    height: 44px;
    text-align: left;
  }

  .mcr-box {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex: none;
    width: 22px;
    height: 22px;
    border: 1.5px solid var(--ink-muted);
    border-radius: 7px;
    background: var(--bg-canvas);
    color: var(--ink-inverse);
  }

  .mcr-box.on {
    border-color: var(--action-primary);
    background: var(--action-primary);
  }

  .mcr-name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 15.5px;
  }

  .mcr-name.quiet {
    color: var(--ink-secondary);
  }
</style>
