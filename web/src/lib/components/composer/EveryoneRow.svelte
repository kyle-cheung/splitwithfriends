<script lang="ts">
  import type { SplitEditor } from '../../splitEditor.svelte';
  import MemberCheckRow from './MemberCheckRow.svelte';

  let { editor }: { editor: SplitEditor } = $props();

  let count = $derived(editor.selectedIds.length);
</script>

<MemberCheckRow
  label="Everyone"
  quiet
  checked={editor.allSelected}
  mixed={!editor.allSelected && count > 0}
  onToggle={() => (editor.allSelected ? editor.clearAll() : editor.selectAll())}
>
  {#snippet trailing()}
    <span class="er-count mono-num">{count} of {editor.fullGroupMembers.length}</span>
  {/snippet}
</MemberCheckRow>

<style>
  .er-count {
    flex: none;
    font-size: 13px;
    color: var(--ink-secondary);
  }
</style>
