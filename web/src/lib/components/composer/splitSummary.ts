import { formatMinor } from '../../currency';
import type { SplitEditor } from '../../splitEditor.svelte';
import { formatBpsToPercentString } from '../../splitMath';

/** What stops the split from being saved, short enough for a button. Null when it adds up. */
export function splitProblem(editor: SplitEditor): string | null {
  if (editor.selectedIds.length === 0) return 'Pick people';

  if (editor.activeType === 'exact') {
    const { hasInvalidInput, remaining } = editor.exactParsed;
    if (hasInvalidInput) return 'Check amounts';
    if (remaining === 0) return null;
    return `${formatMinor(Math.abs(remaining), editor.currency)} ${remaining > 0 ? 'left' : 'over'}`;
  }

  if (editor.activeType === 'percentage') {
    const { hasInvalidInput, remainingBps } = editor.pctParsed;
    if (hasInvalidInput) return 'Check percentages';
    if (remainingBps === 0) return null;
    return `${formatBpsToPercentString(Math.abs(remainingBps))}% ${remainingBps > 0 ? 'left' : 'over'}`;
  }

  return null;
}

export function splitButtonLabel(editor: SplitEditor): string {
  const problem = splitProblem(editor);
  if (problem) return problem;
  if (editor.activeType === 'exact') return 'Exact';
  if (editor.activeType === 'percentage') return 'By %';
  return editor.allSelected
    ? 'Equally'
    : `Equally, ${editor.selectedIds.length} of ${editor.fullGroupMembers.length}`;
}
