<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { CURRENCY_LIST } from '../currency';
  import { buildMemberBadgeMap, FALLBACK_MEMBER_BADGE } from '../memberBadges';
  import {
    appState,
    extractErrorMessage,
    getGroupColor,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type { DefaultSplitType, GroupMember } from '../types';

  interface Props {
    onOpenInvite: () => void;
    onOpenMobileMenu: () => void;
    onOpenMobileBalances: () => void;
    onToggleBalances?: () => void;
  }

  let { onOpenInvite, onOpenMobileMenu, onOpenMobileBalances, onToggleBalances }: Props = $props();

  const SPLIT_MODES: Array<{ value: DefaultSplitType; label: string }> = [
    { value: 'equal', label: 'Equal' },
    { value: 'exact', label: 'Exact' },
    { value: 'percentage', label: 'Percentage' },
  ];

  const allCurrencyOptions: PopoverSelectOption[] = CURRENCY_LIST.map((c) => ({
    value: c.code,
    label: c.code,
    sublabel: c.name,
    badge: c.symbol.trim(),
  }));

  // Group Defaults Popover state
  let defaultsOpen = $state(false);
  let defaultsTriggerEl = $state<HTMLButtonElement | null>(null);
  let defaultsPopoverEl = $state<HTMLDivElement | null>(null);
  let defaultsNameInputEl = $state<HTMLInputElement | null>(null);
  let defaultsStyle = $state('');

  let draftName = $state('');
  let draftDefaultCurrency = $state('USD');
  let draftAvailableCurrencies = $state<string[]>(['USD']);
  let draftSplitType = $state<DefaultSplitType>('equal');
  let draftSimplifyDebts = $state(true);
  let savingDefaults = $state(false);
  let defaultsError = $state('');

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
  let overflowCount = $derived(Math.max(0, appState.members.length - 4));
  let balancesActive = $derived(appState.rightPanelMode === 'balances');

  let remainingCurrencyOptions = $derived<PopoverSelectOption[]>(
    allCurrencyOptions.filter((opt) => !draftAvailableCurrencies.includes(opt.value)),
  );

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) {
        node.parentNode.removeChild(node);
      }
    };
  }

  function computePopoverStyle(trigger: HTMLElement | null, width: number, align: 'left' | 'right'): string {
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

  export async function openGroupDefaults(): Promise<void> {
    if (!activeGroup) return;
    membersOpen = false;
    draftName = activeGroup.name;
    draftDefaultCurrency = activeGroup.default_currency;
    const avail =
      activeGroup.available_currencies && activeGroup.available_currencies.length > 0
        ? activeGroup.available_currencies
        : [activeGroup.default_currency];
    draftAvailableCurrencies = Array.from(new Set([activeGroup.default_currency, ...avail]));
    draftSplitType = activeGroup.default_split_type;
    draftSimplifyDebts = activeGroup.simplify_debts;
    defaultsError = '';
    defaultsOpen = true;
    await tick();
    defaultsStyle = computePopoverStyle(defaultsTriggerEl, 340, 'left');
    defaultsNameInputEl?.focus({ preventScroll: true });
  }

  async function toggleDefaultsPopover(): Promise<void> {
    if (!activeGroup) return;
    if (defaultsOpen) {
      defaultsOpen = false;
      return;
    }
    await openGroupDefaults();
  }

  async function toggleMembersPopover(): Promise<void> {
    if (!activeGroup) return;
    if (membersOpen) {
      membersOpen = false;
      return;
    }
    defaultsOpen = false;
    newMemberName = '';
    membersOpen = true;
    await tick();
    membersStyle = computePopoverStyle(membersTriggerEl, 320, 'right');
  }

  function handleDraftDefaultCurrency(code: string): void {
    draftDefaultCurrency = code;
    draftAvailableCurrencies = Array.from(
      new Set([code, ...draftAvailableCurrencies.filter((c) => c !== code)]),
    );
  }

  function addDraftCurrency(code: string): void {
    if (!draftAvailableCurrencies.includes(code)) {
      draftAvailableCurrencies = [...draftAvailableCurrencies, code];
    }
  }

  function removeDraftCurrency(code: string): void {
    if (code === draftDefaultCurrency) return;
    draftAvailableCurrencies = draftAvailableCurrencies.filter((c) => c !== code);
  }

  async function saveDefaults(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (!activeGroup || savingDefaults) return;
    const trimmed = draftName.trim();
    if (!trimmed) {
      defaultsError = 'Group name cannot be empty.';
      return;
    }
    defaultsError = '';
    savingDefaults = true;
    try {
      await appState.updateGroup(activeGroup.id, {
        name: trimmed,
        default_currency: draftDefaultCurrency,
        available_currencies: Array.from(
          new Set([draftDefaultCurrency, ...draftAvailableCurrencies]),
        ),
        default_split_type: draftSplitType,
        simplify_debts: draftSimplifyDebts,
      });
      defaultsOpen = false;
    } catch (err) {
      defaultsError = extractErrorMessage(err, 'Could not save group defaults.');
    } finally {
      savingDefaults = false;
    }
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
      // Do not close parent popover when interacting with a portaled PopoverSelect menu.
      if (target.closest?.('.ps-menu')) return;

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
        if (document.querySelector('.ps-menu')) return;
        defaultsOpen = false;
        membersOpen = false;
      }
    };

    const handleResize = () => {
      if (defaultsOpen) {
        defaultsStyle = computePopoverStyle(defaultsTriggerEl, 340, 'left');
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
      <div class="gh-title-wrap">
        <span class="gh-dot" style="background:{getGroupColor(activeGroup.id)}"></span>
        <h1 class="gh-title">{activeGroup.name}</h1>
      </div>

      <button
        bind:this={defaultsTriggerEl}
        type="button"
        class="defaults-pill {defaultsOpen ? 'open' : ''}"
        aria-haspopup="dialog"
        aria-expanded={defaultsOpen}
        aria-label="Group defaults and currency ({activeGroup.default_currency})"
        onclick={toggleDefaultsPopover}
      >
        <span class="defaults-label">Default:</span>
        <span class="defaults-cur mono-num">{activeGroup.default_currency}</span>
        <Icon name="chevron-down" size={12} strokeWidth={1.9} />
      </button>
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

<!-- Anchored Group Defaults Popover -->
{#if defaultsOpen && activeGroup}
  <div
    {@attach portal}
    bind:this={defaultsPopoverEl}
    class="gh-popover"
    style={defaultsStyle}
    role="dialog"
    aria-label="Group defaults"
  >
    <div class="pop-header">
      <span class="pop-title">Group defaults</span>
      <button
        type="button"
        class="btn-icon"
        aria-label="Close defaults"
        onclick={() => (defaultsOpen = false)}
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <form class="pop-form" onsubmit={saveDefaults} novalidate>
      {#if defaultsError}
        <div class="pop-error" role="alert">{defaultsError}</div>
      {/if}

      <div class="pop-field">
        <label class="pop-label" for="gh-rename-input">Group name</label>
        <input
          bind:this={defaultsNameInputEl}
          id="gh-rename-input"
          class="input"
          type="text"
          bind:value={draftName}
          maxlength={80}
          disabled={savingDefaults}
        />
      </div>

      <div class="pop-field">
        <span class="pop-label">Default currency</span>
        <PopoverSelect
          options={allCurrencyOptions}
          value={draftDefaultCurrency}
          onSelect={handleDraftDefaultCurrency}
          searchable
          ariaLabel="Default currency"
          disabled={savingDefaults}
          minWidth={220}
          class="pop-select-full"
        />
      </div>

      <div class="pop-field">
        <div class="pop-label-group">
          <div class="pop-label-row">
            <span class="pop-label">Available currencies</span>
            <span class="pop-hint mono-num">{draftAvailableCurrencies.length}</span>
          </div>
          <p class="pop-help">Currencies this group can settle in.</p>
        </div>
        <div class="pop-chips">
          {#each draftAvailableCurrencies as code (code)}
            <span class="pop-chip {code === draftDefaultCurrency ? 'pinned' : ''}">
              <span class="mono-num">{code}</span>
              {#if code !== draftDefaultCurrency}
                <button
                  type="button"
                  class="pop-chip-x"
                  aria-label="Remove {code}"
                  disabled={savingDefaults}
                  onclick={() => removeDraftCurrency(code)}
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
              onSelect={addDraftCurrency}
              placeholder="+ Add"
              searchable
              compact
              ariaLabel="Add currency to group whitelist"
              disabled={savingDefaults}
              minWidth={200}
            />
          {/if}
        </div>
      </div>

      <div class="pop-field">
        <span class="pop-label">Default split</span>
        <div class="pop-segmented" role="radiogroup" aria-label="Default split">
          {#each SPLIT_MODES as option (option.value)}
            <button
              type="button"
              role="radio"
              aria-checked={draftSplitType === option.value}
              class="pop-seg-btn {draftSplitType === option.value ? 'active' : ''}"
              disabled={savingDefaults}
              onclick={() => (draftSplitType = option.value)}
            >
              {option.label}
            </button>
          {/each}
        </div>
      </div>

      <div class="pop-toggle-row">
        <div class="pop-toggle-copy">
          <span class="pop-label">Simplify debts</span>
          <span class="pop-hint">Reduce multi-party transfers</span>
        </div>
        <button
          type="button"
          role="switch"
          aria-checked={draftSimplifyDebts}
          aria-label="Simplify debts"
          class="pop-switch {draftSimplifyDebts ? 'on' : ''}"
          disabled={savingDefaults}
          onclick={() => (draftSimplifyDebts = !draftSimplifyDebts)}
        >
          <span class="pop-switch-thumb"></span>
        </button>
      </div>

      <div class="pop-footer">
        <button
          type="button"
          class="btn btn-sm"
          disabled={savingDefaults}
          onclick={() => (defaultsOpen = false)}
        >
          Cancel
        </button>
        <button type="submit" class="btn btn-sm btn-primary" disabled={savingDefaults}>
          {savingDefaults ? 'Saving...' : 'Save defaults'}
        </button>
      </div>
    </form>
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
    padding: 0 20px;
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
    gap: 10px;
    flex: 1 1 auto;
    min-width: 0;
  }

  .mobile-menu-btn {
    display: none;
    flex-shrink: 0;
  }

  .gh-title-wrap {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 0 1 auto;
    min-width: 0;
  }

  .gh-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex-shrink: 0;
  }

  .gh-title {
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .defaults-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .defaults-pill:hover,
  .defaults-pill.open {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .defaults-label {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .defaults-cur {
    color: var(--ink-primary);
    font-weight: 500;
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
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  :global(.gh-popover .pop-title) {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  :global(.gh-popover .pop-form) {
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  :global(.gh-popover .pop-error) {
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
    font-size: 12px;
  }

  :global(.gh-popover .pop-field) {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  :global(.gh-popover .pop-label-group) {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  :global(.gh-popover .pop-label-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  :global(.gh-popover .pop-label) {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  :global(.gh-popover .pop-hint) {
    font-size: 11px;
    color: var(--ink-muted);
  }

  :global(.gh-popover .pop-help) {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.35;
  }

  :global(.gh-popover .pop-select-full) {
    width: 100%;
    height: 32px;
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
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  :global(.gh-popover .pop-seg-btn.active) {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  :global(.gh-popover .pop-toggle-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-subtle);
  }

  :global(.gh-popover .pop-toggle-copy) {
    display: flex;
    flex-direction: column;
    gap: 1px;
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

  :global(.gh-popover .pop-switch-thumb) {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 15px;
    height: 15px;
    border-radius: 50%;
    background: var(--bg-canvas);
    transition: transform var(--dur-fast) var(--ease-out);
  }

  :global(.gh-popover .pop-switch.on .pop-switch-thumb) {
    transform: translateX(15px);
  }

  :global(.gh-popover .pop-footer) {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 6px;
    padding-top: 4px;
    border-top: 1px solid var(--border-subtle);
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

    .defaults-label,
    .gh-kbd,
    .gh-btn-label {
      display: none;
    }

    .defaults-pill {
      height: 38px;
      padding: 0 8px;
      gap: 3px;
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
      gap: 6px;
    }

    .gh-title-wrap {
      flex: 1 1 auto;
      gap: 6px;
      min-width: 0;
    }

    .gh-title {
      font-size: 14px;
    }

    .avatar-stack-btn {
      display: none;
    }

    .mobile-menu-btn {
      width: 40px;
      height: 40px;
    }

    .defaults-pill {
      height: 38px;
      padding: 0 6px;
      gap: 2px;
      font-size: 11.5px;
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
</style>
