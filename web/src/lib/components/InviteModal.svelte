<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import { api } from '../api/client';
  import { formatMinor } from '../currency';
  import {
    appState,
    extractErrorMessage,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import { buildMemberBadgeMap, FALLBACK_MEMBER_BADGE } from '../memberBadges';
  import type { Expense } from '../types';
  import { focusInView } from '../focusInView';
  import { canShare, shareLink } from '../share';
  import { keepSheetOpen, onPlacementChange, placePopover } from '../overlays/popover';
  import { useOverlay } from '../overlays/stack.svelte';
  import { mobileViewport } from '../overlays/viewport';

  interface Props {
    open: boolean;
    expenses?: Expense[];
    onClose: () => void;
  }

  let { open, expenses, onClose }: Props = $props();

  const SHORT_MONTHS = [
    'Jan',
    'Feb',
    'Mar',
    'Apr',
    'May',
    'Jun',
    'Jul',
    'Aug',
    'Sep',
    'Oct',
    'Nov',
    'Dec',
  ];
  const MAX_TOOLTIP_ROWS = 8;
  const MAX_STACK_AVATARS = 6;
  const instanceId = Math.random().toString(36).slice(2, 8);
  const backfillCheckboxId = `inv-backfill-check-${instanceId}`;
  const backfillTooltipId = `inv-backfill-tooltip-${instanceId}`;
  const rosterPanelId = `inv-roster-panel-${instanceId}`;

  let inviteToken = $state('');
  let inviteUrl = $state('');
  let loadingInvite = $state(false);
  let rotating = $state(false);
  let confirmRotate = $state(false);
  let copied = $state(false);
  let errorMessage = $state('');
  let inviteReqSeq = 0;

  let pendingNames = $state<string[]>([]);
  let placeholderName = $state('');
  let chipBoxEl = $state<HTMLDivElement | null>(null);
  let placeholderInputEl = $state<HTMLInputElement | null>(null);
  let addingMember = $state(false);

  let inviteBackfillCount = $state<number | null>(null);
  let includeInExisting = $state(true);
  let rosterOpen = $state(false);

  let backfillTooltipOpen = $state(false);
  let backfillTooltipPinned = $state(false);
  let backfillTooltipAbove = $state(false);
  let backfillTooltipStyle = $state('');
  let backfillTriggerEl = $state<HTMLButtonElement | null>(null);
  let backfillTooltipEl = $state<HTMLDivElement | null>(null);
  let tooltipCloseTimer: ReturnType<typeof setTimeout> | null = null;

  // Back closes the tooltip before the sheet it was opened from.
  useOverlay(() => ({ open: open && backfillTooltipOpen, onClose: closeBackfillTooltip }));

  let copyTimer: ReturnType<typeof setTimeout> | null = null;
  let rotateConfirmTimer: ReturnType<typeof setTimeout> | null = null;

  let activeGroupId = $derived(appState.activeGroupId);
  let activeGroup = $derived(appState.activeGroup);
  let sourceExpenses = $derived(expenses ?? appState.expenses);

  function resolveInviteUrl(rawUrl: string, token: string): string {
    if (typeof window === 'undefined') return rawUrl;
    if (rawUrl) {
      try {
        return new URL(rawUrl, window.location.origin).toString();
      } catch {
        return rawUrl;
      }
    }
    return token ? `${window.location.origin}/join/${token}` : '';
  }

  let shareUrl = $derived(resolveInviteUrl(inviteUrl, inviteToken));

  let memberBadgeMap = $derived(buildMemberBadgeMap(appState.members));

  let unclaimedCount = $derived(appState.members.filter((m) => !m.user_id).length);
  let visibleStackMembers = $derived(appState.members.slice(0, MAX_STACK_AVATARS));
  let overflowMemberCount = $derived(
    Math.max(0, appState.members.length - MAX_STACK_AVATARS),
  );

  let eligibleExpenses = $derived(
    sourceExpenses.filter(
      (e) =>
        !e.deleted_at &&
        e.split_type === 'equal' &&
        e.split_scope === 'all_group' &&
        !appState.settlements.some((st) => st.expense_id === e.id && !st.voided_at),
    ),
  );

  let backfillEligibleCount = $derived(
    inviteBackfillCount !== null ? inviteBackfillCount : eligibleExpenses.length,
  );

  let visibleEligibleExpenses = $derived(eligibleExpenses.slice(0, MAX_TOOLTIP_ROWS));
  let remainingEligibleCount = $derived(
    Math.max(0, backfillEligibleCount - visibleEligibleExpenses.length),
  );

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function formatShortDate(isoDate: string): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(isoDate || '');
    if (!m) return isoDate || '';
    const monthIdx = Number(m[2]) - 1;
    const day = Number(m[3]);
    if (monthIdx < 0 || monthIdx > 11 || !day) return isoDate;
    return `${SHORT_MONTHS[monthIdx]} ${day}`;
  }

  function clearTooltipTimer(): void {
    if (tooltipCloseTimer !== null) {
      clearTimeout(tooltipCloseTimer);
      tooltipCloseTimer = null;
    }
  }

  function clearCopyTimer(): void {
    if (copyTimer !== null) {
      clearTimeout(copyTimer);
      copyTimer = null;
    }
  }

  function clearRotateConfirmTimer(): void {
    if (rotateConfirmTimer !== null) {
      clearTimeout(rotateConfirmTimer);
      rotateConfirmTimer = null;
    }
  }

  function cancelRotateConfirm(): void {
    clearRotateConfirmTimer();
    confirmRotate = false;
  }

  function updateBackfillTooltipPosition(): void {
    if (!backfillTriggerEl || !backfillTooltipOpen) return;
    const rect = backfillTriggerEl.getBoundingClientRect();
    const margin = 10;
    const gap = 6;
    const maxWidth = Math.min(312, window.innerWidth - margin * 2);
    const measuredWidth = backfillTooltipEl?.offsetWidth ?? maxWidth;
    const width = Math.min(Math.max(240, measuredWidth), maxWidth);

    const estimatedRows = Math.max(1, visibleEligibleExpenses.length);
    const estimatedHeight =
      backfillTooltipEl?.offsetHeight ??
      Math.min(290, 34 + estimatedRows * 26 + (remainingEligibleCount > 0 ? 24 : 0) + 12);

    // Anchor below the trigger so the Add people input above is never covered.
    // Only flip above the Add people input itself if below has critically little space.
    const placement = placePopover(
      { top: chipBoxEl ? chipBoxEl.getBoundingClientRect().top : rect.top, bottom: rect.bottom },
      { height: Math.min(estimatedHeight, 120), minHeight: 110, maxHeight: 300, margin, gap },
    );
    backfillTooltipAbove = placement.above;

    let left = rect.left - 12;
    left = Math.max(margin, Math.min(left, window.innerWidth - width - margin));

    backfillTooltipStyle = `left:${Math.round(left)}px;width:${Math.round(width)}px;${placement.css}`;
  }

  function openBackfillTooltip(): void {
    clearTooltipTimer();
    if (backfillEligibleCount <= 0) return;
    backfillTooltipOpen = true;
    updateBackfillTooltipPosition();
    void tick().then(() => updateBackfillTooltipPosition());
  }

  function closeBackfillTooltip(): void {
    clearTooltipTimer();
    backfillTooltipPinned = false;
    backfillTooltipOpen = false;
  }

  function scheduleCloseBackfillTooltip(): void {
    if (backfillTooltipPinned) return;
    clearTooltipTimer();
    tooltipCloseTimer = setTimeout(() => {
      tooltipCloseTimer = null;
      backfillTooltipOpen = false;
    }, 120);
  }

  function toggleBackfillTooltipPinned(): void {
    clearTooltipTimer();
    if (backfillTooltipOpen && backfillTooltipPinned) {
      closeBackfillTooltip();
      return;
    }
    if (backfillEligibleCount <= 0) return;
    backfillTooltipPinned = true;
    backfillTooltipOpen = true;
    updateBackfillTooltipPosition();
    void tick().then(() => updateBackfillTooltipPosition());
  }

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
    const seq = ++inviteReqSeq;
    loadingInvite = true;
    errorMessage = '';
    try {
      const res = await api.invites.get(groupId);
      if (seq !== inviteReqSeq || !open || appState.activeGroupId !== groupId) return;
      inviteToken = res.invite_token;
      inviteUrl = res.invite_url ?? '';
      inviteBackfillCount =
        typeof res.backfill_eligible_expense_count === 'number'
          ? res.backfill_eligible_expense_count
          : null;
    } catch (err) {
      if (seq !== inviteReqSeq || !open || appState.activeGroupId !== groupId) return;
      errorMessage = extractErrorMessage(err, 'Could not load invite link.');
    } finally {
      if (seq === inviteReqSeq) {
        loadingInvite = false;
      }
    }
  }

  $effect(() => {
    const groupId = activeGroupId;
    if (!open || !groupId) {
      inviteReqSeq += 1;
      loadingInvite = false;
      rotating = false;
      copied = false;
      clearCopyTimer();
      cancelRotateConfirm();
      closeBackfillTooltip();
      return;
    }
    inviteToken = '';
    inviteUrl = '';
    pendingNames = [];
    placeholderName = '';
    inviteBackfillCount = null;
    includeInExisting = true;
    rosterOpen = false;
    copied = false;
    clearCopyTimer();
    cancelRotateConfirm();
    closeBackfillTooltip();
    void loadInvite(groupId);

    return () => {
      clearCopyTimer();
      clearRotateConfirmTimer();
    };
  });

  // InviteModal is the sole owner of ⌘I / Ctrl+I while open.
  $effect(() => {
    if (!open) return;

    const handleCopyShortcut = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      if (
        (e.metaKey || e.ctrlKey) &&
        !e.shiftKey &&
        !e.altKey &&
        e.key.toLowerCase() === 'i'
      ) {
        if (document.querySelector('.ps-menu, .sp-popover, .im-backfill-tooltip')) return;
        e.preventDefault();
        e.stopPropagation();
        if (!shareUrl || loadingInvite || rotating) return;
        void handleCopy();
      }
    };

    window.addEventListener('keydown', handleCopyShortcut, true);
    return () => {
      window.removeEventListener('keydown', handleCopyShortcut, true);
    };
  });

  // Escape cancels pending two-click rotate confirmation without dismissing the modal.
  $effect(() => {
    if (!open || !confirmRotate) return;

    const handleRotateConfirmEscape = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation();
        cancelRotateConfirm();
      }
    };

    window.addEventListener('keydown', handleRotateConfirmEscape, true);
    return () => {
      window.removeEventListener('keydown', handleRotateConfirmEscape, true);
    };
  });

  $effect(() => {
    if (backfillEligibleCount <= 0 && backfillTooltipOpen) {
      closeBackfillTooltip();
    }
  });

  $effect(() => {
    if (!backfillTooltipOpen) return;

    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (backfillTriggerEl?.contains(target) || backfillTooltipEl?.contains(target)) {
        return;
      }
      closeBackfillTooltip();
      keepSheetOpen(e);
    };

    const handleEscapeCapture = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        e.stopImmediatePropagation();
        closeBackfillTooltip();
      }
    };

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleEscapeCapture, true);
    const stopFollowing = onPlacementChange(updateBackfillTooltipPosition);

    return () => {
      clearTooltipTimer();
      stopFollowing();
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleEscapeCapture, true);
    };
  });

  const sharingAvailable = canShare();

  async function handleShare(): Promise<void> {
    if (!shareUrl || loadingInvite || rotating) return;
    // The link is already loaded, so the tap's gesture is still live here.
    const result = await shareLink(shareUrl, `Join ${activeGroup?.name ?? 'my group'} on Receipt Club`);
    if (result === 'failed' || result === 'gesture-expired') {
      toast.error('Could not open sharing. Use Copy instead.');
    }
  }

  async function handleCopy(): Promise<void> {
    if (!shareUrl || loadingInvite || rotating) return;
    let copiedOk = false;
    try {
      await navigator.clipboard.writeText(shareUrl);
      copiedOk = true;
    } catch {
      // Fallback for non-secure contexts
      const input = document.createElement('textarea');
      input.value = shareUrl;
      input.style.position = 'fixed';
      input.style.opacity = '0';
      document.body.appendChild(input);
      input.select();
      copiedOk = document.execCommand('copy');
      document.body.removeChild(input);
    }

    if (!copiedOk) {
      toast.error('Copy failed — select the link and copy it');
      return;
    }

    copied = true;
    clearCopyTimer();
    copyTimer = setTimeout(() => {
      copied = false;
      copyTimer = null;
    }, 2000);
    toast.success('Invite link copied');
  }

  function handleRotateClick(): void {
    if (!activeGroupId || loadingInvite || rotating) return;
    if (!confirmRotate) {
      confirmRotate = true;
      clearRotateConfirmTimer();
      rotateConfirmTimer = setTimeout(() => {
        confirmRotate = false;
        rotateConfirmTimer = null;
      }, 4000);
      return;
    }
    void executeRotate();
  }

  async function executeRotate(): Promise<void> {
    const groupId = activeGroupId;
    if (!groupId || rotating) return;
    cancelRotateConfirm();
    const seq = ++inviteReqSeq;
    rotating = true;
    loadingInvite = false;
    errorMessage = '';
    try {
      const res = await api.invites.rotate(groupId);
      if (seq !== inviteReqSeq || !open || appState.activeGroupId !== groupId) return;
      inviteToken = res.invite_token;
      inviteUrl = res.invite_url ?? '';
      if (typeof res.backfill_eligible_expense_count === 'number') {
        inviteBackfillCount = res.backfill_eligible_expense_count;
      }
      copied = false;
      clearCopyTimer();
      toast.info('Invite link rotated — previous link disabled');
    } catch (err) {
      if (seq !== inviteReqSeq || !open || appState.activeGroupId !== groupId) return;
      errorMessage = extractErrorMessage(err, 'Could not rotate invite link.');
    } finally {
      if (seq === inviteReqSeq) {
        rotating = false;
      }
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
    focusInView(placeholderInputEl);
  }

  function handlePlaceholderKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return;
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
    focusInView(placeholderInputEl);
  }

  async function submitPlaceholders(): Promise<void> {
    if (!activeGroup || addingMember) return;
    const names = allNamesToSubmit;
    if (names.length === 0) {
      focusInView(placeholderInputEl);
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
      focusInView(placeholderInputEl);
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
  mobile="sheet"
  dirty={allNamesToSubmit.length > 0}
  busy={addingMember || rotating}
>
  <div class="inv-content">
    {#if errorMessage}
      <div class="inv-error" role="alert">
        <Icon name="alert-circle" size={14} />
        <span>{errorMessage}</span>
      </div>
    {/if}

    <!-- Shareable Invite Link Bar -->
    <div class="inv-field">
      <div class="inv-label-row">
        <span class="inv-label">Invite link</span>
        <button
          type="button"
          class="rotate-btn {rotating ? 'spinning' : ''} {confirmRotate ? 'confirming' : ''}"
          disabled={loadingInvite || rotating || !activeGroupId}
          onclick={handleRotateClick}
          onblur={cancelRotateConfirm}
          title={confirmRotate
            ? 'Click again to invalidate the current link and generate a new one'
            : 'Generate a new link and invalidate the old one'}
        >
          <span class="rotate-icon" aria-hidden="true">
            <Icon name="refresh" size={12} />
          </span>
          <span>
            {#if rotating}
              Rotating...
            {:else if confirmRotate}
              Confirm rotate?
            {:else}
              Rotate link
            {/if}
          </span>
        </button>
      </div>

      <div class="soft link-bar">
        <span class="link-icon" aria-hidden="true">
          <Icon name="link" size={13} />
        </span>
        <input
          class="link-url mono-num"
          type="text"
          readonly
          value={loadingInvite && !shareUrl ? 'Loading invite link...' : shareUrl}
          aria-label="Shareable invite link"
          onclick={(e) => (e.currentTarget as HTMLInputElement).select()}
        />
        <kbd class="link-kbd" aria-hidden="true">⌘I</kbd>
        {#if sharingAvailable}
          <button
            type="button"
            class="btn share-btn"
            disabled={!shareUrl || loadingInvite || rotating}
            onclick={handleShare}
          >
            <Icon name="share" size={13} />
            <span>Share</span>
          </button>
        {/if}
        <button
          type="button"
          class="btn btn-primary copy-btn {copied ? 'copied' : ''}"
          aria-keyshortcuts="Meta+I Control+I"
          disabled={!shareUrl || loadingInvite || rotating}
          onclick={handleCopy}
        >
          {#if copied}
            <Icon name="check" size={13} />
            <span>Copied</span>
          {:else}
            <span>Copy</span>
          {/if}
        </button>
      </div>
    </div>

    <!-- Add People Chip/Bubble Input + Quiet Backfill Line -->
    <form class="inv-field" onsubmit={handleAddPlaceholder}>
      <label class="inv-label" for="inv-placeholder-input">Add people</label>
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        bind:this={chipBoxEl}
        class="soft chip-box {addingMember ? 'busy' : ''}"
        onclick={(e) => {
          if (!(e.target as HTMLElement | null)?.closest('button')) {
            focusInView(placeholderInputEl);
          }
        }}
      >
        <div class="chip-flow">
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
            data-autofocus={mobileViewport.current ? undefined : ''}
            class="chip-inline-input"
            type="text"
            bind:value={placeholderName}
            placeholder={pendingNames.length === 0 ? 'Names, e.g. Eric, Jay' : 'Add another...'}
            maxlength={120}
            autocomplete="off"
            readonly={addingMember || !activeGroup}
            oninput={handlePlaceholderInput}
            onpaste={handlePlaceholderPaste}
            onkeydown={handlePlaceholderKeydown}
          />
        </div>

        {#if allNamesToSubmit.length > 0 || addingMember}
          <button
            type="submit"
            class="box-action"
            disabled={addingMember || allNamesToSubmit.length === 0 || !activeGroup}
          >
            {#if addingMember}
              Adding...
            {:else if allNamesToSubmit.length > 1}
              Add {allNamesToSubmit.length} seats ↵
            {:else}
              Add seat ↵
            {/if}
          </button>
        {/if}
      </div>

      {#if backfillEligibleCount > 0}
        <div class="inv-backfill-line">
          <label class="inv-backfill-check-label" for={backfillCheckboxId}>
            <input
              id={backfillCheckboxId}
              type="checkbox"
              bind:checked={includeInExisting}
              disabled={addingMember || !activeGroup}
            />
            <span>Also split across</span>
          </label>
          <button
            bind:this={backfillTriggerEl}
            type="button"
            class="im-backfill-trigger"
            aria-describedby={backfillTooltipOpen ? backfillTooltipId : undefined}
            aria-expanded={backfillTooltipOpen}
            onmouseenter={openBackfillTooltip}
            onmouseleave={scheduleCloseBackfillTooltip}
            onfocus={openBackfillTooltip}
            onblur={scheduleCloseBackfillTooltip}
            onclick={toggleBackfillTooltipPinned}
          >
            {backfillEligibleCount === 1
              ? '1 existing expense'
              : `${backfillEligibleCount} existing expenses`}
          </button>
        </div>
      {:else}
        <p class="inv-help">
          Separate names with commas or paste a list—friends claim seats from your invite link.
        </p>
      {/if}
    </form>

    <!-- Collapsible Avatar-Stack Member Roster -->
    <div class="roster-wrap">
      <button
        type="button"
        class="roster-toggle"
        aria-expanded={rosterOpen}
        aria-controls={rosterPanelId}
        onclick={() => (rosterOpen = !rosterOpen)}
      >
        <span class="avatar-stack" aria-hidden="true">
          {#each visibleStackMembers as member (member.id)}
            {const badge = $derived(memberBadgeMap.get(member.id) ?? FALLBACK_MEMBER_BADGE)}
            <span
              class="inv-avatar {!member.user_id ? 'unclaimed' : ''}"
              style={member.user_id ? badge.style : undefined}
            >
              {badge.initials}
            </span>
          {/each}
          {#if overflowMemberCount > 0}
            <span class="inv-avatar unclaimed">+{overflowMemberCount}</span>
          {/if}
        </span>

        <span class="roster-count">
          {appState.members.length}
          {appState.members.length === 1 ? 'member' : 'members'}
          {#if unclaimedCount > 0}
            <span class="roster-pending"> · {unclaimedCount} pending</span>
          {/if}
        </span>

        <span class="roster-chev {rosterOpen ? 'rotated' : ''}" aria-hidden="true">
          <Icon name="chevron-down" size={14} />
        </span>
      </button>

      <div
        id={rosterPanelId}
        class="roster-collapse {rosterOpen ? 'open' : ''}"
        inert={!rosterOpen}
      >
        <div class="roster-clip">
          <div class="roster-list">
            {#each appState.members as member (member.id)}
              {const badge = $derived(memberBadgeMap.get(member.id) ?? FALLBACK_MEMBER_BADGE)}
              <div class="inv-member-row">
                <span
                  class="inv-avatar {!member.user_id ? 'unclaimed' : ''}"
                  style={member.user_id ? badge.style : undefined}
                >
                  {badge.initials}
                </span>

                <div class="inv-member-meta">
                  <span class="inv-member-name">{member.display_name}</span>
                  {#if member.user_id === appState.user?.id}
                    <span class="inv-member-sub">you</span>
                  {/if}
                  {#if getPaymentMethodLabel(member.payment_method)}
                    <span class="inv-member-sub">
                      {getPaymentMethodLabel(member.payment_method)}
                    </span>
                  {/if}
                </div>

                {#if member.user_id}
                  <span class="inv-status claimed">
                    <Icon name="check" size={11} strokeWidth={2.2} />
                    <span>Claimed</span>
                  </span>
                {:else}
                  <span class="inv-status">
                    <span>Unclaimed seat</span>
                  </span>
                {/if}
              </div>
            {/each}
          </div>
        </div>
      </div>
    </div>
  </div>

  {#snippet footer({ close })}
    <button type="button" class="btn" disabled={addingMember || rotating} onclick={close}>Done</button>
  {/snippet}
</Modal>

{#if open && backfillTooltipOpen && backfillEligibleCount > 0}
  <div
    {@attach portal}
    bind:this={backfillTooltipEl}
    id={backfillTooltipId}
    role="tooltip"
    class="im-backfill-tooltip {backfillTooltipAbove ? 'above' : 'below'}"
    style={backfillTooltipStyle}
    onmouseenter={openBackfillTooltip}
    onmouseleave={scheduleCloseBackfillTooltip}
  >
    <div class="im-tt-header">
      <span class="im-tt-heading">Eligible expenses</span>
      <span class="im-tt-count mono-num">{backfillEligibleCount}</span>
    </div>

    {#if visibleEligibleExpenses.length > 0}
      <ul class="im-tt-list">
        {#each visibleEligibleExpenses as exp (exp.id)}
          <li class="im-tt-row">
            <span class="im-tt-title" title={exp.title}>{exp.title}</span>
            <span class="im-tt-date">{formatShortDate(exp.expense_date)}</span>
            <span class="im-tt-amount mono-num">
              {formatMinor(exp.settle_amount_minor, exp.settle_currency)}
            </span>
          </li>
        {/each}
      </ul>
    {/if}

    {#if remainingEligibleCount > 0}
      <div class="im-tt-more">
        {#if visibleEligibleExpenses.length === 0}
          {remainingEligibleCount} equal-split
          {remainingEligibleCount === 1 ? 'expense' : 'expenses'}
        {:else}
          +{remainingEligibleCount} more
        {/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .inv-content {
    display: flex;
    flex-direction: column;
    gap: 20px;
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

  .inv-field {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .inv-label-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 8px;
  }

  .inv-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .inv-help {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.45;
  }

  /* Soft surface controls (Design C: Notion / Apple Minimal Progressive) */
  .soft {
    background: var(--bg-subtle);
    border: 1px solid transparent;
    border-radius: var(--radius-md);
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .soft:hover {
    background: var(--bg-hover);
  }

  .soft:focus-within {
    background: var(--bg-canvas);
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  /* Quiet Rotate link text button */
  .rotate-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-muted);
    padding: 2px 6px;
    margin-right: -6px;
    border-radius: var(--radius-xs);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .rotate-btn:hover:not(:disabled) {
    background: var(--bg-subtle);
    color: var(--ink-primary);
  }

  .rotate-btn.confirming {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .rotate-btn.confirming:hover:not(:disabled) {
    background: var(--neg-border);
    color: var(--neg-ink);
  }

  .rotate-icon {
    display: inline-flex;
  }

  .rotate-btn.spinning .rotate-icon {
    animation: invSpin 650ms linear infinite;
  }

  @keyframes invSpin {
    to {
      transform: rotate(360deg);
    }
  }

  /* Compact shareable link bar with inline ⌘I hint and Copy button */
  .link-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 38px;
    padding: 0 4px 0 11px;
  }

  .link-icon {
    color: var(--ink-muted);
    display: inline-flex;
    flex-shrink: 0;
  }

  .link-url {
    flex: 1;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 11.5px;
    color: var(--ink-primary);
    text-overflow: ellipsis;
  }

  .link-kbd {
    min-width: auto;
    height: auto;
    padding: 0;
    border: none;
    background: transparent;
    box-shadow: none;
    font-family: var(--font-mono);
    font-size: 10.5px;
    font-weight: 400;
    color: var(--ink-muted);
    white-space: nowrap;
    flex-shrink: 0;
  }

  .copy-btn {
    height: 30px;
    min-width: 78px;
    padding: 0 12px;
    flex-shrink: 0;
  }

  .share-btn {
    height: 30px;
    flex-shrink: 0;
  }

  .copy-btn.copied,
  .copy-btn.copied:hover:not(:disabled) {
    background: var(--pos-ink);
    border-color: var(--pos-ink);
  }

  /* Chip / bubble input */
  .chip-box {
    display: flex;
    align-items: flex-end;
    gap: 6px;
    min-height: 36px;
    padding: 4px 4px 4px 9px;
    cursor: text;
  }

  .chip-box.busy {
    background: var(--bg-sidebar);
  }

  .chip-flow {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
  }

  .name-chip {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 24px;
    max-width: 100%;
    padding: 0 4px 0 9px;
    border-radius: var(--radius-full);
    background: var(--bg-canvas);
    box-shadow:
      var(--shadow-xs),
      0 0 0 1px var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1;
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
    width: 16px;
    height: 16px;
    border-radius: 50%;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .name-chip-remove:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .chip-inline-input {
    flex: 1 1 110px;
    min-width: 80px;
    height: 26px;
    border: none;
    outline: none;
    background: transparent;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .chip-inline-input::placeholder {
    color: var(--ink-muted);
  }

  .box-action {
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    font-size: 12px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    white-space: nowrap;
    flex-shrink: 0;
    background: var(--action-primary);
    color: var(--ink-inverse);
    transition: background var(--dur-fast) ease;
  }

  .box-action:hover:not(:disabled) {
    background: var(--action-primary-hover);
  }

  /* Quiet inline backfill row (zero boxed card) */
  .inv-backfill-line {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
    min-height: 22px;
    font-size: 12px;
    color: var(--ink-secondary);
    line-height: 1.4;
  }

  .inv-backfill-check-label {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
    color: inherit;
  }

  .inv-backfill-check-label:hover {
    color: var(--ink-primary);
  }

  .inv-backfill-check-label input[type='checkbox'] {
    width: 14px;
    height: 14px;
    accent-color: var(--action-primary);
    flex-shrink: 0;
    cursor: pointer;
  }

  .im-backfill-trigger {
    display: inline;
    padding: 0 1px;
    border: none;
    background: transparent;
    font: inherit;
    font-weight: 500;
    color: var(--ink-primary);
    text-decoration: underline dotted var(--ink-muted);
    text-decoration-thickness: 1.5px;
    text-underline-offset: 3px;
    cursor: help;
    border-radius: 3px;
    transition:
      color var(--dur-fast) ease,
      text-decoration-color var(--dur-fast) ease;
  }

  .im-backfill-trigger:hover,
  .im-backfill-trigger[aria-expanded='true'] {
    text-decoration-color: var(--ink-primary);
  }

  .im-backfill-trigger:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 1px;
    text-decoration-color: var(--focus-ring);
  }

  /* Portaled backfill tooltip */
  :global(.im-backfill-tooltip) {
    position: fixed;
    z-index: var(--z-popover);
    display: flex;
    flex-direction: column;
    background: var(--bg-elevated);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-popover);
    padding: 8px 11px;
    overflow-y: auto;
    overscroll-behavior: contain;
    animation: imTooltipPopIn 110ms var(--ease-out);
  }

  :global(.im-backfill-tooltip.above) {
    transform-origin: bottom left;
  }

  :global(.im-backfill-tooltip.below) {
    transform-origin: top left;
  }

  @keyframes imTooltipPopIn {
    from {
      opacity: 0;
      transform: translateY(2px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.im-tt-header) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding-bottom: 6px;
    margin-bottom: 4px;
    border-bottom: 1px solid var(--border-subtle);
  }

  :global(.im-tt-heading) {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  :global(.im-tt-count) {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    padding: 1px 6px;
    border-radius: var(--radius-full);
  }

  :global(.im-tt-list) {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  :global(.im-tt-row) {
    display: flex;
    align-items: baseline;
    gap: 8px;
    padding: 3px 0;
    font-size: 12px;
    line-height: 1.35;
  }

  :global(.im-tt-title) {
    flex: 1;
    min-width: 0;
    color: var(--ink-primary);
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.im-tt-date) {
    font-size: 11px;
    color: var(--ink-muted);
    flex-shrink: 0;
    white-space: nowrap;
  }

  :global(.im-tt-amount) {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-primary);
    flex-shrink: 0;
    white-space: nowrap;
    text-align: right;
  }

  :global(.im-tt-more) {
    margin-top: 4px;
    padding-top: 5px;
    border-top: 1px solid var(--border-subtle);
    font-size: 11px;
    color: var(--ink-muted);
  }

  /* Collapsible avatar-stack member roster (Design C) */
  .roster-wrap {
    margin-top: -6px;
  }

  .roster-toggle {
    display: flex;
    align-items: center;
    gap: 10px;
    width: calc(100% + 16px);
    margin: 0 -8px;
    padding: 7px 8px;
    border-radius: var(--radius-md);
    text-align: left;
    transition: background var(--dur-fast) ease;
  }

  .roster-toggle:hover {
    background: var(--bg-sidebar);
  }

  .roster-toggle:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 1px;
  }

  .avatar-stack {
    display: flex;
    align-items: center;
    flex-shrink: 0;
  }

  .inv-avatar {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 9.5px;
    font-weight: 600;
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px solid var(--av-ring);
  }

  .inv-avatar.unclaimed {
    background: var(--bg-canvas);
    border: 1px dashed var(--border-strong);
    color: var(--ink-secondary);
  }

  .avatar-stack .inv-avatar {
    box-shadow: 0 0 0 2px var(--bg-canvas);
  }

  .avatar-stack .inv-avatar + .inv-avatar {
    margin-left: -4px;
  }

  .roster-count {
    flex: 1;
    min-width: 0;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .roster-pending {
    font-weight: 400;
    color: var(--ink-muted);
  }

  .roster-chev {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: transform var(--dur-normal) var(--ease-out);
  }

  .roster-chev.rotated {
    transform: rotate(180deg);
  }

  .roster-collapse {
    display: grid;
    grid-template-rows: 0fr;
    opacity: 0;
    visibility: hidden;
    transition:
      grid-template-rows 220ms var(--ease-out),
      opacity var(--dur-normal) ease,
      visibility 0s 220ms;
  }

  .roster-collapse.open {
    grid-template-rows: 1fr;
    opacity: 1;
    visibility: visible;
    transition:
      grid-template-rows 220ms var(--ease-out),
      opacity var(--dur-normal) ease,
      visibility 0s;
  }

  .roster-clip {
    overflow: hidden;
    min-height: 0;
  }

  .roster-list {
    max-height: 232px;
    overflow-y: auto;
    padding-top: 4px;
  }

  .inv-member-row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 5px 0;
  }

  .inv-member-meta {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: baseline;
    gap: 7px;
  }

  .inv-member-name {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .inv-member-sub {
    font-size: 11px;
    color: var(--ink-muted);
    white-space: nowrap;
    flex-shrink: 0;
  }

  .inv-status {
    font-size: 11px;
    color: var(--ink-muted);
    display: inline-flex;
    align-items: center;
    gap: 4px;
    white-space: nowrap;
    flex-shrink: 0;
  }

  .inv-status.claimed {
    color: var(--pos-ink);
  }

  @media (max-width: 767px) {
    .link-bar {
      min-height: 48px;
      height: auto;
      padding: 2px 2px 2px 11px;
    }

    .link-kbd {
      display: none;
    }

    .copy-btn {
      height: 44px;
      min-width: 76px;
    }

    .share-btn {
      height: 44px;
    }

    .link-url {
      height: 44px;
    }

    .chip-box {
      min-height: 48px;
      padding: 1px 4px 1px 10px;
    }

    .chip-inline-input {
      height: 44px;
      font-size: 16px;
    }

    .chip-flow {
      row-gap: 0;
    }

    .name-chip {
      height: 34px;
      margin: 5px 0;
      padding-right: 0;
      gap: 0;
    }

    .name-chip-remove {
      width: 44px;
      height: 44px;
    }

    .inv-backfill-check-label,
    .im-backfill-trigger {
      min-height: 44px;
    }

    .box-action {
      height: 40px;
      margin-bottom: 2px;
      padding: 0 12px;
    }

    .inv-backfill-line {
      min-height: 44px;
    }

    .roster-toggle {
      min-height: 44px;
    }

    .rotate-btn {
      min-height: 44px;
      padding: 0 8px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .soft,
    .roster-collapse,
    .roster-chev,
    .rotate-btn,
    .rotate-btn.spinning .rotate-icon,
    .box-action,
    .roster-toggle {
      transition: none;
      animation: none;
    }
  }
</style>
