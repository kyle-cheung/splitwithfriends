<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import { api } from '../api/client';
  import {
    appState,
    extractErrorMessage,
    getInitials,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
  }

  let { open, onClose }: Props = $props();

  let inviteToken = $state('');
  let loadingInvite = $state(false);
  let rotating = $state(false);
  let copied = $state(false);
  let errorMessage = $state('');

  let pendingNames = $state<string[]>([]);
  let placeholderName = $state('');
  let placeholderInputEl = $state<HTMLInputElement | null>(null);
  let addingMember = $state(false);

  let inviteBackfillCount = $state<number | null>(null);
  let includeInExisting = $state(true);

  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let activeGroup = $derived(appState.activeGroup);

  let shareUrl = $derived(
    inviteToken && typeof window !== 'undefined'
      ? `${window.location.origin}/join/${inviteToken}`
      : '',
  );

  let unclaimedCount = $derived(appState.members.filter((m) => !m.user_id).length);

  let fallbackBackfillCount = $derived(
    appState.expenses.filter(
      (e) =>
        !e.deleted_at &&
        e.split_type === 'equal' &&
        e.split_scope === 'all_group' &&
        e.splits.every((s) => s.member_id === e.paid_by_member_id || s.settled_minor === 0),
    ).length,
  );

  let backfillEligibleCount = $derived(
    inviteBackfillCount !== null ? inviteBackfillCount : fallbackBackfillCount,
  );

  function mergeUniqueNames(existing: string[], incoming: string[]): string[] {
    const seen = new Set(existing.map((n) => n.toLowerCase()));
    const next = [...existing];
    for (const raw of incoming) {
      const trimmed = raw.trim().slice(0, 60);
      if (!trimmed) continue;
      const lower = trimmed.toLowerCase();
      if (seen.has(lower)) continue;
      seen.add(lower);
      next.push(trimmed);
    }
    return next;
  }

  let allNamesToSubmit = $derived(
    mergeUniqueNames(pendingNames, placeholderName.split(/[,\r\n]+/)),
  );

  async function loadInvite(groupId: string): Promise<void> {
    loadingInvite = true;
    errorMessage = '';
    try {
      const res = await api.invites.get(groupId);
      inviteToken = res.invite_token;
      inviteBackfillCount =
        typeof res.backfill_eligible_expense_count === 'number'
          ? res.backfill_eligible_expense_count
          : null;
    } catch (err) {
      errorMessage = extractErrorMessage(err, 'Could not load invite link.');
    } finally {
      loadingInvite = false;
    }
  }

  $effect(() => {
    if (!open || !activeGroup) {
      copied = false;
      return;
    }
    inviteToken = activeGroup.invite_token ?? '';
    pendingNames = [];
    placeholderName = '';
    inviteBackfillCount = null;
    includeInExisting = true;
    loadInvite(activeGroup.id);
  });

  async function handleCopy(): Promise<void> {
    if (!shareUrl) return;
    try {
      await navigator.clipboard.writeText(shareUrl);
    } catch {
      // Fallback for non-secure contexts
      const input = document.createElement('textarea');
      input.value = shareUrl;
      input.style.position = 'fixed';
      input.style.opacity = '0';
      document.body.appendChild(input);
      input.select();
      document.execCommand('copy');
      document.body.removeChild(input);
    }

    copied = true;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copied = false;
    }, 2000);
    toast.success('Invite link copied');
  }

  async function handleRotate(): Promise<void> {
    if (!activeGroup || rotating) return;
    rotating = true;
    errorMessage = '';
    try {
      const res = await api.invites.rotate(activeGroup.id);
      inviteToken = res.invite_token;
      if (typeof res.backfill_eligible_expense_count === 'number') {
        inviteBackfillCount = res.backfill_eligible_expense_count;
      }
      copied = false;
      toast.info('Invite link rotated — previous link disabled');
    } catch (err) {
      errorMessage = extractErrorMessage(err, 'Could not rotate invite link.');
    } finally {
      rotating = false;
    }
  }

  function commitCurrentInputAsChips(): void {
    const parts = placeholderName.split(/[,\r\n]+/);
    pendingNames = mergeUniqueNames(pendingNames, parts);
    placeholderName = '';
  }

  function handlePlaceholderInput(e: Event & { currentTarget: HTMLInputElement }): void {
    const val = e.currentTarget.value;
    if (addingMember) return;
    if (/[,\r\n]/.test(val)) {
      const parts = val.split(/[,\r\n]/);
      const trailing = parts.pop() ?? '';
      pendingNames = mergeUniqueNames(pendingNames, parts);
      placeholderName = trailing.trimStart();
    }
  }

  function handlePlaceholderPaste(e: ClipboardEvent): void {
    if (addingMember) {
      e.preventDefault();
      return;
    }
    const pasted = e.clipboardData?.getData('text') ?? '';
    if (!/[,\r\n]/.test(pasted)) return;

    e.preventDefault();
    const input = placeholderInputEl;
    const start = input?.selectionStart ?? placeholderName.length;
    const end = input?.selectionEnd ?? placeholderName.length;
    const combined =
      placeholderName.slice(0, start) + pasted + placeholderName.slice(end);
    pendingNames = mergeUniqueNames(pendingNames, combined.split(/[,\r\n]+/));
    placeholderName = '';
    placeholderInputEl?.focus();
  }

  function handlePlaceholderKeydown(e: KeyboardEvent): void {
    if (addingMember) {
      if (e.key === 'Enter') {
        e.preventDefault();
      }
      return;
    }

    if (e.key === ',') {
      e.preventDefault();
      commitCurrentInputAsChips();
      return;
    }

    if (e.key === 'Enter' && e.shiftKey) {
      e.preventDefault();
      commitCurrentInputAsChips();
      return;
    }

    if (e.key === 'Enter') {
      e.preventDefault();
      void submitPlaceholders();
      return;
    }

    if (e.key === 'Backspace' && placeholderName === '' && pendingNames.length > 0) {
      e.preventDefault();
      pendingNames = pendingNames.slice(0, -1);
    }
  }

  function removePendingName(index: number): void {
    if (addingMember) return;
    pendingNames = pendingNames.filter((_, i) => i !== index);
    placeholderInputEl?.focus();
  }

  async function submitPlaceholders(): Promise<void> {
    if (!activeGroup || addingMember) return;
    const names = allNamesToSubmit;
    if (names.length === 0) {
      placeholderInputEl?.focus();
      return;
    }

    addingMember = true;
    try {
      await appState.addMembers(activeGroup.id, names, {
        backfillHistorical: backfillEligibleCount > 0 ? includeInExisting : false,
      });
      pendingNames = [];
      placeholderName = '';
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not add placeholder member'));
    } finally {
      addingMember = false;
      await tick();
      placeholderInputEl?.focus();
    }
  }

  function handleAddPlaceholder(e: SubmitEvent): void {
    e.preventDefault();
    void submitPlaceholders();
  }
