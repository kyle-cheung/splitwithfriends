<script lang="ts">
  import { discardPrompt } from '../overlays/stack.svelte';
  import { followVisibleArea } from '../overlays/viewport';

  /** The one "Discard changes?" question for every overlay in the stack. Mounted once, in App. */

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => node.remove();
  }

  function focusOnOpen(node: HTMLElement): () => void {
    const previous = document.activeElement as HTMLElement | null;
    node.focus({ preventScroll: true });
    return () => previous?.isConnected && previous.focus({ preventScroll: true });
  }
</script>

{#if discardPrompt.open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    {@attach portal}
    {@attach followVisibleArea()}
    class="dp-root"
    data-sheet-blocking
    onclick={(e) => {
      if (!(e.target as Element).closest('.dp-card')) discardPrompt.keepEditing();
    }}
  >
    <div class="dp-frame">
      <div class="dp-card" role="alertdialog" aria-modal="true" aria-labelledby="dp-title" aria-describedby="dp-text">
        <h2 id="dp-title" class="dp-title">Discard changes?</h2>
        <p id="dp-text" class="dp-text">What you've entered here will be lost.</p>
        <div class="dp-actions">
          <button {@attach focusOnOpen} type="button" class="btn" onclick={() => discardPrompt.keepEditing()}>
            Keep editing
          </button>
          <button type="button" class="btn dp-discard" onclick={() => discardPrompt.discard()}>
            Discard
          </button>
        </div>
      </div>
    </div>
  </div>
{/if}

<style>
  .dp-root {
    position: fixed;
    inset: 0;
    z-index: calc(var(--z-popover) + 15);
    background: rgba(17, 24, 39, 0.4);
    touch-action: pinch-zoom;
  }

  .dp-frame {
    position: absolute;
    left: 0;
    right: 0;
    top: var(--visible-top, 0px);
    height: var(--visible-height, 100%);
    padding: 16px;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .dp-card {
    width: 100%;
    max-width: 320px;
    padding: 18px;
    background: var(--bg-canvas);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-modal);
  }

  .dp-title {
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }

  .dp-text {
    margin-top: 4px;
    color: var(--ink-secondary);
  }

  .dp-actions {
    margin-top: 16px;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }

  .dp-actions .btn {
    height: 44px;
    justify-content: center;
  }

  .dp-discard {
    background: var(--neg-ink);
    border-color: var(--neg-ink);
    color: var(--ink-inverse);
  }

  .dp-discard:hover:not(:disabled) {
    background: #be123c;
    border-color: #be123c;
  }
</style>
