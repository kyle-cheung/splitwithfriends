<!--
  The shared bill at /e/{token}: the bill on a receipt slip, and beside or below it what you can do about it.
  Signed out: sign in (claiming joins the group). Signed in without a seat: pick your name. Then claim, save, and go
  to the group or pay. Members who open the link go straight to the group; someone who joins here stays to claim.
-->
<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import AuthView from './AuthView.svelte';
  import ExpenseItems from './ExpenseItems.svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import LinkPage from './link/LinkPage.svelte';
  import ReceiptSlip from './link/ReceiptSlip.svelte';
  import PaymentWarningModal from './PaymentWarningModal.svelte';
  import SharedBillShare from './SharedBillShare.svelte';
  import { APIError, api } from '../api/client';
  import { formatMinor } from '../currency';
  import { buildMemberBadgeMap, getFallbackBadge, type MemberBadge } from '../memberBadges';
  import { useOverlay } from '../overlays/stack.svelte';
  import { extractErrorMessage } from '../stores/app.svelte';
  import type { BatchClaimInput, GroupMember, Settlement, SharedExpenseResponse, User } from '../types';

  interface Props {
    token: string;
    currentUser: User | null;
    onEnterGroupExpense: (groupId: string, expenseId: string) => void;
    /** They joined the group but stay on the receipt. */
    onJoined: (groupId: string) => void;
    onGoHome: () => void;
  }

  let { token, currentUser, onEnterGroupExpense, onJoined, onGoHome }: Props = $props();

  type Step = 'signin' | 'checking' | 'seat' | 'claim';

  const MONTHS_SHORT = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  const FOCUS_REFRESH_THROTTLE_MS = 3000;

  function formatExpenseDate(isoDate: string): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})/.exec((isoDate || '').trim());
    if (!m) return isoDate || '';
    const year = Number(m[1]);
    const month = Number(m[2]);
    const day = Number(m[3]);
    if (month < 1 || month > 12 || day < 1 || day > 31) return isoDate;
    const base = `${MONTHS_SHORT[month - 1]} ${day}`;
    return year !== new Date().getFullYear() ? `${base}, ${year}` : base;
  }

  function firstName(name: string): string {
    return name.trim().split(/\s+/)[0] || 'Someone';
  }

  function scrollBehavior(): ScrollBehavior {
    return window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth';
  }

  // Page state
  let shared = $state<SharedExpenseResponse | null>(null);
  let loading = $state(true);
  let notFound = $state(false);
  let loadError = $state('');
  let reqSeq = 0;
  let loadedToken = '';
  let lastRefreshAt = 0;
  let mutationSeq = 0;
  // The last claim change the server has answered. A preview read before that is already out of date.
  let answeredSeq = 0;
  // Set from a claim change until a fresh preview says what the viewer still has to pay.
  let payStale = $state(false);
  /**
   * The link and person whose first load has happened. Only that first load sends a member into the group: someone
   * who joins here, or is mid-claim when the tab regains focus, stays on the receipt.
   */
  let arrivedFor = '';
  let paymentWarning = $state<{ payments: Settlement[]; resolve: (proceed: boolean) => void } | null>(null);

  let expenseItemsRef = $state<ReturnType<typeof ExpenseItems> | null>(null);
  let slipRef = $state<ReturnType<typeof ReceiptSlip> | null>(null);
  let authRef = $state<ReturnType<typeof AuthView> | null>(null);
  let shareRef = $state<ReturnType<typeof SharedBillShare> | null>(null);
  let authBlockEl = $state<HTMLDivElement | null>(null);
  let seatSectionEl = $state<HTMLElement | null>(null);
  let seatHeadingEl = $state<HTMLHeadingElement | null>(null);
  let shareHeight = $state(0);
  let announcement = $state('');

  const claimCount = $derived(expenseItemsRef?.claimCount() ?? 0);
  const hasClaimChanges = $derived(claimCount > 0);
  const saving = $derived(expenseItemsRef?.editState() === 'saving');
  /** Below 900px the actions stack under the slip and the share area is pinned to the bottom. */
  const stacked = new MediaQuery('max-width: 899px');

  useOverlay(() => ({
    open: hasClaimChanges,
    back: 'always',
    dirty: true,
    busy: saving,
    onClose: () => expenseItemsRef?.discardClaims(),
    onBack: () => {
      expenseItemsRef?.discardClaims();
      onGoHome();
    },
  }));

  // Seat picker and the way into the group
  let joiningSeat = $state(false);
  let joinError = $state('');
  let goingToGroup = $state(false);
  let groupError = $state('');

  async function loadShared(activeToken: string, silent = false): Promise<void> {
    const seq = ++reqSeq;
    const startMutationSeq = mutationSeq;
    const claimsAnswered = answeredSeq === mutationSeq;
    if (!silent || activeToken !== loadedToken) {
      loading = true;
    }
    notFound = false;
    loadError = '';

    try {
      const arrival = `${activeToken}\n${currentUser?.id ?? ''}`;
      const res = await api.shared.get(activeToken);
      if (seq !== reqSeq || startMutationSeq !== mutationSeq) return;
      loadedToken = activeToken;
      lastRefreshAt = Date.now();
      const firstLoad = arrivedFor !== arrival;
      arrivedFor = arrival;

      // Members who open the link (or sign in on it) go straight to the group.
      if (res.is_group_member && firstLoad) {
        onEnterGroupExpense(res.group_id, res.expense.id);
        return;
      }

      shared = res;
      if (claimsAnswered) payStale = false;
    } catch (err) {
      if (seq !== reqSeq || startMutationSeq !== mutationSeq) return;
      if (err instanceof APIError && (err.status === 404 || err.status === 410)) {
        shared = null;
        notFound = true;
      } else {
        loadError = extractErrorMessage(err, 'Could not load this shared expense.');
      }
    } finally {
      if (seq === reqSeq) {
        loading = false;
      }
    }
  }

  $effect(() => {
    const activeToken = token;
    const activeUserId = currentUser?.id ?? '';
    void activeUserId;
    if (!activeToken) {
      notFound = true;
      loading = false;
      return;
    }
    if (activeToken !== loadedToken) {
      mutationSeq += 1;
      answeredSeq = mutationSeq;
      untrack(() => answerPaymentWarning(false));
    }
    const isSilent = untrack(() => Boolean(shared && loadedToken === activeToken));
    void untrack(() => loadShared(activeToken, isSilent));
  });

  // Throttled (min 3s) refresh when viewer returns to this tab/window
  $effect(() => {
    const activeToken = token;
    if (!activeToken) return;

    const handleReturnRefresh = () => {
      if (document.visibilityState === 'hidden') return;
      if (loading || joiningSeat || goingToGroup) return;
      if (Date.now() - lastRefreshAt < FOCUS_REFRESH_THROTTLE_MS) return;
      lastRefreshAt = Date.now();
      void loadShared(activeToken, true);
    };

    window.addEventListener('focus', handleReturnRefresh);
    document.addEventListener('visibilitychange', handleReturnRefresh);
    return () => {
      window.removeEventListener('focus', handleReturnRefresh);
      document.removeEventListener('visibilitychange', handleReturnRefresh);
    };
  });

  // Derived view models
  let badgeMap = $derived(buildMemberBadgeMap(shared?.members ?? []));

  function getSeatBadge(member: GroupMember): MemberBadge {
    return badgeMap.get(member.id) ?? getFallbackBadge(member.display_name);
  }

  let payer = $derived(shared?.members.find((m) => m.id === shared?.expense.paid_by_member_id) ?? null);

  let unclaimedSeats = $derived.by<GroupMember[]>(() => {
    if (!shared) return [];
    if (Array.isArray(shared.claimable_member_ids)) {
      const allowed = new Set(shared.claimable_member_ids);
      return shared.members.filter((m) => allowed.has(m.id));
    }
    return shared.members.filter((m) => !m.user_id);
  });

  let canViewReceipt = $derived(Boolean(shared?.has_receipt && shared?.receipt_id && shared.can_access_receipt));
  let viewerMemberId = $derived(shared?.viewer_member_id ?? null);
  let paidCurrency = $derived(shared?.expense.paid_currency || shared?.expense.settle_currency || 'USD');
  let settleCurrency = $derived(shared?.expense.settle_currency || paidCurrency);
  let isForeignFx = $derived(paidCurrency.trim().toUpperCase() !== settleCurrency.trim().toUpperCase());

  let billMeta = $derived(
    shared
      ? [
          `${payer ? firstName(payer.display_name) : 'Someone'} paid`,
          formatExpenseDate(shared.expense.expense_date),
          shared.group_name,
        ]
          .filter(Boolean)
          .join(' · ')
      : '',
  );

  /** What the actions show. `checking` is the moment after signing in, before the bill is re-read for them. */
  let step = $derived.by<Step>(() => {
    if (!currentUser) return 'signin';
    if (!shared?.authenticated) return 'checking';
    return viewerMemberId ? 'claim' : 'seat';
  });

  let draftTotalMinor = $derived.by<number | null>(() => {
    if (!hasClaimChanges || !viewerMemberId || !expenseItemsRef) return null;
    const preview = expenseItemsRef.previewSummary();
    return preview.members.find((m) => m.member_id === viewerMemberId)?.total_minor ?? 0;
  });

  // On phones, while sign-in is off screen, a pinned button takes people there.
  let authInView = $state(true);
  let showPinnedSignIn = $derived(step === 'signin' && stacked.current && !authInView);

  $effect(() => {
    const el = authBlockEl;
    if (!el) {
      authInView = true;
      return;
    }
    const observer = new IntersectionObserver(
      ([entry]) => {
        // Only while it's below the fold: someone who scrolled past it doesn't need a way back down.
        authInView = entry.isIntersecting || entry.boundingClientRect.top <= 0;
      },
      { rootMargin: '0px 0px -40px 0px' },
    );
    observer.observe(el);
    return () => observer.disconnect();
  });

  // A step change moves focus to what changed. Arriving on a step (after a reload or Google) leaves focus alone.
  let lastStep: Step | null = null;
  $effect(() => {
    const next = shared ? step : null;
    const previous = lastStep;
    lastStep = next;
    if (!previous || !next || previous === next || next === 'checking') return;
    void untrack(() => focusStep(next));
  });

  async function focusStep(next: Step): Promise<void> {
    await tick();
    if (next === 'seat') {
      seatHeadingEl?.focus({ preventScroll: true });
      seatSectionEl?.scrollIntoView({ behavior: scrollBehavior(), block: 'center' });
    } else if (next === 'claim') {
      window.scrollTo({ top: 0, behavior: 'auto' });
      slipRef?.focusTitle();
      announcement = 'Tap the items you had, then save.';
    }
  }

  // Handlers
  /** Tapping an item before there's a seat: go to sign-in, or to picking a name. */
  async function handleNeedIdentity(): Promise<void> {
    await tick();
    if (step === 'signin') {
      authRef?.focus({ preventScroll: true });
      authBlockEl?.scrollIntoView({ behavior: scrollBehavior(), block: 'center' });
    } else if (step === 'seat') {
      seatSectionEl?.querySelector<HTMLButtonElement>('button:not([disabled])')?.focus({ preventScroll: true });
      seatSectionEl?.scrollIntoView({ behavior: scrollBehavior(), block: 'center' });
    }
  }

  async function handleJoinSeat(seatId?: string): Promise<void> {
    if (!currentUser || joiningSeat) return;
    const activeToken = token;
    joiningSeat = true;
    joinError = '';
    try {
      const res = await api.shared.join(activeToken, seatId ? { member_id: seatId } : { display_name: currentUser.name });
      if (token !== activeToken) return;
      // A preview requested before joining still says there's no seat: drop it.
      reqSeq += 1;
      lastRefreshAt = Date.now();
      shared = res;
      onJoined(res.group_id);
    } catch (err) {
      joinError = seatErrorMessage(err);
    } finally {
      joiningSeat = false;
    }
  }

  function seatErrorMessage(err: unknown): string {
    if (err instanceof APIError && err.code === 'SEAT_ALREADY_CLAIMED') {
      return 'Someone else just took that name. Pick another, or join as someone new.';
    }
    if (err instanceof APIError && err.code === 'SEAT_MERGE_CONFLICT') {
      return 'You and that name both have part of the same bill or payment, so they can’t be joined. Ask whoever sent the link to help.';
    }
    return extractErrorMessage(err, 'Could not claim your seat.');
  }

  /** Opens the group with this bill. A guest from before claiming joined groups joins it first. */
  async function handleGoToGroup(): Promise<void> {
    if (!shared || goingToGroup) return;
    if (shared.is_group_member) {
      onEnterGroupExpense(shared.group_id, shared.expense.id);
      return;
    }
    const activeToken = token;
    goingToGroup = true;
    groupError = '';
    try {
      const res = await api.shared.join(activeToken, {});
      if (token !== activeToken) return;
      if (res.is_group_member) {
        onEnterGroupExpense(res.group_id, res.expense.id);
        return;
      }
      shared = res;
      groupError = `Couldn't open ${res.group_name}. Try again in a moment.`;
    } catch (err) {
      groupError = extractErrorMessage(err, `Couldn't open ${shared?.group_name ?? 'the group'}.`);
    } finally {
      goingToGroup = false;
    }
  }

  async function handleSave(): Promise<void> {
    if (!expenseItemsRef) return;
    await expenseItemsRef.saveClaims();
    if (expenseItemsRef.claimCount() > 0) return;
    announcement = 'Saved';
    await tick();
    shareRef?.focusPrimary();
  }

  async function handleDiscard(): Promise<void> {
    expenseItemsRef?.discardClaims();
    await tick();
    shareRef?.focusPrimary();
  }

  // Changing a claim moves the shares of the viewer and of everyone else on that item. If any of
  // them already paid, the payment stays while the share moves, so ask first.
  function confirmClaimImpact(changed: BatchClaimInput[]): Promise<boolean> {
    if (!shared) return Promise.resolve(false);
    const { expense, items } = shared;
    const changedIds = new Set(changed.map((op) => op.item_id));
    const affected = new Set([
      viewerMemberId,
      ...items.filter((it) => changedIds.has(it.id)).flatMap((it) => (it.claims ?? []).map((c) => c.member_id)),
    ]);
    // This page only knows how much each member paid the payer, not the separate payments.
    const payments = expense.splits
      .filter((sp) => sp.paid_minor > 0 && affected.has(sp.member_id))
      .map(
        (sp) =>
          ({
            id: sp.member_id,
            from_member_id: sp.member_id,
            to_member_id: expense.paid_by_member_id,
            currency: settleCurrency,
            amount_minor: sp.paid_minor,
          }) as Settlement,
      );
    if (payments.length === 0) return Promise.resolve(true);
    answerPaymentWarning(false);
    return new Promise((resolve) => {
      paymentWarning = { payments, resolve };
    });
  }

  function answerPaymentWarning(proceed: boolean): void {
    const pending = paymentWarning;
    paymentWarning = null;
    pending?.resolve(proceed);
  }

  async function handleBatchSaveClaims(items: BatchClaimInput[]): Promise<boolean> {
    if (!shared) return false;
    const targetExpenseId = shared.expense.id;
    const activeToken = token;
    if (!(await confirmClaimImpact(items)) || token !== activeToken) return false;

    const seq = ++mutationSeq;
    const isLatest = () => seq === mutationSeq && token === activeToken;
    payStale = true;
    loadError = '';
    try {
      const updated = await api.itemized.batchClaims(targetExpenseId, items);
      if (isLatest() && shared?.expense.id === targetExpenseId) {
        shared = { ...shared, ...updated };
      }
      return true;
    } finally {
      // Claim responses don't say what the viewer still has to pay, so re-read it.
      if (isLatest()) {
        answeredSeq = seq;
        void loadShared(activeToken, true);
      }
    }
  }
