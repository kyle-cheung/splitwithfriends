<!-- Dark glass primary button: deep ink, with light catching only the rim. The parent sets its height, padding and font size. -->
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
    padding: 0 20px;
    border-radius: 999px;
    color: #ffffff;
    font-weight: 600;
    letter-spacing: -0.012em;
    white-space: nowrap;
    background: rgba(17, 24, 39, 0.92);
    -webkit-backdrop-filter: blur(6px) saturate(1.6);
    backdrop-filter: blur(6px) saturate(1.6);
    box-shadow:
      0 0 0 0.5px rgba(17, 24, 39, 0.8),
      0 1px 2px rgba(17, 24, 39, 0.2),
      0 7px 14px -5px rgba(17, 24, 39, 0.45);
    transition:
      filter 150ms ease,
      transform 150ms var(--ease-out);
  }

  .glass-button:hover:not(:disabled) {
    filter: brightness(1.13);
  }

  .glass-button:active:not(:disabled) {
    transform: scale(0.975);
  }

  @media (prefers-reduced-transparency: reduce) {
    .glass-button {
      background: var(--action-primary);
      -webkit-backdrop-filter: none;
      backdrop-filter: none;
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
