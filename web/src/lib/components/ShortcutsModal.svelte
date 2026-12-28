<script lang="ts">
  import Modal from './Modal.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
  }

  let { open, onClose }: Props = $props();

  interface ShortcutRow {
    keys: string[];
    separator?: 'or' | '+' | ' ';
    description: string;
  }

  const navigationShortcuts: ShortcutRow[] = [
    { keys: ['↑', '↓'], separator: ' ', description: 'Move row focus' },
    { keys: ['Shift', '↑ / ↓'], separator: '+', description: 'Extend selection range' },
    { keys: ['Space', 'X'], separator: 'or', description: 'Toggle row selection' },
    { keys: ['⌘A'], description: 'Select all expenses' },
    { keys: ['Enter'], description: 'Inspect focused expense' },
    { keys: ['Esc'], description: 'Close panel, modal, or clear selection' },
  ];

  const actionShortcuts: ShortcutRow[] = [
    { keys: ['C'], description: 'Focus new expense input' },
    { keys: ['S'], description: 'Settle focused expense' },
    { keys: ['Backspace'], description: 'Delete focused or selected' },
    { keys: ['B'], description: 'Toggle Balances panel' },
    { keys: ['G'], description: 'Create new group' },
    { keys: ['I'], description: 'Copy group invite link' },
    { keys: ['⌘K', '/'], separator: 'or', description: 'Open command palette' },
    { keys: ['?'], description: 'Show keyboard shortcuts' },
  ];
</script>

<Modal
  {open}
  {onClose}
  size="lg"
  title="Keyboard shortcuts"
  subtitle="Navigate and settle expenses without lifting your hands."
>
  <div class="sk-grid">
    <section class="sk-col">
      <h3 class="sk-heading">Navigation &amp; Selection</h3>
      <div class="sk-list">
        {#each navigationShortcuts as item (item.description)}
          <div class="sk-row">
            <span class="sk-desc">{item.description}</span>
            <span class="sk-keys">
              {#each item.keys as key, i (key)}
                {#if i > 0 && item.separator === 'or'}
                  <span class="sk-sep">or</span>
                {:else if i > 0 && item.separator === '+'}
                  <span class="sk-sep">+</span>
                {/if}
                <kbd>{key}</kbd>
              {/each}
            </span>
          </div>
        {/each}
      </div>
    </section>

    <section class="sk-col">
      <h3 class="sk-heading">Actions &amp; Workspace</h3>
      <div class="sk-list">
        {#each actionShortcuts as item (item.description)}
          <div class="sk-row">
            <span class="sk-desc">{item.description}</span>
            <span class="sk-keys">
              {#each item.keys as key, i (key)}
                {#if i > 0 && item.separator === 'or'}
                  <span class="sk-sep">or</span>
                {:else if i > 0 && item.separator === '+'}
                  <span class="sk-sep">+</span>
                {/if}
                <kbd>{key}</kbd>
              {/each}
            </span>
          </div>
        {/each}
      </div>
    </section>
  </div>
</Modal>

<style>
  .sk-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 24px;
  }

  .sk-col {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .sk-heading {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-muted);
    letter-spacing: 0.02em;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .sk-list {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .sk-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-height: 26px;
  }

  .sk-desc {
    font-size: 12.5px;
    color: var(--ink-secondary);
  }

  .sk-keys {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .sk-sep {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  @media (max-width: 600px) {
    .sk-grid {
      grid-template-columns: 1fr;
      gap: 16px;
    }
  }
</style>