</script>

{#if shared}
  <LinkPage
    layout="split"
    {onGoHome}
    bottomClearance={step === 'claim' && stacked.current && shareHeight ? `${shareHeight}px` : undefined}
  >
    {#snippet slip()}
      <ReceiptSlip bind:this={slipRef} title={shared!.expense.title} headerExtra={billHeader}>
        <ExpenseItems
          bind:this={expenseItemsRef}
          detail={shared!}
          currentMemberId={viewerMemberId}
          canAssignOthers={false}
          canSelfClaim={Boolean(viewerMemberId)}
          variant="sheet"
          hideHeader={true}
          paper
          onBatchSaveClaims={handleBatchSaveClaims}
          onNeedIdentity={handleNeedIdentity}
        />
      </ReceiptSlip>
    {/snippet}

    {#snippet actions()}
      {#if step === 'signin'}
        <div class="auth-block" bind:this={authBlockEl}>
          <AuthView
            bind:this={authRef}
            embedded
            heading="Sign in to claim your items"
            registerHeading="Create an account to claim your items"
            subtitle={`You’ll join ${shared!.group_name} and can see its other expenses.`}
            nextPath={`/e/${encodeURIComponent(token)}`}
          />
        </div>
      {:else if step === 'checking'}
        {#if loadError}
          <p class="link-error" role="alert">{loadError}</p>
          <div class="link-buttons">
            <GlassButton onclick={() => loadShared(token, true)}>Try again</GlassButton>
          </div>
        {:else}
          <p class="link-status" role="status">Signing you in…</p>
        {/if}
      {:else if step === 'seat'}
        <section class="seat-step" bind:this={seatSectionEl} aria-labelledby="seat-heading">
          <h2 id="seat-heading" class="link-heading" tabindex="-1" bind:this={seatHeadingEl}>Who are you?</h2>
          <p class="link-lead">Pick your name to join {shared!.group_name}, or join as someone new.</p>
          <ul class="seat-list">
            {#each unclaimedSeats as seat (seat.id)}
              <li>
                <button type="button" class="seat" disabled={joiningSeat} onclick={() => handleJoinSeat(seat.id)}>
                  <span class="seat-av" style={getSeatBadge(seat).style} aria-hidden="true">
                    {getSeatBadge(seat).initials}
                  </span>
                  <span class="seat-name">{seat.display_name}</span>
                  <Icon name="chevron-right" size={16} />
                </button>
              </li>
            {/each}
            <li>
              <button type="button" class="seat" disabled={joiningSeat} onclick={() => handleJoinSeat()}>
                <span class="seat-plus" aria-hidden="true"><Icon name="plus" size={14} /></span>
                <span class="seat-name">I’m new, join as {currentUser?.name}</span>
                <Icon name="chevron-right" size={16} />
              </button>
            </li>
          </ul>
          {#if joinError}
            <p class="link-error" role="alert">{joinError}</p>
          {/if}
        </section>
      {:else if viewerMemberId}
        <SharedBillShare
          bind:this={shareRef}
          bind:height={shareHeight}
          shared={shared!}
          {viewerMemberId}
          {draftTotalMinor}
          unsavedCount={claimCount}
          {saving}
          {payStale}
          updateFailed={Boolean(loadError)}
          {goingToGroup}
          {groupError}
          onSave={handleSave}
          onDiscard={handleDiscard}
          onRetry={() => loadShared(token, true)}
          onGoToGroup={handleGoToGroup}
        />
      {/if}
    {/snippet}
  </LinkPage>
{:else if loading}
  <LinkPage layout="stack" {onGoHome}>
    {#snippet slip()}
      <ReceiptSlip>
        <div class="slip-status" role="status">
          <span class="spinner" aria-hidden="true"></span>
          <span>Loading the bill…</span>
        </div>
      </ReceiptSlip>
    {/snippet}
  </LinkPage>
{:else if notFound}
  <LinkPage layout="stack" {onGoHome}>
    {#snippet slip()}
      <ReceiptSlip torn="both" title="This bill link is no longer active" titleSize="sentence" headerExtra={deadSay} />
    {/snippet}
    {#snippet actions()}
      <div class="link-buttons">
        <GlassButton onclick={onGoHome}>Go to Receipt Club</GlassButton>
      </div>
    {/snippet}
  </LinkPage>
{:else}
  <LinkPage layout="stack" {onGoHome}>
    {#snippet slip()}
      <ReceiptSlip title="Couldn’t load this bill" titleSize="sentence" headerExtra={errorSay} />
    {/snippet}
    {#snippet actions()}
      <div class="link-buttons">
        <GlassButton onclick={() => loadShared(token)}>Try again</GlassButton>
        <button type="button" class="text-link" onclick={onGoHome}>Go to Receipt Club</button>
      </div>
    {/snippet}
  </LinkPage>
{/if}

{#if showPinnedSignIn}
  <div class="pin">
    <GlassButton onclick={handleNeedIdentity}>Sign in to claim your items</GlassButton>
  </div>
{/if}

<p class="sr-only" aria-live="polite">{announcement}</p>

{#if paymentWarning && shared}
  <PaymentWarningModal
    open
    action="save"
    payments={paymentWarning.payments}
    members={shared.members}
    onCancel={() => answerPaymentWarning(false)}
    onConfirm={() => answerPaymentWarning(true)}
  />
{/if}

{#snippet billHeader()}
  {#if shared}
    <p class="bill-total mono-num">
      {formatMinor(shared.summary.total_minor, paidCurrency)}
      {#if isForeignFx}
        <span class="bill-fx">≈ {formatMinor(shared.summary.settle_total_minor, settleCurrency)}</span>
      {/if}
    </p>
    <p class="bill-meta">{billMeta}</p>
    {#if canViewReceipt}
      <button type="button" class="bill-receipt" onclick={() => expenseItemsRef?.openReceipt()}>
        <Icon name="receipt" size={13} />
        <span>Receipt</span>
      </button>
    {/if}
  {/if}
{/snippet}

{#snippet deadSay()}
  <p class="slip-say">It may have been reset, or the expense was removed. Ask whoever sent it for a new one.</p>
{/snippet}

{#snippet errorSay()}
  <p class="slip-say">{loadError || 'Something went wrong.'}</p>
{/snippet}

<style>
  /* ---------- Slip header ---------- */
  .bill-total {
    margin: 8px 0 0;
    font-size: 16px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .bill-fx {
    margin-left: 4px;
    font-size: 13px;
    font-weight: 400;
    color: var(--ink-secondary);
  }

  .bill-meta {
    margin: 5px 0 0;
    font-size: 13.5px;
    color: var(--ink-secondary);
    overflow-wrap: anywhere;
    text-wrap: balance;
  }

  .bill-receipt {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-height: 32px;
    margin-top: 8px;
    padding: 0 12px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-primary);
    font-size: 12.5px;
    font-weight: 500;
    transition: background var(--dur-fast) var(--ease-out);
  }

  @media (hover: hover) {
    .bill-receipt:hover {
      background: var(--bg-hover);
    }
  }

  .slip-say {
    max-width: 32ch;
    margin: 8px auto 0;
    font-size: 14px;
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .slip-status {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 34px 24px 30px;
    font-size: 14px;
    color: var(--ink-secondary);
  }

  .spinner {
    width: 18px;
    height: 18px;
    border-radius: 50%;
    border: 2px solid var(--border-hairline);
    border-top-color: var(--ink-primary);
    animation: spin 0.7s linear infinite;
  }

  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }

  /* ---------- Actions ---------- */
  .link-heading {
    margin: 0;
    font-family: var(--font-serif);
    font-size: var(--link-heading-size, 27px);
    font-weight: 400;
    line-height: 1.12;
    letter-spacing: -0.015em;
    text-wrap: balance;
  }

  .link-heading:focus {
    outline: none;
  }

  .link-heading:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 4px;
    border-radius: 2px;
  }

  .link-lead {
    margin: 4px 0 0;
    font-size: var(--link-lead-size, 13.5px);
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .link-status {
    margin: 0;
    font-size: 14px;
    color: var(--ink-secondary);
  }

  .link-error {
    margin: 10px 0 0;
    font-size: 13px;
    color: var(--neg-ink);
  }

  .link-buttons {
    display: grid;
    gap: 6px;
  }

  .link-buttons :global(.glass-button) {
    width: 100%;
    height: 48px;
    font-size: 15px;
  }

  .text-link {
    min-height: 44px;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-primary);
    text-decoration: underline;
    text-decoration-color: color-mix(in srgb, var(--ink-secondary) 40%, transparent);
    text-underline-offset: 3px;
  }

  /* Picking a name: one white list on the paper */
  .seat-list {
    margin: var(--link-block-gap, 16px) 0 0;
    padding: 0 14px;
    list-style: none;
    border-radius: 14px;
    background: var(--bg-canvas);
    box-shadow: var(--shadow-sm);
    text-align: left;
  }

  .seat-list li + li {
    border-top: 1px solid var(--border-subtle);
  }

  .seat {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    min-height: 54px;
    font-size: 15px;
    font-weight: 500;
    color: var(--ink-primary);
    text-align: left;
  }

  .seat :global(svg:last-child) {
    margin-left: auto;
    flex-shrink: 0;
    color: var(--ink-muted);
  }

  .seat:disabled {
    opacity: 0.6;
  }

  @media (hover: hover) {
    .seat:hover:not(:disabled) {
      color: var(--action-primary);
    }
  }

  .seat-name {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .seat-av,
  .seat-plus {
    display: inline-grid;
    place-items: center;
    flex: none;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    font-size: 10.5px;
    font-weight: 600;
  }

  .seat-av {
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px var(--av-border, solid) var(--av-ring);
  }

  .seat-plus {
    border: 1px dashed var(--border-strong);
    color: var(--ink-secondary);
  }

  /* ---------- Pinned sign-in on phones ---------- */
  .pin {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: var(--z-sticky);
    display: flex;
    justify-content: center;
    padding: 12px 18px calc(14px + env(safe-area-inset-bottom, 0px));
    background: var(--bg-paper-bar);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    border-top: 1px solid var(--border-paper);
  }

  .pin :global(.glass-button) {
    width: 100%;
    max-width: 360px;
    height: 48px;
    font-size: 15px;
  }

  @media (max-width: 767px) {
    .bill-receipt {
      min-height: 44px;
      margin-bottom: -6px;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .spinner {
      animation-duration: 2s;
    }
  }

  @media (forced-colors: active) {
    .seat-list,
    .pin {
      border: 1px solid CanvasText;
    }
  }
</style>
