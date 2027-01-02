<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { api } from './lib/api/client';
  import AuthView from './lib/components/AuthView.svelte';
  import BalancesPanel from './lib/components/BalancesPanel.svelte';
  import BrandMark from './lib/components/BrandMark.svelte';
  import BulkActionBar from './lib/components/BulkActionBar.svelte';
  import CommandPalette from './lib/components/CommandPalette.svelte';
  import CreateGroupModal from './lib/components/CreateGroupModal.svelte';
  import DiscardPrompt from './lib/components/DiscardPrompt.svelte';
  import ExpenseInspector from './lib/components/ExpenseInspector.svelte';
  import ExpenseTable from './lib/components/ExpenseTable.svelte';
  import GroupHeader from './lib/components/GroupHeader.svelte';
  import Icon from './lib/components/Icon.svelte';
  import InviteModal from './lib/components/InviteModal.svelte';
  import JoinView from './lib/components/JoinView.svelte';
  import HowItWorksPage from './lib/components/landing/HowItWorksPage.svelte';
  import LandingView from './lib/components/landing/LandingView.svelte';
  import {
    HOW_IT_WORKS_PAGE_TITLE,
    HOW_IT_WORKS_PATH,
    LANDING_TITLE,
  } from './lib/landing/content';
  import LegalPage from './lib/components/LegalPage.svelte';
  import MobileActionBar from './lib/components/MobileActionBar.svelte';
  import Modal from './lib/components/Modal.svelte';
  import OnboardingPayoutModal from './lib/components/OnboardingPayoutModal.svelte';
  import QuickAddBar from './lib/components/QuickAddBar.svelte';
  import ScanHandoffView from './lib/components/ScanHandoffView.svelte';
  import ScanReceiptModal, {
    type ScanReceiptOpenOptions,
  } from './lib/components/ScanReceiptModal.svelte';
  import PaymentWarningModal, {
    type PaymentWarningAction,
  } from './lib/components/PaymentWarningModal.svelte';
  import SettleModal, { type SettleContext } from './lib/components/SettleModal.svelte';
  import SettingsModal from './lib/components/SettingsModal.svelte';
  import Sheet from './lib/components/Sheet.svelte';
  import SharedExpenseView from './lib/components/SharedExpenseView.svelte';
  import ShortcutsModal from './lib/components/ShortcutsModal.svelte';
  import Sidebar from './lib/components/Sidebar.svelte';
  import ToastHost from './lib/components/ToastHost.svelte';
  import type { EditState } from './lib/editState';
  import { compressReceiptImage } from './lib/imageCompress';
  import { confirmDiscard, hasOpenOverlay, useOverlay } from './lib/overlays/stack.svelte';
  import {
    activePaymentsFor,
    changesShares,
    memberNetMinor,
    remainingShareMinor,
  } from './lib/payments';
  import { appState, extractErrorMessage } from './lib/stores/app.svelte';
  import {
    clearPendingExpense,
    parseExpenseText,
    readPendingExpense,
    writePendingExpense,
  } from './lib/pendingExpense';
  import { toast } from './lib/stores/toast.svelte';
  import type {
    CreateExpensePayload,
    CreateReceiptFirstResponse,
    CreateSettlementPayload,
    Expense,
    Group,
    Settlement,
    SuggestedTransfer,
    UpdateExpensePayload,
  } from './lib/types';

  // Client-side route state
  let pathname = $state(
    typeof window !== 'undefined' ? window.location.pathname : '/',
  );
  // Expense typed on the landing page, carried through signup into the composer
  let pendingExpense = $state(readPendingExpense());
  let promptedGroupForExpense = false;
  let wasSignedIn = false;

  let legalPage = $derived.by<'terms' | 'privacy' | null>(() => {
    const match = pathname.match(/^\/(terms|privacy)\/?$/);
    return match ? (match[1] as 'terms' | 'privacy') : null;
  });

  let scanHandoffToken = $derived.by<string | null>(() => {
    const match = pathname.match(/^\/scan\/([^/?#]+)\/?$/);
    if (!match) return null;
    try {
      return decodeURIComponent(match[1]);
    } catch {
      return match[1];
    }
  });

  let onHowItWorks = $derived(pathname.replace(/\/+$/, '') === HOW_IT_WORKS_PATH);
  // Static pages (and token-only phone scan handoff) that render without waiting for the session
  let onPublicPage = $derived(legalPage !== null || onHowItWorks || scanHandoffToken !== null);

  let joinToken = $derived.by<string | null>(() => {
    const match = pathname.match(/^\/join\/([^/?#]+)\/?$/);
    if (!match) return null;
    try {
      return decodeURIComponent(match[1]);
    } catch {
      return match[1];
    }
  });

  let sharedToken = $derived.by<string | null>(() => {
    const match = pathname.match(/^\/(?:e|claim)\/([^/?#]+)\/?$/);
    if (!match) return null;
    try {
      return decodeURIComponent(match[1]);
    } catch {
      return match[1];
    }
  });

  let authRouteMode = $derived.by<'login' | 'register' | null>(() => {
    const normalized = pathname.replace(/\/+$/, '') || '/';
    if (normalized === '/login') return 'login';
    if (normalized === '/signup' || normalized === '/register') return 'register';
    return null;
  });

  // Modals, overlays, and responsive drawers
  let createGroupOpen = $state(false);
  let scanReceiptOpen = $state(false);
  let scanReceiptInitialTab = $state<'scan' | 'manual'>('scan');
  let scanReceiptInitialTitle = $state('');
  let scanReceiptInitialCurrency = $state<string | undefined>(undefined);
  let scanReceiptInitialPaidByMemberId = $state<string | undefined>(undefined);
  let scanReceiptInitialReceiptId = $state<string | undefined>(undefined);
  let scanReceiptInitialPreviewUrl = $state<string | undefined>(undefined);
  let scanReceiptFromQuickAdd = $state(false);
  let scanReceiptFromComposer = $state(false);
  let scanReceiptBackToComposer = $state(false);
  let scanReceiptRef = $state<ScanReceiptModal | null>(null);
  interface ReplaceReceiptConfirm {
    expense: Expense;
    file: File;
    newPreviewUrl: string;
    submitting: boolean;
  }
  let replaceReceiptConfirm = $state<ReplaceReceiptConfirm | null>(null);
  let inviteOpen = $state(false);
  let settingsOpen = $state(false);
  let settingsInitialTab = $state<'profile' | 'tokens'>('profile');
  let commandPaletteOpen = $state(false);
  let shortcutsOpen = $state(false);
  let onboardingPayoutOpen = $state(false);
  let settleRequest = $state.raw<SettleContext | null>(null);
  // The cap tracks the loaded data, so a refresh while the modal is open can lower it.
  let settleContext = $derived<SettleContext | null>(
    settleRequest && { ...settleRequest, amountMinor: settleCapMinor(settleRequest) },
  );
  interface PaymentWarning {
    action: PaymentWarningAction;
    payments: Settlement[];
    resolve: (proceed: boolean) => void;
  }
  let paymentWarning = $state.raw<PaymentWarning | null>(null);
  let handledOAuthQuery = false;

  let mobileSidebarOpen = $state(false);
  /** What the mobile sheet was opened for. It never turns from an expense into Balances by itself. */
  let mobilePanel = $state<'balances' | 'expense' | null>(null);

  // Mutation busy flags
  let creatingExpense = $state(false);
  let savingExpense = $state(false);
  let bulkBusy = $state(false);
  let submittingSettlement = $state(false);
  let copyingInvite = $state(false);

  // Refs, two-pane keyboard focus & range selection anchor
  const SIDEBAR_SWITCH_DEBOUNCE_MS = 80;
  let groupHeaderRef = $state<{ openGroupDefaults: () => Promise<void> } | null>(null);
  let quickAddRef = $state<{
    focusTitle: () => Promise<void>;
    openScan: () => void;
    openPhotoCapture: () => void;
    stageImageFile: (file: File) => Promise<void>;
    clearDraft: () => void;
    startDraft: (draft: { title: string; amount: string }) => Promise<void>;
    returnFromItems: () => Promise<void>;
  } | null>(null);
  let sidebarRef = $state<{
    focusGroup: (groupId?: string | null) => Promise<boolean>;
    getVisibleGroups: () => Group[];
  } | null>(null);
  let expenseTableRef = $state<{
    getActiveTargetExpense: () => Expense | null;
    triggerRowHotkey: (key: 'e' | 'd' | 'p' | 't' | 'a') => boolean;
    isEditingInline: () => boolean;
  } | null>(null);
  let rightPanelEl = $state<HTMLElement | null>(null);
  let inspectorRef = $state<{ editState: () => EditState; isEditing: () => boolean } | null>(null);
  let focusPane = $state<'expenses' | 'sidebar'>('expenses');
  let sidebarPreviewGroupId = $state<string | null>(null);
  let sidebarSwitchTimer: ReturnType<typeof setTimeout> | null = null;
  let pendingFocusFirstExpense = $state(false);
  let selectionAnchorIndex = $state(-1);
  let isTypingFocused = $state(false);
  let popoverOpen = $state(false);
  let mobileViewport = $state(
    typeof window !== 'undefined' ? window.innerWidth < 768 : false,
  );
  let compactDesktop = $state(
    typeof window !== 'undefined'
      ? window.innerWidth >= 768 && window.innerWidth < 1180
      : false,
  );
  let autoCollapsedForCompact = false;

  let activeGroup = $derived(appState.activeGroup);
  let currentMemberId = $derived(appState.currentMember?.id ?? null);
  let isInspecting = $derived(
    appState.rightPanelMode === 'inspector' && appState.inspectedExpense !== null,
  );
  let isInspectingItemized = $derived(
    isInspecting && appState.inspectedExpense?.split_type === 'itemized',
  );
  let rightPanelCollapsed = $derived(appState.rightPanelMode === 'hidden');
  let mobilePanelOpen = $derived(
    mobileViewport && (mobilePanel === 'balances' || (mobilePanel === 'expense' && isInspecting)),
  );
  let expenseEditState = $derived(inspectorRef?.editState() ?? 'clean');

  // The phone sheet already guards its own Back, Escape, swipe and close button.
  useOverlay(() => ({
    open: !mobileViewport && isInspectingItemized && expenseEditState !== 'clean',
    back: 'always',
    dirty: true,
    busy: expenseEditState === 'saving',
    onClose: handleCloseInspector,
  }));

  function leaveInspector(then: () => void): void {
    if (expenseEditState === 'saving') return;
    if (expenseEditState === 'dirty') confirmDiscard(then);
    else then();
  }

  function selectGroup(id: string): void {
    if (id !== appState.activeGroupId) leaveInspector(() => void appState.selectGroup(id));
  }

  // `popoverOpen` covers the few popovers that aren't in the overlay stack.
  let mobileBarHidden = $derived(hasOpenOverlay() || popoverOpen);

  let initStarted = false;

  onMount(() => {
    if (!onPublicPage) {
      initStarted = true;
      void appState.init();
    }

    const handlePopstate = () => {
      pathname = window.location.pathname;
      pendingExpense = readPendingExpense();
    };
    const handleResize = () => {
      const mobile = window.innerWidth < 768;
      const compact = !mobile && window.innerWidth < 1180;
      const wasCompact = compactDesktop;
      mobileViewport = mobile;
      compactDesktop = compact;

      if (compact && !wasCompact) {
        if (appState.rightPanelMode === 'balances') {
          blurIfInsideRightPanel();
          appState.setRightPanelMode('hidden');
          autoCollapsedForCompact = true;
        }
      } else if (!compact && !mobile && wasCompact) {
        if (autoCollapsedForCompact && appState.rightPanelMode === 'hidden') {
          appState.setRightPanelMode('balances');
          autoCollapsedForCompact = false;
        }
      }

      if (!mobile) {
        if (mobileSidebarOpen) mobileSidebarOpen = false;
        mobilePanel = null;
      } else if (focusPane === 'sidebar') {
        exitSidebarFocus({ blurActive: true });
      }
    };
    if (compactDesktop && appState.rightPanelMode === 'balances') {
      appState.setRightPanelMode('hidden');
      autoCollapsedForCompact = true;
    }
    handleResize();
    const syncTypingFocus = () => {
      isTypingFocused = isTypingTarget(document.activeElement);
    };
    const handleFocusOut = () => {
      queueMicrotask(syncTypingFocus);
    };
    const syncPopoverOpen = () => {
      popoverOpen = hasOpenPopover();
    };
    const handleBackgroundSync = () => {
      if (document.visibilityState === 'hidden') return;
      if (!canRunBackgroundSync()) return;
      void appState.syncActiveGroupIfStale(5000);
    };
    const bodyObserver = new MutationObserver(syncPopoverOpen);
    bodyObserver.observe(document.body, { childList: true });
    syncTypingFocus();
    syncPopoverOpen();

    const preventUnhandledFileDrop = (e: DragEvent): void => {
      const types = e.dataTransfer?.types;
      if (types && Array.from(types).includes('Files')) {
        e.preventDefault();
      }
    };

    window.addEventListener('popstate', handlePopstate);
    window.addEventListener('resize', handleResize, { passive: true });
    window.addEventListener('focusin', syncTypingFocus, true);
    window.addEventListener('focusout', handleFocusOut, true);
    window.addEventListener('dragover', preventUnhandledFileDrop);
    window.addEventListener('drop', preventUnhandledFileDrop);
    document.addEventListener('visibilitychange', handleBackgroundSync);
    window.addEventListener('focus', handleBackgroundSync);
    return () => {
      clearPendingSidebarSwitch();
      bodyObserver.disconnect();
      window.removeEventListener('popstate', handlePopstate);
      window.removeEventListener('resize', handleResize);
      window.removeEventListener('focusin', syncTypingFocus, true);
      window.removeEventListener('focusout', handleFocusOut, true);
      window.removeEventListener('dragover', preventUnhandledFileDrop);
      window.removeEventListener('drop', preventUnhandledFileDrop);
      document.removeEventListener('visibilitychange', handleBackgroundSync);
      window.removeEventListener('focus', handleBackgroundSync);
    };
  });

  // LegalPage manages its own title
  $effect(() => {
    if (legalPage === null) {
      document.title = onHowItWorks ? HOW_IT_WORKS_PAGE_TITLE : LANDING_TITLE;
    }
  });

  // Lazily initialize app session when navigating from a public page back into the app
  $effect(() => {
    if (!onPublicPage && !initStarted && !appState.authChecked) {
      initStarted = true;
      void appState.init();
    }
  });

  // Handle one-shot OAuth callback query parameters (?auth_error=..., ?welcome=1, ?linked=1)
  $effect(() => {
    if (!appState.authChecked || handledOAuthQuery || typeof window === 'undefined') return;
    handledOAuthQuery = true;

    const url = new URL(window.location.href);
    const authError = url.searchParams.get('auth_error');
    const welcome = url.searchParams.get('welcome');
    const linked = url.searchParams.get('linked');
    let mutated = false;

    if (authError) {
      mutated = true;
      url.searchParams.delete('auth_error');
      switch (authError) {
        case 'google_cancelled':
          toast.info('Google sign-in was cancelled.');
          break;
        case 'google_state_expired':
          toast.error('Google sign-in expired. Please try again.');
          break;
        case 'google_email_unverified':
          toast.error('Your Google account email must be verified to sign in.');
          break;
        case 'google_account_conflict':
          toast.error('This email is already linked to a different Google account.');
          break;
        default:
          toast.error('Could not complete Google sign-in. Please try again.');
          break;
      }
    }

    if (linked === '1') {
      mutated = true;
      url.searchParams.delete('linked');
      toast.info(
        'Google account linked. For security, your old password, sessions, API tokens, and payout details were cleared.',
      );
      if (appState.user && !appState.user.payment_method) {
        onboardingPayoutOpen = true;
      }
    }

    if (welcome === '1') {
      mutated = true;
      url.searchParams.delete('welcome');
      // Someone who signed up to claim a shared bill stays on it; payout setup can wait for the app
      if (appState.user && !appState.user.payment_method && sharedToken === null) {
        onboardingPayoutOpen = true;
      }
    }

    if (mutated) {
      const cleanUrl = `${url.pathname}${url.search}${url.hash}`;
      try {
        window.history.replaceState({}, '', cleanUrl);
      } catch {
        // Ignore history restrictions.
      }
    }
  });

  // Reset transient UI state when switching active groups
  let lastGroupId = '';
  $effect(() => {
    const gid = appState.activeGroupId ?? '';
    if (gid !== lastGroupId) {
      lastGroupId = gid;
      selectionAnchorIndex = -1;
      mobilePanel = null;
      settleRequest = null;
      untrack(() => answerPaymentWarning(false));
    }
  });

  // The inspected expense was deleted, here or by someone else: its sheet is gone, so don't reopen it on restore
  $effect(() => {
    if (mobilePanel === 'expense' && !isInspecting) mobilePanel = null;
  });

  // Keep focusedExpenseId / focusedExpenseIndex & selection anchor in sync when expenses list changes
  $effect(() => {
    const len = appState.expenses.length;
    appState.syncFocusedExpenseFromId();
    if (len === 0) {
      selectionAnchorIndex = -1;
    } else if (selectionAnchorIndex >= len) {
      selectionAnchorIndex = len - 1;
    }
  });

  // Silently revalidate balances if stale (>10s) whenever SettleModal opens
  let settleWasOpen = false;
  $effect(() => {
    const isOpen = settleContext !== null;
    if (isOpen && !settleWasOpen) {
      if (appState.activeGroupId && !appState.loadingGroup) {
        void appState.syncActiveGroupIfStale(10_000);
      }
    }
    settleWasOpen = isOpen;
  });

  // Complete deferred first-row focus if user pressed Enter/→ from sidebar while group was loading
  $effect(() => {
    if (pendingFocusFirstExpense && !appState.loadingGroup) {
      pendingFocusFirstExpense = false;
      if (
        focusPane === 'expenses' &&
        !isTypingTarget(document.activeElement) &&
        appState.expenses.length > 0 &&
        appState.focusedExpenseIndex < 0
      ) {
        appState.setFocusedExpenseByIndex(0);
      }
    }
  });

  // Redirect authenticated users off /login, /signup, /register and resume an expense typed on the landing page
  $effect(() => {
    if (!appState.authChecked) return;
    if (!appState.user) {
      // Signing out drops an unused expense so it can't reach the next person to sign in here
      if (wasSignedIn) discardPendingExpense();
      wasSignedIn = false;
      return;
    }
    wasSignedIn = true;

    if (authRouteMode !== null) {
      navigateToPath('/', true);
    }

    // Join/share routes own their entry flow. Arriving there authenticated (including
    // an OAuth redirect back to the token URL) abandons the landing expense.
    if (joinToken !== null || sharedToken !== null) {
      discardPendingExpense();
      return;
    }

    if (!pendingExpense || !appState.groupsLoaded || onboardingPayoutOpen) return;

    if (appState.groups.length === 0) {
      // An expense needs a group. Ask once; if dismissed, the next group they create still gets it.
      if (!promptedGroupForExpense) {
        promptedGroupForExpense = true;
        openCreateGroup();
      }
      return;
    }

    if (createGroupOpen || appState.loadingGroup || !quickAddRef) return;
    const draft = parseExpenseText(pendingExpense);
    discardPendingExpense();
    void quickAddRef.startDraft(draft);
  });

  function isMobileViewport(): boolean {
    return typeof window !== 'undefined' && window.innerWidth < 768;
  }

  function clearPendingSidebarSwitch(): void {
    if (sidebarSwitchTimer !== null) {
      clearTimeout(sidebarSwitchTimer);
      sidebarSwitchTimer = null;
    }
    sidebarPreviewGroupId = null;
  }

  function blurIfInsideRightPanel(): void {
    const active = document.activeElement as HTMLElement | null;
    if (active && rightPanelEl?.contains(active)) {
      active.blur();
    }
  }

  function exitSidebarFocus(options?: { blurActive?: boolean }): void {
    clearPendingSidebarSwitch();
    focusPane = 'expenses';
    if (options?.blurActive) {
      const active = document.activeElement as HTMLElement | null;
      if (active?.closest('.sidebar')) {
        active.blur();
      }
    }
  }

  async function focusSidebarActiveGroup(groupId?: string | null): Promise<void> {
    if (isMobileViewport() || !sidebarRef) return;
    const visible = sidebarRef.getVisibleGroups();
    if (visible.length === 0) return;
    pendingFocusFirstExpense = false;
    const preferred = groupId ?? sidebarPreviewGroupId ?? appState.activeGroupId;
    const targetId =
      preferred && visible.some((g) => g.id === preferred)
        ? preferred
        : (visible[0]?.id ?? null);
    if (!targetId) return;
    focusPane = 'sidebar';
    const focused = await sidebarRef.focusGroup(targetId);
    if (!focused) {
      clearPendingSidebarSwitch();
      focusPane = 'expenses';
    }
  }

  function navigateSidebarGroups(delta: -1 | 1): void {
    const groups = sidebarRef?.getVisibleGroups() ?? appState.activeGroups;
    if (groups.length === 0) return;

    const activeEl = document.activeElement as HTMLElement | null;
    const focusedGroupId =
      sidebarPreviewGroupId ??
      activeEl?.closest<HTMLElement>('.group-row')?.dataset.groupId ??
      appState.activeGroupId;
    const currentIdx = groups.findIndex((g) => g.id === focusedGroupId);
    const baseIdx = currentIdx >= 0 ? currentIdx : 0;
    const nextIdx = Math.max(0, Math.min(groups.length - 1, baseIdx + delta));
    const target = groups[nextIdx];
    if (!target) return;

    focusPane = 'sidebar';
    pendingFocusFirstExpense = false;
    sidebarPreviewGroupId = target.id;
    void sidebarRef?.focusGroup(target.id);

    if (sidebarSwitchTimer !== null) {
      clearTimeout(sidebarSwitchTimer);
      sidebarSwitchTimer = null;
    }

    if (target.id === appState.activeGroupId) {
      sidebarPreviewGroupId = null;
      return;
    }

    const targetId = target.id;
    sidebarSwitchTimer = setTimeout(() => {
      sidebarSwitchTimer = null;
      if (sidebarPreviewGroupId === targetId) {
        sidebarPreviewGroupId = null;
        if (targetId !== appState.activeGroupId) {
          selectGroup(targetId);
        }
      }
    }, SIDEBAR_SWITCH_DEBOUNCE_MS);
  }

  function returnFocusToExpenses(targetGroupId?: string | null): void {
    const resolvedGroupId = targetGroupId ?? sidebarPreviewGroupId;
    exitSidebarFocus({ blurActive: true });
    if (resolvedGroupId && resolvedGroupId !== appState.activeGroupId) {
      pendingFocusFirstExpense = true;
      selectGroup(resolvedGroupId);
      return;
    }
    if (appState.expenses.length > 0) {
      appState.setFocusedExpenseByIndex(0);
      pendingFocusFirstExpense = false;
    } else if (appState.loadingGroup) {
      pendingFocusFirstExpense = true;
    } else {
      appState.setFocusedExpenseById(null);
      pendingFocusFirstExpense = false;
    }
  }

  function navigateToPath(nextPath: string, replace = false): void {
    if (typeof window !== 'undefined' && window.location.pathname !== nextPath) {
      try {
        if (replace) {
          window.history.replaceState({}, '', nextPath);
        } else {
          window.history.pushState({}, '', nextPath);
        }
      } catch {
        // Ignore history restrictions
      }
    }
    pathname = nextPath;
  }

  function navigateToRoot(): void {
    navigateToPath('/');
  }

  function handleStartAuth(mode: 'login' | 'register', expenseText = ''): void {
    pendingExpense = expenseText.trim();
    promptedGroupForExpense = false;
    writePendingExpense(pendingExpense);
    navigateToPath(mode === 'register' ? '/signup' : '/login');
  }

  // Used once the expense reaches the composer, or when an invite or share link takes over.
  function discardPendingExpense(): void {
    clearPendingExpense();
    pendingExpense = '';
  }

  async function handleJoinComplete(groupId: string): Promise<void> {
    discardPendingExpense();
    navigateToRoot();
    if (appState.activeGroupId !== groupId) {
      await appState.selectGroup(groupId, { force: true });
    }
  }

  function handleNavigateHome(): void {
    navigateToRoot();
    if (!initStarted && !appState.authChecked) {
      initStarted = true;
      void appState.init();
      return;
    }
    if (appState.user && appState.groups.length === 0) {
      void appState.loadGroups();
    }
  }

  function handleNavigateLegal(page: 'terms' | 'privacy', hash?: string): void {
    const targetPath = `/${page}`;
    const targetUrl = hash ? `${targetPath}${hash.startsWith('#') ? hash : `#${hash}`}` : targetPath;
    if (typeof window !== 'undefined') {
      try {
        window.history.pushState({}, '', targetUrl);
      } catch {
        // Ignore history restrictions
      }
    }
    pathname = targetPath;
  }

  /** Someone joined from a shared bill and is still on it: have the group ready for when they leave. */
  function handleSharedJoined(groupId: string): void {
    appState.loadGroups(groupId).catch((err: unknown) => {
      // `Go to <group>` loads the groups again, so this only matters if they go home instead.
      console.error('Could not load groups after joining from a shared bill', err);
    });
  }

  async function handleEnterGroupExpense(
    groupId: string,
    expenseId: string,
  ): Promise<void> {
    discardPendingExpense();
    navigateToRoot();
    if (
      appState.groups.length === 0 ||
      !appState.groups.some((g) => g.id === groupId)
    ) {
      await appState.loadGroups(groupId);
    } else if (appState.activeGroupId !== groupId) {
      await appState.selectGroup(groupId, { force: true });
    } else {
      await appState.refreshActiveGroup();
    }
    appState.inspectExpense(expenseId);
    appState.setFocusedExpenseById(expenseId);
    if (isMobileViewport()) {
      mobilePanel = 'expense';
    }
  }

  function openCreateGroup(): void {
    createGroupOpen = true;
  }

  function closeCreateGroup(): void {
    createGroupOpen = false;
  }

  function openSettings(tab: 'profile' | 'tokens' = 'profile'): void {
    settingsInitialTab = tab;
    settingsOpen = true;
  }

  function openScanReceipt(
    input?: 'scan' | 'manual' | ScanReceiptOpenOptions,
  ): void {
    const opts: ScanReceiptOpenOptions =
      typeof input === 'string' ? { initialTab: input } : (input ?? {});
    leaveInspector(() => {
      // A completed scan replaces the inspector. Discard the old draft only after confirmation.
      if (expenseEditState === 'dirty') handleCloseInspector();
      startScanReceipt(opts);
    });
  }

  function openReceiptPhotoOrScan(): void {
    if (activeGroup && quickAddRef) {
      quickAddRef.openPhotoCapture();
      return;
    }
    openScanReceipt('scan');
  }

  function startScanReceipt(opts: ScanReceiptOpenOptions): void {
    scanReceiptInitialTab = opts.initialTab ?? 'scan';
    scanReceiptInitialTitle = opts.title?.trim() ?? '';
    scanReceiptInitialCurrency = opts.currency?.trim() || undefined;
    scanReceiptInitialPaidByMemberId = opts.paidByMemberId?.trim() || undefined;
    scanReceiptInitialReceiptId = opts.receiptId?.trim() || undefined;
    scanReceiptInitialPreviewUrl = opts.previewUrl || undefined;
    scanReceiptFromQuickAdd = Boolean(opts.fromQuickAdd);
    scanReceiptFromComposer = Boolean(opts.fromComposer);
    scanReceiptBackToComposer = Boolean(opts.backToComposer);
    scanReceiptOpen = true;
    // Must stay synchronous: the camera only opens inside the user's tap.
    if (opts.camera) scanReceiptRef?.launchCamera();
  }

  function backFromScanReceipt(): void {
    scanReceiptOpen = false;
    scanReceiptFromQuickAdd = false;
    void quickAddRef?.returnFromItems();
  }

  async function handleReceiptExpenseCreated(
    result: CreateReceiptFirstResponse,
  ): Promise<void> {
    if (scanReceiptFromQuickAdd) {
      quickAddRef?.clearDraft();
      scanReceiptFromQuickAdd = false;
    }
    await appState.handleReceiptExpenseCreated(result);
    if (isMobileViewport()) {
      mobilePanel = 'expense';
    }
  }

  function openMobileBalances(): void {
    appState.setRightPanelMode('balances');
    mobilePanel = 'balances';
  }

  /** Every way out of the mobile sheet ends at the expense list, whatever opened it. */
  function closeMobilePanel(): void {
    mobilePanel = null;
    appState.inspectExpense(null);
  }

  function handleToggleBalances(): void {
    if (!activeGroup) return;
    autoCollapsedForCompact = false;
    if (isMobileViewport()) {
      openMobileBalances();
      return;
    }
    if (appState.rightPanelMode !== 'hidden') {
      blurIfInsideRightPanel();
    }
    appState.toggleBalancesPanel();
  }

  function handleCloseBalancesPanel(): void {
    autoCollapsedForCompact = false;
    blurIfInsideRightPanel();
    appState.setRightPanelMode('hidden');
  }

  function handleCloseCompactOverlay(): void {
    autoCollapsedForCompact = false;
    blurIfInsideRightPanel();
    appState.setRightPanelMode('hidden');
  }

  function handleCloseInspector(): void {
    autoCollapsedForCompact = false;
    blurIfInsideRightPanel();
    appState.setRightPanelMode('hidden');
  }

  async function focusQuickAdd(): Promise<void> {
    if (!activeGroup || !quickAddRef) return;
    exitSidebarFocus();
    pendingFocusFirstExpense = false;
    clearFocusedExpense();
    await quickAddRef.focusTitle();
  }

  function clearFocusedExpense(): void {
    appState.setFocusedExpenseById(null);
    selectionAnchorIndex = -1;
  }

  function canRunBackgroundSync(): boolean {
    if (!appState.authChecked || !appState.user || !appState.activeGroupId) return false;
    if (onPublicPage || joinToken !== null || sharedToken !== null) return false;
    if (
      appState.loadingGroup ||
      creatingExpense ||
      savingExpense ||
      bulkBusy ||
      submittingSettlement
    ) {
      return false;
    }
    if (
      hasOpenModal() ||
      hasOpenPopover() ||
      expenseTableRef?.isEditingInline() ||
      inspectorRef?.isEditing()
    ) {
      return false;
    }
    return true;
  }

  // Changing or deleting an expense someone already paid for is allowed, but it moves balances while
  // the payment stays, so ask first.
  async function confirmPaymentImpact(
    action: 'save' | 'delete',
    expenseIds: string[],
  ): Promise<boolean> {
    const groupId = appState.activeGroupId;
    if (!groupId) return false;
    // Someone else may have recorded a payment since this page last loaded.
    const { settlements } = await api.settlements.list(groupId);
    if (appState.activeGroupId !== groupId) return false;
    const payments = expenseIds.flatMap((id) => activePaymentsFor(id, settlements));
    return payments.length === 0 || askPaymentWarning(action, payments);
  }

  function askPaymentWarning(
    action: PaymentWarningAction,
    payments: Settlement[],
  ): Promise<boolean> {
    answerPaymentWarning(false);
    return new Promise((resolve) => {
      paymentWarning = { action, payments, resolve };
    });
  }

  function answerPaymentWarning(proceed: boolean): void {
    const pending = paymentWarning;
    paymentWarning = null;
    pending?.resolve(proceed);
  }

  async function confirmExpensePatch(id: string, patch: UpdateExpensePayload): Promise<boolean> {
    const target = appState.expenses.find((e) => e.id === id);
    if (!target || !changesShares(target, patch)) return true;
    return confirmPaymentImpact('save', [id]);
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
  ): Promise<boolean> {
    try {
      if (!(await confirmExpensePatch(id, patch))) return false;
      await appState.updateExpense(id, patch);
      return true;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not update expense'));
      return false;
    }
  }

  async function handleUpdateExpense(
    id: string,
    patch: UpdateExpensePayload,
  ): Promise<boolean> {
    if (savingExpense) return false;
    savingExpense = true;
    try {
      if (!(await confirmExpensePatch(id, patch))) return false;
      await appState.updateExpense(id, patch);
      return true;
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not save expense changes'));
      return false;
    } finally {
      savingExpense = false;
    }
  }

  async function handleDeleteExpense(expense: Expense): Promise<void> {
    if (savingExpense) return;
    savingExpense = true;
    try {
      if (!(await confirmPaymentImpact('delete', [expense.id]))) return;
      await appState.deleteExpense(expense.id);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not delete expense'));
    } finally {
      savingExpense = false;
    }
  }

  async function handleSetExpenseReceipt(
    expenseId: string,
    receiptId: string,
    expectedReceiptId?: string,
  ): Promise<void> {
    await appState.setExpenseReceipt(expenseId, receiptId, expectedReceiptId);
  }

  async function handleDeleteExpenseReceipt(
    expenseId: string,
    expectedReceiptId?: string,
  ): Promise<void> {
    await appState.deleteExpenseReceipt(expenseId, expectedReceiptId);
  }

  function isSupportedImageFile(file: File): boolean {
    if (file.type.startsWith('image/')) return true;
    return /\.(jpe?g|png|webp|heic|heif|gif)$/i.test(file.name);
  }

  function closeReplaceReceiptConfirm(): void {
    const current = replaceReceiptConfirm;
    if (!current || current.submitting) return;
    URL.revokeObjectURL(current.newPreviewUrl);
    replaceReceiptConfirm = null;
  }

  $effect(() => {
    return () => {
      if (replaceReceiptConfirm) {
        URL.revokeObjectURL(replaceReceiptConfirm.newPreviewUrl);
      }
    };
  });

  function handleDropReceiptOnEmpty(file: File): void {
    if (!activeGroup || !quickAddRef) return;
    void quickAddRef.stageImageFile(file);
  }

  async function handleDropReceiptOnRow(
    expense: Expense,
    file: File,
  ): Promise<void> {
    if (!isSupportedImageFile(file)) {
      toast.error('Drop a JPEG, PNG, or WebP receipt photo');
      return;
    }

    if (expense.receipt_id) {
      if (replaceReceiptConfirm) {
        URL.revokeObjectURL(replaceReceiptConfirm.newPreviewUrl);
      }
      replaceReceiptConfirm = {
        expense,
        file,
        newPreviewUrl: URL.createObjectURL(file),
        submitting: false,
      };
      return;
    }

    const targetExpenseId = expense.id;
    const targetTitle = expense.title;
    try {
      const prepared = await compressReceiptImage(file);
      const uploaded = await api.receipts.upload(prepared);
      await appState.setExpenseReceipt(targetExpenseId, uploaded.receipt_id, '');
      toast.success(`Receipt attached to "${targetTitle}"`, {
        action: {
          label: 'Undo',
          icon: 'undo',
          shortcut: 'Z',
          onClick: async () => {
            try {
              await appState.deleteExpenseReceipt(targetExpenseId, uploaded.receipt_id);
            } catch (err) {
              toast.error(extractErrorMessage(err, 'Could not remove receipt photo'));
            }
          },
        },
      });
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not attach receipt photo'));
    }
  }

  async function confirmReplaceRowReceipt(): Promise<void> {
    const pending = replaceReceiptConfirm;
    if (!pending || pending.submitting) return;
    replaceReceiptConfirm = { ...pending, submitting: true };
    try {
      const prepared = await compressReceiptImage(pending.file);
      const uploaded = await api.receipts.upload(prepared);
      await appState.setExpenseReceipt(
        pending.expense.id,
        uploaded.receipt_id,
        pending.expense.receipt_id ?? '',
      );
      URL.revokeObjectURL(pending.newPreviewUrl);
      replaceReceiptConfirm = null;
      toast.success(`Receipt replaced on "${pending.expense.title}"`);
    } catch (err) {
      if (replaceReceiptConfirm) {
        replaceReceiptConfirm = { ...replaceReceiptConfirm, submitting: false };
      }
      toast.error(extractErrorMessage(err, 'Could not replace receipt photo'));
    }
  }

  // Row focus, inspect, and selection
  function handleExpenseRowClick(expense: Expense, _index?: number): void {
    exitSidebarFocus();
    pendingFocusFirstExpense = false;
    appState.lastCreatedExpenseId = null;
    appState.setFocusedExpenseById(expense.id);
    if (expense.id === appState.inspectedExpenseId && isInspecting) return;
    leaveInspector(() => {
      appState.inspectExpense(expense.id);
      if (isMobileViewport()) mobilePanel = 'expense';
    });
  }

  function handleSelectExpenseFromPalette(expenseId: string): void {
    const idx = appState.expenses.findIndex((e) => e.id === expenseId);
    if (idx < 0) return;
    handleExpenseRowClick(appState.expenses[idx], idx);
  }

  function handleSettleUpFromPalette(): void {
    if (!activeGroup) return;
    autoCollapsedForCompact = false;
    if (isMobileViewport()) {
      openMobileBalances();
    } else {
      appState.setRightPanelMode('balances');
    }
  }

  function handleToggleSelectExpense(id: string, shiftKey: boolean): void {
    exitSidebarFocus();
    pendingFocusFirstExpense = false;
    appState.lastCreatedExpenseId = null;
    const idx = appState.expenses.findIndex((e) => e.id === id);
    if (idx < 0) return;

    if (shiftKey && selectionAnchorIndex >= 0) {
      const start = Math.min(selectionAnchorIndex, idx);
      const end = Math.max(selectionAnchorIndex, idx);
      const rangeIds = appState.expenses.slice(start, end + 1).map((e) => e.id);
      appState.setSelectedExpenseIds([...appState.selectedExpenseIds, ...rangeIds]);
      appState.setFocusedExpenseByIndex(idx);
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
    appState.setFocusedExpenseByIndex(idx);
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
  // The selection can change while the warning is open, so act on the ids it was shown for.
  async function runBulk(
    action: 'save' | 'delete',
    failureMessage: string,
    run: (expenseIds: string[]) => Promise<unknown>,
  ): Promise<void> {
    const expenseIds = [...appState.selectedExpenseIds];
    if (bulkBusy || expenseIds.length === 0) return;
    bulkBusy = true;
    try {
      if (await confirmPaymentImpact(action, expenseIds)) await run(expenseIds);
    } catch (err) {
      toast.error(extractErrorMessage(err, failureMessage));
    } finally {
      bulkBusy = false;
    }
  }

  function handleBulkSetCurrency(currency: string): Promise<void> {
    return runBulk('save', 'Could not update currency', (expense_ids) =>
      appState.bulkUpdateExpenses({
        expense_ids,
        paid_currency: currency,
        settle_currency: currency,
      }),
    );
  }

  function handleBulkSetPaidBy(memberId: string): Promise<void> {
    return runBulk('save', 'Could not update payer', (expense_ids) =>
      appState.bulkUpdateExpenses({ expense_ids, paid_by_member_id: memberId }),
    );
  }

  function handleBulkSplitEquallyAll(): Promise<void> {
    return runBulk('save', 'Could not reset splits', (expense_ids) =>
      appState.bulkUpdateExpenses({
        expense_ids,
        split_type: 'equal',
        split_scope: 'all_group',
      }),
    );
  }

  function handleBulkDelete(): Promise<void> {
    return runBulk('delete', 'Could not delete selected expenses', async (expenseIds) => {
      await appState.bulkDeleteExpenses(expenseIds);
      selectionAnchorIndex = -1;
    });
  }

  // Balances & Settlements handlers
  function settleCapMinor(request: SettleContext): number {
    const { fromMemberId, toMemberId, currency, expense } = request;
    if (!expense) {
      const { balances } = appState;
      if (!balances) return request.amountMinor;
      const suggested = balances.currencies
        .find((c) => c.currency === currency)
        ?.transfers.find((t) => t.from_member_id === fromMemberId && t.to_member_id === toMemberId);
      return Math.max(
        0,
        Math.min(
          suggested?.amount_minor ?? request.amountMinor,
          -memberNetMinor(balances, currency, fromMemberId),
          memberNetMinor(balances, currency, toMemberId),
        ),
      );
    }
    const current = appState.expenses.find((e) => e.id === expense.id);
    if (current?.paid_by_member_id !== toMemberId || current.settle_currency !== currency) return 0;
    const split = current.splits.find((s) => s.member_id === fromMemberId);
    return split ? remainingShareMinor(split) : 0;
  }

  function handleQuickSettleSplit(
    expense: Expense,
    memberId: string,
    amountMinorOverride?: number,
  ): void {
    if (memberId === expense.paid_by_member_id) return;
    const sp = expense.splits.find((s) => s.member_id === memberId);
    const remaining = sp ? remainingShareMinor(sp) : Math.max(0, amountMinorOverride ?? 0);
    if (remaining <= 0) {
      toast.info('Already paid for this expense');
      return;
    }
    settleRequest = {
      fromMemberId: memberId,
      toMemberId: expense.paid_by_member_id,
      currency: expense.settle_currency,
      amountMinor: remaining,
      expense,
    };
  }

  function handleOpenSettleTransfer(transfer: SuggestedTransfer): void {
    settleRequest = {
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
      settleRequest = null;
    } finally {
      submittingSettlement = false;
    }
  }

  async function handleVoidSettlement(settlement: Settlement): Promise<void> {
    if (!(await askPaymentWarning('void', [settlement]))) return;
    try {
      await appState.voidSettlement(settlement.id);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not void payment'));
    }
  }

  async function handleCopyInviteLink(): Promise<void> {
    if (!activeGroup) {
      toast.info('Create or select a group first');
      return;
    }
    if (copyingInvite) return;
    const groupId = activeGroup.id;
    copyingInvite = true;
    try {
      const res = await api.invites.get(groupId);
      if (appState.activeGroupId !== groupId) return;
      const url = res.invite_url
        ? new URL(res.invite_url, window.location.origin).toString()
        : `${window.location.origin}/join/${res.invite_token}`;
      let copiedOk = false;
      try {
        await navigator.clipboard.writeText(url);
        copiedOk = true;
      } catch {
        const el = document.createElement('textarea');
        el.value = url;
        el.style.position = 'fixed';
        el.style.opacity = '0';
        document.body.appendChild(el);
        el.select();
        copiedOk = document.execCommand('copy');
        document.body.removeChild(el);
      }
      if (!copiedOk) {
        toast.error('Could not copy invite link');
        return;
      }
      toast.success('Invite link copied');
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not copy invite link'));
    } finally {
      copyingInvite = false;
    }
  }

  function settleExpenseShortcut(target: Expense): void {
    if (!activeGroup) return;

    // Prefer the current user's own share; otherwise the first member with something left to pay
    if (currentMemberId && target.paid_by_member_id !== currentMemberId) {
      const mySplit = target.splits.find((s) => s.member_id === currentMemberId);
      if (mySplit && remainingShareMinor(mySplit) > 0) {
        handleQuickSettleSplit(target, currentMemberId);
        return;
      }
    }
    const debtor = target.splits.find(
      (s) => s.member_id !== target.paid_by_member_id && remainingShareMinor(s) > 0,
    );
    if (debtor) {
      handleQuickSettleSplit(target, debtor.member_id);
    } else {
      toast.info('Nobody has anything left to pay for this expense');
    }
  }

  // Global keyboard ergonomics (Natural Arrow Keys — zero J/K)
  const NON_TEXT_INPUT_TYPES = new Set([
    'checkbox',
    'radio',
    'button',
    'submit',
    'reset',
    'range',
    'file',
    'image',
    'color',
  ]);

  function isTypingTarget(target: EventTarget | null): boolean {
    const el = target instanceof Element ? target : document.activeElement;
    if (!el) return false;
    const tag = el.tagName;
    if (tag === 'TEXTAREA' || tag === 'SELECT') return true;
    if (tag === 'INPUT') {
      const type = ((el as HTMLInputElement).type || 'text').toLowerCase();
      return !NON_TEXT_INPUT_TYPES.has(type);
    }
    if (el instanceof HTMLElement && el.isContentEditable) return true;
    if (el.closest('[contenteditable="true"]')) return true;
    return false;
  }

  function isInteractiveControl(target: EventTarget | null): boolean {
    const el = target instanceof Element ? target : document.activeElement;
    if (!el) return false;
    return Boolean(
      el.closest(
        'button, a[href], [role="button"], [role="switch"], input[type="checkbox"], input[type="radio"]',
      ),
    );
  }

  function hasOpenModal(): boolean {
    return (
      commandPaletteOpen ||
      shortcutsOpen ||
      onboardingPayoutOpen ||
      createGroupOpen ||
      scanReceiptOpen ||
      inviteOpen ||
      settingsOpen ||
      settleContext !== null ||
      paymentWarning !== null ||
      replaceReceiptConfirm !== null
    );
  }

  function hasOpenMobileDrawer(): boolean {
    return mobileSidebarOpen || mobilePanelOpen;
  }

  function hasOpenPopover(): boolean {
    return Boolean(
      document.querySelector(
        '.ps-menu, .sp-popover, .ep-popover, .gh-popover, .ei-picker, .ei-menu, .ei-lightbox-backdrop, .sr-lightbox-backdrop, [data-lightbox-open="true"], [data-sheet-blocking], .modal-backdrop, .bp-breakdown-popover, .bp-amt-breakdown-tip, .im-backfill-tooltip',
      ),
    );
  }

  $effect(() => {
    if (
      onPublicPage ||
      !appState.authChecked ||
      !appState.user ||
      joinToken !== null ||
      sharedToken !== null
    ) {
      return;
    }

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.isComposing) return;

      const mod = e.metaKey || e.ctrlKey;
      const lowerKey = e.key.toLowerCase();

      if (lowerKey === 'z' && !mod && !e.altKey && !e.shiftKey && !e.repeat &&
          !e.defaultPrevented && !isTypingTarget(e.target) && !hasOpenPopover() && !hasOpenModal()) {
        const undo = [...toast.items].reverse().find((t) => !t.exiting && t.action?.shortcut === 'Z');
        if (undo) {
          e.preventDefault();
          void toast.runAction(undo);
          return;
        }
      }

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
          exitSidebarFocus({ blurActive: true });
          commandPaletteOpen = true;
        }
        return;
      }

      // ⌘I / Ctrl+I: copy active group's shareable invite link directly to clipboard
      // (InviteModal owns ⌘I / Ctrl+I while open so its Copy button updates in place.)
      if (mod && !e.shiftKey && !e.altKey && lowerKey === 'i') {
        if (
          activeGroup &&
          !hasOpenModal() &&
          !hasOpenPopover() &&
          !hasOpenMobileDrawer() &&
          !isTypingTarget(e.target) &&
          !expenseTableRef?.isEditingInline()
        ) {
          e.preventDefault();
          void handleCopyInviteLink();
        }
        return;
      }

      // Escape: close topmost overlay -> clear selection -> inspector -> Balances -> focus Groups sidebar
      if (e.key === 'Escape') {
        if (
          e.defaultPrevented ||
          hasOpenPopover() ||
          expenseTableRef?.isEditingInline()
        ) {
          return;
        }
        // Dialogs, sheets, the palette and the groups drawer: the overlay stack closes the topmost one,
        // asking first if it has unsaved work.
        if (hasOpenOverlay()) return;
        if (isTypingTarget(e.target)) {
          (document.activeElement as HTMLElement | null)?.blur?.();
          return;
        }
        if (appState.selectedExpenseIds.length > 0) {
          e.preventDefault();
          appState.clearSelection();
          selectionAnchorIndex = -1;
          return;
        }
        if (!isMobileViewport() && activeGroup && appState.rightPanelMode === 'inspector') {
          e.preventDefault();
          handleCloseInspector();
          return;
        }
        if (!isMobileViewport() && activeGroup && appState.rightPanelMode === 'balances') {
          e.preventDefault();
          blurIfInsideRightPanel();
          appState.setRightPanelMode('hidden');
          autoCollapsedForCompact = false;
          return;
        }
        if (!isMobileViewport() && (sidebarRef?.getVisibleGroups().length ?? 0) > 0) {
          e.preventDefault();
          void focusSidebarActiveGroup();
          return;
        }
        return;
      }

      // Strictly ignore workspace shortcuts when typing or inside any open modal/popover/mobile drawer/inline edit
      if (
        isTypingTarget(e.target) ||
        hasOpenModal() ||
        hasOpenPopover() ||
        hasOpenMobileDrawer() ||
        expenseTableRef?.isEditingInline()
      ) {
        return;
      }

      const compactOverlayOpen = compactDesktop && !rightPanelCollapsed;

      // ⌘A / Ctrl+A: select all visible expenses (expenses pane only, blocked behind compact overlay)
      if (mod && !e.altKey && lowerKey === 'a') {
        if (
          !compactOverlayOpen &&
          focusPane === 'expenses' &&
          activeGroup &&
          appState.expenses.length > 0
        ) {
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
        if (!shortcutsOpen) {
          exitSidebarFocus({ blurActive: true });
        }
        shortcutsOpen = !shortcutsOpen;
        return;
      }

      // / opens Command Palette
      if (e.key === '/' && !e.shiftKey) {
        e.preventDefault();
        exitSidebarFocus({ blurActive: true });
        commandPaletteOpen = true;
        return;
      }

      // Two-pane keyboard navigation: Groups sidebar mode
      if (focusPane === 'sidebar') {
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
          e.preventDefault();
          if (!e.shiftKey) {
            navigateSidebarGroups(e.key === 'ArrowDown' ? 1 : -1);
          }
          return;
        }

        if (e.key === 'ArrowRight' && !e.shiftKey) {
          e.preventDefault();
          const activeEl = document.activeElement as HTMLElement | null;
          const focusedGroupId =
            activeEl?.closest<HTMLElement>('.group-row')?.dataset.groupId ?? null;
          returnFocusToExpenses(focusedGroupId);
          return;
        }

        if (e.key === 'Enter' && !e.shiftKey) {
          const activeEl = document.activeElement as HTMLElement | null;
          const focusedGroupRow = activeEl?.closest<HTMLElement>('.group-row') ?? null;
          if (focusedGroupRow || !isInteractiveControl(e.target)) {
            e.preventDefault();
            returnFocusToExpenses(focusedGroupRow?.dataset.groupId ?? null);
          }
          return;
        }

        // Prevent expense-table actions while navigating groups in the sidebar
        if (
          e.key === 'Backspace' ||
          e.key === 'Delete' ||
          e.key === ' ' ||
          lowerKey === 'x' ||
          lowerKey === 'e' ||
          lowerKey === 'd' ||
          lowerKey === 'p' ||
          lowerKey === 't' ||
          lowerKey === 'a' ||
          lowerKey === 's'
        ) {
          if (e.key === ' ' && (document.activeElement as HTMLElement | null)?.closest('.group-row')) {
            e.preventDefault();
          }
          return;
        }
      }

      // ArrowDown / ArrowUp (with optional Shift range multi-select) in expenses pane
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        if (compactOverlayOpen) return;
        const len = appState.expenses.length;
        if (!activeGroup || len === 0) return;
        e.preventDefault();

        const active = document.activeElement as HTMLElement | null;
        if (active?.closest('.sidebar, .et-row')) {
          active.blur();
        }

        const delta = e.key === 'ArrowDown' ? 1 : -1;
        const currentIdx = appState.focusedExpenseIndex;

        if (e.shiftKey) {
          appState.lastCreatedExpenseId = null;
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
          appState.setFocusedExpenseByIndex(nextIdx);
          const start = Math.min(anchor, nextIdx);
          const end = Math.max(anchor, nextIdx);
          appState.setSelectedExpenseIds(
            appState.expenses.slice(start, end + 1).map((ex) => ex.id),
          );
        } else {
          let nextIdx: number;
          if (currentIdx < 0) {
            if (delta > 0 && appState.lastCreatedExpenseId) {
              const createdIdx = appState.expenses.findIndex(
                (ex) => ex.id === appState.lastCreatedExpenseId,
              );
              nextIdx = createdIdx >= 0 ? createdIdx : 0;
            } else {
              nextIdx = delta > 0 ? 0 : len - 1;
            }
          } else {
            nextIdx = Math.max(0, Math.min(len - 1, currentIdx + delta));
          }
          appState.lastCreatedExpenseId = null;
          appState.setFocusedExpenseByIndex(nextIdx);
          selectionAnchorIndex = -1;
        }
        return;
      }

      // Remaining single-key shortcuts require no Shift
      if (e.shiftKey) return;

      // Space or x toggles checkbox selection on focused row
      if (e.key === ' ' || lowerKey === 'x') {
        if (compactOverlayOpen) return;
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
        if (compactOverlayOpen) return;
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
        if (compactOverlayOpen) {
          if (appState.rightPanelMode !== 'inspector') return;
          if (appState.inspectedExpense) {
            e.preventDefault();
            void handleDeleteExpense(appState.inspectedExpense);
          }
          return;
        }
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
        if (compactOverlayOpen) return;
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
          leaveInspector(handleToggleBalances);
        }
        return;
      }

      // g: open Create Group modal
      if (lowerKey === 'g') {
        e.preventDefault();
        exitSidebarFocus({ blurActive: true });
        openCreateGroup();
        return;
      }

      // r: open Scan Receipt modal (supports AI itemize & receipt-first new-group creation)
      if (lowerKey === 'r') {
        e.preventDefault();
        exitSidebarFocus({ blurActive: true });
        openScanReceipt('scan');
        return;
      }

      // i: open Invite modal (if active group)
      if (lowerKey === 'i') {
        if (activeGroup) {
          e.preventDefault();
          exitSidebarFocus({ blurActive: true });
          inviteOpen = true;
        }
        return;
      }

      // Row-scoped inline edit hotkeys (E/D/P/T/A) — strictly hovered or focused row in expenses pane
      if (
        lowerKey === 'e' ||
        lowerKey === 'd' ||
        lowerKey === 'p' ||
        lowerKey === 't' ||
        lowerKey === 'a'
      ) {
        if (compactOverlayOpen) return;
        if (focusPane === 'expenses' && activeGroup && expenseTableRef) {
          const handled = expenseTableRef.triggerRowHotkey(lowerKey);
          if (handled) {
            e.preventDefault();
          }
        }
        return;
      }

      // s: settle hovered or focused expense (strictly row-scoped in expenses pane)
      if (lowerKey === 's') {
        if (compactOverlayOpen) return;
        if (focusPane === 'expenses' && activeGroup && expenseTableRef) {
          const target = expenseTableRef.getActiveTargetExpense();
          if (target) {
            e.preventDefault();
            settleExpenseShortcut(target);
          }
        }
      }
    };

    window.addEventListener('keydown', handleKeydown);
    return () => window.removeEventListener('keydown', handleKeydown);
  });
</script>

{#if legalPage !== null}
  <LegalPage
    page={legalPage}
    onNavigateHome={handleNavigateHome}
    onNavigateLegal={handleNavigateLegal}
  />
{:else if onHowItWorks}
  <HowItWorksPage onNavigateHome={handleNavigateHome} onStartAuth={handleStartAuth} />
{:else if scanHandoffToken !== null}
  <ScanHandoffView token={scanHandoffToken} onGoHome={handleNavigateHome} />
{:else if !appState.authChecked}
  <div class="boot-shell" role="status" aria-label="Loading workspace">
    <div class="boot-card">
      <BrandMark size="lg" />
    </div>
  </div>
{:else if joinToken !== null}
  <JoinView
    token={joinToken}
    onJoined={(gid) => void handleJoinComplete(gid)}
    onNavigateHome={handleNavigateHome}
  />
{:else if sharedToken !== null}
  <SharedExpenseView
    token={sharedToken}
    currentUser={appState.user}
    onEnterGroupExpense={(gid: string, eid: string) => void handleEnterGroupExpense(gid, eid)}
    onJoined={handleSharedJoined}
    onGoHome={handleNavigateHome}
  />
{:else if !appState.user}
  {#if authRouteMode !== null}
    <AuthView
      initialMode={authRouteMode}
      {pendingExpense}
      onBackToLanding={() => navigateToPath('/')}
    />
  {:else}
    <LandingView
      onStartAuth={handleStartAuth}
      onNavigateHowItWorks={() => navigateToPath(HOW_IT_WORKS_PATH)}
    />
  {/if}
{:else}
  <div class="app-shell">
    <!-- Left Sidebar (236px desktop; slide-out overlay drawer on < 768px) -->
    <Sidebar
      bind:this={sidebarRef}
      onOpenCreateGroup={() => openCreateGroup()}
      onOpenCommandPalette={() => (commandPaletteOpen = true)}
      onOpenSettings={() => openSettings('profile')}
      onOpenScanReceipt={() => openScanReceipt('scan')}
      mobileOpen={mobileSidebarOpen}
      onCloseMobile={() => (mobileSidebarOpen = false)}
      keyboardFocused={focusPane === 'sidebar'}
      previewGroupId={sidebarPreviewGroupId}
      onKeyboardFocusChange={(focused) => {
        if (focused && !isMobileViewport()) {
          focusPane = 'sidebar';
          pendingFocusFirstExpense = false;
        } else if (!focused && focusPane === 'sidebar') {
          exitSidebarFocus();
        }
      }}
      onSelectGroup={selectGroup}
      onMouseSelectGroup={() => {
        exitSidebarFocus();
        pendingFocusFirstExpense = false;
      }}
      onTabChange={() => {
        clearPendingSidebarSwitch();
      }}
    />

    <!-- Center Workspace Canvas -->
    <main
      class="canvas"
      onpointerdown={() => {
        if (focusPane === 'sidebar') exitSidebarFocus();
      }}
      onfocusin={(e) => {
        pendingFocusFirstExpense = false;
        if (focusPane === 'sidebar') exitSidebarFocus();
        if ((e.target as Element | null)?.closest?.('.qa-bar')) clearFocusedExpense();
      }}
    >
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
          <BrandMark size="sm" />
        </header>

        <section class="empty-workspace" aria-label="Get started">
          <div class="empty-card">
            <span class="empty-icon" aria-hidden="true">
              <Icon name="receipt" size={20} strokeWidth={1.9} />
            </span>
            <h1 class="empty-title">Create your first spend group</h1>
            <p class="empty-copy">
              Track shared expenses for a trip, household, or dinner. Split evenly, by exact amounts, or percentages across currencies.
            </p>
            <div class="empty-cta-row">
              <button
                type="button"
                class="btn btn-primary empty-cta"
                onclick={() => openCreateGroup()}
              >
                <Icon name="plus" size={14} strokeWidth={2.2} />
                <span>Create group</span>
                <kbd class="empty-cta-kbd">G</kbd>
              </button>
              <button
                type="button"
                class="btn empty-cta"
                onclick={() => openScanReceipt('scan')}
              >
                <Icon name="camera" size={14} />
                <span>Scan a receipt</span>
                <kbd>R</kbd>
              </button>
            </div>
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
          bind:this={groupHeaderRef}
          onOpenInvite={() => (inviteOpen = true)}
          onOpenMobileMenu={() => (mobileSidebarOpen = true)}
          onToggleBalances={() => leaveInspector(handleToggleBalances)}
        />

        <QuickAddBar
          bind:this={quickAddRef}
          group={activeGroup}
          members={appState.members}
          {currentMemberId}
          balances={appState.balances}
          submitting={creatingExpense}
          onCreateExpense={handleCreateExpense}
          onOpenScanReceipt={openScanReceipt}
          onSheetFocus={clearFocusedExpense}
        />

        <div class="sheet-stage">
          <ExpenseTable
            bind:this={expenseTableRef}
            expenses={appState.expenses}
            members={appState.members}
            settlements={appState.settlements}
            {currentMemberId}
            availableCurrencies={activeGroup.available_currencies}
            defaultCurrency={activeGroup.default_currency}
            focusedIndex={focusPane === 'expenses' ? appState.focusedExpenseIndex : -1}
            hotkeysActive={focusPane === 'expenses' && !hasOpenModal() && !hasOpenMobileDrawer() && !(compactDesktop && !rightPanelCollapsed) && !isTypingFocused && !popoverOpen}
            selectedIds={appState.selectedExpenseIds}
            inspectedExpenseId={appState.inspectedExpenseId}
            loading={appState.loadingGroup}
            emptyHint={mobileViewport ? 'Tap Add an expense below to start tracking.' : undefined}
            onRowClick={handleExpenseRowClick}
            onToggleSelect={handleToggleSelectExpense}
            onToggleSelectAll={handleToggleSelectAll}
            onInlineUpdate={handleInlineUpdateExpense}
            onQuickSettleSplit={handleQuickSettleSplit}
            onDropReceiptOnEmpty={handleDropReceiptOnEmpty}
            onDropReceiptOnRow={(expense, file) => void handleDropReceiptOnRow(expense, file)}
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

          <MobileActionBar
            hidden={mobileBarHidden}
            scanLabel="Add receipt"
            onScan={() => openReceiptPhotoOrScan()}
            onAdd={() => void focusQuickAdd()}
            onBalances={openMobileBalances}
          />
        </div>
      {/if}
    </main>

    <!-- Right Panel (Balances or Expense Inspector) -->
    {#if activeGroup}
      {#snippet rightPanelContent(closeSheet?: () => void)}
        {#if isInspecting && appState.inspectedExpense}
          {#key appState.inspectedExpense.id}
            <ExpenseInspector
              bind:this={inspectorRef}
              expense={appState.inspectedExpense}
              group={activeGroup}
              members={appState.members}
              {currentMemberId}
              settlements={appState.settlements}
              saving={savingExpense}
              syncVersion={appState.lastGroupSyncAt}
              backLabel="Expenses"
              onClose={closeSheet ?? (() => leaveInspector(handleCloseInspector))}
              onUpdateExpense={handleUpdateExpense}
              onDeleteExpense={handleDeleteExpense}
              onSettleSplit={handleQuickSettleSplit}
              onVoidSettlement={handleVoidSettlement}
              onRefreshGroup={() => appState.refreshActiveGroup({ silent: true })}
              onSetReceipt={handleSetExpenseReceipt}
              onDeleteReceipt={handleDeleteExpenseReceipt}
            />
          {/key}
        {:else}
          <BalancesPanel
            group={activeGroup}
            members={appState.members}
            {currentMemberId}
            balances={appState.balances}
            settlements={appState.settlements}
            loading={appState.loadingGroup}
            hidden={!closeSheet && rightPanelCollapsed}
            onClose={closeSheet ?? handleCloseBalancesPanel}
            onOpenSettleTransfer={handleOpenSettleTransfer}
            onVoidSettlement={handleVoidSettlement}
          />
        {/if}
      {/snippet}

      {#if mobileViewport}
        <Sheet
          open={mobilePanelOpen}
          onClose={closeMobilePanel}
          label={isInspecting ? 'Expense details' : 'Group balances'}
          dirty={expenseEditState === 'dirty'}
          busy={savingExpense || expenseEditState === 'saving'}
          blocking={false}
          height="full"
          flush
          hideCloseButton
          class="rp-sheet"
        >
          {#snippet children({ close })}
            {@render rightPanelContent(close)}
          {/snippet}
        </Sheet>
      {:else}
        {#if compactDesktop && !rightPanelCollapsed}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div
            class="rp-compact-backdrop"
            onclick={() => leaveInspector(handleCloseCompactOverlay)}
          ></div>
        {/if}

        <aside
          bind:this={rightPanelEl}
          class="right-panel {compactDesktop ? 'compact-overlay' : ''} {rightPanelCollapsed ? 'collapsed' : ''} {isInspecting ? 'inspecting' : ''} {isInspectingItemized ? 'itemized' : ''}"
          aria-label={isInspecting ? 'Expense details' : 'Group balances'}
          aria-hidden={rightPanelCollapsed ? 'true' : undefined}
          inert={rightPanelCollapsed}
          onpointerdown={() => {
            if (focusPane === 'sidebar') exitSidebarFocus();
          }}
          onfocusin={() => {
            if (focusPane === 'sidebar') exitSidebarFocus();
          }}
        >
          <div class="rp-inner">
            {@render rightPanelContent()}
          </div>
        </aside>
      {/if}
    {/if}
  </div>

  <!-- Modals & Command Palette -->
  <CreateGroupModal
    open={createGroupOpen}
    {pendingExpense}
    onClose={closeCreateGroup}
  />

  <ScanReceiptModal
    bind:this={scanReceiptRef}
    open={scanReceiptOpen}
    initialTab={scanReceiptInitialTab}
    initialTitle={scanReceiptInitialTitle}
    initialCurrency={scanReceiptInitialCurrency}
    initialPaidByMemberId={scanReceiptInitialPaidByMemberId}
    initialReceiptId={scanReceiptInitialReceiptId}
    initialPreviewUrl={scanReceiptInitialPreviewUrl}
    groups={appState.orderedGroups}
    {activeGroup}
    activeMembers={appState.members}
    currentUserId={appState.user?.id ?? null}
    groupChosen={scanReceiptFromComposer}
    onClose={() => (scanReceiptOpen = false)}
    onBack={scanReceiptBackToComposer ? backFromScanReceipt : undefined}
    onCreated={handleReceiptExpenseCreated}
  />

  <Modal
    open={replaceReceiptConfirm !== null}
    onClose={closeReplaceReceiptConfirm}
    title="Replace receipt?"
    size="sm"
    busy={replaceReceiptConfirm?.submitting ?? false}
  >
    {#if replaceReceiptConfirm}
      <div class="rrc-body">
        <p class="rrc-copy">
          Replace the receipt photo on <strong>{replaceReceiptConfirm.expense.title}</strong>?
        </p>
        <div class="rrc-compare">
          <div class="rrc-thumb-col">
            <span class="rrc-thumb-label">Current</span>
            <div class="rrc-thumb-frame">
              {#if replaceReceiptConfirm.expense.receipt_id}
                <img
                  src={api.receipts.getImageUrl(replaceReceiptConfirm.expense.receipt_id)}
                  alt="Current receipt"
                  class="rrc-thumb-img"
                />
              {/if}
            </div>
          </div>
          <span class="rrc-arrow" aria-hidden="true">
            <Icon name="arrow-right" size={14} />
          </span>
          <div class="rrc-thumb-col">
            <span class="rrc-thumb-label">New</span>
            <div class="rrc-thumb-frame rrc-thumb-new">
              <img
                src={replaceReceiptConfirm.newPreviewUrl}
                alt="New receipt"
                class="rrc-thumb-img"
              />
            </div>
          </div>
        </div>
      </div>
    {/if}

    {#snippet footer()}
      <button
        type="button"
        class="btn btn-sm"
        disabled={replaceReceiptConfirm?.submitting ?? false}
        onclick={closeReplaceReceiptConfirm}
      >
        Cancel
      </button>
      <button
        type="button"
        class="btn btn-sm btn-primary"
        disabled={replaceReceiptConfirm?.submitting ?? false}
        onclick={() => void confirmReplaceRowReceipt()}
      >
        {replaceReceiptConfirm?.submitting ? 'Replacing…' : 'Replace'}
      </button>
    {/snippet}
  </Modal>

  <InviteModal
    open={inviteOpen}
    expenses={appState.expenses}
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
      balances={appState.balances}
      submitting={submittingSettlement}
      unsavedBehind={expenseEditState !== 'clean'}
      onClose={() => (settleRequest = null)}
      onViewBalances={() => {
        settleRequest = null;
        if (mobileViewport) {
          openMobileBalances();
        } else {
          appState.setRightPanelMode('balances');
        }
      }}
      onSubmit={handleCreateSettlement}
    />
  {/if}

  <PaymentWarningModal
    open={paymentWarning !== null}
    action={paymentWarning?.action ?? 'save'}
    payments={paymentWarning?.payments ?? []}
    members={appState.members}
    onCancel={() => answerPaymentWarning(false)}
    onConfirm={() => answerPaymentWarning(true)}
  />

  <CommandPalette
    open={commandPaletteOpen}
    groups={appState.orderedGroups}
    activeGroupId={appState.activeGroupId}
    expenses={appState.expenses}
    members={appState.members}
    balancesOpen={appState.rightPanelMode !== 'hidden'}
    onClose={() => (commandPaletteOpen = false)}
    onSelectGroup={selectGroup}
    onSelectExpense={handleSelectExpenseFromPalette}
    onOpenGroupSettings={() => void groupHeaderRef?.openGroupDefaults?.()}
    onSettleUp={() => leaveInspector(handleSettleUpFromPalette)}
    onNewExpense={() => void focusQuickAdd()}
    onAttachReceiptPhoto={activeGroup ? () => openReceiptPhotoOrScan() : undefined}
    onScanReceipt={() => openScanReceipt('scan')}
    onNewGroup={() => openCreateGroup()}
    onCopyInviteLink={() => void handleCopyInviteLink()}
    onToggleBalances={() => leaveInspector(handleToggleBalances)}
    onOpenProfile={() => openSettings('profile')}
    onOpenShortcuts={() => (shortcutsOpen = true)}
  />

  <ShortcutsModal
    open={shortcutsOpen}
    onClose={() => (shortcutsOpen = false)}
  />
{/if}

{#if appState.user}
  <OnboardingPayoutModal
    open={onboardingPayoutOpen}
    onClose={() => (onboardingPayoutOpen = false)}
  />
{/if}

<DiscardPrompt />

<ToastHost bottomOffset={appState.selectedExpenseIds.length > 0} />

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
    animation: bootPulse 1.4s ease-in-out infinite;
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
    --rp-itemized-width: 420px;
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

  .empty-cta-row {
    margin-top: 8px;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .empty-cta {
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
  .rp-compact-backdrop {
    position: fixed;
    top: var(--header-height);
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 59;
    background: rgba(17, 24, 39, 0.14);
    animation: rpFadeIn 130ms ease-out;
  }

  .right-panel {
    width: var(--rp-balances-width);
    flex-shrink: 0;
    height: 100%;
    border-left: 1px solid var(--border-hairline);
    background: var(--bg-panel);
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

  .right-panel.inspecting.itemized {
    width: var(--rp-itemized-width);
  }

  .right-panel.collapsed {
    width: 0;
    border-left-width: 0;
  }

  .right-panel.compact-overlay {
    position: fixed;
    right: 0;
    top: var(--header-height);
    bottom: 0;
    height: auto;
    z-index: 60;
    box-shadow: var(--shadow-modal);
    border-left: 1px solid var(--border-hairline);
    transform: translateX(0);
    transition:
      transform 180ms var(--ease-out),
      visibility 180ms var(--ease-out);
  }

  .right-panel.compact-overlay.collapsed {
    width: var(--rp-balances-width);
    border-left-width: 1px;
    transform: translateX(100%);
    box-shadow: none;
    pointer-events: none;
    visibility: hidden;
  }

  @keyframes rpFadeIn {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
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

  .right-panel.inspecting.itemized .rp-inner {
    width: var(--rp-itemized-width);
  }

  @media (max-width: 1079px) {
    .app-shell {
      --rp-balances-width: 276px;
      --rp-inspector-width: 296px;
      --rp-itemized-width: 360px;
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

    .empty-cta-kbd,
    .empty-hints {
      display: none;
    }

    .bulk-float {
      bottom: var(--mobile-bar-clearance);
    }
  }

  /* Replace receipt confirmation modal (row drop onto expense that already has a receipt) */
  .rrc-body {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .rrc-copy {
    margin: 0;
    font-size: 13px;
    line-height: 1.45;
    color: var(--ink-secondary);
  }

  .rrc-copy strong {
    color: var(--ink-primary);
    font-weight: 600;
  }

  .rrc-compare {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 14px;
    padding: 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
  }

  .rrc-thumb-col {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
  }

  .rrc-thumb-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  .rrc-thumb-frame {
    width: 72px;
    height: 92px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--bg-canvas);
    overflow: hidden;
    box-shadow: var(--shadow-xs);
  }

  .rrc-thumb-new {
    border-color: var(--focus-ring);
  }

  .rrc-thumb-img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .rrc-arrow {
    color: var(--ink-muted);
    display: inline-flex;
    margin-top: 16px;
  }
</style>
