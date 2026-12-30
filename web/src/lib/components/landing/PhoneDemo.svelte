<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte';
  import BalancesPanel from '../BalancesPanel.svelte';
  import ExpenseInspector from '../ExpenseInspector.svelte';
  import ExpenseTable from '../ExpenseTable.svelte';
  import Icon from '../Icon.svelte';
  import QuickAddBar from '../QuickAddBar.svelte';
  import type { LandingDemoStore } from '../../landing/demoStore.svelte';
  import { prefersReducedMotion } from '../../landing/maps';
  import type {
    CreateExpensePayload,
    Expense,
    UpdateExpensePayload,
  } from '../../types';

  interface QuickAddHandle {
    focusTitle: () => Promise<void>;
    openSheet: () => Promise<void>;
    clearDraft: () => void;
    setDemoValues: (values: {
      title?: string;
      amount?: string;
      currency?: string;
      paidByMemberId?: string;
    }) => void;
    submitDemo: () => Promise<void>;
  }

  interface Props {
    store: LandingDemoStore;
    stacked?: boolean;
    onSaveCustomClub?: (clubName: string) => void;
  }

  let {
    store,
    stacked = false,
    onSaveCustomClub,
  }: Props = $props();

  let phoneEl = $state<HTMLElement | null>(null);
  let screenEl = $state<HTMLDivElement | null>(null);
  let listEl = $state<HTMLDivElement | null>(null);
  let quickAddRef = $state<QuickAddHandle | null>(null);

  let balancesSheetOpen = $state(false);
  let inspectedExpenseId = $state<string | null>(null);
  let swapping = $state(false);

  // Drag-to-dismiss state for Balances & Inspector sheets
  let sheetDragY = $state(0);
  let sheetDragging = $state(false);

  // Guided fingertip choreography state
  const STOP = Symbol('demo-stop');
  let abortToken = 0;
  const pendingWaits = new Map<ReturnType<typeof setTimeout>, (reason: unknown) => void>();
  let playing = $state(false);
  let tipVisible = $state(false);
  let tipDown = $state(false);
  let tipInstant = $state(false);
  let tipX = $state(268);
  let tipY = $state(580);
  let seenScenarios = new Set<string>();
  let playingScenarioId: string | null = null;
  let lastWindowKeydownAt = 0;
  let swapTimer: ReturnType<typeof setTimeout> | null = null;

  let inspectedExpense = $derived<Expense | null>(
    inspectedExpenseId
      ? (store.expenses.find((e) => e.id === inspectedExpenseId && !e.deleted_at) ?? null)
      : null,
  );

  let scenarioEmoji = $derived.by(() => {
    const fromStore = (store as { scenarioEmoji?: string }).scenarioEmoji;
    if (fromStore) return fromStore;
    if (store.scenarioId === 'tokyo') return '🗼';
    if (store.scenarioId === 'night') return '🍸';
    return '✨';
  });

  let memberNamesSubtitle = $derived(
    store.members.map((m) => m.display_name).join(', '),
  );

  let hasOpenOverlay = $derived(
    balancesSheetOpen || inspectedExpense !== null,
  );

  function setDemoStatus(next: 'playing' | 'interactive'): void {
    playing = next === 'playing';
  }

  function clearFauxClasses(): void {
    if (!screenEl) return;
    screenEl
      .querySelectorAll('.demo-press, .demo-faux-focus')
      .forEach((el) => el.classList.remove('demo-press', 'demo-faux-focus'));
  }

  /** Closes every sheet and drops any half-entered QuickAdd draft so a fresh run starts clean. */
  function resetDemoSurface(): void {
    quickAddRef?.clearDraft();
    balancesSheetOpen = false;
    inspectedExpenseId = null;
    sheetDragY = 0;
    sheetDragging = false;
  }

  /** Invalidates the current run and settles its pending waits now instead of when their timers fire. */
  function abortRun(): void {
    abortToken += 1;
    for (const [id, reject] of pendingWaits) {
      clearTimeout(id);
      reject(STOP);
    }
    pendingWaits.clear();
  }

  export function cancelAutoplay(): void {
    if (!playing && !tipVisible) return;
    abortRun();
    tipVisible = false;
    tipDown = false;
    clearFauxClasses();
    if (playing) {
      if (playingScenarioId) seenScenarios.add(playingScenarioId);
      playingScenarioId = null;
      setDemoStatus('interactive');
    }
  }

  function wait(ms: number, token: number): Promise<void> {
    return new Promise((resolve, reject) => {
      if (token !== abortToken) {
        reject(STOP);
        return;
      }
      const id = setTimeout(() => {
        pendingWaits.delete(id);
        resolve();
      }, ms);
      pendingWaits.set(id, reject);
    });
  }

  function assertAlive(token: number): void {
    if (token !== abortToken) throw STOP;
  }

  /** Viewport px per phone-local px: client rects include the frame's CSS `zoom`, local lengths don't. */
  function frameZoom(): number {
    if (!screenEl || screenEl.offsetWidth === 0) return 1;
    return screenEl.getBoundingClientRect().width / screenEl.offsetWidth || 1;
  }

  function pointInScreen(el: Element): { x: number; y: number } {
    if (!screenEl) return { x: 160, y: 320 };
    const zoom = frameZoom();
    const s = screenEl.getBoundingClientRect();
    const r = el.getBoundingClientRect();
    const width = r.width / zoom;
    const offsetX = width > 200 ? width * 0.56 : width / 2;
    return {
      x: (r.left - s.left) / zoom + offsetX,
      y: (r.top - s.top + r.height / 2) / zoom + 2,
    };
  }

  function tipRestPoint(): { x: number; y: number } {
    if (!screenEl) return { x: 268, y: 580 };
    return {
      x: Math.max(40, screenEl.clientWidth - 52),
      y: Math.max(120, screenEl.clientHeight - 48),
    };
  }

  async function moveTipTo(x: number, y: number, token: number, durationMs = 640): Promise<void> {
    assertAlive(token);
    tipInstant = false;
    tipX = x;
    tipY = y;
    await wait(durationMs, token);
  }

  async function tapTarget(
    el: HTMLElement,
    token: number,
    options: {
      afterMs?: number;
      onTap?: () => void | Promise<void>;
      fauxFocus?: boolean;
      clickEl?: boolean;
    } = {},
  ): Promise<void> {
    assertAlive(token);
    const { afterMs = 360, onTap, fauxFocus = false, clickEl = false } = options;

    // Ensure element is visible inside scrollable sheet/list without scrolling page
    const scrollParent = el.closest<HTMLElement>('.bp-scroll, .phone-list, .qa-sheet-body');
    if (scrollParent) {
      const pr = scrollParent.getBoundingClientRect();
      const er = el.getBoundingClientRect();
      if (er.bottom > pr.bottom - 12 || er.top < pr.top + 12) {
        const delta = (er.top - pr.top) / frameZoom() - scrollParent.clientHeight * 0.4;
        scrollParent.scrollTop = Math.max(0, scrollParent.scrollTop + delta);
        await wait(140, token);
      }
    }

    const pos = pointInScreen(el);
    await moveTipTo(pos.x, pos.y, token, 640);

    tipDown = true;
    el.classList.add('demo-press');
    await wait(145, token);

    clearFauxClasses();
    if (fauxFocus) {
      el.classList.add('demo-faux-focus');
    }

    // Preserve any real page focus outside the phone (e.g. hero CTA input)
    const activeOutsideBefore =
      document.activeElement instanceof HTMLElement &&
      phoneEl &&
      !phoneEl.contains(document.activeElement)
        ? document.activeElement
        : null;

    if (onTap) {
      await onTap();
    } else if (clickEl) {
      el.click();
    }

    await tick();
    // Prevent real modal/sheet autofocus from stealing focus from outside the phone
    if (phoneEl && document.activeElement instanceof HTMLElement && phoneEl.contains(document.activeElement)) {
      if (activeOutsideBefore && activeOutsideBefore.isConnected) {
        activeOutsideBefore.focus({ preventScroll: true });
      } else {
        document.activeElement.blur();
      }
    }

    await wait(165, token);
    tipDown = false;
    el.classList.remove('demo-press');
    if (afterMs > 0) {
      await wait(afterMs, token);
    }
  }

  async function typeDemoValue(
    text: string,
    token: number,
    apply: (partial: string) => void,
    charMs = 48,
  ): Promise<void> {
    let built = '';
    for (const ch of text) {
      assertAlive(token);
      built += ch;
      apply(built);
      await wait(charMs, token);
    }
  }

  async function runChoreography(options: { force?: boolean; initialDelayMs?: number } = {}): Promise<void> {
    const { force = false, initialDelayMs = 880 } = options;
    if (!force && prefersReducedMotion()) {
      setDemoStatus('interactive');
      return;
    }

    const demoAction = store.demoAction;
    if (!demoAction || !screenEl) {
      setDemoStatus('interactive');
      return;
    }

    abortRun();
    const token = abortToken;
    playingScenarioId = store.scenarioId;
    setDemoStatus('playing');
    resetDemoSurface();
    clearFauxClasses();
    await tick();

    // Place fingertip at rest off bottom-right before revealing
    const rest = tipRestPoint();
    tipVisible = false;
    tipDown = false;
    tipInstant = true;
    tipX = rest.x;
    tipY = rest.y;
    await tick();

    try {
      await wait(initialDelayMs, token);
      tipInstant = false;
      tipVisible = true;
      await wait(320, token);

      // 1. Tap QuickAdd trigger -> open sheet without stealing keyboard focus
      const triggerEl = screenEl.querySelector<HTMLElement>('[data-demo="qa-trigger"]');
      if (!triggerEl || !quickAddRef) throw STOP;
      await tapTarget(triggerEl, token, {
        afterMs: 280,
        onTap: async () => {
          await quickAddRef?.openSheet();
        },
      });

      // 2. Move to Title input & type character-by-character via setDemoValues
      const titleEl = screenEl.querySelector<HTMLElement>('[data-demo="qa-title"]');
      if (!titleEl || !quickAddRef) throw STOP;
      await tapTarget(titleEl, token, { afterMs: 60, fauxFocus: true });
      await typeDemoValue(demoAction.title, token, (val) => {
        quickAddRef?.setDemoValues({ title: val });
      });

      // 3. Move to Amount input & type character-by-character via setDemoValues
      const amountEl = screenEl.querySelector<HTMLElement>('[data-demo="qa-amount"]');
      if (!amountEl || !quickAddRef) throw STOP;
      await tapTarget(amountEl, token, { afterMs: 60, fauxFocus: true });
      await typeDemoValue(
        demoAction.amount,
        token,
        (val) => {
          quickAddRef?.setDemoValues({
            amount: val,
            currency: demoAction.currency,
          });
        },
        56,
      );

      // Optional payer swap (e.g. Night Out Downtown -> Devon)
      if (demoAction.paidByMemberId && demoAction.paidByMemberId !== store.currentMemberId) {
        const payerWrap = screenEl.querySelector<HTMLElement>('[data-demo="qa-payer"]');
        const payerBtn = payerWrap?.querySelector<HTMLElement>('button') ?? payerWrap;
        if (payerBtn) {
          await tapTarget(payerBtn, token, {
            afterMs: 220,
            onTap: () => {
              quickAddRef?.setDemoValues({ paidByMemberId: demoAction.paidByMemberId });
            },
          });
        }
      }

      await wait(160, token);

      // 4. Tap Add expense submit
      const submitEl = screenEl.querySelector<HTMLElement>('[data-demo="qa-submit"]');
      if (!submitEl || !quickAddRef) throw STOP;
      await tapTarget(submitEl, token, {
        afterMs: 1100,
        onTap: async () => {
          await quickAddRef?.submitDemo();
          if (listEl) listEl.scrollTop = 0;
        },
      });

      // 5. Open Balances bottom sheet
      const balancesBtn = screenEl.querySelector<HTMLElement>('[data-demo="open-balances"]');
      if (!balancesBtn) throw STOP;
      await tapTarget(balancesBtn, token, {
        afterMs: 800,
        onTap: () => {
          inspectedExpenseId = null;
          balancesSheetOpen = true;
        },
      });

      // 6. Tap "You" row inside real BalancesPanel to expand clean single-line balance
      const youRow = screenEl.querySelector<HTMLElement>(
        `[data-demo="bp-member-${store.currentMemberId}"]`,
      );
      if (!youRow) throw STOP;
      await tapTarget(youRow, token, {
        afterMs: 1400,
        clickEl: true,
      });

      // Glide fingertip away and hand control cleanly to the visitor
      const endRest = tipRestPoint();
      await moveTipTo(endRest.x - 12, endRest.y + 12, token, 480);
      tipVisible = false;
      seenScenarios.add(playingScenarioId ?? store.scenarioId);
      playingScenarioId = null;
      setDemoStatus('interactive');
    } catch (err) {
      if (err !== STOP) throw err;
    } finally {
      // A superseded run must not strip the press/focus classes the newer run just applied.
      if (token === abortToken) clearFauxClasses();
    }
  }

  export function replayDemo(): void {
    cancelAutoplay();
    resetDemoSurface();
    if (store.scenarioId === 'custom') {
      store.switchScenario(store.mapScene, { reset: true });
    } else {
      store.resetScenario(store.scenarioId);
    }
    if (swapTimer !== null) clearTimeout(swapTimer);
    swapping = true;
    swapTimer = setTimeout(() => {
      swapping = false;
      swapTimer = null;
      void runChoreography({ force: true, initialDelayMs: 480 });
    }, 180);
  }

  export function onScenarioChanged(autoPlay: boolean): void {
    cancelAutoplay();
    resetDemoSurface();
    if (swapTimer !== null) clearTimeout(swapTimer);
    swapping = true;
    swapTimer = setTimeout(() => {
      swapping = false;
      swapTimer = null;
      if (listEl) listEl.scrollTop = 0;
      const shouldPlay =
        autoPlay &&
        store.demoAction !== null &&
        !seenScenarios.has(store.scenarioId) &&
        !prefersReducedMotion();
      if (shouldPlay) {
        void runChoreography({ force: false, initialDelayMs: 480 });
      } else {
        setDemoStatus('interactive');
      }
    }, 220);
  }

  // Real component mutation handlers wired directly to the isolated demo store
  function handleCreateExpense(payload: CreateExpensePayload): boolean {
    try {
      store.addExpense(payload);
      return true;
    } catch (err) {
      store.showToast(err instanceof Error ? err.message : 'Could not add expense', {
        kind: 'error',
      });
      return false;
    }
  }

  function handleInlineUpdateExpense(id: string, patch: UpdateExpensePayload): boolean {
    try {
      store.updateExpense(id, patch);
      return true;
    } catch (err) {
      store.showToast(err instanceof Error ? err.message : 'Could not update expense', {
        kind: 'error',
      });
      return false;
    }
  }

  function handleUpdateExpense(id: string, patch: UpdateExpensePayload): boolean {
    return handleInlineUpdateExpense(id, patch);
  }

  function handleDeleteExpense(expense: Expense): void {
    try {
      store.deleteExpense(expense.id);
      if (inspectedExpenseId === expense.id) {
        inspectedExpenseId = null;
      }
    } catch (err) {
      store.showToast(err instanceof Error ? err.message : 'Could not delete expense', {
        kind: 'error',
      });
    }
  }

  function handleInspectExpense(expense: Expense): void {
    balancesSheetOpen = false;
    inspectedExpenseId = expense.id;
  }

  // Drag-down-to-dismiss handle for Balances & Inspector sheets
  function handleSheetDragStart(e: PointerEvent, closeFn: () => void): void {
    if (e.button !== 0) return;
    cancelAutoplay(); // a handle drag never scrolls the page (touch-action: none) and may not end in a click
    const startY = e.clientY;
    const zoom = frameZoom();
    sheetDragging = true;
    sheetDragY = 0;

    const onMove = (ev: PointerEvent) => {
      sheetDragY = Math.max(0, (ev.clientY - startY) / zoom);
    };
    const onUp = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onUp);
      const shouldClose = sheetDragY > 76;
      sheetDragging = false;
      sheetDragY = 0;
      if (shouldClose) closeFn();
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onUp);
  }

  function handlePhoneKeydown(e: KeyboardEvent): void {
    if (e.key !== 'Escape') return;
    if (
      e.defaultPrevented ||
      document.querySelector('.ps-menu, .sp-popover')
    ) {
      return;
    }
    if (inspectedExpenseId !== null) {
      e.preventDefault();
      inspectedExpenseId = null;
      return;
    }
    if (balancesSheetOpen) {
      e.preventDefault();
      balancesSheetOpen = false;
    }
  }

  onMount(() => {
    const trackWindowKeydown = (e: KeyboardEvent) => {
      if (e.isTrusted && e.key === 'Tab') {
        lastWindowKeydownAt = Date.now();
      }
    };
    window.addEventListener('keydown', trackWindowKeydown, { capture: true, passive: true });

    const el = phoneEl;
    const onTrustedTakeover = (e: Event) => {
      if (!e.isTrusted || !playing) return;
      // A finger landing on the phone may just be scrolling the page past it. Touch takes over on
      // `click` instead, which browsers fire for taps but never for scroll gestures.
      if (e.type === 'pointerdown' && (e as PointerEvent).pointerType === 'touch') return;
      if (e.type === 'focusin') {
        // Only treat focusin as user takeover if it followed a real keyboard event (e.g. Tab into phone)
        // so programmatic modal autofocus during autoplay never cancels the demo.
        if (Date.now() - lastWindowKeydownAt > 140) return;
      }
      cancelAutoplay();
    };

    const takeoverEvents: Array<keyof HTMLElementEventMap> = [
      'pointerdown',
      'keydown',
      'wheel',
      'click',
      'focusin',
    ];
    if (el) {
      for (const evt of takeoverEvents) {
        el.addEventListener(evt, onTrustedTakeover, { capture: true, passive: true });
      }
    }

    const startInitial = () => {
      if (!prefersReducedMotion()) {
        void runChoreography({ force: false, initialDelayMs: 900 });
      } else {
        setDemoStatus('interactive');
      }
    };

    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        startInitial();
      }
    };

    if (document.visibilityState === 'visible') {
      startInitial();
    } else {
      document.addEventListener('visibilitychange', onVisibility, { once: true });
    }

    return () => {
      window.removeEventListener('keydown', trackWindowKeydown, true);
      document.removeEventListener('visibilitychange', onVisibility);
      if (el) {
        for (const evt of takeoverEvents) {
          el.removeEventListener(evt, onTrustedTakeover, true);
        }
      }
    };
  });

  onDestroy(() => {
    abortRun();
    if (swapTimer !== null) clearTimeout(swapTimer);
  });
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section
  bind:this={phoneEl}
  class="phone-frame {stacked ? 'is-stacked' : ''} {playing ? 'is-playing' : ''}"
  aria-label="Interactive Receipt Club demo"
  onkeydown={handlePhoneKeydown}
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

    <!-- Real Receipt Club App Surface (position: static so QuickAddBar containedSheet pins to .phone-screen) -->
    <div class="phone-app {swapping ? 'is-swapping' : ''}">
      <header class="phone-gh">
        <div class="phone-gh-title">
          <strong class="phone-gh-heading">
            <span class="phone-gh-emoji" aria-hidden="true">{scenarioEmoji}</span>
            <span class="phone-gh-name">{store.group.name}</span>
          </strong>
          <span>{memberNamesSubtitle}</span>
        </div>
      </header>

      {#if store.scenarioId === 'custom'}
        <div class="phone-custom-bar">
          <span class="phone-custom-note">Club ready</span>
          <button
            type="button"
            class="phone-custom-cta"
            onclick={() => onSaveCustomClub?.(store.group.name)}
          >
            <span>Save &amp; invite friends</span>
            <Icon name="arrow-right" size={12} strokeWidth={2.1} />
          </button>
        </div>
      {/if}

      <QuickAddBar
        bind:this={quickAddRef}
        group={store.group}
        members={store.members}
        currentMemberId={store.currentMemberId}
        balances={store.balances}
        forceMobile={true}
        containedSheet={true}
        hideTrigger={true}
        hideBackfill={true}
        defaultDate={store.defaultExpenseDate}
        initialCurrency={store.quickAddInitialCurrency}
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
          hideRowSettle={true}
          hideBackfillDot={true}
          hotkeysActive={false}
          inspectedExpenseId={inspectedExpenseId}
          highlightExpenseId={store.lastAddedExpenseId}
          emptyHint={store.scenarioId === 'custom'
            ? 'Create a free account to add your first expense and invite friends.'
            : 'Tap + Add expense below — balances update automatically.'}
          onRowClick={handleInspectExpense}
          onToggleSelect={() => {}}
          onToggleSelectAll={() => {}}
          onInlineUpdate={handleInlineUpdateExpense}
          onQuickSettleSplit={() => {}}
        />
      </div>

      <!-- Bottom Action Dock -->
      <div class="phone-dock">
        <button
          type="button"
          class="phone-dock-add"
          data-demo="qa-trigger"
          onclick={() => {
            if (store.scenarioId === 'custom') {
              onSaveCustomClub?.(store.group.name);
              return;
            }
            void quickAddRef?.openSheet();
          }}
        >
          <Icon name="plus" size={15} strokeWidth={2.2} />
          <span>Add expense</span>
        </button>
        <button
          type="button"
          class="phone-dock-bal"
          aria-label="Balances"
          title="Balances"
          data-demo="open-balances"
          onclick={() => {
            inspectedExpenseId = null;
            balancesSheetOpen = true;
          }}
        >
          <Icon name="arrow-left-right" size={17} strokeWidth={1.85} />
        </button>
      </div>
    </div>

    <!-- Real BalancesPanel Bottom Sheet -->
    {#if balancesSheetOpen}
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        class="phone-sheet-backdrop"
        onclick={(e) => {
          if (e.target === e.currentTarget) balancesSheetOpen = false;
        }}
      >
        <div
          class="phone-sheet {sheetDragging ? 'dragging' : ''}"
          style={sheetDragY > 0 ? `transform: translateY(${sheetDragY}px)` : undefined}
          role="dialog"
          aria-modal="true"
          aria-label="Balances"
        >
          <div
            class="phone-sheet-handle"
            aria-hidden="true"
            onpointerdown={(e) => handleSheetDragStart(e, () => (balancesSheetOpen = false))}
          >
            <span></span>
          </div>
          <div class="phone-sheet-content">
            <BalancesPanel
              group={store.group}
              members={store.members}
              currentMemberId={store.currentMemberId}
              currentUserId={store.currentUserId}
              balances={store.balances}
              settlements={store.settlements}
              forceMobile={true}
              hideModeToggle={true}
              compact={true}
              inertSettle={true}
              hideSubAmounts={true}
              onClose={() => (balancesSheetOpen = false)}
              onOpenSettleTransfer={() => {}}
              onVoidSettlement={() => {}}
            />
          </div>
        </div>
      </div>
    {/if}

    <!-- Real ExpenseInspector Bottom Sheet -->
    {#if inspectedExpense}
      <!-- svelte-ignore a11y_click_events_have_key_events -->
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <div
        class="phone-sheet-backdrop"
        onclick={(e) => {
          if (e.target === e.currentTarget) inspectedExpenseId = null;
        }}
      >
        <div
          class="phone-sheet {sheetDragging ? 'dragging' : ''}"
          style={sheetDragY > 0 ? `transform: translateY(${sheetDragY}px)` : undefined}
          role="dialog"
          aria-modal="true"
          aria-label="Expense details"
        >
          <div
            class="phone-sheet-handle"
            aria-hidden="true"
            onpointerdown={(e) => handleSheetDragStart(e, () => (inspectedExpenseId = null))}
          >
            <span></span>
          </div>
          <div class="phone-sheet-content">
            <ExpenseInspector
              expense={inspectedExpense}
              group={store.group}
              members={store.members}
              currentMemberId={store.currentMemberId}
              settlements={store.settlements}
              forceMobile={true}
              hideBackfill={true}
              hideBackfillNotice={true}
              inertSettle={true}
              hideHistory={true}
              backLabel="Expenses"
              onClose={() => (inspectedExpenseId = null)}
              onUpdateExpense={handleUpdateExpense}
              onDeleteExpense={handleDeleteExpense}
              onSettleSplit={() => {}}
              onVoidSettlement={() => {}}
            />
          </div>
        </div>
      </div>
    {/if}

    <!-- Phone-local Toast (never leaks into global toast.svelte.ts) -->
    {#if store.toast}
      <div
        class="phone-toast {hasOpenOverlay ? 'above-sheet' : ''} kind-{store.toast.kind}"
        role="status"
        aria-live="polite"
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
          <button
            type="button"
            class="phone-toast-undo"
            onclick={() => store.undo()}
          >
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
    class="phone-tip {tipVisible ? 'is-on' : ''} {tipDown ? 'is-down' : ''} {tipInstant ? 'is-instant' : ''}"
    style="transform: translate({tipX}px, {tipY}px);"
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

  .phone-frame.is-stacked {
    width: 340px;
    height: 700px;
    zoom: var(--phone-zoom, 1);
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
    padding-bottom: 14px;
    background: var(--bg-canvas);
    transition: opacity 240ms ease;
  }

  .phone-app.is-swapping {
    opacity: 0;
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

  .phone-dock {
    flex-shrink: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 12px 6px;
    border-top: 1px solid var(--border-hairline);
    background: rgba(255, 255, 255, 0.96);
  }

  .phone-dock-add {
    flex: 1;
    min-width: 0;
    height: 42px;
    padding: 0 14px;
    border-radius: 10px;
    background: #111827;
    color: #ffffff;
    font-size: 13.5px;
    font-weight: 500;
    letter-spacing: -0.01em;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    box-shadow: 0 1px 2px rgba(17, 24, 39, 0.16);
    transition:
      background 120ms ease,
      transform 120ms ease;
  }

  .phone-dock-add:hover {
    background: #1f2937;
  }

  .phone-dock-add:active {
    transform: scale(0.98);
  }

  .phone-dock-bal {
    width: 42px;
    height: 42px;
    flex-shrink: 0;
    border-radius: 10px;
    border: 1px solid var(--border-hairline);
    background: #f7f8fa;
    color: var(--ink-primary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition:
      background 120ms ease,
      border-color 120ms ease,
      transform 120ms ease;
  }

  .phone-dock-bal:hover {
    background: #eef0f3;
    border-color: var(--border-strong);
  }

  .phone-dock-bal:active {
    transform: scale(0.96);
  }

  .phone-custom-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 14px;
    background: var(--bg-sidebar);
    border-bottom: 1px solid var(--border-hairline);
    flex-shrink: 0;
  }

  .phone-custom-note {
    font-size: 11px;
    color: var(--ink-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .phone-custom-cta {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 9px;
    border-radius: 999px;
    background: var(--ink-primary);
    color: var(--ink-inverse);
    font-size: 11px;
    font-weight: 600;
    white-space: nowrap;
    flex-shrink: 0;
    transition: background 120ms ease, transform 120ms ease;
  }

  .phone-custom-cta:hover {
    background: var(--action-primary-hover);
  }

  .phone-custom-cta:active {
    transform: scale(0.97);
  }

  .phone-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding-bottom: 10px;
    scrollbar-width: none;
    overscroll-behavior: contain;
  }

  /*
   * Stacked, the phone fills most of the screen, so its scrollers must not trap a swipe meant for the page.
   * While the demo plays, swipes always scroll the page (scripted scrolling still works on overflow: hidden).
   * Afterwards the visitor can scroll inside, and the page takes over at either end.
   */
  .phone-frame.is-stacked .phone-list {
    overscroll-behavior: auto;
  }

  .phone-frame.is-stacked.is-playing .phone-list,
  .phone-frame.is-stacked.is-playing :global(.bp-scroll),
  .phone-frame.is-stacked.is-playing :global(.qa-sheet-body) {
    overflow: hidden;
  }

  .phone-list::-webkit-scrollbar {
    display: none;
  }

  /* Tight mobile refinements for real components inside the 320px phone screen */
  .phone-screen :global(.qa-mobile-trigger-wrap.qa-force-mobile) {
    padding: 9px 14px;
  }

  .phone-screen :global(.qa-sheet-backdrop.qa-sheet-contained) {
    z-index: 80;
    border-radius: 0;
  }

  .phone-screen :global(.qa-sheet-backdrop.qa-sheet-contained .qa-sheet) {
    max-height: 86%;
    border-top-left-radius: 16px;
    border-top-right-radius: 16px;
  }

  .phone-screen :global(.qa-sheet-backdrop.qa-sheet-contained .qa-sheet-footer) {
    padding-bottom: 22px;
  }

  .phone-screen :global(.et-wrap.et-force-mobile) {
    overflow: visible;
  }

  .phone-screen :global(.et-m-list) {
    padding-bottom: 8px;
  }

  /* Contained bottom sheets for BalancesPanel & ExpenseInspector */
  .phone-sheet-backdrop {
    position: absolute;
    inset: 0;
    z-index: 72;
    background: rgba(17, 24, 39, 0.34);
    display: flex;
    align-items: flex-end;
    justify-content: center;
    animation: phoneScrimIn 180ms ease-out;
  }

  .phone-sheet {
    width: 100%;
    height: 85%;
    max-height: 86%;
    background: var(--bg-canvas);
    border-top-left-radius: 16px;
    border-top-right-radius: 16px;
    box-shadow: 0 -14px 40px -10px rgba(15, 23, 42, 0.22);
    display: flex;
    flex-direction: column;
    overflow: hidden;
    animation: phoneSheetUp 280ms var(--ease-out);
    transition: transform 220ms var(--ease-out);
  }

  .phone-sheet.dragging {
    transition: none;
  }

  .phone-sheet-handle {
    display: flex;
    justify-content: center;
    padding: 8px 0 4px;
    flex-shrink: 0;
    cursor: grab;
    touch-action: none;
  }

  .phone-sheet-handle span {
    width: 34px;
    height: 4px;
    border-radius: 999px;
    background: var(--border-strong);
  }

  .phone-sheet-content {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    padding-bottom: 16px;
  }

  /* Phone-local toast */
  .phone-toast {
    position: absolute;
    z-index: 96;
    top: 98px;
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

  .phone-screen :global(.demo-faux-focus) {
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
      transform 620ms cubic-bezier(0.45, 0.05, 0.2, 1),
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

  @keyframes phoneScrimIn {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @keyframes phoneSheetUp {
    from {
      transform: translateY(24px);
      opacity: 0.7;
    }
    to {
      transform: translateY(0);
      opacity: 1;
    }
  }

  @keyframes phoneToastIn {
    from {
      transform: translateY(-10px) scale(0.98);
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
    .phone-sheet,
    .phone-sheet-backdrop,
    .phone-toast,
    .phone-tip,
    .phone-tip i {
      transition-duration: 0.01ms !important;
      animation-duration: 0.01ms !important;
    }
  }
</style>
