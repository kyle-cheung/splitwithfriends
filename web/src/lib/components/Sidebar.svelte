<script lang="ts">
  import { tick } from 'svelte';
  import BrandMark from './BrandMark.svelte';
  import Icon from './Icon.svelte';
  import { useOverlay } from '../overlays/stack.svelte';
  import { formatMinor } from '../currency';
  import { resolveGroupEmoji } from '../groupEmoji';
  import {
    appState,
    getInitials,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import type { Group } from '../types';

  interface Props {
    onOpenCreateGroup: () => void;
    onOpenCommandPalette: () => void;
    onOpenSettings: () => void;
    onOpenScanReceipt?: () => void;
    mobileOpen?: boolean;
    onCloseMobile?: () => void;
    keyboardFocused?: boolean;
    previewGroupId?: string | null;
    onKeyboardFocusChange?: (focused: boolean) => void;
    onSelectGroup?: (id: string) => void;
    onMouseSelectGroup?: () => void;
    onTabChange?: (tab: 'groups' | 'archived') => void;
  }

  let {
    onOpenCreateGroup,
    onOpenCommandPalette,
    onOpenSettings,
    onOpenScanReceipt,
    mobileOpen = false,
    onCloseMobile,
    keyboardFocused = false,
    previewGroupId = null,
    onKeyboardFocusChange,
    onSelectGroup,
    onMouseSelectGroup,
    onTabChange,
  }: Props = $props();

  type SidebarTab = 'groups' | 'archived';

  let effectiveActiveGroupId = $derived(previewGroupId ?? appState.activeGroupId);
  let hasArchived = $derived(appState.archivedGroups.length > 0);
  let selectedTab = $state<SidebarTab>('groups');
  let visibleGroups = $derived(
    selectedTab === 'archived' && hasArchived
      ? appState.archivedGroups
      : appState.activeGroups,
  );

  let hoveredGroupId = $state<string | null>(null);
  let signingOut = $state(false);
  let tabHeadEl = $state<HTMLElement | null>(null);
  let groupsTabEl = $state<HTMLButtonElement | null>(null);
  let archivedTabEl = $state<HTMLButtonElement | null>(null);
  let tabIndEl = $state<HTMLSpanElement | null>(null);
  let listWrapEl = $state<HTMLDivElement | null>(null);
  let groupListEl = $state<HTMLElement | null>(null);
  let pointerDownInGroups = false;
  let switchAnimSeq = 0;
  let lastFollowedGroupKey: string | null = null;

  const TAB_SLIDE_PX = 14;
  const TAB_EASE = 'cubic-bezier(0.16, 1, 0.3, 1)';

  function clearGhosts(): void {
    if (!listWrapEl) return;
    for (const ghost of listWrapEl.querySelectorAll('.group-list.ghost')) {
      for (const anim of ghost.getAnimations()) anim.cancel();
      ghost.remove();
    }
  }

  function positionTabIndicator(): void {
    if (!tabIndEl) return;
    const activeTabEl = selectedTab === 'archived' ? archivedTabEl : groupsTabEl;
    if (!activeTabEl) return;
    tabIndEl.style.left = `${activeTabEl.offsetLeft}px`;
    tabIndEl.style.width = `${activeTabEl.offsetWidth}px`;
  }

  async function switchTab(
    nextTab: SidebarTab,
    opts?: { fromUserClick?: boolean },
  ): Promise<void> {
    if (nextTab === selectedTab) return;
    if (nextTab === 'archived' && !hasArchived) return;

    if (opts?.fromUserClick) {
      onTabChange?.(nextTab);
    }

    const seq = ++switchAnimSeq;
    const reducedMotion =
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches;

    let beforeInd: { left: number; width: number } | null = null;
    let ghostEl: HTMLElement | null = null;
    let ghostStartOpacity = 1;
    let ghostStartTransform = 'none';
    let beforeScrollTop = 0;

    if (!reducedMotion && tabHeadEl && tabIndEl && groupListEl && listWrapEl) {
      const headRect = tabHeadEl.getBoundingClientRect();
      const indRect = tabIndEl.getBoundingClientRect();
      if (indRect.width > 0) {
        beforeInd = {
          left: indRect.left - headRect.left,
          width: indRect.width,
        };
      }

      clearGhosts();
      const listStyle = getComputedStyle(groupListEl);
      const computedOpacity = Number.parseFloat(listStyle.opacity);
      ghostStartOpacity = Number.isFinite(computedOpacity) ? computedOpacity : 1;
      ghostStartTransform = listStyle.transform && listStyle.transform !== 'none' ? listStyle.transform : 'none';
      if (ghostStartOpacity >= 0.05) {
        beforeScrollTop = groupListEl.scrollTop;
        const clone = groupListEl.cloneNode(true) as HTMLElement;
        clone.classList.add('ghost');
        clone.setAttribute('aria-hidden', 'true');
        clone.removeAttribute('aria-label');
        clone.inert = true;
        clone.querySelectorAll('[data-group-id]').forEach((el) => {
          el.removeAttribute('data-group-id');
        });
        ghostEl = clone;
      }
    } else {
      clearGhosts();
    }

    selectedTab = nextTab;
    await tick();

    if (seq !== switchAnimSeq) return;

    const activeTabEl = selectedTab === 'archived' ? archivedTabEl : groupsTabEl;
    if (!tabIndEl || !activeTabEl) {
      clearGhosts();
      return;
    }

    const targetLeft = activeTabEl.offsetLeft;
    const targetWidth = activeTabEl.offsetWidth;

    for (const anim of tabIndEl.getAnimations()) anim.cancel();
    tabIndEl.style.left = `${targetLeft}px`;
    tabIndEl.style.width = `${targetWidth}px`;

    if (groupListEl) {
      for (const anim of groupListEl.getAnimations()) anim.cancel();
      groupListEl.scrollTop = 0;
      groupListEl
        .querySelector<HTMLElement>('.group-row.active')
        ?.scrollIntoView({ block: 'nearest' });
    }

    if (reducedMotion || !beforeInd) {
      clearGhosts();
      return;
    }

    const dir = nextTab === 'archived' ? 1 : -1;

    tabIndEl.animate(
      [
        { left: `${beforeInd.left}px`, width: `${beforeInd.width}px` },
        { left: `${targetLeft}px`, width: `${targetWidth}px` },
      ],
      { duration: 220, easing: TAB_EASE },
    );

    if (ghostEl && listWrapEl) {
      clearGhosts();
      listWrapEl.appendChild(ghostEl);
      ghostEl.scrollTop = beforeScrollTop;
      const ghostRef = ghostEl;
      const ghostAnim = ghostRef.animate(
        [
          { opacity: ghostStartOpacity, transform: ghostStartTransform },
          { opacity: 0, transform: `translateX(${-dir * TAB_SLIDE_PX}px)` },
        ],
        { duration: 90, easing: 'linear', fill: 'forwards' },
      );
      const cleanupGhost = () => {
        if (ghostRef.parentNode) ghostRef.remove();
      };
      ghostAnim.finished.then(cleanupGhost, cleanupGhost);
    }

    if (groupListEl) {
      groupListEl.animate(
        [
          { opacity: 0, transform: `translateX(${dir * TAB_SLIDE_PX}px)` },
          { opacity: 1, transform: 'none' },
        ],
        { duration: 200, delay: ghostEl ? 60 : 0, easing: TAB_EASE, fill: 'backwards' },
      );
    }
  }

  function handleTabClick(nextTab: SidebarTab): void {
    void switchTab(nextTab, { fromUserClick: true });
  }

  // Selected tab follows the open group whenever either the open group or its status changes.
  // Clicking a tab only browses and never changes appState.activeGroupId.
  $effect(() => {
    const archivedCount = appState.archivedGroups.length;
    const activeId = appState.activeGroupId;
    const activeStatus = appState.activeGroup?.status ?? null;

    if (archivedCount === 0) {
      lastFollowedGroupKey = `${activeId ?? ''}:${activeStatus ?? ''}`;
      if (selectedTab !== 'groups') {
        selectedTab = 'groups';
        clearGhosts();
      }
      return;
    }

    const nextKey = `${activeId ?? ''}:${activeStatus ?? ''}`;
    if (nextKey === lastFollowedGroupKey) return;

    const hadPrevious = lastFollowedGroupKey !== null;
    lastFollowedGroupKey = nextKey;

    const targetTab: SidebarTab = activeStatus === 'archived' ? 'archived' : 'groups';
    if (targetTab !== selectedTab) {
      if (hadPrevious && tabIndEl) {
        void switchTab(targetTab);
      } else {
        selectedTab = targetTab;
        clearGhosts();
      }
    }
  });

  // Keep the tab underline aligned on mount, count changes, drawer open, and resize.
  $effect(() => {
    if (!hasArchived) return;
    void selectedTab;
    void appState.activeGroups.length;
    void appState.archivedGroups.length;
    void mobileOpen;
    void tick().then(() => positionTabIndicator());
  });

  $effect(() => {
    if (!tabHeadEl || typeof ResizeObserver === 'undefined') return;
    let cancelled = false;
    const ro = new ResizeObserver(() => {
      positionTabIndicator();
    });
    ro.observe(tabHeadEl);
    if (groupsTabEl) ro.observe(groupsTabEl);
    if (archivedTabEl) ro.observe(archivedTabEl);
    void document.fonts?.ready.then(() => {
      if (!cancelled) positionTabIndicator();
    });
    return () => {
      cancelled = true;
      ro.disconnect();
    };
  });

  $effect(() => {
    return () => clearGhosts();
  });

  function findGroupButton(targetId: string): HTMLButtonElement | null {
    if (!groupListEl) return null;
    const buttons = groupListEl.querySelectorAll<HTMLButtonElement>('button.group-row');
    return Array.from(buttons).find((el) => el.dataset.groupId === targetId) ?? null;
  }

  export function getVisibleGroups(): Group[] {
    return visibleGroups;
  }

  export async function focusGroup(groupId?: string | null): Promise<boolean> {
    const list = visibleGroups;
    if (list.length === 0) return false;
    const targetId =
      groupId && list.some((g) => g.id === groupId)
        ? groupId
        : list.some((g) => g.id === appState.activeGroupId)
          ? appState.activeGroupId
          : list[0].id;
    if (!targetId) return false;
    let btn = findGroupButton(targetId);
    if (!btn) {
      await tick();
      btn = findGroupButton(targetId);
    }
    if (!btn) return false;
    btn.focus({ preventScroll: true });
    btn.scrollIntoView({ block: 'nearest' });
    return true;
  }

  let hoveredGroup = $derived(
    hoveredGroupId ? (appState.groups.find((g) => g.id === hoveredGroupId) ?? null) : null,
  );

  interface GroupSpendDisplay {
    primary: string;
    extraCount: number;
    breakdown: string | null;
  }

  function getGroupSpendDisplay(group: Group): GroupSpendDisplay {
    const spendMap: Record<string, number> = {};
    if (group.id === appState.activeGroupId && appState.balances?.currencies?.length) {
      for (const cur of appState.balances.currencies) {
        spendMap[cur.currency] = cur.total_spend_minor;
      }
    } else if (group.total_spend_by_currency) {
      for (const [code, amt] of Object.entries(group.total_spend_by_currency)) {
        spendMap[code] = amt;
      }
    }

    const nonZero = Object.entries(spendMap).filter(([, amt]) => amt > 0);
    const defaultAmt = spendMap[group.default_currency] ?? 0;

    let displayCur = group.default_currency;
    let displayAmt = defaultAmt;

    if (displayAmt === 0 && nonZero.length > 0) {
      displayCur = nonZero[0][0];
      displayAmt = nonZero[0][1];
    }

    const extraCount = nonZero.filter(([code]) => code !== displayCur).length;
    const breakdown =
      nonZero.length > 1
        ? nonZero.map(([code, amt]) => formatMinor(amt, code)).join(' · ')
        : null;

    return {
      primary: formatMinor(displayAmt, displayCur),
      extraCount,
      breakdown,
    };
  }

  let groupRows = $derived(
    visibleGroups.map((group) => ({
      group,
      spend: getGroupSpendDisplay(group),
    })),
  );

  function formatGroupPreview(group: Group): string {
    const spend = getGroupSpendDisplay(group);
    if (spend.breakdown) {
      return spend.breakdown;
    }
    const parts: string[] = [];
    const memberCount =
      group.id === appState.activeGroupId && appState.members.length > 0
        ? appState.members.length
        : group.members?.length;
    if (memberCount !== undefined && memberCount > 0) {
      parts.push(`${memberCount} ${memberCount === 1 ? 'member' : 'members'}`);
    }
    const currencies =
      group.available_currencies && group.available_currencies.length > 0
        ? group.available_currencies
        : [group.default_currency];
    parts.push(currencies.join(', '));
    return parts.join(' · ');
  }

  async function handleSelectGroup(groupId: string, e?: MouseEvent): Promise<void> {
    const isPointerClick = Boolean(e && e.detail > 0);
    pointerDownInGroups = false;
    if (isPointerClick) {
      onMouseSelectGroup?.();
      (e?.currentTarget as HTMLElement | null)?.blur?.();
    }
    if (onSelectGroup) onSelectGroup(groupId);
    else await appState.selectGroup(groupId);
    onCloseMobile?.();
  }

  function handleGroupFocus(e: FocusEvent, groupId: string): void {
    hoveredGroupId = groupId;
    if (mobileOpen) return;
    const el = e.currentTarget as HTMLElement | null;
    const isKeyboard = !pointerDownInGroups && (el?.matches(':focus-visible') ?? false);
    if (isKeyboard) {
      onKeyboardFocusChange?.(true);
    }
  }

  function handleGroupListFocusOut(e: FocusEvent): void {
    const next = e.relatedTarget as Node | null;
    if (!next || !groupListEl?.contains(next)) {
      onKeyboardFocusChange?.(false);
    }
  }

  function handleOpenCreateGroup(): void {
    onCloseMobile?.();
    onOpenCreateGroup();
  }

  function handleOpenScanReceipt(): void {
    onCloseMobile?.();
    onOpenScanReceipt?.();
  }

  function handleOpenCommandPalette(): void {
    onCloseMobile?.();
    onOpenCommandPalette();
  }

  function handleOpenSettings(): void {
    onCloseMobile?.();
    onOpenSettings();
  }

  async function handleSignOut(): Promise<void> {
    if (signingOut) return;
    signingOut = true;
    try {
      onCloseMobile?.();
      await appState.logout();
    } finally {
      signingOut = false;
    }
  }

  useOverlay(() => ({ open: mobileOpen, onClose: () => onCloseMobile?.() }));
</script>

{#if mobileOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="sb-mobile-backdrop" onclick={() => onCloseMobile?.()}></div>
{/if}

<aside
  class="sidebar {mobileOpen ? 'mobile-open' : ''} {keyboardFocused && !mobileOpen ? 'kb-focused' : ''}"
  aria-label="Groups navigation"
>
  <!-- Brand + Command Palette trigger -->
  <div class="sb-top">
    <div class="brand">
      <BrandMark size="sm" />
    </div>

    <div class="sb-top-actions">
      <button
        type="button"
        class="cmd-trigger"
        title="Command palette (⌘K)"
        aria-label="Open command palette"
        onclick={handleOpenCommandPalette}
      >
        <Icon name="search" size={12} />
        <kbd>⌘K</kbd>
      </button>

      {#if mobileOpen}
        <button
          type="button"
          class="btn-icon mobile-close-btn"
          aria-label="Close navigation"
          onclick={() => onCloseMobile?.()}
        >
          <Icon name="x" size={16} />
        </button>
      {/if}
    </div>
  </div>

  <!-- Quiet Groups List (tabs only when at least one group is archived) -->
  {#if hasArchived}
    <div bind:this={tabHeadEl} class="sb-section-head tabbed">
      <button
        bind:this={groupsTabEl}
        type="button"
        class="sb-tab"
        aria-pressed={selectedTab === 'groups'}
        onclick={() => handleTabClick('groups')}
      >
        <span class="sb-tab-label">
          Groups
          <span class="sb-tab-count mono-num">{appState.activeGroups.length}</span>
        </span>
      </button>
      <button
        bind:this={archivedTabEl}
        type="button"
        class="sb-tab"
        aria-pressed={selectedTab === 'archived'}
        onclick={() => handleTabClick('archived')}
      >
        <span class="sb-tab-label">
          Archived
          <span class="sb-tab-count mono-num">{appState.archivedGroups.length}</span>
        </span>
      </button>
      <span bind:this={tabIndEl} class="sb-tab-ind" aria-hidden="true"></span>
      {#if keyboardFocused && !mobileOpen}
        <span class="sb-kb-hint" aria-hidden="true">
          <kbd>↑↓</kbd>
          <kbd>↵</kbd>
        </span>
      {/if}
    </div>
  {:else}
    <div class="sb-section-head">
      <span class="sb-section-label">Groups</span>
      {#if keyboardFocused && !mobileOpen}
        <span class="sb-kb-hint" aria-hidden="true">
          <kbd>↑↓</kbd>
          <kbd>↵</kbd>
        </span>
      {:else if appState.groups.length > 0}
        <span class="sb-section-count mono-num">{appState.groups.length}</span>
      {/if}
    </div>
  {/if}

  <div bind:this={listWrapEl} class="group-list-wrap">
    <nav
      bind:this={groupListEl}
      class="group-list"
      aria-label={selectedTab === 'archived' && hasArchived ? 'Archived groups' : 'Groups'}
      onfocusout={handleGroupListFocusOut}
    >
      {#if appState.groups.length === 0}
        <div class="groups-empty">
          No groups yet. Create one to start splitting.
        </div>
      {:else if groupRows.length === 0}
        <div class="groups-empty">
          No active groups.
        </div>
      {:else}
        {#each groupRows as { group, spend } (group.id)}
          <button
            type="button"
            class="group-row {group.id === effectiveActiveGroupId ? 'active' : ''}"
            data-group-id={group.id}
            aria-current={group.id === appState.activeGroupId ? 'page' : undefined}
            title={formatGroupPreview(group)}
            onpointerdown={() => {
              pointerDownInGroups = true;
            }}
            onpointerup={() => {
              pointerDownInGroups = false;
            }}
            onpointercancel={() => {
              pointerDownInGroups = false;
            }}
            onclick={(e) => handleSelectGroup(group.id, e)}
            onmouseenter={() => (hoveredGroupId = group.id)}
            onmouseleave={() => {
              pointerDownInGroups = false;
              if (hoveredGroupId === group.id) hoveredGroupId = null;
            }}
            onfocus={(e) => handleGroupFocus(e, group.id)}
            onblur={() => {
              if (hoveredGroupId === group.id) hoveredGroupId = null;
            }}
          >
            <span class="g-emoji" aria-hidden="true">{resolveGroupEmoji(group)}</span>
            <span class="g-name">{group.name}</span>
            <span class="g-spend mono-num">
              <span>{spend.primary}</span>
              {#if spend.extraCount > 0}
                <span
                  class="g-spend-extra"
                  aria-label="plus {spend.extraCount} more {spend.extraCount === 1 ? 'currency' : 'currencies'}"
                >
                  +{spend.extraCount}
                </span>
              {/if}
            </span>
          </button>
        {/each}
      {/if}
    </nav>
  </div>

  <!-- Whisper-quiet hover preview + New Group action -->
  <div class="sb-actions">
    <div class="hover-whisper {hoveredGroup ? 'visible' : ''}" aria-live="polite">
      {#if hoveredGroup}
        <span class="whisper-text">{formatGroupPreview(hoveredGroup)}</span>
      {/if}
    </div>

    {#if onOpenScanReceipt}
      <button type="button" class="sb-add-btn" onclick={handleOpenScanReceipt}>
        <Icon name="camera" size={14} />
        <span>Scan receipt</span>
        <kbd aria-hidden="true">R</kbd>
      </button>
    {/if}

    <button type="button" class="sb-add-btn" onclick={handleOpenCreateGroup}>
      <Icon name="plus" size={14} />
      <span>New group</span>
      <kbd>G</kbd>
    </button>
  </div>

  <!-- User Footer -->
  {#if appState.user}
    <div class="sb-footer">
      <button
        type="button"
        class="user-btn"
        onclick={handleOpenSettings}
        title="Profile & API settings"
      >
        <span class="user-avatar" aria-hidden="true">
          {getInitials(appState.user.name)}
        </span>
        <span class="user-meta">
          <span class="user-name">{appState.user.name}</span>
          {#if getPaymentMethodLabel(appState.user.payment_method)}
            <span class="user-pay-badge">{getPaymentMethodLabel(appState.user.payment_method)}</span>
          {:else}
            <span class="user-sub">Settings</span>
          {/if}
        </span>
      </button>

      <button
        type="button"
        class="btn-icon signout-btn"
        title="Sign out"
        aria-label="Sign out"
        disabled={signingOut}
        onclick={handleSignOut}
      >
        <Icon name="log-out" size={14} />
      </button>
    </div>
  {/if}
</aside>

<style>
  .sb-mobile-backdrop {
    display: none;
  }

  .sidebar {
    /* The one warm surface in the app: everything inside takes warm versions of the neutral colours */
    --bg-sidebar: #fdfaf6;
    --bg-subtle: #f7f0e7;
    --bg-hover: #f7f0e7;
    --border-hairline: #f0e8de;
    --border-strong: #ddd2c5;
    --ink-muted: #858490;
    width: var(--sidebar-width);
    flex-shrink: 0;
    height: 100%;
    background: var(--bg-sidebar);
    border-right: 1px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
    user-select: none;
    transition: border-color var(--dur-fast) ease;
  }

  .sidebar.kb-focused {
    border-right-color: var(--border-strong);
  }

  .sb-top {
    height: 56px;
    padding: 0 10px 0 13px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    border-bottom: 1px solid var(--border-hairline);
    flex-shrink: 0;
  }

  .brand {
    display: flex;
    align-items: center;
    min-width: 0;
  }

  .sb-top-actions {
    display: flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .cmd-trigger {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 26px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-muted);
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .cmd-trigger:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .cmd-trigger kbd {
    border: none;
    box-shadow: none;
    background: transparent;
    padding: 0;
    min-width: 0;
    height: auto;
    font-size: 10.5px;
    color: inherit;
  }

  .mobile-close-btn {
    display: none;
  }

  .sb-section-head {
    padding: 12px 13px 6px;
    min-height: 34px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-shrink: 0;
  }

  .sb-section-head.tabbed {
    position: relative;
    height: 34px;
    padding: 0 13px;
    justify-content: flex-start;
    align-items: stretch;
    gap: 16px;
    border-bottom: 1px solid var(--border-hairline);
    white-space: nowrap;
  }

  .sb-tab {
    position: relative;
    display: flex;
    align-items: center;
    padding-top: 6px;
    background: transparent;
    border: none;
  }

  .sb-tab:focus-visible {
    outline: none;
  }

  .sb-tab-label {
    display: inline-flex;
    align-items: baseline;
    gap: 5px;
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.02em;
    line-height: 16px;
    color: var(--ink-secondary);
    border-radius: 3px;
    transition: color var(--dur-fast) ease;
  }

  .sb-tab:hover .sb-tab-label,
  .sb-tab[aria-pressed='true'] .sb-tab-label {
    color: var(--ink-primary);
  }

  .sb-tab:focus-visible .sb-tab-label {
    outline: 2px solid var(--focus-ring);
    outline-offset: 3px;
  }

  .sb-tab-count {
    font-size: 10.5px;
    font-weight: 400;
    color: var(--ink-muted);
  }

  .sb-tab-ind {
    position: absolute;
    left: 0;
    bottom: -1px;
    height: 1.5px;
    background: var(--ink-primary);
    pointer-events: none;
  }

  .sb-section-head.tabbed .sb-kb-hint {
    position: absolute;
    right: 13px;
    top: 20px;
    margin-top: -7.5px;
  }

  .sb-section-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: 0.02em;
    transition: color var(--dur-fast) ease;
  }

  .sidebar.kb-focused .sb-section-label {
    color: var(--ink-primary);
  }

  .sb-section-count {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  .sb-kb-hint {
    display: inline-flex;
    align-items: center;
    gap: 3px;
  }

  .sb-kb-hint kbd {
    min-width: 15px;
    height: 15px;
    padding: 0 3.5px;
    font-size: 9.5px;
    color: var(--ink-muted);
  }

  .group-list-wrap {
    position: relative;
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .group-list {
    flex: 1;
    min-height: 0;
    padding: 3px 8px 6px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .sb-section-head.tabbed + .group-list-wrap .group-list {
    padding: 5px 8px;
  }

  .group-list:global(.ghost) {
    position: absolute;
    inset: 0;
    pointer-events: none;
  }

  .groups-empty {
    padding: 12px 8px;
    font-size: 12px;
    color: var(--ink-muted);
    line-height: 1.45;
  }

  .group-row {
    width: 100%;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 8px;
    border-radius: var(--radius-sm);
    color: var(--ink-secondary);
    font-size: 12.5px;
    font-weight: 500;
    text-align: left;
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .group-row:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .group-row.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs), 0 0 0 1px rgba(17, 24, 39, 0.06);
  }

  .group-row:focus {
    outline: none;
  }

  .group-row:focus-visible,
  .sidebar.kb-focused .group-row:focus {
    outline: none;
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow:
      0 0 0 1px var(--focus-ring),
      0 0 0 3px var(--focus-ring-soft),
      var(--shadow-xs);
  }

  .g-emoji {
    width: 18px;
    font-size: 14px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .g-name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .g-spend {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 11px;
    font-weight: 400;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .g-spend-extra {
    display: inline-flex;
    align-items: center;
    padding: 0 3.5px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-muted);
    font-size: 9.5px;
    font-weight: 500;
    line-height: 1.45;
  }

  .group-row.active .g-spend {
    color: var(--ink-secondary);
  }

  .group-row.active .g-spend-extra {
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
  }

  .sb-actions {
    padding: 4px 8px 8px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    flex-shrink: 0;
  }

  .hover-whisper {
    height: 18px;
    padding: 0 6px;
    display: flex;
    align-items: center;
    opacity: 0;
    transition: opacity var(--dur-fast) ease;
    pointer-events: none;
  }

  .hover-whisper.visible {
    opacity: 1;
  }

  .whisper-text {
    font-size: 11px;
    color: var(--ink-muted);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .sb-add-btn {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 6px 8px;
    border-radius: var(--radius-sm);
    color: var(--ink-secondary);
    font-size: 12.5px;
    font-weight: 500;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .sb-add-btn span {
    flex: 1;
    text-align: left;
  }

  .sb-add-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sb-footer {
    padding: 8px;
    border-top: 1px solid var(--border-hairline);
    display: flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  .user-btn {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 5px 6px;
    border-radius: var(--radius-sm);
    text-align: left;
    transition: background var(--dur-fast) ease;
  }

  .user-btn:hover {
    background: var(--bg-hover);
  }

  .user-avatar {
    width: 26px;
    height: 26px;
    border-radius: var(--radius-full);
    background: var(--bg-accent-soft);
    border: 1px solid var(--border-hairline);
    color: var(--ink-primary);
    font-size: 10.5px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .user-meta {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 1px;
  }

  .user-name {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    line-height: 1.25;
  }

  .user-pay-badge {
    display: inline-flex;
    align-items: center;
    width: fit-content;
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-xs);
    padding: 0 5px;
    line-height: 1.45;
  }

  .user-sub {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.25;
  }

  .signout-btn {
    flex-shrink: 0;
  }

  @media (max-width: 767px) {
    .sb-mobile-backdrop {
      display: block;
      position: fixed;
      inset: 0;
      z-index: calc(var(--z-modal) - 5);
      background: rgba(17, 24, 39, 0.32);
      backdrop-filter: blur(1px);
    }

    .sidebar {
      position: fixed;
      top: 0;
      bottom: 0;
      left: 0;
      width: min(290px, 84vw);
      z-index: var(--z-modal);
      transform: translateX(-100%);
      transition: transform 180ms var(--ease-out), box-shadow 180ms var(--ease-out);
    }

    /* Only while open: closed, the shadow would reach back onto the page's left edge */
    .sidebar.mobile-open {
      transform: translateX(0);
      box-shadow: var(--shadow-modal);
    }

    .sidebar kbd {
      display: none;
    }

    .mobile-close-btn {
      display: inline-flex;
      width: 36px;
      height: 36px;
    }

    .sb-section-head.tabbed {
      height: 46px;
      min-height: 46px;
      padding: 0 13px;
      gap: 20px;
    }

    .sb-tab {
      min-height: 44px;
      min-width: 44px;
      padding-top: 4px;
    }

    .sb-tab-label {
      font-size: 12.5px;
    }

    .sb-tab-count {
      font-size: 11.5px;
    }

    .group-row,
    .sb-add-btn,
    .user-btn {
      min-height: 44px;
    }

    .signout-btn {
      width: 44px;
      height: 44px;
    }

    .sb-top-actions {
      gap: 8px;
    }

    .cmd-trigger {
      justify-content: center;
      width: 36px;
      height: 36px;
      padding: 0;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .sb-tab-label,
    .sb-section-label {
      transition: none;
    }
  }
</style>
