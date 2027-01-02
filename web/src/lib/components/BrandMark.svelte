<script lang="ts">
  import LogoMark from './LogoMark.svelte';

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
</script>

<span class="bm-root bm-{size} {className}">
  {#if showIcon}
    <LogoMark />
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
    font-size: 20px;
    gap: 7px;
  }

  .bm-md {
    font-size: 23px;
    gap: 8px;
  }

  .bm-lg {
    font-size: 28px;
    gap: 10px;
  }

  .bm-wordmark {
    font-family: var(--font-serif);
    font-weight: 400;
    letter-spacing: -0.015em;
    line-height: 1;
    color: var(--ink-primary);
    white-space: nowrap;
  }
</style>
