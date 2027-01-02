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
    { keys: ['↑', '↓'], separator: ' ', description: 'Move row or switch groups' },
    { keys: ['Shift', '↑ / ↓'], separator: '+', description: 'Extend selection range' },
    { keys: ['Space', 'X'], separator: 'or', description: 'Toggle row selection' },
    { keys: ['⌘A'], description: 'Select all expenses' },
    { keys: ['Enter'], description: 'Inspect focused expense' },
    { keys: ['Enter', '→'], separator: 'or', description: 'Return to expenses from sidebar' },
    { keys: ['Esc'], description: 'Close panel, clear, or focus Groups' },
  ];

  const actionShortcuts: ShortcutRow[] = [
    { keys: ['C'], description: 'Focus new expense input' },
    { keys: ['P'], description: 'Add / view receipt (when Add bar focused)' },
    { keys: ['R'], description: 'Scan receipt' },
    { keys: ['Z'], description: 'Undo recent removal' },
    { keys: ['Backspace'], description: 'Delete focused or selected' },
    { keys: ['B'], description: 'Toggle Balances panel' },
    { keys: ['G'], description: 'Create new group' },
    { keys: ['I'], description: 'Open group invite' },
    { keys: ['⌘I'], description: 'Copy invite link' },
    { keys: ['⌘K', '/'], separator: 'or', description: 'Open command palette' },
    { keys: ['?'], description: 'Show keyboard shortcuts' },
  ];

  const rowShortcuts: ShortcutRow[] = [
    { keys: ['E'], description: 'Edit expense title inline' },
    { keys: ['D'], description: 'Edit expense date inline' },
    { keys: ['P'], description: 'Change payer inline' },
    { keys: ['T'], description: 'Edit split inline' },
    { keys: ['A'], description: 'Edit amount inline' },
    { keys: ['S'], description: 'Settle expense share' },
  ];

  const popoverShortcuts: ShortcutRow[] = [
    { keys: ['E', 'X', 'P', 'I'], description: 'Equal, Exact, %, Itemized' },
    { keys: ['1–9'], description: 'Split: toggle member' },
    { keys: ['A', 'C'], description: 'Split: select all, clear' },
    { keys: ['F'], description: 'Split: include future members' },
    { keys: ['1–9'], description: 'Dropdown: pick item' },
    { keys: ['Type'], description: 'Dropdown: filter items' },
  ];
</script>

<Modal
  {open}
  {onClose}
  closeOnBack
  size="lg"
  title="Keyboard shortcuts"
  subtitle="Navigate, edit inline, and settle expenses without lifting your hands."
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

  <section class="sk-row-section">
    <div class="sk-heading-row">
      <h3 class="sk-heading">Hovered / Focused Row</h3>
      <span class="sk-heading-hint">Active only while hovering or focusing an expense row</span>
    </div>
    <div class="sk-row-grid">
      {#each rowShortcuts as item (item.description)}
        <div class="sk-row">
          <span class="sk-desc">{item.description}</span>
          <span class="sk-keys">
            {#each item.keys as key (key)}
              <kbd>{key}</kbd>
            {/each}
          </span>
        </div>
      {/each}
    </div>
  </section>

  <section class="sk-row-section">
    <div class="sk-heading-row">
      <h3 class="sk-heading">Split Editor &amp; Dropdowns</h3>
      <span class="sk-heading-hint">Active while open; split keys pause while typing an amount</span>
    </div>
    <div class="sk-row-grid">
      {#each popoverShortcuts as item (item.description)}
        <div class="sk-row">
          <span class="sk-desc">{item.description}</span>
          <span class="sk-keys">
            {#each item.keys as key (key)}
              <kbd>{key}</kbd>
            {/each}
          </span>
        </div>
      {/each}
    </div>
  </section>

  <p class="sk-note">
    <kbd>Esc</kbd> steps out cleanly: inline edit → overlay → selection → inspector → Balances → Groups sidebar
    (<kbd>↑</kbd> <kbd>↓</kbd> switch groups, <kbd>Enter</kbd> or <kbd>→</kbd> return to expenses).
  </p>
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

  .sk-row-section {
    margin-top: 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .sk-heading-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .sk-heading-row .sk-heading {
    padding-bottom: 0;
    border-bottom: none;
  }

  .sk-heading-hint {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .sk-row-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    column-gap: 24px;
    row-gap: 4px;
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

  .sk-note {
    margin-top: 14px;
    padding-top: 12px;
    border-top: 1px solid var(--border-subtle);
    font-size: 11.5px;
    line-height: 1.6;
    color: var(--ink-muted);
  }

  .sk-note kbd {
    margin: 0 1px;
    vertical-align: 1px;
  }

  @media (max-width: 600px) {
    .sk-grid,
    .sk-row-grid {
      grid-template-columns: 1fr;
      gap: 16px;
    }

    .sk-row-grid {
      row-gap: 4px;
    }

    .sk-heading-row {
      flex-direction: column;
      gap: 2px;
    }
  }
</style>
