<script lang="ts">
  import { formatMinor } from '../../currency';
  import type { SplitEditor } from '../../splitEditor.svelte';
  import type { DefaultSplitType } from '../../types';
  import EveryoneRow from './EveryoneRow.svelte';
  import MemberCheckRow from './MemberCheckRow.svelte';
  import SplitModeTabs from './SplitModeTabs.svelte';

  interface Props {
    editor: SplitEditor;
    onSelectType: (type: DefaultSplitType) => void;
    onSelectItemized?: () => void;
  }

  let { editor, onSelectType, onSelectItemized }: Props = $props();

  let rows = $derived(
    editor.visibleMembers.map((member) => ({
      member,
      checked: editor.selectedSet.has(member.id),
    })),
  );
</script>

<!-- Equal split only: Exact and % need the keyboard, so they get their own view (SharesView) -->
<SplitModeTabs value={editor.activeType} onSelect={onSelectType} {onSelectItemized} />

<div class="spn-list">
  <EveryoneRow {editor} />
  {#each rows as { member, checked } (member.id)}
    <MemberCheckRow
      label={member.display_name}
      {checked}
      demoId="split-member-{member.id}"
      onToggle={() => editor.toggleMember(member.id)}
    >
      {#snippet trailing()}
        <span class="spn-share mono-num">
          {checked && editor.totalMinor > 0
            ? formatMinor(editor.equalShares.get(member.id) ?? 0, editor.currency)
            : '–'}
        </span>
      {/snippet}
    </MemberCheckRow>
  {/each}
  {#if editor.showFutureToggle}
    <MemberCheckRow
      label="Include future members"
      quiet
      checked={editor.includeFutureMembers}
      onToggle={() => editor.toggleFutureMembers()}
    />
  {/if}
</div>

<style>
  .spn-list {
    margin-top: 4px;
  }

  .spn-share {
    flex: none;
    font-size: 14px;
    color: var(--ink-secondary);
  }
</style>
