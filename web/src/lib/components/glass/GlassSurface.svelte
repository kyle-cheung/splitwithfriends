<!--
  Softly blurred Liquid Glass capsule. It fills its parent, so the parent sets the size.
  Set `--glass-fill` (0 to 0.9) on a parent to make the body whiter or clearer.
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { createCapsuleLens, supportsBackdropRefraction, type GlassLens } from '../../liquidGlass';
  import GlassRim from './GlassRim.svelte';

  interface Props {
    children: Snippet;
    /** Bend the backdrop at the edge (Chromium only). Leave off over paper grain, which it streaks. */
    refract?: boolean;
  }

  let { children, refract = false }: Props = $props();

  // Keep refraction below the bezel width: above it the lens folds the backdrop over itself and smears
  const BEZEL_PX = 15;
  const REFRACTION_PX = 13;

  const uid = $props.id();
  const lensId = `glass-lens-${uid}`;
  let surfaceEl = $state<HTMLDivElement | null>(null);
  let lens = $state<GlassLens | null>(null);

  // The lens map must match the capsule's size, which changes with layout and font loading
  $effect(() => {
    const el = surfaceEl;
    if (!refract || !el || !supportsBackdropRefraction()) return;
    const observer = new ResizeObserver(() => {
      lens = createCapsuleLens(el.offsetWidth, el.offsetHeight, BEZEL_PX);
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
      lens = null;
    };
  });
</script>

<div
  bind:this={surfaceEl}
  class={['glass-surface', { 'has-lens': lens !== null }]}
  style:--glass-lens={lens ? `url('#${lensId}')` : undefined}
>
  {#if lens}
    <svg class="glass-lens-defs" width="0" height="0" aria-hidden="true">
      <filter
        id={lensId}
        filterUnits="userSpaceOnUse"
        primitiveUnits="userSpaceOnUse"
        x="0"
        y="0"
        width={lens.width}
        height={lens.height}
        color-interpolation-filters="sRGB"
      >
        <feImage
          href={lens.mapUrl}
          x="0"
          y="0"
          width={lens.width}
          height={lens.height}
          preserveAspectRatio="none"
          result="lens"
        />
        <feDisplacementMap
          in="SourceGraphic"
          in2="lens"
          scale={REFRACTION_PX}
          xChannelSelector="R"
          yChannelSelector="G"
        />
      </filter>
    </svg>
  {/if}
  <GlassRim />
  {@render children()}
</div>

<style>
  /*
   * The body and bevel are sibling layers on purpose: an element with `backdrop-filter` becomes the
   * backdrop root for its children, which would stop nested glass from sampling the page behind.
   */
  .glass-surface {
    position: relative;
    isolation: isolate;
    display: flex;
    align-items: center;
    width: 100%;
    height: 100%;
    padding: 4px;
    border-radius: 999px;
    box-shadow:
      0 0 0 0.5px rgba(17, 24, 39, 0.2),
      0 1px 2px rgba(17, 24, 39, 0.1),
      0 12px 22px -10px rgba(17, 24, 39, 0.26);
  }

  .glass-surface::before,
  .glass-surface::after {
    content: '';
    position: absolute;
    z-index: -1;
    inset: 0;
    border-radius: inherit;
    pointer-events: none;
  }

  /* Out of flow, or it would become a flex item */
  .glass-lens-defs {
    position: absolute;
  }

  /* Body: enough blur to melt fine detail behind labels while large colour changes still show through */
  .glass-surface::before {
    background: linear-gradient(
      180deg,
      rgba(255, 255, 255, calc(var(--glass-fill, 0.3) + 0.1)) 0%,
      rgba(255, 255, 255, var(--glass-fill, 0.3)) 50%,
      rgba(255, 255, 255, calc(var(--glass-fill, 0.3) + 0.06)) 100%
    );
    -webkit-backdrop-filter: blur(3px) saturate(1.6);
    backdrop-filter: blur(3px) saturate(1.6);
    box-shadow:
      inset 0 2px 3px -1px rgba(255, 255, 255, 0.95),
      inset 0 -3px 5px -2px rgba(71, 105, 145, 0.34),
      inset 5px 0 7px -5px rgba(255, 255, 255, 0.9),
      inset -5px 0 7px -5px rgba(71, 105, 145, 0.26);
  }

  .glass-surface.has-lens::before {
    backdrop-filter: var(--glass-lens) blur(3px) saturate(1.6);
  }

  /* Bevel for browsers without the lens: the curved edge smears what is behind it a little more */
  .glass-surface::after {
    padding: 3px;
    -webkit-backdrop-filter: blur(1.5px);
    backdrop-filter: blur(1.5px);
    -webkit-mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    -webkit-mask-composite: xor;
    mask:
      linear-gradient(#000 0 0) content-box,
      linear-gradient(#000 0 0);
    mask-composite: exclude;
  }

  .glass-surface.has-lens::after {
    display: none;
  }

  @media (prefers-reduced-transparency: reduce) {
    .glass-surface::before,
    .glass-surface.has-lens::before {
      background: #f3f4f6;
      -webkit-backdrop-filter: none;
      backdrop-filter: none;
    }
  }

  @media (forced-colors: active) {
    .glass-surface {
      border: 1px solid ButtonText;
    }
  }
</style>
