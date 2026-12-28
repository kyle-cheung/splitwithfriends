<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from './lib/api/client';
  import AuthView from './lib/components/AuthView.svelte';
  import BalancesPanel from './lib/components/BalancesPanel.svelte';
  import BulkActionBar from './lib/components/BulkActionBar.svelte';
  import CommandPalette from './lib/components/CommandPalette.svelte';
  import CreateGroupModal from './lib/components/CreateGroupModal.svelte';
  import ExpenseInspector from './lib/components/ExpenseInspector.svelte';
  import ExpenseTable from './lib/components/ExpenseTable.svelte';
  import GroupHeader from './lib/components/GroupHeader.svelte';
  import Icon from './lib/components/Icon.svelte';
  import InviteModal from './lib/components/InviteModal.svelte';
  import JoinView from './lib/components/JoinView.svelte';
  import QuickAddBar from './lib/components/QuickAddBar.svelte';
  import SettleModal, { type SettleContext } from './lib/components/SettleModal.svelte';
  import SettingsModal from './lib/components/SettingsModal.svelte';
  import ShortcutsModal from './lib/components/ShortcutsModal.svelte';
  import Sidebar from './lib/components/Sidebar.svelte';
  import ToastHost from './lib/components/ToastHost.svelte';
  import { appState, extractErrorMessage } from './lib/stores/app.svelte';
  import { toast } from './lib/stores/toast.svelte';
  import type {
    CreateExpensePayload,
    CreateSettlementPayload,
    Expense,
    Settlement,
    SuggestedTransfer,
    UpdateExpensePayload,
  } from './lib/types';

  // Client-side route state
  let pathname = $state(
    typeof window !== 'undefined' ? window.location.pathname : '/',
  );

  let joinToken = $derived.by<string | null>(() => {
    const match = pathname.match(/^\/join\/([^/?#]+)\/?$/);
    if (!match) return null;
    try {
      return decodeURIComponent(match[1]);
    } catch {
      return match[1];
    }
  });

  // Modals, overlays, and responsive drawers
  let createGroupOpen = $state(false);
  let inviteOpen = $state(false);
  let settingsOpen = $state(false);
  let settingsInitialTab = $state<'profile' | 'tokens'>('profile');
  let commandPaletteOpen = $state(false);
  let shortcutsOpen = $state(false);
  let settleContext = $state<SettleContext | null>(null);

  let mobileSidebarOpen = $state(false);
  let mobileRightPanelOpen = $state(false);

  // Mutation busy flags
  let creatingExpense = $state(false);
  let savingExpense = $state(false);
  let bulkBusy = $state(false);
  let submittingSettlement = $state(false);

  // Refs & keyboard range selection anchor
  let quickAddRef = $state<{ focusTitle: () => Promise<void> } | null>(null);
  let selectionAnchorIndex = $state(-1);

  let activeGroup = $derived(appState.activeGroup);
  let currentMemberId = $derived(appState.currentMember?.id ?? null);
  let isInspecting = $derived(
    appState.rightPanelMode === 'inspector' && appState.inspectedExpense !== null,
  );
  let rightPanelCollapsed = $derived(appState.rightPanelMode === 'hidden');
  let effectiveSimplifyDebts = $derived(
    appState.balances
      ? appState.balances.simplify_debts
      : (activeGroup?.simplify_debts ?? true),
  );

  onMount(() => {
    void appState.init();

    const handlePopstate = () => {
      pathname = window.location.pathname;
    };
    const handleResize = () => {
      if (window.innerWidth >= 768) {
        if (mobileSidebarOpen) mobileSidebarOpen = false;
        if (mobileRightPanelOpen) mobileRightPanelOpen = false;
      }
    };
    window.addEventListener('popstate', handlePopstate);
    window.addEventListener('resize', handleResize, { passive: true });
    return () => {
      window.removeEventListener('popstate', handlePopstate);
      window.removeEventListener('resize', handleResize);
    };
  });

  // Reset transient UI state when switching active groups
  let lastGroupId = '';
  $effect(() => {
    const gid = appState.activeGroupId ?? '';
    if (gid !== lastGroupId) {
      lastGroupId = gid;
      selectionAnchorIndex = -1;
      mobileRightPanelOpen = false;
      settleContext = null;
    }
  });

  // Keep focusedExpenseIndex in bounds when expenses list changes
  $effect(() => {
    const len = appState.expenses.length;
    if (len === 0) {
      if (appState.focusedExpenseIndex !== -1) {
        appState.focusedExpenseIndex = -1;
      }
      selectionAnchorIndex = -1;
    } else if (appState.focusedExpenseIndex >= len) {
      appState.focusedExpenseIndex = len - 1;
    }
  });

  function isMobileViewport(): boolean {
    return typeof window !== 'undefined' && window.innerWidth < 768;
  }

  function navigateToRoot(): void {
    if (typeof window !== 'undefined' && window.location.pathname !== '/') {
      try {
        window.history.pushState({}, '', '/');
      } catch {
        // Ignore history restrictions
      }
    }
    pathname = '/';
  }

  async function handleJoinComplete(groupId: string): Promise<void> {
    navigateToRoot();
    if (appState.activeGroupId !== groupId) {
      await appState.selectGroup(groupId, { force: true });
    }
  }

  function handleNavigateHome(): void {
    navigateToRoot();
    if (appState.user && appState.groups.length === 0) {
      void appState.loadGroups();
    }
  }

  function openSettings(tab: 'profile' | 'tokens' = 'profile'): void {
    settingsInitialTab = tab;
    settingsOpen = true;
  }

  function openMobileBalances(): void {
    appState.inspectExpense(null);
    appState.rightPanelMode = 'balances';
    mobileRightPanelOpen = true;
  }

  function handleToggleBalances(): void {
    if (!activeGroup) return;
    if (isMobileViewport()) {
      if (mobileRightPanelOpen && appState.rightPanelMode === 'balances') {
        mobileRightPanelOpen = false;
      } else {
        openMobileBalances();
      }
      return;
    }
    appState.toggleBalancesPanel();
  }

  function handleCloseBalancesPanel(): void {
    if (isMobileViewport()) {
      mobileRightPanelOpen = false;
    } else {
      appState.rightPanelMode = 'hidden';
    }
  }

  function handleCloseInspector(): void {
    appState.inspectExpense(null);
  }

  async function focusQuickAdd(): Promise<void> {
    if (!activeGroup || !quickAddRef) return;
    await quickAddRef.focusTitle();
  }

  // Expense CRUD handlers
  async function handleCreateExpense(payload: CreateExpensePayload): Promise<boolean> {
    if (creatingExpense) return false;
    creatingExpense = true;
    try {
      await appState.createExpense(payload);
      return true;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not add expense'));
      return false;
    } finally {
      creatingExpense = false;
    }
  }

  async function handleInlineUpdateExpense(
    id: string,
    patch: UpdateExpensePayload,
  ): Promise<void> {
    try {
      await appState.updateExpense(id, patch);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update expense'));
    }
  }

  async function handleUpdateExpense(
    id: string,
    patch: UpdateExpensePayload,
  ): Promise<void> {
    if (savingExpense) return;
    savingExpense = true;
    try {
      await appState.updateExpense(id, patch);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not save expense changes'));
    } finally {
      savingExpense = false;
    }
  }

  async function handleDeleteExpense(expense: Expense): Promise<void> {
    if (savingExpense) return;
    savingExpense = true;
    try {
      const wasMobileInspector = isMobileViewport() && mobileRightPanelOpen;
      await appState.deleteExpense(expense.id);
      if (wasMobileInspector) {
        mobileRightPanelOpen = false;
      }
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not delete expense'));
    } finally {
      savingExpense = false;
    }
  }

  // Row focus, inspect, and selection
  function handleExpenseRowClick(expense: Expense, index: number): void {
    appState.focusedExpenseIndex = index;
    appState.inspectExpense(expense.id);
    if (isMobileViewport()) {
      mobileRightPanelOpen = true;
    }
  }

  function handleToggleSelectExpense(id: string, shiftKey: boolean): void {
    const idx = appState.expenses.findIndex((e) => e.id === id);
    if (idx < 0) return;

    if (shiftKey && selectionAnchorIndex >= 0) {
      const start = Math.min(selectionAnchorIndex, idx);
      const end = Math.max(selectionAnchorIndex, idx);
      const rangeIds = appState.expenses.slice(start, end + 1).map((e) => e.id);
      appState.setSelectedExpenseIds([...appState.selectedExpenseIds, ...rangeIds]);
      appState.focusedExpenseIndex = idx;
      return;
    }

    const exists = appState.selectedExpenseIds.includes(id);
    if (exists) {
      appState.setSelectedExpenseIds(
        appState.selectedExpenseIds.filter((eid) => eid !== id),
      );
    } else {
      appState.setSelectedExpenseIds([...appState.selectedExpenseIds, id]);
    }
    selectionAnchorIndex = idx;
    appState.focusedExpenseIndex = idx;
  }

  function handleToggleSelectAll(): void {
    const allIds = appState.expenses.map((e) => e.id);
    if (allIds.length === 0) return;
    const allSelected =
      appState.selectedExpenseIds.length === allIds.length &&
      allIds.every((id) => appState.selectedExpenseIds.includes(id));

    if (allSelected) {
      appState.clearSelection();
      selectionAnchorIndex = -1;
    } else {
      appState.setSelectedExpenseIds(allIds);
    }
  }

  // Bulk actions
  async function handleBulkSetCurrency(currency: string): Promise<void> {
    if (bulkBusy || appState.selectedExpenseIds.length === 0) return;
    bulkBusy = true;
    try {
      await appState.bulkUpdateExpenses({
        expense_ids: [...appState.selectedExpenseIds],
        paid_currency: currency,
        settle_currency: currency,
      });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update currency'));
    } finally {
      bulkBusy = false;
    }
  }

  async function handleBulkSetPaidBy(memberId: string): Promise<void> {
    if (bulkBusy || appState.selectedExpenseIds.length === 0) return;
    bulkBusy = true;
    try {
      await appState.bulkUpdateExpenses({
        expense_ids: [...appState.selectedExpenseIds],
        paid_by_member_id: memberId,
      });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update payer'));
    } finally {
      bulkBusy = false;
    }
  }

  async function handleBulkSplitEquallyAll(): Promise<void> {
    if (bulkBusy || appState.selectedExpenseIds.length === 0) return;
    bulkBusy = true;
    try {
      await appState.bulkUpdateExpenses({
        expense_ids: [...appState.selectedExpenseIds],
        split_type: 'equal',
        split_scope: 'all_group',
      });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not reset splits'));
    } finally {
      bulkBusy = false;
    }
  }

  async function handleBulkDelete(): Promise<void> {
    if (bulkBusy || appState.selectedExpenseIds.length === 0) return;
    bulkBusy = true;
    try {
      await appState.bulkDeleteExpenses([...appState.selectedExpenseIds]);
      selectionAnchorIndex = -1;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not delete selected expenses'));
    } finally {
      bulkBusy = false;
    }
  }

  // Balances & Settlements handlers
  async function handleToggleSimplifyDebts(enabled: boolean): Promise<void> {
    if (!activeGroup) return;
    try {
      await appState.updateGroup(activeGroup.id, { simplify_debts: enabled });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update debt simplification'));
    }
  }

  function handleQuickSettleSplit(expense: Expense, memberId: string): void {
    if (memberId === expense.paid_by_member_id) return;
    const sp = expense.splits.find((s) => s.member_id === memberId);
    if (!sp) return;
    const remaining = Math.max(0, sp.share_minor - sp.settled_minor);
    if (remaining <= 0) {
      toast.info('This share is already settled');
      return;
    }
    settleContext = {
      mode: 'expense_split',
      fromMemberId: memberId,
      toMemberId: expense.paid_by_member_id,
      currency: expense.settle_currency,
      amountMinor: remaining,
      expense,
    };
  }

  function handleOpenSettleTransfer(transfer: SuggestedTransfer): void {
    settleContext = {
      mode: 'balance_total',
      fromMemberId: transfer.from_member_id,
      toMemberId: transfer.to_member_id,
      currency: transfer.currency,
      amountMinor: transfer.amount_minor,
    };
  }

  async function handleCreateSettlement(
    payload: CreateSettlementPayload,
  ): Promise<void> {
    if (submittingSettlement) return;
    submittingSettlement = true;
    try {
      await appState.createSettlement(payload);
      settleContext = null;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not record settlement'));
    } finally {
      submittingSettlement = false;
    }
  }

  async function handleVoidSettlement(settlement: Settlement): Promise<void> {
    try {
      await appState.voidSettlement(settlement.id);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not undo settlement'));
    }
  }

  async function handleCopyInviteLink(): Promise<void> {
    if (!activeGroup) {
      toast.info('Create or select a group first');
      return;
    }
    try {
      const res = await api.invites.get(activeGroup.id);
      const url = `${window.location.origin}/join/${res.invite_token}`;
      try {
        await navigator.clipboard.writeText(url);
      } catch {
        const el = document.createElement('textarea');
        el.value = url;
        el.style.position = 'fixed';
        el.style.opacity = '0';
        document.body.appendChild(el);
        el.select();
        document.execCommand('copy');
        document.body.removeChild(el);
      }
      toast.success('Invite link copied');
    } catch {
      inviteOpen = true;
    }
  }

  function settleFocusedExpenseShortcut(): void {
    if (!activeGroup) return;
    const focused =
      appState.focusedExpenseIndex >= 0
        ? (appState.expenses[appState.focusedExpenseIndex] ?? null)
        : appState.inspectedExpense;
    if (!focused) return;

    // Prefer current user's own unsettled share; otherwise first unsettled debtor split
    if (currentMemberId && focused.paid_by_member_id !== currentMemberId) {
      const mySplit = focused.splits.find((s) => s.member_id === currentMemberId);
      if (mySplit && mySplit.share_minor - mySplit.settled_minor > 0) {
        handleQuickSettleSplit(focused, currentMemberId);
        return;
      }
    }
    const debtor = focused.splits.find(
      (s) =>
        s.member_id !== focused.paid_by_member_id &&
        s.share_minor - s.settled_minor > 0,
    );
    if (debtor) {
      handleQuickSettleSplit(focused, debtor.member_id);
    } else {
      toast.info('This expense is already settled');
    }
  }

  // Global keyboard ergonomics (Natural Arrow Keys — zero J/K)
  function isTypingTarget(target: EventTarget | null): boolean {
    const el = target instanceof Element ? target : document.activeElement;
    if (!el) return false;
    const tag = el.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
    if (el instanceof HTMLElement && el.isContentEditable) return true;
    if (el.closest('[contenteditable="true"]')) return true;
    return false;
  }

  function isInteractiveControl(target: EventTarget | null): boolean {
    const el = target instanceof Element ? target : document.activeElement;
    if (!el) return false;
    return Boolean(el.closest('button, a[href], [role="button"], [role="switch"]'));
  }

  function hasOpenModal(): boolean {
    return (
      commandPaletteOpen ||
      shortcutsOpen ||
      createGroupOpen ||
      inviteOpen ||
      settingsOpen ||
      settleContext !== null
    );
  }

  function hasOpenMobileDrawer(): boolean {
    return mobileSidebarOpen || mobileRightPanelOpen;
  }

  function hasOpenPopover(): boolean {
    return Boolean(
      document.querySelector(
        '.ps-menu, .sp-popover, .gh-popover, .qa-sheet-backdrop',
      ),
    );
  }

  $effect(() => {
    if (!appState.authChecked || !appState.user || joinToken !== null) return;

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.isComposing) return;

      const mod = e.metaKey || e.ctrlKey;
      const lowerKey = e.key.toLowerCase();

      // ⌘K / Ctrl+K toggles Command Palette
      if (mod && !e.altKey && lowerKey === 'k') {
        if (hasOpenPopover()) return;
        if (commandPaletteOpen) {
          e.preventDefault();
          commandPaletteOpen = false;
          return;
        }
        if (!hasOpenModal() && !hasOpenMobileDrawer()) {
          e.preventDefault();
          commandPaletteOpen = true;
        }
        return;
      }

      // Escape: close topmost overlay -> else clear selection -> else return inspector to balances
      if (e.key === 'Escape') {
        if (hasOpenPopover()) return;
        if (commandPaletteOpen) {
          e.preventDefault();
          commandPaletteOpen = false;
          return;
        }
        if (shortcutsOpen) {
          e.preventDefault();
          shortcutsOpen = false;
          return;
        }
        if (settleContext !== null) {
          e.preventDefault();
          settleContext = null;
          return;
        }
        if (inviteOpen) {
          e.preventDefault();
          inviteOpen = false;
          return;
        }
        if (createGroupOpen) {
          e.preventDefault();
          createGroupOpen = false;
          return;
        }
        if (settingsOpen) {
          e.preventDefault();
          settingsOpen = false;
          return;
        }
        if (mobileSidebarOpen) {
          e.preventDefault();
          mobileSidebarOpen = false;
          return;
        }
        if (isTypingTarget(e.target)) {
          (document.activeElement as HTMLElement | null)?.blur?.();
          return;
        }
        if (mobileRightPanelOpen) {
          e.preventDefault();
          mobileRightPanelOpen = false;
          if (appState.rightPanelMode === 'inspector') {
            appState.inspectExpense(null);
          }
          return;
        }
        if (appState.selectedExpenseIds.length > 0) {
          e.preventDefault();
          appState.clearSelection();
          selectionAnchorIndex = -1;
          return;
        }
        if (appState.rightPanelMode === 'inspector') {
          e.preventDefault();
          appState.inspectExpense(null);
          return;
        }
        return;
      }

      // Strictly ignore workspace shortcuts when typing or inside any open modal/popover/mobile drawer
      if (
        isTypingTarget(e.target) ||
        hasOpenModal() ||
        hasOpenPopover() ||
        hasOpenMobileDrawer()
      ) {
        return;
      }

      // ⌘A / Ctrl+A: select all visible expenses
      if (mod && !e.altKey && lowerKey === 'a') {
        if (activeGroup && appState.expenses.length > 0) {
          e.preventDefault();
          appState.setSelectedExpenseIds(appState.expenses.map((ex) => ex.id));
        }
        return;
      }

      // Ignore remaining shortcuts when Ctrl/Meta/Alt is held
      if (mod || e.altKey) return;

      // ? toggles keyboard shortcuts reference modal
      if (e.key === '?') {
        e.preventDefault();
        shortcutsOpen = !shortcutsOpen;
        return;
      }

      // / opens Command Palette
      if (e.key === '/' && !e.shiftKey) {
        e.preventDefault();
        commandPaletteOpen = true;
        return;
      }

      // ArrowDown / ArrowUp (with optional Shift range multi-select)
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        const len = appState.expenses.length;
        if (!activeGroup || len === 0) return;
        e.preventDefault();

        const delta = e.key === 'ArrowDown' ? 1 : -1;
        const currentIdx = appState.focusedExpenseIndex;

        if (e.shiftKey) {
          const anchor =
            selectionAnchorIndex >= 0
              ? selectionAnchorIndex
              : currentIdx >= 0
                ? currentIdx
                : delta > 0
                  ? 0
                  : len - 1;
          selectionAnchorIndex = anchor;
          const nextIdx =
            currentIdx < 0
              ? anchor
              : Math.max(0, Math.min(len - 1, currentIdx + delta));
          appState.focusedExpenseIndex = nextIdx;
          const start = Math.min(anchor, nextIdx);
          const end = Math.max(anchor, nextIdx);
          appState.setSelectedExpenseIds(
            appState.expenses.slice(start, end + 1).map((ex) => ex.id),
          );
        } else {
          const nextIdx =
            currentIdx < 0
              ? delta > 0
                ? 0
                : len - 1
              : Math.max(0, Math.min(len - 1, currentIdx + delta));
          appState.focusedExpenseIndex = nextIdx;
          selectionAnchorIndex = -1;
        }
        return;
      }

      // Remaining single-key shortcuts require no Shift
      if (e.shiftKey) return;

      // Space or x toggles checkbox selection on focused row
      if (e.key === ' ' || lowerKey === 'x') {
        if (e.key === ' ' && isInteractiveControl(e.target)) return;
        const idx = appState.focusedExpenseIndex;
        if (activeGroup && idx >= 0 && idx < appState.expenses.length) {
          e.preventDefault();
          handleToggleSelectExpense(appState.expenses[idx].id, false);
        }
        return;
      }

      // Enter inspects focused expense
      if (e.key === 'Enter') {
        if (isInteractiveControl(e.target)) return;
        const idx = appState.focusedExpenseIndex;
        if (activeGroup && idx >= 0 && idx < appState.expenses.length) {
          e.preventDefault();
          handleExpenseRowClick(appState.expenses[idx], idx);
        }
        return;
      }

      // Backspace / Delete removes selected expenses or focused/inspected expense
      if (e.key === 'Backspace' || e.key === 'Delete') {
        if (!activeGroup) return;
        if (appState.selectedExpenseIds.length > 0) {
          e.preventDefault();
          void handleBulkDelete();
          return;
        }
        const focused =
          appState.focusedExpenseIndex >= 0
            ? (appState.expenses[appState.focusedExpenseIndex] ?? null)
            : appState.inspectedExpense;
        if (focused) {
          e.preventDefault();
          void handleDeleteExpense(focused);
        }
        return;
      }

      // c: focus Quick Add title input
      if (lowerKey === 'c') {
        if (activeGroup) {
          e.preventDefault();
          void focusQuickAdd();
        }
        return;
      }

      // b: toggle right Balances panel
      if (lowerKey === 'b') {
        if (activeGroup) {
          e.preventDefault();
          handleToggleBalances();
        }
        return;
      }

      // g: open Create Group modal
      if (lowerKey === 'g') {
        e.preventDefault();
        createGroupOpen = true;
        return;
      }

      // i: open Invite modal (if active group)
      if (lowerKey === 'i') {
        if (activeGroup) {
          e.preventDefault();
          inviteOpen = true;
        }
        return;
      }

      // s: settle focused expense
      if (lowerKey === 's') {
        if (activeGroup) {
          e.preventDefault();
          settleFocusedExpenseShortcut();
        }
      }
    };

    window.addEventListener('keydown', handleKeydown);
    return () => window.removeEventListener('keydown', handleKeydown);
  });
