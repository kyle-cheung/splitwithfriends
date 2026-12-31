<!--
  Radio group with a raised glass pill that slides to the selected option. Place it inside a GlassSurface.
  A `value` that matches no option hides the pill.
-->
<script lang="ts" generics="T extends string">
  import GlassRim from './GlassRim.svelte';

  interface Props {
    options: readonly { value: T; label: string }[];
    value: string;
    /** Accessible name for the group */
    label: string;
    onSelect: (value: T) => void;
  }

  let { options, value, label, onSelect }: Props = $props();

  let groupEl = $state<HTMLDivElement | null>(null);
  let selectedIndex = $derived(options.findIndex((o) => o.value === value));
  let pillIndex = $derived(Math.max(0, selectedIndex));

  const KEY_STEPS: Record<string, number> = {
    ArrowLeft: -1,
    ArrowUp: -1,
    ArrowRight: 1,
    ArrowDown: 1,
  };

  function handleKeydown(e: KeyboardEvent, index: number): void {
    const step = KEY_STEPS[e.key];
    if (!step) return;
    e.preventDefault();
    const next = (index + step + options.length) % options.length;
    onSelect(options[next].value);
    groupEl?.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus({ preventScroll: true });
  }
</script>

<div
  bind:this={groupEl}
  class="glass-segmented"
  role="radiogroup"
  aria-label={label}
  style:--count={options.length}
  style:--index={pillIndex}
>
  <span
    class={['glass-pill', { 'is-hidden': selectedIndex === -1 }]}
    aria-hidden="true"
  >
    <GlassRim />
  </span>
  {#each options as option, i (option.value)}
    <button
      type="button"
      role="radio"
      aria-checked={i === selectedIndex}
      tabindex={i === pillIndex ? 0 : -1}
      onclick={() => onSelect(option.value)}
      onkeydown={(e) => handleKeydown(e, i)}
    >
      {option.label}
    </button>
  {/each}
</div>

<style>
  /* Equal columns let the pill slide with pure CSS (no measuring) */
  .glass-segmented {
    position: relative;
    display: inline-grid;
    grid-template-columns: repeat(var(--count), 1fr);
    height: 100%;
  }

  /* Slides on the compositor: one column wide, translated by whole columns */
  .glass-pill {
    position: absolute;
    z-index: 0;
    top: 0;
    bottom: 0;
    left: 0;
    width: calc(100% / var(--count));
    transform: translateX(calc(var(--index) * 100%));
    border-radius: 999px;
    background: linear-gradient(
      180deg,
      rgba(255, 255, 255, 0.74) 0%,
      rgba(255, 255, 255, 0.62) 48%,
      rgba(255, 255, 255, 0.7) 100%
    );
    box-shadow:
      inset 0 2px 3px -1px #ffffff,
      inset 0 -3px 5px -2px rgba(71, 105, 145, 0.3),
      0 0 0 0.5px rgba(17, 24, 39, 0.2),
      0 1px 2px rgba(17, 24, 39, 0.14),
      0 5px 10px -4px rgba(17, 24, 39, 0.28);
    transition:
      transform 320ms var(--ease-out),
      opacity 200ms ease,
      scale 200ms var(--ease-out);
    pointer-events: none;
  }

  .glass-segmented:active .glass-pill {
    scale: 0.97;
  }

  .glass-pill.is-hidden {
    opacity: 0;
    scale: 0.92;
  }

  /* Labels carry a soft light halo so they stay crisp over whatever the blur leaves behind */
  [role='radio'] {
    position: relative;
    z-index: 1;
    height: 100%;
    padding: var(--glass-option-padding, 0 14px);
    border-radius: 999px;
    color: var(--ink-primary);
    font-size: var(--glass-label-size, 13px);
    font-weight: 500;
    letter-spacing: -0.008em;
    white-space: nowrap;
    text-shadow:
      0 0 1px rgba(255, 255, 255, 0.9),
      0 0 2px rgba(255, 255, 255, 0.9),
      0 0 5px rgba(255, 255, 255, 0.85),
      0 0 10px rgba(255, 255, 255, 0.6);
  }

  @media (prefers-reduced-transparency: reduce) {
    .glass-pill {
      background: #ffffff;
    }
  }

  @media (forced-colors: active) {
    [aria-checked='true'] {
      outline: 2px solid Highlight;
      outline-offset: -2px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .glass-pill {
      transition-duration: 0.01ms;
    }
  }
</style>