</script>

<Modal
  {open}
  {onClose}
  title={activeGroup ? `Invite to ${activeGroup.name}` : 'Invite friends'}
  subtitle="Share this link so friends can join or claim a placeholder seat."
  size="md"
>
  <div class="inv-content">
    {#if errorMessage}
      <div class="inv-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>{errorMessage}</span>
      </div>
    {/if}

    <!-- Shareable Link -->
    <div class="inv-section">
      <div class="inv-label-row">
        <span class="inv-label">Shareable invite link</span>
        <button
          type="button"
          class="rotate-btn"
          disabled={loadingInvite || rotating || !activeGroup}
          onclick={handleRotate}
          title="Generate a new link and invalidate the old one"
        >
          <Icon name="refresh" size={12} />
          <span>{rotating ? 'Rotating...' : 'Rotate link'}</span>
        </button>
      </div>

      <div class="link-bar">
        <div class="link-input-wrap">
          <span class="link-icon" aria-hidden="true">
            <Icon name="link" size={13} />
          </span>
          <input
            class="link-input mono-num"
            type="text"
            readonly
            value={loadingInvite && !shareUrl ? 'Loading invite link...' : shareUrl}
            aria-label="Shareable invite link"
            onclick={(e) => (e.currentTarget as HTMLInputElement).select()}
          />
        </div>

        <button
          type="button"
          class="btn btn-primary copy-btn {copied ? 'copied' : ''}"
          disabled={!shareUrl || loadingInvite}
          onclick={handleCopy}
        >
          <Icon name={copied ? 'check' : 'copy'} size={13} />
          <span>{copied ? 'Copied!' : 'Copy link'}</span>
        </button>
      </div>
    </div>

    <!-- Quick Add Placeholder Member(s) -->
    <div class="inv-section">
      <label class="inv-label" for="inv-placeholder-input">
        Add placeholder members before inviting
      </label>
      <form class="placeholder-form" onsubmit={handleAddPlaceholder}>
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="chip-input-box {addingMember ? 'busy' : ''}"
          onclick={() => placeholderInputEl?.focus()}
        >
          {#each pendingNames as name, idx (name)}
            <span class="name-chip">
              <span>{name}</span>
              <button
                type="button"
                class="name-chip-remove"
                aria-label="Remove {name}"
                disabled={addingMember}
                onmousedown={(e) => e.preventDefault()}
                onclick={(e) => {
                  e.stopPropagation();
                  removePendingName(idx);
                }}
              >
                <Icon name="x" size={11} />
              </button>
            </span>
          {/each}
          <input
            bind:this={placeholderInputEl}
            id="inv-placeholder-input"
            class="chip-inline-input"
            type="text"
            bind:value={placeholderName}
            placeholder={pendingNames.length === 0 ? 'e.g. Eric, Jay (comma or Enter)' : 'Add another...'}
            maxlength={120}
            autocomplete="off"
            readonly={addingMember || !activeGroup}
            oninput={handlePlaceholderInput}
            onpaste={handlePlaceholderPaste}
            onkeydown={handlePlaceholderKeydown}
          />
        </div>
        <button
          type="submit"
          class="btn placeholder-submit-btn"
          disabled={addingMember || allNamesToSubmit.length === 0 || !activeGroup}
        >
          <Icon name="user-plus" size={13} />
          <span>
            {addingMember
              ? 'Adding...'
              : allNamesToSubmit.length > 1
                ? `Add ${allNamesToSubmit.length} seats`
                : 'Add seat'}
          </span>
        </button>
      </form>

      {#if backfillEligibleCount > 0}
        <label class="inv-backfill-toggle">
          <input
            type="checkbox"
            bind:checked={includeInExisting}
            disabled={addingMember || !activeGroup}
          />
          <span>
            Include in {backfillEligibleCount} existing "all group" equal
            {backfillEligibleCount === 1 ? 'expense' : 'expenses'}
          </span>
        </label>
      {/if}

      <p class="inv-help">
        Separate names with commas or paste a list—they can claim their seat when they open your link.
      </p>
    </div>

    <!-- Group Members List -->
    <div class="inv-section">
      <div class="inv-label-row">
        <span class="inv-label">Group members ({appState.members.length})</span>
        {#if unclaimedCount > 0}
          <span class="unclaimed-summary">
            {unclaimedCount} unclaimed {unclaimedCount === 1 ? 'seat' : 'seats'}
          </span>
        {/if}
      </div>

      <div class="inv-members">
        {#each appState.members as member (member.id)}
          <div class="inv-member-row">
            <span class="inv-avatar {!member.user_id ? 'unclaimed' : ''}">
              {getInitials(member.display_name)}
            </span>

            <div class="inv-member-meta">
              <span class="inv-member-name">
                {member.display_name}
                {#if member.user_id === appState.user?.id}
                  <span class="you-tag">(you)</span>
                {/if}
              </span>
              {#if getPaymentMethodLabel(member.payment_method)}
                <span class="pay-sub">{getPaymentMethodLabel(member.payment_method)}</span>
              {/if}
            </div>

            {#if member.user_id}
              <span class="status-pill claimed">
                <Icon name="check" size={11} strokeWidth={2.2} />
                <span>Claimed</span>
              </span>
            {:else}
              <span class="status-pill unclaimed">
                <span>Unclaimed seat</span>
              </span>
            {/if}
          </div>
        {/each}
      </div>
    </div>
  </div>

  {#snippet footer()}
    <button type="button" class="btn" onclick={onClose}>Done</button>
  {/snippet}
</Modal>

<style>
  .inv-content {
    display: flex;
    flex-direction: column;
    gap: 18px;
  }

  .inv-error {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
  }

  .inv-section {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .inv-label-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .inv-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .inv-help {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.4;
  }

  .rotate-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding: 2px 6px;
    border-radius: var(--radius-xs);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .rotate-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .link-bar {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .link-input-wrap {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 7px;
    height: 34px;
    padding: 0 9px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
  }

  .link-icon {
    color: var(--ink-muted);
    display: inline-flex;
    flex-shrink: 0;
  }

  .link-input {
    width: 100%;
    border: none;
    outline: none;
    background: transparent;
    font-size: 11.5px;
    color: var(--ink-primary);
  }

  .copy-btn {
    height: 34px;
    flex-shrink: 0;
  }

  .copy-btn.copied {
    background: var(--pos-ink);
    border-color: var(--pos-ink);
  }

  .placeholder-form {
    display: flex;
    align-items: flex-start;
    gap: 6px;
  }

  .chip-input-box {
    flex: 1;
    min-width: 0;
    min-height: 34px;
    padding: 4px 8px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
    cursor: text;
    transition:
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .chip-input-box:hover:not(:focus-within) {
    border-color: var(--border-strong);
  }

  .chip-input-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .chip-input-box.busy {
    background: var(--bg-sidebar);
  }

  .name-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 4px 0 8px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1;
    max-width: 100%;
  }

  .name-chip > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .name-chip-remove {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .name-chip-remove:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .chip-inline-input {
    flex: 1 1 90px;
    min-width: 72px;
    height: 24px;
    border: none;
    outline: none;
    background: transparent;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .chip-inline-input::placeholder {
    color: var(--ink-muted);
  }

  .placeholder-submit-btn {
    height: 34px;
    flex-shrink: 0;
  }

  .inv-backfill-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    font-size: 12px;
    color: var(--ink-secondary);
    line-height: 1.35;
    cursor: pointer;
    transition: border-color var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .inv-backfill-toggle:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .inv-backfill-toggle input[type='checkbox'] {
    width: 14px;
    height: 14px;
    accent-color: var(--action-primary);
    flex-shrink: 0;
    cursor: pointer;
  }

  .unclaimed-summary {
    font-size: 11px;
    font-weight: 500;
    color: var(--warn-ink);
  }

  .inv-members {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-canvas);
  }

  .inv-member-row {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 8px 11px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .inv-member-row:last-child {
    border-bottom: none;
  }

  .inv-avatar {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-primary);
    font-size: 10px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .inv-avatar.unclaimed {
    background: var(--bg-canvas);
    border-style: dashed;
    border-color: var(--border-strong);
    color: var(--ink-muted);
  }

  .inv-member-meta {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .inv-member-name {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .you-tag {
    font-weight: 400;
    color: var(--ink-muted);
    margin-left: 3px;
  }

  .pay-sub {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .status-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 7px;
    border-radius: var(--radius-full);
    font-size: 11px;
    font-weight: 500;
    flex-shrink: 0;
  }

  .status-pill.claimed {
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
  }

  .status-pill.unclaimed {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  @media (max-width: 767px) {
    .link-bar,
    .placeholder-form {
      flex-direction: column;
      align-items: stretch;
    }

    .link-input-wrap,
    .copy-btn,
    .placeholder-submit-btn {
      height: 44px;
    }

    .chip-input-box {
      min-height: 44px;
      padding: 6px 10px;
    }

    .chip-inline-input {
      height: 30px;
      font-size: 14px;
    }
  }
</style>
