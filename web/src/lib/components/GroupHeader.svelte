<script lang="ts">
  import { tick } from 'svelte';
  import EmojiPickerPopover from './EmojiPickerPopover.svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { CURRENCY_LIST } from '../currency';
  import { inferGroupEmoji, resolveGroupEmoji } from '../groupEmoji';
  import { buildMemberBadgeMap, FALLBACK_MEMBER_BADGE } from '../memberBadges';
  import {
    appState,
    extractErrorMessage,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    DefaultSplitType,
    Group,
    GroupMember,
    UpdateGroupPayload,
  } from '../types';

  interface Props {
    onOpenInvite: () => void;
    onOpenMobileMenu: () => void;
    onOpenMobileBalances: () => void;
    onToggleBalances?: () => void;
  }

  let { onOpenInvite, onOpenMobileMenu, onOpenMobileBalances, onToggleBalances }: Props = $props();

  const SPLIT_MODES: Array<{ value: DefaultSplitType; label: string; shortLabel: string }> = [
    { value: 'equal', label: 'Equal', shortLabel: 'Equal' },
    { value: 'exact', label: 'Exact', shortLabel: 'Exact' },
    { value: 'percentage', label: 'Percentage', shortLabel: 'Percent' },
  ];

  const allCurrencyOptions: PopoverSelectOption[] = CURRENCY_LIST.map((c) => ({
    value: c.code,
    label: c.code,
    sublabel: c.name,
    badge: c.symbol.trim(),
  }));

  // Emoji Picker Popover state
  let emojiOpen = $state(false);
  let emojiTriggerEl = $state<HTMLButtonElement | null>(null);
  let optimisticEmoji = $state<{ groupId: string; value: string } | null>(null);

  // Inline Group Title editing state
  let editingTitle = $state(false);
  let titleDraft = $state('');
  let savingTitle = $state(false);
  let optimisticTitle = $state<{ groupId: string; value: string } | null>(null);
  let titleBtnEl = $state<HTMLButtonElement | null>(null);
  let titleInputEl = $state<HTMLInputElement | null>(null);
  let titleEditGuarded = false;

  // Group Settings Popover state (instant auto-save)
  let defaultsOpen = $state(false);
  let defaultsTriggerEl = $state<HTMLButtonElement | null>(null);
  let defaultsPopoverEl = $state<HTMLDivElement | null>(null);
  let splitGroupEl = $state<HTMLDivElement | null>(null);
  let defaultsStyle = $state('');

  let optDefaultCurrency = $state('USD');
  let optAvailableCurrencies = $state<string[]>(['USD']);
  let optSplitType = $state<DefaultSplitType>('equal');
  let optSimplifyDebts = $state(true);
  let defaultsError = $state('');
  let saveState = $state<'idle' | 'saving' | 'saved'>('idle');
  let summaryFlashText = $state<string | null>(null);

  let savedIndicatorTimer: ReturnType<typeof setTimeout> | null = null;
  let summaryFlashTimer: ReturnType<typeof setTimeout> | null = null;
  let pendingSettingsOps = 0;
  let settingsQueue: Promise<void> = Promise.resolve();
  let settingsEpoch = 0;
  let lastGroupId: string | null = null;

  // Members Popover state
  let membersOpen = $state(false);
  let membersTriggerEl = $state<HTMLButtonElement | null>(null);
  let membersPopoverEl = $state<HTMLDivElement | null>(null);
  let membersStyle = $state('');

  let newMemberName = $state('');
  let addingMember = $state(false);
  let removingMemberId = $state<string | null>(null);

  let activeGroup = $derived(appState.activeGroup);
  let memberBadgeMap = $derived(buildMemberBadgeMap(appState.members));
  let visibleMembers = $derived(appState.members.slice(0, 4));
  let overflowCount = $derived(Math.max(0, appState.members.length - 4));
  let balancesActive = $derived(appState.rightPanelMode === 'balances');

  let displayedTitle = $derived.by(() => {
    if (!activeGroup) return '';
    if (optimisticTitle && optimisticTitle.groupId === activeGroup.id) {
      return optimisticTitle.value;
    }
    return activeGroup.name;
  });

  let selectedEmoji = $derived.by(() => {
    if (!activeGroup) return '';
    if (optimisticEmoji && optimisticEmoji.groupId === activeGroup.id) {
      return optimisticEmoji.value.trim();
    }
    return activeGroup.emoji?.trim() ?? '';
  });

  let autoEmoji = $derived(
    activeGroup ? inferGroupEmoji(displayedTitle || activeGroup.name, activeGroup.id) : '',
  );

  let resolvedEmoji = $derived.by(() => {
    if (!activeGroup) return '';
    if (optimisticEmoji && optimisticEmoji.groupId === activeGroup.id) {
      return optimisticEmoji.value.trim() || autoEmoji;
    }
    return resolveGroupEmoji({
      id: activeGroup.id,
      name: displayedTitle || activeGroup.name,
      emoji: activeGroup.emoji,
    });
  });

  let extraCurrencyCount = $derived(Math.max(0, optAvailableCurrencies.length - 1));

  let displayedSplitShortLabel = $derived(
    SPLIT_MODES.find((m) => m.value === optSplitType)?.shortLabel ?? 'Equal',
  );

  let headerDefaultsSummary = $derived.by(() => {
    const cur =
      extraCurrencyCount > 0
        ? `${optDefaultCurrency} +${extraCurrencyCount}`
        : optDefaultCurrency;
    const mode = SPLIT_MODES.find((m) => m.value === optSplitType)?.label ?? 'Equal';
    const debtMode = optSimplifyDebts ? 'Simplified' : 'Direct';
    return `${cur} · ${mode} · ${debtMode}`;
  });

  let settingsAriaSummary = $derived.by(() => {
    const cur =
      extraCurrencyCount > 0
        ? `${optDefaultCurrency} plus ${extraCurrencyCount} more`
        : optDefaultCurrency;
    const simp = optSimplifyDebts ? 'Simplify debts on' : 'Simplify debts off';
    return `${cur}, ${displayedSplitShortLabel} split, ${simp}`;
  });

  let remainingCurrencyOptions = $derived<PopoverSelectOption[]>(
    allCurrencyOptions.filter((opt) => !optAvailableCurrencies.includes(opt.value)),
  );

  function syncOptimisticFromGroup(group: Group | null): void {
    if (!group) return;
    optDefaultCurrency = group.default_currency;
    const avail =
      group.available_currencies && group.available_currencies.length > 0
        ? group.available_currencies
        : [group.default_currency];
    optAvailableCurrencies = Array.from(new Set([group.default_currency, ...avail]));
    optSplitType = group.default_split_type;
    optSimplifyDebts = group.simplify_debts;
  }

  // Keep optimistic settings synchronized with activeGroup and cleanly reset on group switch
  $effect(() => {
    const group = activeGroup;
    const gid = group?.id ?? null;

    if (gid !== lastGroupId) {
      lastGroupId = gid;
      settingsEpoch++;
      pendingSettingsOps = 0;
      if (savedIndicatorTimer) {
        clearTimeout(savedIndicatorTimer);
        savedIndicatorTimer = null;
      }
      if (summaryFlashTimer) {
        clearTimeout(summaryFlashTimer);
        summaryFlashTimer = null;
      }
      summaryFlashText = null;
      saveState = 'idle';
      defaultsError = '';
      emojiOpen = false;
      defaultsOpen = false;
      membersOpen = false;
      if (editingTitle) {
        titleEditGuarded = true;
        editingTitle = false;
      }
      titleDraft = group?.name ?? '';
      syncOptimisticFromGroup(group);
      return;
    }

    if (group && pendingSettingsOps === 0) {
      syncOptimisticFromGroup(group);
    }
  });

  // Clean up saved status & summary flash timers on unmount
  $effect(() => {
    return () => {
      if (savedIndicatorTimer) {
        clearTimeout(savedIndicatorTimer);
        savedIndicatorTimer = null;
      }
      if (summaryFlashTimer) {
        clearTimeout(summaryFlashTimer);
        summaryFlashTimer = null;
      }
    };
  });

  function triggerSummaryFlash(customText?: string): void {
    if (summaryFlashTimer) {
      clearTimeout(summaryFlashTimer);
      summaryFlashTimer = null;
    }
    summaryFlashText = customText ?? headerDefaultsSummary;
    summaryFlashTimer = setTimeout(() => {
      summaryFlashText = null;
      summaryFlashTimer = null;
    }, 1800);
  }

  function badgeFor(memberId: string) {
    return memberBadgeMap.get(memberId) ?? FALLBACK_MEMBER_BADGE;
  }

  function stackAvatarStyle(member: GroupMember): string {
    const b = badgeFor(member.id);
    return member.user_id
      ? `background: ${b.bg}; color: ${b.fg}; box-shadow: 0 0 0 1px ${b.ring};`
      : `background: ${b.bg}; color: ${b.fg}; border-color: ${b.ring};`;
  }

  function memberAvatarStyle(member: GroupMember): string {
    const b = badgeFor(member.id);
    return `background: ${b.bg}; color: ${b.fg}; border-color: ${b.ring};`;
  }

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function computePopoverStyle(
    trigger: HTMLElement | null,
    width: number,
    align: 'left' | 'right',
  ): string {
    const margin = 12;
    const clampedWidth = Math.min(width, window.innerWidth - margin * 2);
    if (!trigger) {
      const left = Math.max(margin, Math.round((window.innerWidth - clampedWidth) / 2));
      return `left:${left}px;top:62px;width:${Math.round(clampedWidth)}px;`;
    }
    const rect = trigger.getBoundingClientRect();
    let left = align === 'right' ? rect.right - clampedWidth : rect.left;
    left = Math.max(margin, Math.min(left, window.innerWidth - clampedWidth - margin));
    const top = Math.max(margin, Math.min(rect.bottom + 6, window.innerHeight - 160));
    return `left:${Math.round(left)}px;top:${Math.round(top)}px;width:${Math.round(clampedWidth)}px;`;
  }

  // --- Emoji Picker ---
  function toggleEmojiPopover(): void {
    if (!activeGroup) return;
    if (emojiOpen) {
      emojiOpen = false;
      return;
    }
    defaultsOpen = false;
    membersOpen = false;
    if (editingTitle) {
      void commitTitleEdit();
    }
    emojiOpen = true;
  }

  function handleCloseEmoji(returnFocus = false): void {
    emojiOpen = false;
    if (returnFocus) {
      emojiTriggerEl?.focus({ preventScroll: true });
    }
  }

  async function handleSelectEmoji(emoji: string): Promise<void> {
    const group = activeGroup;
    emojiOpen = false;
    if (!group) return;

    const nextEmoji = emoji.trim();
    const currentEmoji = group.emoji?.trim() ?? '';
    if (nextEmoji === currentEmoji) return;

    const targetGroupId = group.id;
    optimisticEmoji = { groupId: targetGroupId, value: nextEmoji };
    try {
      await appState.updateGroup(targetGroupId, { emoji: nextEmoji }, { silent: true });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update group emoji'));
    } finally {
      if (optimisticEmoji?.groupId === targetGroupId) {
        optimisticEmoji = null;
      }
    }
  }

  // --- Inline Group Title Editing ---
  async function startEditingTitle(): Promise<void> {
    if (!activeGroup || editingTitle) return;
    emojiOpen = false;
    defaultsOpen = false;
    membersOpen = false;
    titleDraft = displayedTitle || activeGroup.name;
    titleEditGuarded = false;
    editingTitle = true;
    await tick();
    titleInputEl?.focus({ preventScroll: true });
    titleInputEl?.select();
  }

  function cancelTitleEdit(restoreFocus = false): void {
    titleEditGuarded = true;
    editingTitle = false;
    titleDraft = activeGroup?.name ?? '';
    if (restoreFocus) {
      void tick().then(() => {
        titleBtnEl?.focus({ preventScroll: true });
      });
    }
  }

  async function commitTitleEdit(): Promise<void> {
    if (!editingTitle || titleEditGuarded || savingTitle) return;
    titleEditGuarded = true;
    const group = activeGroup;
    const trimmed = titleDraft.trim();
    editingTitle = false;

    if (!group || !trimmed || trimmed === group.name) {
      titleDraft = group?.name ?? '';
      return;
    }

    const targetGroupId = group.id;
    optimisticTitle = { groupId: targetGroupId, value: trimmed };
    savingTitle = true;
    try {
      await appState.updateGroup(targetGroupId, { name: trimmed }, { silent: true });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not rename group'));
    } finally {
      if (optimisticTitle?.groupId === targetGroupId) {
        optimisticTitle = null;
      }
      savingTitle = false;
    }
  }

  function handleTitleKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (e.key === 'Enter') {
      e.preventDefault();
      void commitTitleEdit();
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      cancelTitleEdit(true);
    }
  }

  function handleTitleBlur(): void {
    if (!titleEditGuarded) {
      void commitTitleEdit();
    }
  }

  // --- Group Settings Popover (Instant Auto-Save) ---
  export async function openGroupDefaults(): Promise<void> {
    if (!activeGroup) return;
    emojiOpen = false;
    membersOpen = false;
    if (editingTitle) {
      void commitTitleEdit();
    }
    if (pendingSettingsOps === 0) {
      syncOptimisticFromGroup(activeGroup);
    }
    defaultsError = '';
    defaultsOpen = true;
    await tick();
    defaultsStyle = computePopoverStyle(defaultsTriggerEl, 344, 'left');
  }

  async function toggleDefaultsPopover(): Promise<void> {
    if (!activeGroup) return;
    if (defaultsOpen) {
      defaultsOpen = false;
      return;
    }
    await openGroupDefaults();
  }

  function enqueueSettingsUpdate(payload: UpdateGroupPayload, flashMessage?: string): void {
    const group = activeGroup;
    if (!group) return;
    const targetGroupId = group.id;
    const epoch = settingsEpoch;

    defaultsError = '';
    if (savedIndicatorTimer) {
      clearTimeout(savedIndicatorTimer);
      savedIndicatorTimer = null;
    }
    pendingSettingsOps++;
    saveState = 'saving';
    triggerSummaryFlash(flashMessage);

    settingsQueue = settingsQueue
      .catch(() => {})
      .then(async () => {
        try {
          await appState.updateGroup(targetGroupId, payload, { silent: true });
          if (epoch !== settingsEpoch) return;
          pendingSettingsOps = Math.max(0, pendingSettingsOps - 1);
          if (pendingSettingsOps === 0) {
            syncOptimisticFromGroup(appState.activeGroup);
            saveState = 'saved';
            savedIndicatorTimer = setTimeout(() => {
              if (epoch === settingsEpoch && pendingSettingsOps === 0) {
                saveState = 'idle';
              }
            }, 1600);
          }
        } catch (err) {
          if (epoch !== settingsEpoch) return;
          pendingSettingsOps = Math.max(0, pendingSettingsOps - 1);
          defaultsError = extractErrorMessage(err, 'Could not save group settings.');
          if (pendingSettingsOps === 0) {
            saveState = 'idle';
            syncOptimisticFromGroup(appState.activeGroup);
          }
        }
      });
  }

  function handleDefaultCurrencyChange(code: string): void {
    if (!activeGroup || code === optDefaultCurrency) return;
    const nextAvailable = Array.from(
      new Set([code, ...optAvailableCurrencies.filter((c) => c !== code)]),
    );
    optDefaultCurrency = code;
    optAvailableCurrencies = nextAvailable;
    enqueueSettingsUpdate({
      default_currency: code,
      available_currencies: nextAvailable,
    });
  }

  function handleAddCurrency(code: string): void {
    if (!activeGroup || optAvailableCurrencies.includes(code)) return;
    const nextAvailable = [...optAvailableCurrencies, code];
    optAvailableCurrencies = nextAvailable;
    enqueueSettingsUpdate(
      {
        available_currencies: nextAvailable,
      },
      `${nextAvailable.join(' · ')} available`,
    );
  }

  function handleRemoveCurrency(code: string): void {
    if (!activeGroup || code === optDefaultCurrency) return;
    if (!optAvailableCurrencies.includes(code)) return;
    const nextAvailable = optAvailableCurrencies.filter((c) => c !== code);
    optAvailableCurrencies = nextAvailable;
    enqueueSettingsUpdate(
      {
        available_currencies: nextAvailable,
      },
      `${nextAvailable.join(' · ')} available`,
    );
  }

  function handleSplitTypeChange(mode: DefaultSplitType): void {
    if (!activeGroup || mode === optSplitType) return;
    optSplitType = mode;
    enqueueSettingsUpdate({
      default_split_type: mode,
    });
  }

  function handleSplitKeydown(e: KeyboardEvent): void {
    const step =
      e.key === 'ArrowRight' || e.key === 'ArrowDown'
        ? 1
        : e.key === 'ArrowLeft' || e.key === 'ArrowUp'
          ? -1
          : 0;
    if (!step) return;

    e.preventDefault();
    const idx = SPLIT_MODES.findIndex((m) => m.value === optSplitType);
    const nextIdx = (idx + step + SPLIT_MODES.length) % SPLIT_MODES.length;
    handleSplitTypeChange(SPLIT_MODES[nextIdx].value);

    void tick().then(() => {
      splitGroupEl
        ?.querySelector<HTMLButtonElement>('[aria-checked="true"]')
        ?.focus({ preventScroll: true });
    });
  }

  function handleSimplifyDebtsToggle(): void {
    if (!activeGroup) return;
    const next = !optSimplifyDebts;
    optSimplifyDebts = next;
    enqueueSettingsUpdate({
      simplify_debts: next,
    });
  }

  // --- Members Popover ---
  async function toggleMembersPopover(): Promise<void> {
    if (!activeGroup) return;
    if (membersOpen) {
      membersOpen = false;
      return;
    }
    emojiOpen = false;
    defaultsOpen = false;
    newMemberName = '';
    membersOpen = true;
    await tick();
    membersStyle = computePopoverStyle(membersTriggerEl, 320, 'right');
  }

  async function handleAddMember(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!activeGroup || addingMember) return;
    const trimmed = newMemberName.trim();
    if (!trimmed) return;
    addingMember = true;
    try {
      await appState.addMember(activeGroup.id, { display_name: trimmed });
      newMemberName = '';
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not add member'));
    } finally {
      addingMember = false;
    }
  }

  async function handleRemoveMember(member: GroupMember): Promise<void> {
    if (!activeGroup || removingMemberId) return;
    removingMemberId = member.id;
    try {
      await appState.removeMember(activeGroup.id, member.id);
    } catch (err) {
      toast.error(extractErrorMessage(err, `Could not remove ${member.display_name}`));
    } finally {
      removingMemberId = null;
    }
  }

  function canRemoveMember(member: GroupMember): boolean {
    if (!appState.user) return false;
    if (member.user_id === appState.user.id) return false;
    if (member.role === 'owner') return false;
    return true;
  }

  function handleBalancesClick(): void {
    if (window.innerWidth < 768) {
      onOpenMobileBalances();
    } else if (onToggleBalances) {
      onToggleBalances();
    } else if (appState.rightPanelMode === 'balances') {
      appState.setRightPanelMode('hidden');
    } else {
      appState.setRightPanelMode('balances');
    }
  }

  // Close popovers on outside click, Escape, or resize
  $effect(() => {
    if (!defaultsOpen && !membersOpen) return;

    const handlePointerDown = (e: PointerEvent) => {
      const target = e.target as Element | null;
      if (!target) return;
      // Do not close parent popover when interacting with portaled sub-popovers.
      if (target.closest?.('.ps-menu, .ep-popover')) return;

      if (defaultsOpen) {
        if (!defaultsTriggerEl?.contains(target) && !defaultsPopoverEl?.contains(target)) {
          defaultsOpen = false;
        }
      }
      if (membersOpen) {
        if (!membersTriggerEl?.contains(target) && !membersPopoverEl?.contains(target)) {
          membersOpen = false;
        }
      }
    };

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector('.ps-menu, .ep-popover')) return;
        e.preventDefault();
        e.stopPropagation();
        const wasDefaults = defaultsOpen;
        const wasMembers = membersOpen;
        defaultsOpen = false;
        membersOpen = false;
        if (wasDefaults) {
          defaultsTriggerEl?.focus({ preventScroll: true });
        } else if (wasMembers) {
          membersTriggerEl?.focus({ preventScroll: true });
        }
      }
    };

    const handleResize = () => {
      if (defaultsOpen) {
        defaultsStyle = computePopoverStyle(defaultsTriggerEl, 344, 'left');
      }
      if (membersOpen) {
        membersStyle = computePopoverStyle(membersTriggerEl, 320, 'right');
      }
    };

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeydown);
    window.addEventListener('resize', handleResize, { passive: true });

    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeydown);
      window.removeEventListener('resize', handleResize);
    };
  });
