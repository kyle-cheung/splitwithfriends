<!--
  The white receipt slip on link pages, torn at the bottom (or at both ends for a dead link).
  The paper, its torn edge and its shadow are a layer behind the content, not a mask or filter on it: either would clip
  focus rings and popovers, and a filter would also trap anything `position: fixed` inside the slip.
  Rows inside can use `--slip-rule` for the dashed line between them.
-->
<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    torn?: 'bottom' | 'both';
    /** Small line above the title, such as "You’re invited to join". */
    eyebrow?: string;
    /** The page's h1. Leave out to lay out the whole slip yourself. */
    title?: string;
    /** `sentence` is a smaller size for titles that read as a sentence. */
    titleSize?: 'name' | 'sentence';
    /** Above the eyebrow and title, such as a status line. */
    headerTop?: Snippet;
    /** Under the title, such as the total, who paid, or what to do next. */
    headerExtra?: Snippet;
    /** The slip's body, under the header. */
    children?: Snippet;
  }

  let {
    torn = 'bottom',
    eyebrow,
    title,
    titleSize = 'name',
    headerTop,
    headerExtra,
    children,
  }: Props = $props();

  let titleEl = $state<HTMLHeadingElement | null>(null);

  /** For a step change: moves focus to the title without scrolling the page. */
  export function focusTitle(): void {
    titleEl?.focus({ preventScroll: true });
  }
</script>

<div class={['slip', torn === 'both' && 'torn-both', !children && 'header-only']}>
  <div class="slip-paper" aria-hidden="true"><div class="slip-sheet"></div></div>
  <div class="slip-content">
    {#if title}
      <header class="slip-head">
        {@render headerTop?.()}
        {#if eyebrow}
          <p class="slip-eyebrow">{eyebrow}</p>
        {/if}
        <h1 bind:this={titleEl} class={['slip-title', titleSize === 'sentence' && 'sentence']} tabindex="-1">
          {title}
        </h1>
        {@render headerExtra?.()}
      </header>
    {/if}
    {@render children?.()}
  </div>
</div>

<style>
  .slip {
    --slip-teeth: 7px;
    --slip-rule: 1px dashed var(--border-strong);
    position: relative;
    width: 100%;
    /* Room for the teeth, so nothing sits on them */
    padding-bottom: 10px;
  }

  .slip.torn-both {
    padding-top: 10px;
  }

  .slip-paper {
    position: absolute;
    inset: 0;
    filter: var(--shadow-slip);
    pointer-events: none;
  }

  .slip-sheet {
    position: absolute;
    inset: 0;
    background: var(--bg-canvas);
    -webkit-mask:
      conic-gradient(from -45deg at bottom, #0000, #000 1deg 89deg, #0000 90deg) 50% 100% /
        calc(2 * var(--slip-teeth)) 51% repeat-x,
      linear-gradient(#000 0 0) top / 100% 50% no-repeat;
    mask:
      conic-gradient(from -45deg at bottom, #0000, #000 1deg 89deg, #0000 90deg) 50% 100% /
        calc(2 * var(--slip-teeth)) 51% repeat-x,
      linear-gradient(#000 0 0) top / 100% 50% no-repeat;
  }

  .torn-both .slip-sheet {
    -webkit-mask:
      conic-gradient(from 135deg at top, #0000, #000 1deg 89deg, #0000 90deg) 50% 0 /
        calc(2 * var(--slip-teeth)) 51% repeat-x,
      conic-gradient(from -45deg at bottom, #0000, #000 1deg 89deg, #0000 90deg) 50% 100% /
        calc(2 * var(--slip-teeth)) 51% repeat-x;
    mask:
      conic-gradient(from 135deg at top, #0000, #000 1deg 89deg, #0000 90deg) 50% 0 /
        calc(2 * var(--slip-teeth)) 51% repeat-x,
      conic-gradient(from -45deg at bottom, #0000, #000 1deg 89deg, #0000 90deg) 50% 100% /
        calc(2 * var(--slip-teeth)) 51% repeat-x;
  }

  /* Positioned, and after the paper, so it paints above it without making a stacking context of its own */
  .slip-content {
    position: relative;
  }

  .slip-head {
    padding: 24px 20px 18px;
    text-align: center;
  }

  .header-only .slip-head {
    padding: 30px 24px 26px;
  }

  .slip-eyebrow {
    margin: 0 0 6px;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .slip-title {
    margin: 0;
    font-family: var(--font-serif);
    font-size: 38px;
    font-weight: 400;
    line-height: 1.05;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
    overflow-wrap: anywhere;
    text-wrap: balance;
  }

  .slip-title.sentence {
    font-size: 33px;
    line-height: 1.1;
    overflow-wrap: normal;
  }

  .slip-title:focus {
    outline: none;
  }

  .slip-title:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 4px;
    border-radius: 2px;
  }

  @media (forced-colors: active) {
    .slip-paper {
      display: none;
    }

    .slip {
      border: 1px solid CanvasText;
    }
  }
</style>
