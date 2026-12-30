<script lang="ts">
  import Icon from './Icon.svelte';

  interface Props {
    size?: 'sm' | 'md' | 'lg';
    showIcon?: boolean;
    class?: string;
  }

  let {
    size = 'md',
    showIcon = true,
    class: className = '',
  }: Props = $props();

  let iconSize = $derived(size === 'sm' ? 13 : size === 'lg' ? 16 : 14);
</script>

<span class="bm-root bm-{size} {className}">
  {#if showIcon}
    <span class="bm-mark" aria-hidden="true">
      <Icon name="receipt" size={iconSize} strokeWidth={2} />
    </span>
  {/if}
  <span class="bm-wordmark">Receipt Club</span>
</span>

<style>
  .bm-root {
    display: inline-flex;
    align-items: center;
    user-select: none;
    line-height: 1;
  }

  .bm-sm {
    gap: 7px;
  }

  .bm-md {
    gap: 8px;
  }

  .bm-lg {
    gap: 10px;
  }

  .bm-mark {
    background: var(--action-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .bm-sm .bm-mark {
    width: 22px;
    height: 22px;
    border-radius: 6px;
  }

  .bm-md .bm-mark {
    width: 24px;
    height: 24px;
    border-radius: 6px;
  }

  .bm-lg .bm-mark {
    width: 28px;
    height: 28px;
    border-radius: 7px;
  }

  .bm-wordmark {
    font-family: var(--font-serif);
    font-weight: 400;
    letter-spacing: -0.015em;
    line-height: 1;
    color: var(--ink-primary);
    white-space: nowrap;
  }

  .bm-sm .bm-wordmark {
    font-size: 20px;
  }

  .bm-md .bm-wordmark {
    font-size: 23px;
  }

  .bm-lg .bm-wordmark {
    font-size: 28px;
  }
</style>
