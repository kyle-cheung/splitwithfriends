<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte';
  import BalancesPanel from '../BalancesPanel.svelte';
  import ExpenseInspector from '../ExpenseInspector.svelte';
  import ExpenseItems from '../ExpenseItems.svelte';
  import ExpenseTable from '../ExpenseTable.svelte';
  import GlassButton from '../glass/GlassButton.svelte';
  import Icon from '../Icon.svelte';
  import MobileActionBar from '../MobileActionBar.svelte';
  import QuickAddBar from '../QuickAddBar.svelte';
  import SettleModal, { type SettleContext } from '../SettleModal.svelte';
  import Sheet from '../Sheet.svelte';
  import DemoReceiptCamera from './DemoReceiptCamera.svelte';
  import { Choreo, STOP } from '../../landing/choreo.svelte';
  import type { LandingDemoStore } from '../../landing/demoStore.svelte';
  import { prefersReducedMotion } from '../../landing/maps';
  import {
    SCENARIOS,
    scenarioById,
    type DemoStage,
    type LandingScenarioId,
    type QuickAddHandle,
  } from '../../landing/scenarios';
  import type {
    CreateExpensePayload,
    CreateSettlementPayload,
    Expense,
    SetItemClaimsInput,
    Settlement,
    SuggestedTransfer,
    UpdateExpensePayload,
  } from '../../types';

  interface Props {
    store: LandingDemoStore;
    /** True from the first scripted tap until the visitor takes over, including gaps between scenarios */
    playing?: boolean;
    /**
     * The scenario the phone is showing or switching to. It changes as a switch begins, before the old scenario
     * has faded out, so the switcher, background and map move with the visitor's tap.
     */
    activeScenarioId?: LandingScenarioId;
  }

  let {
    store,
    playing = $bindable(false),
    activeScenarioId = $bindable(),
  }: Props = $props();

  /** The composer handle, plus the Escape handler `QuickAddBar` is gaining (kata `aqfk`, workstream A). */
  type ComposerRef = QuickAddHandle & { handleEscape?: () => boolean };

  const SCENARIO_HOLD_MS = 1800;
  /** A switch fades the old scenario out, swaps it while invisible, holds, then fades the new one in. */
  const SWAP_OUT_MS = 200;
  const SWAP_HOLD_MS = 50;
  const FIRST_RUN_DELAY_MS = 900;
  /** Autoplay waits until this much of the action bar, where every script starts, is on screen. */
  const BAR_VISIBLE_RATIO = 0.95;

  let phoneEl = $state<HTMLElement | null>(null);
  let screenEl = $state<HTMLDivElement | null>(null);
  let listEl = $state<HTMLDivElement | null>(null);
  let quickAddRef = $state<ComposerRef | null>(null);

  let balancesOpen = $state(false);
  let inspectedExpenseId = $state<string | null>(null);
  let settleRequest = $state.raw<SettleContext | null>(null);
  let cameraOpen = $state(false);
  let receiptExpenseId = $state<string | null>(null);
  /** The receipt was just scanned and isn't in the list until Add expense. */
  let receiptIsDraft = $state(false);
  let composerOpen = $state(false);
  let swapping = $state(false);

  const choreo = new Choreo(
    () => screenEl,
    () => phoneEl,
  );
  // Off once the visitor takes over, so looping back can't reset a scenario they edited. Play turns it on again.
  let looping = !prefersReducedMotion();
  // Nothing has played yet: the first run waits for the phone to be on screen
  let awaitingFirstRun = true;
  const seenScenarios = new Set<string>();
  let lastWindowKeydownAt = 0;
  let swapTimer: ReturnType<typeof setTimeout> | null = null;
  /** Bumped by every new or cancelled swap, so a superseded one stops at its next step. */
  let swapToken = 0;
  /** Where a swap still fading out is going. Pausing then lands there at once, matching the switcher. */
  let pendingSwapId: LandingScenarioId | null = null;
  /** Whether the fingertip was shown when Pause froze the run, so Play restores it cleanly. */
  let tipWasVisibleOnPause = false;

  let inspectedExpense = $derived<Expense | null>(
    inspectedExpenseId
      ? (store.expenses.find((e) => e.id === inspectedExpenseId && !e.deleted_at) ?? null)
      : null,
  );
  let panelOpen = $derived(balancesOpen || inspectedExpense !== null);
  // An itemized expense's items, shown here rather than in `ExpenseInspector`, which would fetch them from the API
  let receiptDetail = $derived(receiptExpenseId ? store.itemizedDetail(receiptExpenseId) : null);
  let hasOpenOverlay = $derived(
    panelOpen || settleRequest !== null || cameraOpen || receiptDetail !== null || composerOpen,
  );
  let memberNamesSubtitle = $derived(store.members.map((m) => m.display_name).join(', '));

  /** What scripts may open directly. See `DemoStage` in `landing/scenarios`. */
  const stage: DemoStage = {
    get store() {
      return store;
    },
    get composer() {
      if (!quickAddRef) throw STOP;
      return quickAddRef;
    },
    openAdd: async () => {
      await quickAddRef?.openSheet();
    },
    openBalances,
    openScan,
    scrollListTop: () => {
      if (listEl) listEl.scrollTop = 0;
    },
  };

  /* ── Surfaces ─────────────────────────────────────────────────────── */

  /** Scripts only open things while playing, so a call while stopped is the visitor's: autoplay must not wipe it. */
  function claimForVisitor(): void {
    if (playing) return;
    if (choreo.isPaused) stopForTakeover();
    awaitingFirstRun = false;
    looping = false;
  }

  function openBalances(): void {
    claimForVisitor();
    closeSurfaces();
    balancesOpen = true;
  }

  function openExpense(expense: Expense): void {
    claimForVisitor();
    closeSurfaces();
    if (expense.split_type === 'itemized') receiptExpenseId = expense.id;
    else inspectedExpenseId = expense.id;
  }

  function closePanel(): void {
    balancesOpen = false;
    inspectedExpenseId = null;
  }

  /** Closes the panel, the camera and the receipt's items. */
  function closeSurfaces(): void {
    closePanel();
    cameraOpen = false;
    closeReceipt();
  }

  /** Closes the receipt's items. A scan that was never added is dropped, as closing the app's scan sheet does. */
  function closeReceipt(): void {
    if (receiptIsDraft) store.discardScannedReceipt();
    receiptIsDraft = false;
    receiptExpenseId = null;
  }

  /** The sample receipt camera, in every scenario. Never the visitor's camera or files, and no API. */
  function openScan(): void {
    claimForVisitor();
    closeSurfaces();
    cameraOpen = true;
  }

  function handleCapture(): void {
    attempt(() => {
      const expense = store.startScannedReceipt();
      cameraOpen = false;
      receiptExpenseId = expense.id;
      receiptIsDraft = true;
    }, 'Could not add the receipt');
  }

  /** Add expense under a fresh scan: the receipt joins the list and the items close onto it. */
  function finalizeReceipt(): void {
    attempt(() => {
      store.finalizeScannedReceipt();
      receiptIsDraft = false;
      receiptExpenseId = null;
    }, 'Could not add the receipt');
  }

  function deleteReceipt(): void {
    const id = receiptExpenseId;
    if (id && attempt(() => store.deleteExpense(id), 'Could not delete expense')) receiptExpenseId = null;
  }

  /** Throws back to `ExpenseItems`, which shows the store's error in place, as it does for the API's. */
  async function handleSetItemClaims(itemId: string, input: SetItemClaimsInput): Promise<void> {
    if (receiptExpenseId) store.setItemClaims(receiptExpenseId, itemId, input);
  }

  /** Closes every sheet and drops any half-entered draft so a fresh run starts clean. */
  function resetDemoSurface(): void {
    quickAddRef?.clearDraft();
    closeSurfaces();
    settleRequest = null;
  }

  /* ── Autoplay ─────────────────────────────────────────────────────── */

  /** Ends the current run permanently and hands the phone to the visitor (takeover or tab switch). */
  function stopForTakeover(): void {
    tipWasVisibleOnPause = false;
    choreo.abort();
    finishPendingSwap();
    clearSwap();
    choreo.tip.visible = false;
    choreo.tip.down = false;
    choreo.clearFaux();
    seenScenarios.add(store.scenarioId);
    playing = false;
    looping = false;
  }

  /** Pauses the current run in place so pressing Play picks up where it left off. */
  export function pauseDemo(): void {
    if (!playing) return;
    if (pendingSwapId !== null || swapping) {
      stopForTakeover();
      return;
    }
    tipWasVisibleOnPause = choreo.tip.visible;
    choreo.pause();
    choreo.tip.visible = false;
    choreo.tip.down = false;
    screenEl?.querySelectorAll('.demo-press').forEach((el) => el.classList.remove('demo-press'));
    playing = false;
  }

  function clearSwap(): void {
    swapToken += 1;
    if (swapTimer !== null) clearTimeout(swapTimer);
    swapTimer = null;
    pendingSwapId = null;
    swapping = false;
  }

  /** Lands a swap that is still fading out, so the phone shows the scenario the switcher already does. */
  function finishPendingSwap(): void {
    if (pendingSwapId === null || store.scenarioId === pendingSwapId) return;
    swapScenarioNow(pendingSwapId, { reset: true });
  }

  function swapScenarioNow(id: LandingScenarioId, options: { reset?: boolean } = {}): void {
    resetDemoSurface();
    store.discardScannedReceipt();
    store.switchScenario(id, options);
    if (listEl) listEl.scrollTop = 0;
  }

  /** Resolves true after `ms`, or never if the swap was superseded first. */
  function swapStep(ms: number, token: number): Promise<boolean> {
    return new Promise((resolve) => {
      swapTimer = setTimeout(() => {
        swapTimer = null;
        resolve(token === swapToken);
      }, ms);
    });
  }

  /** Plays the current scenario's script, then moves on to the next scenario. */
  async function runScenario(initialDelayMs: number): Promise<void> {
    awaitingFirstRun = false;
    if (!screenEl) {
      playing = false;
      return;
    }

    const run = choreo.begin();
    playing = true;
    resetDemoSurface();
    choreo.clearFaux();
    await tick();
    choreo.parkTip();
    await tick();

    try {
      await run.wait(initialDelayMs);
      choreo.tip.instant = false;
      choreo.tip.visible = true;
      await run.wait(320);

      await scenarioById(store.scenarioId).script(run, stage);

      // Glide the fingertip away and leave the result on screen long enough to read
      const rest = choreo.restPoint();
      await run.moveTip(rest.x - 12, rest.y + 12, 480);
      choreo.tip.visible = false;
      seenScenarios.add(store.scenarioId);

      if (!looping) {
        playing = false;
        return;
      }
      await run.wait(SCENARIO_HOLD_MS);
      void startScenario(nextScenarioId(store.scenarioId));
    } catch (err) {
      if (err !== STOP) throw err;
      // A missing demo target stops the current run itself; an aborted run was already handled.
      if (run.alive) {
        choreo.tip.visible = false;
        playing = false;
      }
    } finally {
      // A superseded run must not strip the press/focus classes the newer run just applied.
      if (run.alive) choreo.clearFaux();
    }
  }

  function nextScenarioId(id: string): LandingScenarioId {
    const index = SCENARIOS.findIndex((s) => s.id === id);
    return SCENARIOS[(index + 1) % SCENARIOS.length].id;
  }

  /**
   * Fades the current scenario out, swaps in a freshly seeded one while the phone is blank, fades it in and plays it.
   * Sheets close at the start, while their scenario is still the one behind them, so none shows the next one's data.
   */
  async function startScenario(id: LandingScenarioId): Promise<void> {
    awaitingFirstRun = false;
    choreo.abort();
    clearSwap();
    choreo.tip.visible = false;
    choreo.tip.down = false;
    choreo.clearFaux();
    playing = true;
    activeScenarioId = id;
    pendingSwapId = id;
    const token = swapToken;
    resetDemoSurface();
    swapping = true;

    if (!(await swapStep(SWAP_OUT_MS, token))) return;
    swapScenarioNow(id, { reset: true });
    pendingSwapId = null;

    if (!(await swapStep(SWAP_HOLD_MS, token))) return;
    swapping = false;
    void runScenario(480);
  }

  export function replayDemo(): void {
    looping = !prefersReducedMotion();
    if (choreo.isPaused) {
      playing = true;
      choreo.tip.visible = tipWasVisibleOnPause;
      choreo.resume();
      return;
    }
    void startScenario(store.scenarioId as LandingScenarioId);
  }

  /**
   * Picking a scenario keeps the loop going from there. Once the visitor has taken over, an unseen
   * scenario plays once, and a seen one opens as they left it, with any expenses they added.
   */
  export function selectScenario(id: LandingScenarioId): void {
    if ((pendingSwapId ?? store.scenarioId) === id) return;
    if (!prefersReducedMotion() && (playing || !seenScenarios.has(id))) {
      void startScenario(id);
      return;
    }
    stopForTakeover();
    activeScenarioId = id;
    swapScenarioNow(id);
  }

  /* ── Real component handlers, wired to the in-memory store ────────── */

  function attempt(action: () => void, fallback: string): boolean {
    try {
      action();
      return true;
    } catch (err) {
      store.showToast(err instanceof Error ? err.message : fallback, { kind: 'error' });
      return false;
    }
  }

  function handleCreateExpense(payload: CreateExpensePayload): boolean {
    return attempt(() => store.addExpense(payload), 'Could not add expense');
  }

  function handleUpdateExpense(id: string, patch: UpdateExpensePayload): boolean {
    return attempt(() => store.updateExpense(id, patch), 'Could not update expense');
  }

  function handleDeleteExpense(expense: Expense): void {
    if (attempt(() => store.deleteExpense(expense.id), 'Could not delete expense')) {
      if (inspectedExpenseId === expense.id) inspectedExpenseId = null;
    }
  }

  function handleVoidSettlement(settlement: Settlement): void {
    attempt(() => store.voidSettlement(settlement.id), 'Could not void payment');
  }

  function handleOpenSettleTransfer(transfer: SuggestedTransfer): void {
    settleRequest = {
      fromMemberId: transfer.from_member_id,
      toMemberId: transfer.to_member_id,
      currency: transfer.currency,
      amountMinor: transfer.amount_minor,
    };
  }

  function handleSettleSplit(expense: Expense, memberId: string): void {
    if (memberId === expense.paid_by_member_id) return;
    const split = expense.splits.find((s) => s.member_id === memberId);
    const remaining = split ? split.share_minor - split.paid_minor : 0;
    if (remaining <= 0) {
      store.showToast('Already paid for this expense', { kind: 'info' });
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

  /** Throws back to `SettleModal`, which shows the store's error in place, as it does for the API's. */
  function handleSettle(payload: CreateSettlementPayload): void {
    store.recordSettlement(payload);
    settleRequest = null;
  }

  /**
   * Contained sheets leave Escape alone, so the phone closes its topmost layer itself, one per press. On the window,
   * so it works after a click on the phone left focus on the page. An open menu or popover takes Escape first.
   */
  function handleWindowKeydown(e: KeyboardEvent): void {
    if (e.key !== 'Escape' || e.defaultPrevented || !hasOpenOverlay) return;
    if (document.querySelector('.ps-menu, .sp-popover')) return;
    if (cameraOpen) cameraOpen = false;
    else if (settleRequest !== null) settleRequest = null;
    else if (receiptExpenseId !== null) closeReceipt();
    else if (panelOpen) closePanel();
    else if (!quickAddRef?.handleEscape?.()) return;
    if (e.isTrusted) {
      awaitingFirstRun = false;
      if (playing || choreo.isPaused) stopForTakeover();
      else looping = false;
    }
    e.preventDefault();
  }

  /* ── Takeover & the visibility-gated first run ────────────────────── */

  onMount(() => {
    const trackWindowKeydown = (e: KeyboardEvent) => {
      if (e.isTrusted && e.key === 'Tab') lastWindowKeydownAt = Date.now();
    };
    window.addEventListener('keydown', trackWindowKeydown, { capture: true, passive: true });

    const el = phoneEl;
    const onTrustedTakeover = (e: Event) => {
      if (!e.isTrusted) return;
      // A finger landing on the phone may just be scrolling the page past it. Touch takes over on
      // `click` instead, which browsers fire for taps but never for scroll gestures.
      // A sheet's top is the exception: a drag there moves the sheet and ends without a click.
      const isTouchDown = e.type === 'pointerdown' && (e as PointerEvent).pointerType === 'touch';
      if (isTouchDown && !(e.target as Element).closest('.sheet-top, [data-sheet-drag]')) return;
      // Programmatic focus during autoplay is not a takeover; only Tab into the phone is.
      if (e.type === 'focusin' && Date.now() - lastWindowKeydownAt > 140) return;
      // Before the first run, too: the visitor got there first, so autoplay must not start over their work
      awaitingFirstRun = false;
      if (playing || choreo.isPaused) stopForTakeover();
      else looping = false;
    };
    const takeoverEvents = ['pointerdown', 'keydown', 'click', 'focusin'] as const;
    for (const evt of takeoverEvents) {
      el?.addEventListener(evt, onTrustedTakeover, { capture: true, passive: true });
    }

    // On a phone the demo sits below the fold: start only once its action bar is on screen and the tab is shown
    let barOnScreen = false;
    const startWhenSeen = () => {
      if (!awaitingFirstRun || prefersReducedMotion()) return;
      if (barOnScreen && document.visibilityState === 'visible') void runScenario(FIRST_RUN_DELAY_MS);
    };
    const observer = new IntersectionObserver(
      ([entry]) => {
        barOnScreen = entry.intersectionRatio >= BAR_VISIBLE_RATIO;
        startWhenSeen();
      },
      { threshold: [0, BAR_VISIBLE_RATIO, 1] },
    );
    const bar = screenEl?.querySelector('.mobile-action-bar');
    if (bar) observer.observe(bar);
    document.addEventListener('visibilitychange', startWhenSeen);

    return () => {
      observer.disconnect();
      window.removeEventListener('keydown', trackWindowKeydown, true);
      document.removeEventListener('visibilitychange', startWhenSeen);
      for (const evt of takeoverEvents) el?.removeEventListener(evt, onTrustedTakeover, true);
    };
  });

  onDestroy(() => {
    choreo.abort();
    if (swapTimer !== null) clearTimeout(swapTimer);
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<section
  bind:this={phoneEl}
  class="phone-frame {playing ? 'is-playing' : ''}"
  aria-label="Interactive Receipt Club demo"
  data-no-overlay-history
>
  <div bind:this={screenEl} class="phone-screen">
    <!-- iOS Status Bar -->
    <div class="phone-status" aria-hidden="true">
      <span class="phone-clock">{store.clock}</span>
      <span class="phone-status-icons">
        <svg width="17" height="11" viewBox="0 0 17 11" fill="#111827">
          <rect y="7" width="3" height="4" rx=".8" />
          <rect x="4.5" y="5" width="3" height="6" rx=".8" />
          <rect x="9" y="2.6" width="3" height="8.4" rx=".8" />
          <rect x="13.5" width="3" height="11" rx=".8" />
        </svg>
        <svg width="15" height="11" viewBox="0 0 15 11" fill="none" stroke="#111827" stroke-width="1.7" stroke-linecap="round">
          <path d="M1 3.6a9.4 9.4 0 0 1 13 0" />
          <path d="M3.5 6.3a5.8 5.8 0 0 1 8 0" />
          <path d="M6.3 8.9a1.8 1.8 0 0 1 2.4 0" />
        </svg>
        <svg width="24" height="11" viewBox="0 0 24 11">
          <rect x=".5" y=".5" width="20" height="10" rx="3" fill="none" stroke="#111827" stroke-opacity=".4" />
          <rect x="2" y="2" width="15" height="7" rx="1.7" fill="#111827" />
          <path d="M22 3.7v3.6c.9-.3 1.4-1 1.4-1.8S22.9 4 22 3.7z" fill="#111827" fill-opacity=".45" />
        </svg>
      </span>
    </div>

    <!-- Dynamic Island -->
    <div class="phone-island" aria-hidden="true"></div>

    <!-- Real Receipt Club App Surface (position: static so contained sheets pin to .phone-screen) -->
    <div class="phone-app {swapping ? 'is-swapping' : ''}">
      <header class="phone-gh">
        <div class="phone-gh-title">
          <strong class="phone-gh-heading">
            <span class="phone-gh-emoji" aria-hidden="true">{store.scenarioEmoji}</span>
            <span class="phone-gh-name">{store.group.name}</span>
          </strong>
          <span>{memberNamesSubtitle}</span>
        </div>
      </header>

      <QuickAddBar
        bind:this={quickAddRef}
        group={store.group}
        members={store.members}
        currentMemberId={store.currentMemberId}
        balances={store.composerBalances}
        forceMobile={true}
        containedSheet={true}
        hideBackfill={true}
        defaultDate={store.defaultExpenseDate}
        initialCurrency={store.quickAddInitialCurrency}
        onSheetOpenChange={(open) => (composerOpen = open)}
        onCreateExpense={handleCreateExpense}
      />

      <div bind:this={listEl} class="phone-list">
        <ExpenseTable
          expenses={store.expenses}
          members={store.members}
          currentMemberId={store.currentMemberId}
          availableCurrencies={store.group.available_currencies}
          defaultCurrency={store.group.default_currency}
          forceMobile={true}
          hotkeysActive={false}
          inspectedExpenseId={inspectedExpenseId}
          highlightExpenseId={store.lastAddedExpenseId}
          emptyHint="Tap Add an expense below — balances update automatically."
          onRowClick={openExpense}
          onToggleSelect={() => {}}
          onToggleSelectAll={() => {}}
          onInlineUpdate={handleUpdateExpense}
          onQuickSettleSplit={() => {}}
        />
      </div>
    </div>

    <!-- The app's own phone bar. Scripts open things through `stage`, not by clicking it: see `DemoStage`. -->
    <MobileActionBar
      forceMobile
      hidden={hasOpenOverlay}
      onScan={openScan}
      onAdd={() => void quickAddRef?.focusTitle()}
      onBalances={openBalances}
    />

    <!-- Balances or one expense, in one contained sheet, as the app shows them on a phone -->
    <Sheet
      open={panelOpen}
      onClose={closePanel}
      label={inspectedExpense ? 'Expense details' : 'Group balances'}
      contained
      autoFocus={false}
      blocking={false}
      height="full"
      flush
      hideCloseButton
    >
      {#if inspectedExpense}
        <ExpenseInspector
          expense={inspectedExpense}
          group={store.group}
          members={store.members}
          currentMemberId={store.currentMemberId}
          settlements={store.settlements}
          forceMobile={true}
          hideBackfill={true}
          hideBackfillNotice={true}
          hideHistory={true}
          backLabel="Expenses"
          onClose={closePanel}
          onUpdateExpense={handleUpdateExpense}
          onDeleteExpense={handleDeleteExpense}
          onSettleSplit={handleSettleSplit}
          onVoidSettlement={handleVoidSettlement}
        />
      {:else}
        <BalancesPanel
          group={store.group}
          members={store.members}
          currentMemberId={store.currentMemberId}
          currentUserId={store.currentUserId}
          balances={store.balances}
          settlements={store.settlements}
          forceMobile={true}
          compact={true}
          hideSubAmounts={true}
          onClose={closePanel}
          onOpenSettleTransfer={handleOpenSettleTransfer}
          onVoidSettlement={handleVoidSettlement}
        />
      {/if}
    </Sheet>

    <DemoReceiptCamera open={cameraOpen} onCapture={handleCapture} onClose={() => (cameraOpen = false)} />

    <!--
      An itemized expense: tap who had what. A fresh scan joins the list only on Add expense. Only claims and delete
      are wired, so nothing here opens an overlay or the API.
    -->
    <Sheet
      open={receiptDetail !== null}
      onClose={closeReceipt}
      title={receiptDetail?.expense.title ?? 'Items'}
      contained
      autoFocus={false}
      blocking={false}
      height="full"
    >
      {#if receiptDetail}
        <ExpenseItems
          detail={receiptDetail}
          currentMemberId={store.currentMemberId}
          canAssignOthers={true}
          variant="sheet"
          onDeleteExpense={receiptIsDraft ? undefined : async () => deleteReceipt()}
          onToggleClaim={(itemId, memberId, on, unitIndex) =>
            handleSetItemClaims(itemId, { member_id: memberId, on, unit_index: unitIndex ?? null })}
          onSetClaims={(itemId, memberIds, unitIndex, opts) =>
            handleSetItemClaims(
              itemId,
              opts?.all
                ? { all: true, unit_index: unitIndex ?? null }
                : { member_ids: memberIds, unit_index: unitIndex ?? null },
            )}
        />
      {/if}
      {#snippet footer()}
        {#if receiptIsDraft}
          <div class="phone-finalize-glass">
            <GlassButton data-demo="ei-finalize" onclick={finalizeReceipt}>Add expense</GlassButton>
          </div>
        {:else}
          <button type="button" class="btn phone-finalize-btn" onclick={closeReceipt}>Done</button>
        {/if}
      {/snippet}
    </Sheet>

    <SettleModal
      open={settleRequest !== null}
      context={settleRequest}
      group={store.group}
      members={store.members}
      currentMemberId={store.currentMemberId}
      balances={store.balances}
      contained
      autoFocus={false}
      disableExternalLinks
      onExternalLinkBlocked={(provider) =>
        store.showToast(`${provider} opens from the app`, { kind: 'info' })}
      onClose={() => (settleRequest = null)}
      onViewBalances={() => {
        settleRequest = null;
        openBalances();
      }}
      onSubmit={handleSettle}
    />

    <!-- Phone-local Toast (never leaks into global toast.svelte.ts) -->
    {#if store.toast}
      <div
        class="phone-toast {hasOpenOverlay ? 'above-sheet' : ''} kind-{store.toast.kind}"
        role="status"
        aria-live={playing ? 'off' : 'polite'}
      >
        <span class="phone-toast-icon" aria-hidden="true">
          {#if store.toast.kind === 'error'}
            <Icon name="alert-circle" size={14} strokeWidth={2.1} />
          {:else if store.toast.kind === 'info'}
            <Icon name="info" size={14} strokeWidth={2.1} />
          {:else}
            <Icon name="check" size={14} strokeWidth={2.2} />
          {/if}
        </span>
        <span class="phone-toast-msg">{store.toast.message}</span>
        {#if store.toast.undoable && store.canUndo}
          <button type="button" class="phone-toast-undo" onclick={() => store.undo()}>
            Undo
          </button>
        {/if}
      </div>
    {/if}

    <!-- iOS Home Indicator -->
    <div class="phone-homebar" aria-hidden="true"></div>
  </div>

  <!-- Guided Fingertip Cursor -->
  <div
    class="phone-tip {choreo.tip.visible ? 'is-on' : ''} {choreo.tip.down ? 'is-down' : ''} {choreo.tip.instant ? 'is-instant' : ''}"
    style="transform: translate({choreo.tip.x}px, {choreo.tip.y}px); --tip-glide: {choreo.tip.glideMs}ms;"
    aria-hidden="true"
  >
    <i></i>
  </div>
</section>

<style>
  /* Fixed 340×700 logical phone (~1:2.06, true iPhone proportions). Desktop sizes it with CSS `zoom`,
     which re-lays out text at native resolution (crisp), unlike transform: scale(). */
  .phone-frame {
    /* The takeover click listener makes the whole frame tappable; don't let iOS flash all of it */
    -webkit-tap-highlight-color: transparent;
    position: relative;
    box-sizing: border-box;
    flex-shrink: 0;
    width: 340px;
    height: 700px;
    zoom: var(--phone-zoom, 1);
    padding: 10px;
    display: flex;
    border-radius: 54px;
    background: linear-gradient(
      135deg,
      #4a515e 0%,
      #1c222d 14%,
      #10151f 50%,
      #1c222d 86%,
      #565d6a 100%
    );
    box-shadow:
      inset 0 0 0 1px rgba(255, 255, 255, 0.18),
      inset 0 0 0 3px #0a0e16,
      0 1px 2px rgba(17, 24, 39, 0.28),
      0 18px 30px -14px rgba(17, 24, 39, 0.3),
      0 54px 84px -28px rgba(17, 24, 39, 0.36),
      0 0 72px rgba(17, 24, 39, 0.06);
  }

  /* Side hardware buttons */
  .phone-frame::before,
  .phone-frame::after {
    content: '';
    position: absolute;
    width: 3px;
    border-radius: 2px;
    background: #2a303c;
  }

  .phone-frame::before {
    left: -2.5px;
    top: 150px;
    height: 52px;
    box-shadow:
      0 66px 0 #2a303c,
      0 -46px 0 0 #2a303c;
  }

  .phone-frame::after {
    right: -2.5px;
    top: 184px;
    height: 84px;
  }

  .phone-screen {
    /* Clear the phone's drawn home indicator, whatever the visitor's own device reports */
    --sheet-bottom-inset: 22px;
    --mobile-bar-gap: 22px;
    position: relative;
    width: 100%;
    height: 100%;
    flex: 1;
    min-width: 0;
    min-height: 0;
    border-radius: 44px;
    overflow: hidden;
    overflow: clip;
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    isolation: isolate;
    font-size: 13px;
    line-height: 1.35;
    user-select: none;
    -webkit-user-select: none;
  }

  .phone-screen :global(input),
  .phone-screen :global(textarea) {
    user-select: text;
    -webkit-user-select: text;
  }

  .phone-status {
    position: absolute;
    z-index: 92;
    top: 0;
    left: 0;
    right: 0;
    height: 44px;
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 4px 24px 0 30px;
    font-weight: 600;
    font-size: 13px;
    letter-spacing: -0.01em;
    color: var(--ink-primary);
    pointer-events: none;
  }

  .phone-status-icons {
    display: flex;
    align-items: center;
    gap: 5px;
  }

  .phone-island {
    position: absolute;
    z-index: 93;
    top: 10px;
    left: 50%;
    width: 90px;
    height: 26px;
    margin-left: -45px;
    border-radius: 20px;
    background: #05070b;
    pointer-events: none;
  }

  .phone-homebar {
    position: absolute;
    z-index: 94;
    bottom: 7px;
    left: 50%;
    width: 112px;
    height: 4px;
    margin-left: -56px;
    border-radius: 4px;
    background: #111827;
    pointer-events: none;
  }

  /* Static positioning so QuickAddBar's containedSheet fills .phone-screen */
  .phone-app {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    padding-top: 44px;
    background: var(--bg-canvas);
    transition:
      opacity 240ms var(--ease-out),
      transform 240ms var(--ease-out);
  }

  /* Fading out uses these timings, fading back in the ones above */
  .phone-app.is-swapping {
    opacity: 0;
    transform: translateY(4px);
    transition-duration: 200ms;
    transition-timing-function: ease;
  }

  .phone-finalize-btn {
    width: 100%;
    min-height: 44px;
  }

  /* Matches the composer's Add expense */
  .phone-finalize-glass {
    --glass-button-radius: 13px;
    width: 100%;
    height: 48px;
  }

  .phone-finalize-glass :global(.glass-button) {
    width: 100%;
    height: 100%;
    font-size: 16px;
  }

  .phone-gh {
    display: flex;
    align-items: center;
    min-height: 52px;
    padding: 4px 16px 6px;
    border-bottom: 1px solid var(--border-hairline);
    flex-shrink: 0;
    background: var(--bg-canvas);
  }

  .phone-gh-title {
    flex: 1;
    min-width: 0;
  }

  .phone-gh-heading {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
    line-height: 1.25;
  }

  .phone-gh-emoji {
    flex-shrink: 0;
    font-size: 15px;
    line-height: 1;
  }

  .phone-gh-name {
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .phone-gh-title > span {
    display: block;
    margin-top: 1px;
    font-size: 11.5px;
    color: var(--ink-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* The action bar floats over the list, as in the app */
  .phone-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding-bottom: var(--mobile-bar-clearance);
    scrollbar-width: none;
  }

  /*
   * The phone's scrollers must not trap a swipe or wheel meant for the page. While the demo plays, scrolling
   * always moves the page (scripted scrolling still works on overflow: hidden). Afterwards the visitor can
   * scroll inside, and the page takes over at either end.
   */
  .phone-frame.is-playing .phone-list,
  .phone-frame.is-playing :global(.bp-scroll),
  .phone-frame.is-playing :global([data-sheet-body]),
  .phone-frame.is-playing :global([data-sheet-scroll]),
  .phone-frame.is-playing :global(.cc-choices) {
    overflow: hidden;
  }

  .phone-list::-webkit-scrollbar {
    display: none;
  }

  /* Tight mobile refinements for real components inside the 320px phone screen */
  .phone-screen :global(.et-wrap.et-force-mobile) {
    overflow: visible;
  }

  .phone-screen :global(.et-m-list) {
    padding-bottom: 8px;
  }

  /* The app drops the bar's plus icon below 360px wide; the phone's screen is always 320px */
  .phone-screen :global(.mab-add .glass-button svg) {
    display: none;
  }

  /* Phone-local toast, just above the action bar so it never covers the row it announces at the top */
  .phone-toast {
    position: absolute;
    z-index: 96;
    bottom: var(--mobile-bar-clearance);
    left: 12px;
    right: 12px;
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 40px;
    padding: 0 6px 0 12px;
    border-radius: 11px;
    background: #111827;
    color: #ffffff;
    font-size: 12px;
    font-weight: 500;
    box-shadow: 0 12px 28px -8px rgba(15, 23, 42, 0.45);
    animation: phoneToastIn 260ms var(--ease-out);
  }

  .phone-toast.above-sheet {
    top: 48px;
    bottom: auto;
  }

  .phone-toast-icon {
    display: inline-flex;
    align-items: center;
    color: #34d399;
    flex-shrink: 0;
  }

  .phone-toast.kind-error .phone-toast-icon {
    color: #fb7185;
  }

  .phone-toast.kind-info .phone-toast-icon {
    color: #93c5fd;
  }

  .phone-toast-msg {
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .phone-toast-undo {
    height: 28px;
    padding: 0 9px;
    border-radius: 7px;
    color: #d1d5db;
    font-size: 12px;
    font-weight: 500;
    flex-shrink: 0;
    transition: background 120ms ease, color 120ms ease;
  }

  .phone-toast-undo:hover {
    background: rgba(255, 255, 255, 0.12);
    color: #ffffff;
  }

  /* Visual tap & faux-focus highlights during autoplay */
  .phone-screen :global(.demo-press) {
    transform: scale(0.975);
  }

  /* The composer's amount field draws its focus on the box around it */
  .phone-screen :global(.demo-faux-focus:not([data-demo='qa-amount'])),
  .phone-screen :global(.cc-amount:has(.demo-faux-focus)) {
    border-color: var(--focus-ring) !important;
    box-shadow: 0 0 0 3px var(--focus-ring-soft) !important;
  }

  /* Guided fingertip cursor */
  .phone-tip {
    position: absolute;
    z-index: 100;
    left: 10px;
    top: 10px;
    width: 0;
    height: 0;
    pointer-events: none;
    opacity: 0;
    transition:
      transform var(--tip-glide, 500ms) cubic-bezier(0.45, 0.05, 0.2, 1),
      opacity 280ms ease;
  }

  .phone-tip.is-instant {
    transition: none;
  }

  .phone-tip.is-on {
    opacity: 1;
  }

  .phone-tip i {
    position: absolute;
    left: -19px;
    top: -19px;
    width: 38px;
    height: 38px;
    border-radius: 50%;
    background: rgba(31, 41, 55, 0.2);
    box-shadow:
      inset 0 0 0 1.5px rgba(255, 255, 255, 0.78),
      0 0 0 1px rgba(17, 24, 39, 0.16),
      0 6px 16px -4px rgba(17, 24, 39, 0.3);
    transition: transform 150ms var(--ease-out);
  }

  .phone-tip.is-down i {
    transform: scale(0.78);
  }

  .phone-tip.is-down::after {
    content: '';
    position: absolute;
    left: -19px;
    top: -19px;
    width: 38px;
    height: 38px;
    border-radius: 50%;
    box-shadow: 0 0 0 1.5px rgba(17, 24, 39, 0.35);
    animation: phoneTipRipple 480ms ease-out forwards;
  }

  @keyframes phoneTipRipple {
    to {
      transform: scale(1.75);
      opacity: 0;
    }
  }

  @keyframes phoneToastIn {
    from {
      transform: translateY(10px) scale(0.98);
      opacity: 0;
    }
    to {
      transform: translateY(0) scale(1);
      opacity: 1;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .phone-frame,
    .phone-app,
    .phone-toast,
    .phone-tip,
    .phone-tip i {
      transition-duration: 0.01ms !important;
      animation-duration: 0.01ms !important;
    }
  }
</style>