</script>

{#if !appState.authChecked}
  <div class="boot-shell" role="status" aria-label="Loading workspace">
    <div class="boot-card">
      <span class="boot-mark" aria-hidden="true">
        <Icon name="scale" size={16} strokeWidth={2.1} />
      </span>
      <span class="boot-label">SplitWithFriends</span>
    </div>
  </div>
{:else if joinToken !== null}
  <JoinView
    token={joinToken}
    onJoined={(gid) => void handleJoinComplete(gid)}
    onNavigateHome={handleNavigateHome}
  />
{:else if !appState.user}
  <AuthView />
{:else}
  <div class="app-shell">
    <!-- Left Sidebar (236px desktop; slide-out overlay drawer on < 768px) -->
    <Sidebar
      onOpenCreateGroup={() => (createGroupOpen = true)}
      onOpenCommandPalette={() => (commandPaletteOpen = true)}
      onOpenSettings={() => openSettings('profile')}
      mobileOpen={mobileSidebarOpen}
      onCloseMobile={() => (mobileSidebarOpen = false)}
    />

    <!-- Center Workspace Canvas -->
    <main class="canvas">
      {#if appState.groups.length === 0}
        <header class="empty-mobile-bar">
          <button
            type="button"
            class="btn-icon empty-menu-btn"
            aria-label="Open groups menu"
            onclick={() => (mobileSidebarOpen = true)}
          >
            <Icon name="menu" size={18} />
          </button>
          <span class="empty-mobile-brand">SplitWithFriends</span>
        </header>

        <section class="empty-workspace" aria-label="Get started">
          <div class="empty-card">
            <span class="empty-icon" aria-hidden="true">
              <Icon name="scale" size={20} strokeWidth={1.9} />
            </span>
            <h1 class="empty-title">Create your first spend group</h1>
            <p class="empty-copy">
              Track shared expenses for a trip, household, or dinner. Split evenly, by exact amounts, or percentages across currencies.
            </p>
            <button
              type="button"
              class="btn btn-primary empty-cta"
              onclick={() => (createGroupOpen = true)}
            >
              <Icon name="plus" size={14} strokeWidth={2.2} />
              <span>Create group</span>
              <kbd class="empty-cta-kbd">G</kbd>
            </button>
            <div class="empty-hints">
              <button
                type="button"
                class="empty-hint-btn"
                onclick={() => (commandPaletteOpen = true)}
              >
                <kbd>⌘K</kbd>
                <span>Command palette</span>
              </button>
              <span class="empty-hint-dot" aria-hidden="true">·</span>
              <button
                type="button"
                class="empty-hint-btn"
                onclick={() => (shortcutsOpen = true)}
              >
                <kbd>?</kbd>
                <span>Shortcuts</span>
              </button>
            </div>
          </div>
        </section>
      {:else if activeGroup}
        <GroupHeader
          onOpenInvite={() => (inviteOpen = true)}
          onOpenMobileMenu={() => (mobileSidebarOpen = true)}
          onOpenMobileBalances={openMobileBalances}
        />

        <QuickAddBar
          bind:this={quickAddRef}
          group={activeGroup}
          members={appState.members}
          {currentMemberId}
          submitting={creatingExpense}
          onCreateExpense={handleCreateExpense}
        />

        <div class="sheet-stage">
          <ExpenseTable
            expenses={appState.expenses}
            members={appState.members}
            {currentMemberId}
            focusedIndex={appState.focusedExpenseIndex}
            selectedIds={appState.selectedExpenseIds}
            inspectedExpenseId={appState.inspectedExpenseId}
            loading={appState.loadingGroup}
            onRowClick={handleExpenseRowClick}
            onToggleSelect={handleToggleSelectExpense}
            onToggleSelectAll={handleToggleSelectAll}
            onInlineUpdate={handleInlineUpdateExpense}
            onQuickSettleSplit={handleQuickSettleSplit}
          />

          <div class="bulk-float">
            <BulkActionBar
              selectedCount={appState.selectedExpenseIds.length}
              availableCurrencies={activeGroup.available_currencies}
              members={appState.members}
              {currentMemberId}
              busy={bulkBusy}
              onClear={() => {
                appState.clearSelection();
                selectionAnchorIndex = -1;
              }}
              onSetCurrency={handleBulkSetCurrency}
              onSetPaidBy={handleBulkSetPaidBy}
              onSplitEquallyAll={handleBulkSplitEquallyAll}
              onDelete={handleBulkDelete}
            />
          </div>
        </div>
      {/if}
    </main>

    <!-- Right Panel (Balances or Expense Inspector) -->
    {#if activeGroup}
      {#if mobileRightPanelOpen}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          class="rp-mobile-backdrop"
          onclick={() => (mobileRightPanelOpen = false)}
        ></div>
      {/if}

      <aside
        class="right-panel {rightPanelCollapsed ? 'collapsed' : ''} {isInspecting ? 'inspecting' : ''} {mobileRightPanelOpen ? 'mobile-open' : ''}"
        aria-label={isInspecting ? 'Expense details' : 'Group balances'}
      >
        <div class="rp-sheet-handle" aria-hidden="true">
          <span></span>
        </div>

        <div class="rp-inner">
          {#if isInspecting && appState.inspectedExpense}
            <ExpenseInspector
              expense={appState.inspectedExpense}
              group={activeGroup}
              members={appState.members}
              {currentMemberId}
              settlements={appState.settlements}
              saving={savingExpense}
              onClose={handleCloseInspector}
              onUpdateExpense={handleUpdateExpense}
              onDeleteExpense={handleDeleteExpense}
              onSettleSplit={handleQuickSettleSplit}
              onVoidSettlement={handleVoidSettlement}
            />
          {:else}
            <BalancesPanel
              group={activeGroup}
              members={appState.members}
              {currentMemberId}
              balances={appState.balances}
              settlements={appState.settlements}
              loading={appState.loadingGroup}
              onClose={handleCloseBalancesPanel}
              onToggleSimplifyDebts={handleToggleSimplifyDebts}
              onOpenSettleTransfer={handleOpenSettleTransfer}
              onVoidSettlement={handleVoidSettlement}
            />
          {/if}
        </div>
      </aside>
    {/if}
  </div>

  <!-- Modals & Command Palette -->
  <CreateGroupModal
    open={createGroupOpen}
    onClose={() => (createGroupOpen = false)}
  />

  <InviteModal
    open={inviteOpen}
    onClose={() => (inviteOpen = false)}
  />

  <SettingsModal
    open={settingsOpen}
    initialTab={settingsInitialTab}
    onClose={() => (settingsOpen = false)}
  />

  {#if activeGroup}
    <SettleModal
      open={settleContext !== null}
      context={settleContext}
      group={activeGroup}
      members={appState.members}
      {currentMemberId}
      submitting={submittingSettlement}
      onClose={() => (settleContext = null)}
      onSubmit={handleCreateSettlement}
    />
  {/if}

  <CommandPalette
    open={commandPaletteOpen}
    groups={appState.groups}
    activeGroupId={appState.activeGroupId}
    balancesOpen={appState.rightPanelMode !== 'hidden'}
    simplifyDebts={effectiveSimplifyDebts}
    onClose={() => (commandPaletteOpen = false)}
    onSelectGroup={(gid) => void appState.selectGroup(gid)}
    onNewExpense={() => void focusQuickAdd()}
    onNewGroup={() => (createGroupOpen = true)}
    onCopyInviteLink={() => void handleCopyInviteLink()}
    onToggleBalances={handleToggleBalances}
    onToggleSimplifyDebts={() => void handleToggleSimplifyDebts(!effectiveSimplifyDebts)}
    onOpenProfile={() => openSettings('profile')}
    onOpenShortcuts={() => (shortcutsOpen = true)}
  />

  <ShortcutsModal
    open={shortcutsOpen}
    onClose={() => (shortcutsOpen = false)}
  />
{/if}

<ToastHost />

<style>
  /* Calm minimal boot loading state */
  .boot-shell {
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-canvas);
  }

  .boot-card {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    animation: bootPulse 1.4s ease-in-out infinite;
  }

  .boot-mark {
    width: 26px;
    height: 26px;
    border-radius: var(--radius-sm);
    background: var(--action-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .boot-label {
    font-size: 13.5px;
    font-weight: 600;
    letter-spacing: -0.02em;
    color: var(--ink-secondary);
  }

  @keyframes bootPulse {
    0%,
    100% {
      opacity: 0.55;
    }
    50% {
      opacity: 1;
    }
  }

  /* 3-Zone Linear Light Shell */
  .app-shell {
    --header-height: 56px;
    --rp-balances-width: 284px;
    --rp-inspector-width: 316px;
    height: 100%;
    width: 100%;
    display: flex;
    background: var(--bg-canvas);
    overflow: hidden;
  }

  /* Center Sheet Canvas */
  .canvas {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg-canvas);
    overflow: hidden;
    position: relative;
  }

  .sheet-stage {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    position: relative;
    overflow: hidden;
  }

  .bulk-float {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 16px;
    z-index: var(--z-bulkbar);
    pointer-events: none;
  }

  .bulk-float :global(.bulk-dock) {
    position: static;
    margin-top: 0;
    bottom: auto;
  }

  /* Welcoming Empty Workspace (0 groups) */
  .empty-mobile-bar {
    display: none;
  }

  .empty-workspace {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 32px 20px;
    background: var(--bg-canvas);
  }

  .empty-card {
    width: 100%;
    max-width: 380px;
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
  }

  .empty-icon {
    width: 44px;
    height: 44px;
    border-radius: var(--radius-lg);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-primary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 4px;
    box-shadow: var(--shadow-xs);
  }

  .empty-title {
    font-size: 16px;
    font-weight: 600;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
  }

  .empty-copy {
    font-size: 13px;
    line-height: 1.55;
    color: var(--ink-secondary);
  }

  .empty-cta {
    margin-top: 8px;
    height: 36px;
    padding: 0 14px;
    gap: 7px;
    font-size: 13px;
  }

  .empty-cta-kbd {
    background: rgba(255, 255, 255, 0.14);
    border-color: rgba(255, 255, 255, 0.24);
    color: var(--ink-inverse);
    box-shadow: none;
  }

  .empty-hints {
    margin-top: 10px;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
    color: var(--ink-muted);
  }

  .empty-hint-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 3px 6px;
    border-radius: var(--radius-xs);
    color: var(--ink-muted);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .empty-hint-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .empty-hint-dot {
    opacity: 0.5;
  }

  /* Right Panel (Desktop Docked Column) */
  .rp-mobile-backdrop {
    display: none;
  }

  .right-panel {
    width: var(--rp-balances-width);
    flex-shrink: 0;
    height: 100%;
    border-left: 1px solid var(--border-hairline);
    background: #fafbfc;
    overflow: hidden;
    display: flex;
    flex-direction: column;
    transition:
      width var(--dur-normal) var(--ease-out),
      border-left-width var(--dur-normal) var(--ease-out);
  }

  .right-panel.inspecting {
    width: var(--rp-inspector-width);
  }

  .right-panel.collapsed {
    width: 0;
    border-left-width: 0;
  }

  .rp-sheet-handle {
    display: none;
  }

  .rp-inner {
    width: var(--rp-balances-width);
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }

  .right-panel.inspecting .rp-inner {
    width: var(--rp-inspector-width);
  }

  @media (max-width: 1080px) {
    .app-shell {
      --rp-balances-width: 276px;
      --rp-inspector-width: 296px;
    }
  }

  /* Mobile Responsive Polish (< 768px) */
  @media (max-width: 767px) {
    .empty-mobile-bar {
      height: 56px;
      padding: 0 10px;
      border-bottom: 1px solid var(--border-hairline);
      display: flex;
      align-items: center;
      gap: 8px;
      flex-shrink: 0;
    }

    .empty-menu-btn {
      width: 44px;
      height: 44px;
    }

    .empty-mobile-brand {
      font-size: 14px;
      font-weight: 600;
      letter-spacing: -0.02em;
      color: var(--ink-primary);
    }

    .empty-cta-kbd,
    .empty-hints {
      display: none;
    }

    .bulk-float {
      bottom: 10px;
    }

    .rp-mobile-backdrop {
      display: block;
      position: fixed;
      inset: 0;
      z-index: calc(var(--z-modal) - 6);
      background: rgba(17, 24, 39, 0.34);
      backdrop-filter: blur(2px);
      animation: rpFadeIn 140ms ease-out;
    }

    @keyframes rpFadeIn {
      from {
        opacity: 0;
      }
      to {
        opacity: 1;
      }
    }

    .right-panel,
    .right-panel.inspecting,
    .right-panel.collapsed {
      position: fixed;
      left: 0;
      right: 0;
      bottom: 0;
      width: 100%;
      height: 86dvh;
      max-height: calc(100dvh - 40px);
      border-left: none;
      border-top: 1px solid var(--border-hairline);
      border-radius: 14px 14px 0 0;
      box-shadow: var(--shadow-modal);
      z-index: calc(var(--z-modal) - 4);
      transform: translateY(105%);
      pointer-events: none;
      transition: transform 200ms var(--ease-out);
    }

    .right-panel.mobile-open {
      transform: translateY(0);
      pointer-events: auto;
    }

    .rp-sheet-handle {
      display: flex;
      justify-content: center;
      padding: 8px 0 2px;
      background: var(--bg-canvas);
      flex-shrink: 0;
    }

    .rp-sheet-handle span {
      width: 36px;
      height: 4px;
      border-radius: var(--radius-full);
      background: var(--border-strong);
    }

    .rp-inner,
    .right-panel.inspecting .rp-inner {
      width: 100%;
    }
  }
</style>
