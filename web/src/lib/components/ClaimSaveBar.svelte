<script lang="ts">
  import { prefersReducedMotion } from 'svelte/motion';
  import { slide } from 'svelte/transition';

  let { count, busy, onSave, onDiscard }: {
    count: number;
    busy: boolean;
    onSave: () => Promise<void>;
    onDiscard: () => void;
  } = $props();
</script>

{#if count > 0}
  <div
    class="claim-dock"
    in:slide={{ duration: prefersReducedMotion.current ? 0 : 180 }}
    out:slide={{ duration: prefersReducedMotion.current ? 0 : 140 }}
  >
    <footer class="claim-save-bar">
      <span aria-live="polite" aria-atomic="true">{count} unsaved {count === 1 ? 'change' : 'changes'}</span>
      <button type="button" class="btn discard" disabled={busy} onclick={onDiscard}>Discard</button>
      <button type="button" class="btn save" disabled={busy} onclick={onSave}>
        {busy ? 'Saving…' : 'Save'}
      </button>
    </footer>
  </div>
{/if}

<style>
  /* Keep one set of controls in the list, even when its end is outside the viewport. */
  .claim-dock {
    container-type: inline-size;
    position: sticky;
    top: var(--claim-bar-top, 0px);
    bottom: var(--panel-bottom-inset, env(safe-area-inset-bottom, 0px));
    z-index: var(--z-sticky);
    flex-shrink: 0;
    padding: 8px 12px 12px;
    pointer-events: none;
  }

  .claim-save-bar {
    pointer-events: auto;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 9px 9px 9px 14px;
    background: var(--bg-canvas);
    border: 1px solid var(--pos-border);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-sm);
    font-size: 13px;
    font-weight: 500;
  }

  span { margin-right: auto; }
  .btn { flex-shrink: 0; min-height: 36px; border-radius: var(--radius-md); }
  .discard {
    padding-inline: 7px;
    color: var(--ink-secondary);
    background: transparent;
    border-color: transparent;
  }
  .discard:hover:not(:disabled) { background: var(--bg-subtle); }

  .save {
    min-width: 100px;
    padding-inline: 12px;
    color: var(--ink-inverse);
    background: #047857;
    border-color: transparent;
    font-weight: 600;
    box-shadow: 0 1px 2px #1118271a;
  }
  .save:hover:not(:disabled) { background: #065f46; }

  @media (max-width: 767px), (pointer: coarse) {
    .btn { min-height: 44px; }
    .save { min-width: 112px; }
  }

  @container (max-width: 350px) {
    .claim-save-bar { gap: 4px; }
    .save { min-width: 96px; }
  }

  @container (max-width: 319px) {
    .claim-save-bar { font-size: 12px; }
    .save { min-width: 80px; }
  }
</style>
