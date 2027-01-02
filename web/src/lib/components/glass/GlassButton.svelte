<!-- Glass primary button: the primary colour, with light catching only the rim. The parent sets its height, padding and font size, and `--glass-button-radius` if it is not a capsule. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import GlassRim from './GlassRim.svelte';

  interface Props extends Omit<HTMLButtonAttributes, 'class' | 'children'> {
    children: Snippet;
  }

  let { children, type = 'button', ...rest }: Props = $props();
</script>

<button {...rest} {type} class="glass-button">
  <GlassRim />
  {@render children()}
</button>

<style>
  .glass-button {
    --glass-rim: linear-gradient(
      128deg,
      rgba(255, 255, 255, 0.85) 0%,
      rgba(255, 255, 255, 0.25) 20%,
      rgba(255, 255, 255, 0.08) 45%,
      rgba(255, 255, 255, 0.08) 60%,
      rgba(255, 255, 255, 0.3) 82%,
      rgba(255, 255, 255, 0.75) 100%
    );
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 0 20px;
    border-radius: var(--glass-button-radius, 999px);
    color: var(--ink-inverse);
    font-weight: 600;
    letter-spacing: -0.012em;
    white-space: nowrap;
    background: rgb(var(--action-primary-rgb) / 0.92);
    box-shadow:
      0 0 0 0.5px rgb(var(--action-primary-rgb) / 0.8),
      0 1px 2px rgb(var(--action-primary-rgb) / 0.2),
      0 7px 14px -5px rgb(var(--action-primary-rgb) / 0.45);
    transition:
      filter 150ms ease,
      transform 150ms var(--ease-out);
  }

  /* Phones keep :hover after a tap, which would leave the button dark */
  @media (hover: hover) {
    .glass-button:hover:not(:disabled) {
      filter: brightness(var(--action-hover-brightness));
    }
  }

  .glass-button:active:not(:disabled) {
    transform: scale(0.975);
  }

  .glass-button:disabled {
    --glass-rim-opacity: var(--action-disabled-rim);
    background: var(--action-disabled-bg);
    color: var(--action-disabled-ink);
    opacity: var(--action-disabled-opacity);
    box-shadow: none;
  }

  @media (prefers-reduced-transparency: reduce) {
    .glass-button:not(:disabled) {
      background: var(--action-primary);
    }
  }

  @media (forced-colors: active) {
    .glass-button {
      border: 1px solid ButtonText;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .glass-button {
      transition-duration: 0.01ms;
    }
  }
</style>