</script>

<header class="group-header">
  <div class="gh-left">
    <button
      type="button"
      class="btn-icon mobile-menu-btn"
      aria-label="Open groups menu"
      onclick={onOpenMobileMenu}
    >
      <Icon name="menu" size={18} />
    </button>

    {#if activeGroup}
      <div class="gh-identity">
        <button
          bind:this={emojiTriggerEl}
          type="button"
          class="gh-emoji-btn {emojiOpen ? 'open' : ''}"
          title="Change group emoji"
          aria-label="Change group emoji"
          aria-haspopup="dialog"
          aria-expanded={emojiOpen}
          onclick={toggleEmojiPopover}
        >
          <span class="gh-emoji-glyph" aria-hidden="true">{resolvedEmoji}</span>
        </button>

        {#if editingTitle}
          <div class="gh-title-editor">
            <span class="gh-title-mirror" aria-hidden="true">{titleDraft || ' '}</span>
            <input
              bind:this={titleInputEl}
              type="text"
              class="gh-title-input"
              bind:value={titleDraft}
              maxlength={80}
              aria-label="Group name"
              disabled={savingTitle}
              onkeydown={handleTitleKeydown}
              onblur={handleTitleBlur}
            />
          </div>
        {:else}
          <button
            bind:this={titleBtnEl}
            type="button"
            class="gh-title-btn"
            title="Click to rename group"
            aria-label="Rename group: {displayedTitle}"
            onclick={startEditingTitle}
          >
            <h1 class="gh-title">{displayedTitle}</h1>
          </button>
        {/if}
      </div>

      <button
        bind:this={defaultsTriggerEl}
        type="button"
        class="gh-tune-btn {defaultsOpen ? 'open' : ''}"
        title="Group settings & defaults"
        aria-haspopup="dialog"
        aria-expanded={defaultsOpen}
        aria-label="Group settings: {settingsAriaSummary}"
        onclick={toggleDefaultsPopover}
      >
        <svg class="gh-tune-svg" viewBox="0 0 24 24" aria-hidden="true">
          <path d="M3 7h18M3 17h18" />
          <circle cx="8.5" cy="7" r="3" />
          <circle cx="15.5" cy="17" r="3" />
        </svg>
      </button>

      <div class="gh-summary {summaryFlashText ? 'flash' : ''}" aria-live="polite">
        <span class="gh-summary-text mono-num">{summaryFlashText ?? headerDefaultsSummary}</span>
      </div>
    {:else}
      <h1 class="gh-title text-muted">No group selected</h1>
    {/if}
  </div>

  {#if activeGroup}
    <div class="gh-right">
      <!-- Member Avatar Stack -->
      <button
        bind:this={membersTriggerEl}
        type="button"
        class="avatar-stack-btn {membersOpen ? 'open' : ''}"
        aria-haspopup="dialog"
        aria-expanded={membersOpen}
        aria-label="Group members ({appState.members.length})"
        title="Manage members ({appState.members.length})"
        onclick={toggleMembersPopover}
      >
        <span class="avatar-stack">
          {#each visibleMembers as member (member.id)}
            <span
              class="stack-avatar {!member.user_id ? 'unclaimed' : ''}"
              style={stackAvatarStyle(member)}
              title="{member.display_name}{!member.user_id ? ' (Unclaimed seat)' : ''}"
            >
              {badgeFor(member.id).initials}
            </span>
          {/each}
          {#if overflowCount > 0}
            <span class="stack-avatar overflow mono-num">+{overflowCount}</span>
          {/if}
        </span>
      </button>

      <!-- Invite button -->
      <button
        type="button"
        class="btn btn-sm gh-action-btn"
        aria-label="Invite members"
        onclick={onOpenInvite}
      >
        <Icon name="user-plus" size={13} />
        <span class="gh-btn-label">Invite</span>
        <kbd class="gh-kbd">I</kbd>
      </button>

      <!-- Balances toggle pill -->
      <button
        type="button"
        class="btn btn-sm gh-balances-btn {balancesActive ? 'active' : ''}"
        aria-label="Toggle balances"
        aria-pressed={balancesActive}
        onclick={handleBalancesClick}
      >
        <Icon name="panel-right" size={13} />
        <span class="gh-btn-label">Balances</span>
        <kbd class="gh-kbd">B</kbd>
      </button>
    </div>
  {/if}
</header>

<EmojiPickerPopover
  open={emojiOpen && Boolean(activeGroup)}
  anchorEl={emojiTriggerEl}
  {selectedEmoji}
  {autoEmoji}
  onSelect={handleSelectEmoji}
  onClose={handleCloseEmoji}
  align="left"
/>

<!-- Anchored Group Settings Popover (Linear Settings Rows + Instant Auto-Save) -->
{#if defaultsOpen && activeGroup}
  <div
    {@attach portal}
    bind:this={defaultsPopoverEl}
    class="gh-popover gh-settings-popover"
    style={defaultsStyle}
    role="dialog"
    aria-label="Group settings"
  >
    <div class="pop-header">
      <div class="pop-header-left">
        <span class="pop-title">Group settings</span>
        {#if saveState === 'saving'}
          <span class="pop-save-status saving" aria-live="polite">Saving…</span>
        {:else if saveState === 'saved'}
          <span class="pop-save-status saved" aria-live="polite">
            <Icon name="check" size={11} strokeWidth={2.4} />
            <span>Saved</span>
          </span>
        {/if}
      </div>
      <button
        type="button"
        class="btn-icon"
        aria-label="Close group settings"
        onclick={() => (defaultsOpen = false)}
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <div class="gs-body">
      {#if defaultsError}
        <div class="pop-error" role="alert">{defaultsError}</div>
      {/if}

      <!-- Row 1: Default currency -->
      <div class="gs-row">
        <span class="gs-label">Default currency</span>
        <PopoverSelect
          options={allCurrencyOptions}
          value={optDefaultCurrency}
          onSelect={handleDefaultCurrencyChange}
          searchable
          compact
          align="right"
          ariaLabel="Default currency"
          minWidth={220}
          class="gs-currency-select"
        />
      </div>

      <!-- Row 2: Available currencies -->
      <div class="gs-row gs-row-stack">
        <div class="gs-row-head">
          <div class="gs-copy">
            <div class="gs-label-line">
              <span class="gs-label">Available currencies</span>
              <span class="gs-count mono-num">{optAvailableCurrencies.length}</span>
            </div>
            <p class="gs-help">Currencies this group can settle in.</p>
          </div>
        </div>
        <div class="pop-chips">
          {#each optAvailableCurrencies as code (code)}
            <span class="pop-chip {code === optDefaultCurrency ? 'pinned' : ''}">
              <span class="mono-num">{code}</span>
              {#if code !== optDefaultCurrency}
                <button
                  type="button"
                  class="pop-chip-x"
                  aria-label="Remove {code}"
                  onclick={() => handleRemoveCurrency(code)}
                >
                  <Icon name="x" size={10} />
                </button>
              {/if}
            </span>
          {/each}

          {#if remainingCurrencyOptions.length > 0}
            <PopoverSelect
              options={remainingCurrencyOptions}
              value=""
              onSelect={handleAddCurrency}
              placeholder="+ Add"
              searchable
              compact
              ariaLabel="Add currency to group whitelist"
              minWidth={200}
            />
          {/if}
        </div>
      </div>

      <!-- Row 3: Default split -->
      <div class="gs-row gs-row-stack">
        <span class="gs-label">Default split</span>
        <div
          bind:this={splitGroupEl}
          class="pop-segmented"
          role="radiogroup"
          aria-label="Default split"
        >
          {#each SPLIT_MODES as option (option.value)}
            <button
              type="button"
              role="radio"
              aria-checked={optSplitType === option.value}
              tabindex={optSplitType === option.value ? 0 : -1}
              class="pop-seg-btn {optSplitType === option.value ? 'active' : ''}"
              onclick={() => handleSplitTypeChange(option.value)}
              onkeydown={handleSplitKeydown}
            >
              {option.label}
            </button>
          {/each}
        </div>
      </div>

      <!-- Row 4: Simplify debts -->
      <div class="gs-row">
        <div class="gs-copy">
          <span class="gs-label">Simplify debts</span>
          <span class="gs-help">Reduce multi-party transfers</span>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={optSimplifyDebts}
          aria-label="Simplify debts"
          class="pop-switch {optSimplifyDebts ? 'on' : ''}"
          onclick={handleSimplifyDebtsToggle}
        >
          <span class="pop-switch-thumb"></span>
        </button>
      </div>
    </div>
  </div>
{/if}

<!-- Anchored Members Popover -->
{#if membersOpen && activeGroup}
  <div
    {@attach portal}
    bind:this={membersPopoverEl}
    class="gh-popover"
    style={membersStyle}
    role="dialog"
    aria-label="Group members"
  >
    <div class="pop-header">
      <span class="pop-title">Members ({appState.members.length})</span>
      <button
        type="button"
        class="btn-icon"
        aria-label="Close members"
        onclick={() => (membersOpen = false)}
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <div class="members-list">
      {#each appState.members as member (member.id)}
        <div class="member-row">
          <span
            class="member-avatar {!member.user_id ? 'unclaimed' : ''}"
            style={memberAvatarStyle(member)}
          >
            {badgeFor(member.id).initials}
          </span>
          <div class="member-info">
            <div class="member-name-line">
              <span class="member-name">{member.display_name}</span>
              {#if member.user_id === appState.user?.id}
                <span class="member-you">you</span>
              {/if}
            </div>
            <div class="member-badges">
              {#if !member.user_id}
                <span class="badge-unclaimed">Unclaimed</span>
              {/if}
              {#if getPaymentMethodLabel(member.payment_method)}
                <span class="badge-pay">{getPaymentMethodLabel(member.payment_method)}</span>
              {/if}
            </div>
          </div>
          {#if canRemoveMember(member)}
            <button
              type="button"
              class="btn-icon member-remove"
              title="Remove {member.display_name}"
              aria-label="Remove {member.display_name}"
              disabled={removingMemberId === member.id}
              onclick={() => handleRemoveMember(member)}
            >
              <Icon name="trash" size={13} />
            </button>
          {/if}
        </div>
      {/each}
    </div>

    <form class="add-member-form" onsubmit={handleAddMember}>
      <input
        class="input add-member-input"
        type="text"
        bind:value={newMemberName}
        placeholder="Add placeholder member..."
        aria-label="Placeholder member name"
        maxlength={60}
        disabled={addingMember}
      />
      <button
        type="submit"
        class="btn btn-sm btn-primary"
        disabled={addingMember || !newMemberName.trim()}
      >
        <Icon name="plus" size={12} />
        <span>Add</span>
      </button>
    </form>
  </div>
{/if}

<style>
  .group-header {
    height: 56px;
    padding: 0 22px;
    background: var(--bg-canvas);
    border-bottom: 1px solid var(--border-hairline);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-shrink: 0;
  }

  .gh-left {
    display: flex;
    align-items: center;
    gap: 0;
    flex: 1 1 auto;
    min-width: 0;
  }

  .mobile-menu-btn {
    display: none;
    flex-shrink: 0;
  }

  .gh-identity {
    display: flex;
    align-items: center;
    gap: 0;
    flex: 0 1 auto;
    min-width: 0;
  }

  .gh-emoji-btn {
    width: 24px;
    height: 24px;
    margin-left: -5px;
    border: solid transparent;
    border-width: 0 1px;
    border-radius: var(--radius-sm);
    background-color: transparent;
    background-clip: padding-box;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    transition:
      background-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .gh-emoji-btn:hover,
  .gh-emoji-btn.open {
    background-color: var(--bg-hover);
  }

  .gh-emoji-btn:focus-visible {
    outline: none;
    box-shadow: inset 0 0 0 1.5px var(--focus-ring);
  }

  .gh-emoji-glyph {
    font-size: 16px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transform: translateY(0.5px);
    user-select: none;
  }

  /* Inline Group Title Editing */
  .gh-title-btn {
    display: inline-flex;
    align-items: center;
    height: 24px;
    padding: 0 4px;
    border: solid transparent;
    border-width: 0 1px;
    border-radius: var(--radius-sm);
    background-color: transparent;
    background-clip: padding-box;
    min-width: 0;
    max-width: 100%;
    text-align: left;
    transition:
      background-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .gh-title-btn:hover {
    background-color: var(--bg-hover);
  }

  .gh-title-btn:focus-visible {
    outline: none;
    box-shadow: inset 0 0 0 1.5px var(--focus-ring);
  }

  .gh-title {
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.025em;
    line-height: 20px;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .gh-title-editor {
    display: inline-grid;
    align-items: center;
    min-width: 64px;
    max-width: min(360px, 42vw);
  }

  .gh-title-mirror,
  .gh-title-input {
    grid-area: 1 / 1;
    font-family: var(--font-sans);
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.025em;
    line-height: 20px;
    height: 24px;
    padding: 0 4px;
    border: solid transparent;
    border-width: 0 1px;
    border-radius: var(--radius-sm);
    min-width: 0;
  }

  .gh-title-mirror {
    visibility: hidden;
    white-space: pre;
    padding-right: 12px;
    pointer-events: none;
    overflow: hidden;
  }

  .gh-title-input {
    width: 100%;
    color: var(--ink-primary);
    background-color: var(--bg-canvas);
    background-clip: padding-box;
    box-shadow: inset 0 0 0 1.5px var(--focus-ring);
    outline: none;
  }

  /* Quiet Group Sliders Trigger + Hover/Flash Summary (GPT-6.3 Astra) */
  .gh-tune-btn {
    width: 24px;
    height: 24px;
    margin-left: -1px;
    border: solid transparent;
    border-width: 0 1px;
    border-radius: var(--radius-sm);
    background-color: transparent;
    background-clip: padding-box;
    color: var(--ink-muted);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    transition:
      background-color var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .gh-tune-btn:hover,
  .gh-tune-btn.open {
    background-color: var(--bg-hover);
    color: var(--ink-primary);
  }

  .gh-tune-btn:focus-visible {
    outline: none;
    color: var(--ink-primary);
    box-shadow: inset 0 0 0 1.5px var(--focus-ring);
  }

  .gh-tune-svg {
    width: 15px;
    height: 15px;
    fill: none;
    stroke: currentColor;
    stroke-width: 1.8;
    stroke-linecap: round;
    stroke-linejoin: round;
    flex-shrink: 0;
  }

  .gh-tune-svg circle {
    fill: var(--bg-canvas);
    transition:
      transform 200ms var(--ease-out),
      fill var(--dur-fast) ease;
  }

  .gh-tune-btn:hover .gh-tune-svg circle,
  .gh-tune-btn.open .gh-tune-svg circle {
    fill: var(--bg-hover);
  }

  .gh-tune-btn:hover .gh-tune-svg circle:first-of-type,
  .gh-tune-btn:focus-visible .gh-tune-svg circle:first-of-type,
  .gh-tune-btn.open .gh-tune-svg circle:first-of-type {
    transform: translateX(7px);
  }

  .gh-tune-btn:hover .gh-tune-svg circle:last-of-type,
  .gh-tune-btn:focus-visible .gh-tune-svg circle:last-of-type,
  .gh-tune-btn.open .gh-tune-svg circle:last-of-type {
    transform: translateX(-7px);
  }

  .gh-summary {
    display: inline-flex;
    align-items: center;
    min-width: 0;
    overflow: hidden;
    font-size: 12px;
    color: var(--ink-secondary);
    opacity: 0;
    transform: translateX(-4px);
    transition:
      opacity 160ms var(--ease-out),
      transform 160ms var(--ease-out);
    pointer-events: none;
    user-select: none;
  }

  .gh-summary::before {
    content: '';
    width: 1px;
    height: 12px;
    margin: 0 9px 0 8px;
    background: var(--border-hairline);
    flex-shrink: 0;
  }

  .gh-summary-text {
    font-family: var(--font-sans);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .gh-tune-btn:hover + .gh-summary,
  .gh-tune-btn:focus-visible + .gh-summary,
  .gh-tune-btn.open + .gh-summary,
  .gh-summary.flash {
    opacity: 1;
    transform: none;
  }

  .gh-right {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
  }

  .avatar-stack-btn {
    display: inline-flex;
    align-items: center;
    height: 30px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    transition: background var(--dur-fast) ease;
  }

  .avatar-stack-btn:hover,
  .avatar-stack-btn.open {
    background: var(--bg-hover);
  }

  .avatar-stack {
    display: inline-flex;
    align-items: center;
  }

  .stack-avatar {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--bg-subtle);
    border: 1.5px solid var(--bg-canvas);
    box-shadow: 0 0 0 1px var(--border-hairline);
    color: var(--ink-primary);
    font-size: 9.5px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-left: -6px;
  }

  .stack-avatar:first-child {
    margin-left: 0;
  }

  .stack-avatar.unclaimed {
    background: var(--bg-canvas);
    border: 1.5px dashed var(--border-strong);
    box-shadow: none;
    color: var(--ink-muted);
  }

  .stack-avatar.overflow {
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 10px;
  }

  .gh-balances-btn.active {
    background: var(--bg-subtle);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  /* Portaled Popovers */
  :global(.gh-popover) {
    position: fixed;
    z-index: calc(var(--z-popover) - 5);
    max-height: calc(100dvh - 76px);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-popover);
    overflow-y: auto;
    animation: ghPopIn 120ms var(--ease-out);
  }

  @keyframes ghPopIn {
    from {
      opacity: 0;
      transform: translateY(-3px) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  :global(.gh-popover .pop-header) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  :global(.gh-popover .pop-header-left) {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  :global(.gh-popover .pop-title) {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  :global(.gh-popover .pop-save-status) {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 18px;
    padding: 0 6px;
    border-radius: var(--radius-full);
    font-size: 10.5px;
    font-weight: 500;
    line-height: 1;
  }

  :global(.gh-popover .pop-save-status.saving) {
    background: var(--bg-subtle);
    color: var(--ink-muted);
  }

  :global(.gh-popover .pop-save-status.saved) {
    background: var(--pos-bg);
    color: var(--pos-ink);
  }

  :global(.gh-popover .pop-error) {
    margin: 10px 12px 2px;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
    font-size: 12px;
  }

  /* Hairline-ruled Linear Settings Rows */
  :global(.gh-settings-popover .gs-body) {
    display: flex;
    flex-direction: column;
  }

  :global(.gh-settings-popover .gs-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 11px 14px;
    border-top: 1px solid var(--border-subtle);
  }

  :global(.gh-settings-popover .gs-row:first-child) {
    border-top: none;
  }

  :global(.gh-settings-popover .gs-row-stack) {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }

  :global(.gh-settings-popover .gs-row-head) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  :global(.gh-settings-popover .gs-copy) {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  :global(.gh-settings-popover .gs-label-line) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  :global(.gh-settings-popover .gs-label) {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1.35;
  }

  :global(.gh-settings-popover .gs-count) {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    padding: 0 5px;
    border-radius: var(--radius-full);
    line-height: 1.6;
  }

  :global(.gh-settings-popover .gs-help) {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.35;
  }

  :global(.gh-settings-popover .gs-currency-select) {
    min-width: 84px;
    background: var(--bg-canvas);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  :global(.gh-popover .pop-chips) {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
  }

  :global(.gh-popover .pop-chip) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 24px;
    padding: 0 7px;
    border-radius: var(--radius-full);
    background: var(--bg-selected);
    border: 1px solid var(--border-selected);
    color: var(--focus-ring);
    font-size: 11px;
    font-weight: 500;
  }

  :global(.gh-popover .pop-chip.pinned) {
    background: var(--bg-subtle);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  :global(.gh-popover .pop-chip-x) {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    color: inherit;
    opacity: 0.7;
  }

  :global(.gh-popover .pop-chip-x:hover) {
    opacity: 1;
    background: rgba(37, 99, 235, 0.12);
  }

  :global(.gh-popover .pop-segmented) {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 2px;
    padding: 2px;
    background: var(--bg-subtle);
    border-radius: var(--radius-sm);
  }

  :global(.gh-popover .pop-seg-btn) {
    height: 26px;
    border-radius: 4px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  :global(.gh-popover .pop-seg-btn:hover) {
    color: var(--ink-primary);
  }

  :global(.gh-popover .pop-seg-btn.active) {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  :global(.gh-popover .pop-seg-btn:focus-visible) {
    outline: none;
    box-shadow:
      inset 0 0 0 1.5px var(--focus-ring),
      var(--shadow-xs);
  }

  :global(.gh-popover .pop-switch) {
    position: relative;
    width: 34px;
    height: 19px;
    border-radius: var(--radius-full);
    background: var(--border-strong);
    flex-shrink: 0;
    transition: background var(--dur-fast) ease;
  }

  :global(.gh-popover .pop-switch.on) {
    background: var(--action-primary);
  }

  :global(.gh-popover .pop-switch:focus-visible) {
    outline: none;
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  :global(.gh-popover .pop-switch-thumb) {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    background: var(--bg-canvas);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.16);
    transition: transform var(--dur-fast) var(--ease-out);
  }

  :global(.gh-popover .pop-switch.on .pop-switch-thumb) {
    transform: translateX(15px);
  }

  /* Members popover */
  :global(.gh-popover .members-list) {
    max-height: 260px;
    overflow-y: auto;
    padding: 6px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  :global(.gh-popover .member-row) {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
  }

  :global(.gh-popover .member-row:hover) {
    background: var(--bg-sidebar);
  }

  :global(.gh-popover .member-avatar) {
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

  :global(.gh-popover .member-avatar.unclaimed) {
    background: var(--bg-canvas);
    border-style: dashed;
    border-color: var(--border-strong);
    color: var(--ink-muted);
  }

  :global(.gh-popover .member-info) {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  :global(.gh-popover .member-name-line) {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }

  :global(.gh-popover .member-name) {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.gh-popover .member-you) {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  :global(.gh-popover .member-badges) {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px;
  }

  :global(.gh-popover .badge-unclaimed) {
    font-size: 10px;
    font-weight: 500;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
    line-height: 1.5;
  }

  :global(.gh-popover .badge-pay) {
    font-size: 10px;
    font-weight: 500;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    line-height: 1.5;
  }

  :global(.gh-popover .member-remove) {
    width: 24px;
    height: 24px;
    color: var(--ink-muted);
    opacity: 0.6;
  }

  :global(.gh-popover .member-remove:hover) {
    opacity: 1;
    color: var(--neg-ink);
    background: var(--neg-bg);
  }

  :global(.gh-popover .add-member-form) {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 10px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
  }

  :global(.gh-popover .add-member-input) {
    height: 28px;
    font-size: 12px;
  }

  @media (max-width: 767px) {
    .group-header {
      padding: 0 10px;
      gap: 6px;
    }

    .mobile-menu-btn {
      display: inline-flex;
      width: 42px;
      height: 42px;
    }

    .gh-summary,
    .gh-kbd,
    .gh-btn-label {
      display: none;
    }

    .gh-left {
      gap: 4px;
    }

    .gh-emoji-btn,
    .gh-tune-btn {
      width: 34px;
      height: 36px;
      margin-left: 0;
    }

    .gh-title-btn,
    .gh-title-mirror,
    .gh-title-input {
      height: 36px;
    }

    .gh-title-editor {
      max-width: 100%;
    }

    .avatar-stack-btn {
      height: 42px;
      padding: 0 4px;
    }

    .gh-action-btn,
    .gh-balances-btn {
      min-width: 42px;
      height: 42px;
      padding: 0 10px;
    }
  }

  @media (max-width: 639px) {
    .group-header {
      padding: 0 8px;
      gap: 6px;
    }

    .gh-left {
      gap: 2px;
    }

    .gh-identity {
      flex: 0 1 auto;
      gap: 2px;
      min-width: 0;
    }

    .gh-title-btn {
      padding: 0 5px;
    }

    .gh-title {
      font-size: 14px;
    }

    .gh-title-editor {
      flex: 1 1 auto;
      max-width: 100%;
    }

    .gh-title-mirror,
    .gh-title-input {
      font-size: 14px;
      padding: 0 5px;
    }

    .avatar-stack-btn {
      display: none;
    }

    .mobile-menu-btn {
      width: 40px;
      height: 40px;
    }

    .gh-emoji-btn,
    .gh-tune-btn {
      width: 34px;
      height: 38px;
    }

    .gh-right {
      gap: 4px;
    }

    .gh-action-btn,
    .gh-balances-btn {
      min-width: 40px;
      width: 40px;
      height: 40px;
      padding: 0;
      justify-content: center;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .gh-emoji-btn,
    .gh-title-btn,
    .gh-tune-btn,
    .gh-tune-svg circle,
    .gh-summary,
    :global(.gh-popover),
    :global(.gh-popover .pop-switch),
    :global(.gh-popover .pop-switch-thumb) {
      transition: none;
      animation: none;
    }
  }
</style>
