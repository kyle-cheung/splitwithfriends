<!--
  The shell of every page reached from a link: paper, the brand, a receipt slip, what you can do about it, and the
  legal links. `split` puts the actions beside the slip from 900px up and keeps them in view while a long slip
  scrolls; `stack` is one centred column. Below 900px both stack.

  The main region sets `--link-heading-size`, `--link-lead-size`, `--link-block-gap` (heading to controls) and
  `--link-align`, so headings in the actions (AuthView's, a page's own) switch to the larger, left-aligned style when
  they sit beside the slip.
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import BrandMark from '../BrandMark.svelte';
  import LegalLinks from '../LegalLinks.svelte';
  import PaperBackdrop from '../PaperBackdrop.svelte';

  interface Props {
    layout?: 'stack' | 'split';
    /** Makes the brand a link home. Plain clicks call this; modified clicks open `/` as usual. */
    onGoHome?: () => void;
    /** Space to keep clear at the bottom for a bar pinned there, such as `76px`. Safe-area insets are added for you. */
    bottomClearance?: string;
    slip: Snippet;
    actions?: Snippet;
  }

  let { layout = 'stack', onGoHome, bottomClearance, slip, actions }: Props = $props();

  function handleHomeClick(e: MouseEvent): void {
    if (!onGoHome || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    e.preventDefault();
    onGoHome();
  }
</script>

<div class={['link-page', `layout-${layout}`]} style:--link-bottom-clearance={bottomClearance}>
  <PaperBackdrop />
  <div class="lp-inner">
    <div class="lp-brand">
      {#if onGoHome}
        <a class="lp-home" href="/" onclick={handleHomeClick}>
          <BrandMark size="sm" />
        </a>
      {:else}
        <BrandMark size="sm" />
      {/if}
    </div>

    <main class="lp-main">
      <div class="lp-slip">{@render slip()}</div>
      {#if actions}
        <div class="lp-actions">{@render actions()}</div>
      {/if}
    </main>

    <footer class="lp-foot">
      <LegalLinks variant="footer" newTab compact />
    </footer>
  </div>
</div>

<style>
  .link-page {
    position: relative;
    min-height: 100dvh;
    background: var(--bg-cream);
    overflow-x: clip;
  }

  /* Positioned so it paints above the fixed paper behind it */
  .lp-inner {
    --lp-top: 22px;
    --lp-side: 18px;
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: calc(var(--lp-top) + env(safe-area-inset-top, 0px)) max(var(--lp-side), env(safe-area-inset-right, 0px))
      calc(var(--link-bottom-clearance, 0px) + env(safe-area-inset-bottom, 0px))
      max(var(--lp-side), env(safe-area-inset-left, 0px));
  }

  /* A short slip sits a little lower than a bill does */
  .layout-stack .lp-inner {
    --lp-top: clamp(22px, 11dvh, 120px);
  }

  .lp-brand {
    margin-bottom: 20px;
  }

  .lp-home {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    margin: -10px 0;
    padding: 0 6px;
    border-radius: var(--radius-md);
    color: inherit;
    text-decoration: none;
  }

  .lp-home:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
  }

  .lp-main {
    --link-heading-size: 27px;
    --link-lead-size: 13.5px;
    --link-block-gap: 16px;
    --link-align: center;
    width: 100%;
    max-width: 400px;
  }

  .lp-slip {
    min-width: 0;
  }

  .lp-actions {
    padding: 22px 4px 0;
    text-align: var(--link-align);
  }

  .lp-foot {
    margin: 22px 0;
  }

  @media (min-width: 640px) {
    .layout-split .lp-inner {
      --lp-top: 36px;
    }

    .lp-main {
      max-width: 420px;
    }

    .lp-actions {
      max-width: 360px;
      margin: 0 auto;
    }
  }

  @media (min-width: 900px) {
    .layout-split .lp-inner {
      --lp-top: clamp(36px, 7dvh, 80px);
    }

    .layout-split .lp-brand {
      margin-bottom: 32px;
    }

    .layout-split .lp-main {
      --link-heading-size: 38px;
      --link-lead-size: 14.5px;
      --link-block-gap: 24px;
      --link-align: left;
      display: grid;
      grid-template-columns: 420px 340px;
      column-gap: 80px;
      align-items: start;
      max-width: 840px;
    }

    .layout-split .lp-actions {
      position: sticky;
      top: calc(32px + env(safe-area-inset-top, 0px));
      max-width: none;
      margin: 0;
      padding: 36px 0 0;
    }
  }
</style>
