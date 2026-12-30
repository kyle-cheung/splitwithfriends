<script lang="ts">
  import type { SplitEditor } from '../../splitEditor.svelte';
  import { splitProblem } from './splitSummary';

  interface Props {
    editor: SplitEditor;
    disabled: boolean;
    onDone: () => void;
  }

  let { editor, disabled, onDone }: Props = $props();

  let isExact = $derived(editor.activeType === 'exact');
  let problem = $derived(splitProblem(editor));
  let left = $derived(isExact ? editor.exactParsed.remaining : editor.pctParsed.remainingBps);
  let canAssignRest = $derived(
    left !== 0 && editor.selectedIds.length > 0 && (!isExact || editor.totalMinor > 0),
  );

  function assignRest(): void {
    if (isExact) editor.splitRemainderExact();
    else editor.splitRemainderPct();
  }
</script>

<div class="sf">
  <span class={['sf-left', { 'mono-num': problem, bad: problem }]} role="status">
    {problem ?? 'All assigned'}
  </span>
  {#if canAssignRest}
    <button type="button" class="sf-rest" {disabled} onclick={assignRest}>
      {left > 0 ? 'Split the rest' : 'Split evenly'}
    </button>
  {/if}
</div>
<button type="button" class="btn btn-primary sf-done" {disabled} onclick={onDone}>
  Done
</button>

<style>
  .sf {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: 1;
    min-width: 0;
  }

  .sf-left {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .sf-left.bad {
    color: var(--neg-ink);
  }

  .sf-rest {
    flex: none;
    height: 44px;
    font-size: 14px;
    font-weight: 500;
    color: var(--focus-ring);
  }

  .sf-done {
    flex: none;
    min-width: 92px;
    height: 44px;
    border-radius: 12px;
    font-size: 16px;
    font-weight: 600;
  }
</style>
