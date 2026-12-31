<script lang="ts">
  import { tick, untrack } from 'svelte';
  import BrandMark from './BrandMark.svelte';
  import ExpenseItems from './ExpenseItems.svelte';
  import GoogleContinueButton from './GoogleContinueButton.svelte';
  import Icon from './Icon.svelte';
  import LegalLinks from './LegalLinks.svelte';
  import PaymentWarningModal from './PaymentWarningModal.svelte';
  import SignupCodeStep from './SignupCodeStep.svelte';
  import TurnstileCheck from './TurnstileCheck.svelte';
  import { APIError, api, isPendingSignup } from '../api/client';
  import { formatMinor, minorToInputString } from '../currency';
  import {
    buildMemberBadgeMap,
    getFallbackBadge,
    type MemberBadge,
  } from '../memberBadges';
  import { readPendingSignup } from '../pendingSignup';
  import { signupErrorMessage } from '../signupErrors';
  import {
    appState,
    extractErrorMessage,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import { TurnstileError } from '../turnstile';
  import type {
    GroupMember,
    ItemizedExpenseDetail,
    PendingSignup,
    Settlement,
    SharedExpenseResponse,
    User,
  } from '../types';

  interface Props {
    token: string;
    currentUser: User | null;
    onAuthenticated: (user: User) => Promise<void>;
    onEnterGroupExpense: (groupId: string, expenseId: string) => void;
    onGoHome: () => void;
  }

  let {
    token,
    currentUser,
    onAuthenticated,
    onEnterGroupExpense,
    onGoHome,
  }: Props = $props();

  const MONTHS_SHORT = [
    'Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun',
    'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec',
  ];

  function formatExpenseDate(isoDate: string): string {
    const m = /^(\d{4})-(\d{2})-(\d{2})/.exec((isoDate || '').trim());
    if (!m) return isoDate || '';
    const year = Number(m[1]);
    const month = Number(m[2]);
    const day = Number(m[3]);
    if (month < 1 || month > 12 || day < 1 || day > 31) return isoDate;
    const nowYear = new Date().getFullYear();
    const base = `${MONTHS_SHORT[month - 1]} ${day}`;
    return year !== nowYear ? `${base}, ${year}` : base;
  }

  function firstName(name: string): string {
    const trimmed = name.trim();
    if (!trimmed) return 'them';
    return trimmed.split(/\s+/)[0];
  }

  function sanitizePaymentHandle(
    raw: string,
    kind: 'venmo' | 'cashapp',
  ): string | null {
    const trimmed = raw.trim();
    const stripped =
      kind === 'venmo' ? trimmed.replace(/^@+/, '') : trimmed.replace(/^\$+/, '');
    if (!stripped) return null;
    if (
      stripped.includes('://') ||
      /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(stripped) ||
      /[\s/\\:?#&%<>'"`\u0000-\u001f\u007f]/.test(stripped)
    ) {
      return null;
    }
    if (kind === 'cashapp' && !/^[A-Za-z0-9_-]+$/.test(stripped)) {
      return null;
    }
    return stripped;
  }

  // Page state
  const FOCUS_REFRESH_THROTTLE_MS = 3000;
  let shared = $state<SharedExpenseResponse | null>(null);
  let loading = $state(true);
  let notFound = $state(false);
  let loadError = $state('');
  let reqSeq = 0;
  let loadedToken = '';
  let lastRefreshAt = 0;
  let mutationQueue: Promise<void> = Promise.resolve();
  let mutationSeq = 0;
  // The last claim change the server has answered. A preview read before that is already out of date.
  let answeredSeq = 0;
  // Set from a claim change until a fresh preview says what the viewer still has to pay.
  let payStale = $state(false);
  let paymentWarning = $state<{
    payments: Settlement[];
    resolve: (proceed: boolean) => void;
  } | null>(null);

  let expenseItemsRef = $state<{ openReceipt: () => void } | null>(null);

  // Inline Auth card state
  /** A signup waiting for its emailed code, including one from before a reload. */
  let pendingSignup = $state<PendingSignup | null>(readPendingSignup());
  let authMode = $state<'login' | 'register'>(untrack(() => (pendingSignup ? 'register' : 'login')));
  let authName = $state('');
  let authEmail = $state('');
  let authPassword = $state('');
  let authSubmitting = $state(false);
  let authError = $state('');
  let turnstile = $state<TurnstileCheck | null>(null);
  let codeStepBusy = $state(false);
  /** Cloudflare must not see this page until someone chooses email signup by using its form. */
  let signupFormUsed = $state(false);
  let codeStep = $state<SignupCodeStep | null>(null);
  let turnstileSiteKey = $derived(appState.authProviders.turnstile_site_key);
  let codeStepVisible = $derived(
    appState.authProviders.password && authMode === 'register' && pendingSignup !== null,
  );

  // Seat picker state
  let joiningSeat = $state(false);
  let joinError = $state('');

  // Identity bar nudge/focus
  let identityBarEl = $state<HTMLDivElement | null>(null);
  let authNameInputEl = $state<HTMLInputElement | null>(null);
  let authEmailInputEl = $state<HTMLInputElement | null>(null);
  let firstSeatBtnEl = $state<HTMLButtonElement | null>(null);
  let identityNudge = $state(false);
  let nudgeTimer: ReturnType<typeof setTimeout> | null = null;

  // Pay helper drawer in fixed bottom bar
  let payDrawerOpen = $state(false);
  let copiedField = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  $effect(() => {
    return () => {
      if (nudgeTimer) clearTimeout(nudgeTimer);
      if (copyTimer) clearTimeout(copyTimer);
    };
  });

  async function loadShared(activeToken: string, silent = false): Promise<void> {
    const seq = ++reqSeq;
    const startMutationSeq = mutationSeq;
    const claimsAnswered = answeredSeq === mutationSeq;
    const isNewToken = activeToken !== loadedToken;
    if (!silent || isNewToken) {
      loading = true;
    }
    notFound = false;
    loadError = '';

    try {
      const res = await api.shared.get(activeToken);
      if (seq !== reqSeq || startMutationSeq !== mutationSeq) return;
      loadedToken = activeToken;
      lastRefreshAt = Date.now();

      if (res.is_group_member) {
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
      if (loading || joiningSeat || authSubmitting) return;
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

  let payer = $derived.by<GroupMember | null>(() => {
    if (!shared) return null;
    return (
      shared.members.find((m) => m.id === shared?.expense.paid_by_member_id) ??
      null
    );
  });

  let unclaimedSeats = $derived.by<GroupMember[]>(() => {
    if (!shared) return [];
    if (Array.isArray(shared.claimable_member_ids)) {
      const allowed = new Set(shared.claimable_member_ids);
      return shared.members.filter((m) => allowed.has(m.id));
    }
    return shared.members.filter((m) => !m.user_id);
  });

  let canViewReceipt = $derived(
    Boolean(shared?.has_receipt && shared?.receipt_id && shared.can_access_receipt),
  );

  let viewerMemberId = $derived(shared?.viewer_member_id ?? null);
  let viewerMember = $derived.by<GroupMember | null>(() => {
    if (!shared || !viewerMemberId) return null;
    return shared.members.find((m) => m.id === viewerMemberId) ?? null;
  });

  let viewerBadge = $derived.by<MemberBadge | null>(() => {
    if (viewerMember) {
      return badgeMap.get(viewerMember.id) ?? getFallbackBadge(viewerMember.display_name);
    }
    if (currentUser) {
      return getFallbackBadge(currentUser.name);
    }
    return null;
  });

  let viewerDisplayName = $derived(
    viewerMember?.display_name ?? currentUser?.name ?? '',
  );

  let isIdentified = $derived(Boolean(currentUser && viewerMemberId));

  let paidCurrency = $derived(
    shared?.expense.paid_currency || shared?.expense.settle_currency || 'USD',
  );
  let settleCurrency = $derived(
    shared?.expense.settle_currency || paidCurrency,
  );
  let isForeignFx = $derived(
    paidCurrency.trim().toUpperCase() !== settleCurrency.trim().toUpperCase(),
  );
  let isUsdCurrency = $derived(settleCurrency.trim().toUpperCase() === 'USD');

  let myBreakdown = $derived.by(() => {
    if (!shared || !viewerMemberId) return null;
    return (
      shared.summary.members.find((m) => m.member_id === viewerMemberId) ?? null
    );
  });

  let mySplit = $derived.by(() => {
    if (!shared || !viewerMemberId) return null;
    return (
      shared.expense.splits.find((s) => s.member_id === viewerMemberId) ??
      shared.summary.splits.find((s) => s.member_id === viewerMemberId) ??
      null
    );
  });

  let myTotalMinor = $derived(myBreakdown?.total_minor ?? 0);
  let myExtrasMinor = $derived(myBreakdown?.extras_minor ?? 0);
  let mySettleMinor = $derived(
    mySplit?.share_minor ?? myBreakdown?.settle_minor ?? myTotalMinor,
  );
  let myPaidMinor = $derived(mySplit?.paid_minor ?? 0);
  let myRemainingMinor = $derived(Math.max(0, shared?.viewer_payable_minor ?? 0));
  let formattedRemaining = $derived(formatMinor(myRemainingMinor, settleCurrency));
  let isViewerPayer = $derived(
    Boolean(viewerMemberId && shared?.expense.paid_by_member_id === viewerMemberId),
  );
  let hasPaidShare = $derived(
    !isViewerPayer && mySettleMinor > 0 && myPaidMinor >= mySettleMinor,
  );
  // The viewer's net in the settle currency: positive when the group owes them.
  let myNetMinor = $derived(shared?.viewer_net_minor ?? 0);
  let formattedNet = $derived(formatMinor(Math.abs(myNetMinor), settleCurrency));
  let canPay = $derived(!isViewerPayer && !payStale && myRemainingMinor > 0);

  // Payment helper derivations for payer
  let payerMethod = $derived(payer?.payment_method ?? '');
  let payerHandle = $derived((payer?.payment_handle ?? '').trim());
  let payerMethodLabel = $derived(getPaymentMethodLabel(payerMethod));
  let hasPayerPaymentInfo = $derived(
    Boolean(payerMethod && (payerHandle || payerMethod === 'cash')),
  );

  let safeVenmoHandle = $derived(
    payerMethod === 'venmo' ? sanitizePaymentHandle(payerHandle, 'venmo') : null,
  );
  let safeCashTag = $derived(
    payerMethod === 'cashapp'
      ? sanitizePaymentHandle(payerHandle, 'cashapp')
      : null,
  );

  let majorRemainingForDeepLink = $derived(
    minorToInputString(myRemainingMinor, settleCurrency),
  );

  let paymentMemo = $derived.by(() => {
    if (!shared) return '';
    return shared.group_name
      ? `${shared.group_name}: ${shared.expense.title}`
      : shared.expense.title;
  });

  let venmoUrl = $derived.by<string | null>(() => {
    if (!safeVenmoHandle || myRemainingMinor <= 0) return null;
    const base = `venmo://paycharge?txn=pay&recipients=${encodeURIComponent(safeVenmoHandle)}`;
    // Strictly pass numeric amount ONLY when currency === "USD"
    const amountPart = isUsdCurrency
      ? `&amount=${encodeURIComponent(majorRemainingForDeepLink)}`
      : '';
    return `${base}${amountPart}&note=${encodeURIComponent(paymentMemo)}`;
  });

  let cashAppUrl = $derived.by<string | null>(() => {
    if (!safeCashTag || myRemainingMinor <= 0) return null;
    const base = `https://cash.app/$${encodeURIComponent(safeCashTag)}`;
    // Strictly pass numeric amount ONLY when currency === "USD"
    return isUsdCurrency
      ? `${base}/${encodeURIComponent(majorRemainingForDeepLink)}`
      : base;
  });

  // Handlers
  async function handleNeedIdentity(): Promise<void> {
    identityNudge = false;
    await tick();
    identityNudge = true;
    if (nudgeTimer) clearTimeout(nudgeTimer);
    nudgeTimer = setTimeout(() => {
      identityNudge = false;
      nudgeTimer = null;
    }, 520);

    identityBarEl?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    if (!currentUser) {
      if (codeStepVisible) {
        codeStep?.focus();
      } else if (authMode === 'register') {
        authNameInputEl?.focus({ preventScroll: true });
      } else {
        authEmailInputEl?.focus({ preventScroll: true });
      }
    } else {
      firstSeatBtnEl?.focus({ preventScroll: true });
    }
  }

  async function handleAuthSubmit(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (authSubmitting) return;
    authError = '';

    const trimmedEmail = authEmail.trim();
    const trimmedName = authName.trim();

    if (authMode === 'register' && !trimmedName) {
      authError = 'Please enter your name.';
      return;
    }
    if (!trimmedEmail) {
      authError = 'Please enter your email.';
      return;
    }
    if (!authPassword) {
      authError = 'Please enter a password.';
      return;
    }
    if (authMode === 'register' && authPassword.length < 6) {
      authError = 'Password must be at least 6 characters.';
      return;
    }

    const submittedMode = authMode;
    authSubmitting = true;
    try {
      if (submittedMode === 'login') {
        const { user } = await api.auth.login({ email: trimmedEmail, password: authPassword });
        await finishAuth(user);
        return;
      }
      signupFormUsed = true;
      await tick();
      const turnstileToken = await turnstile?.getToken();
      const res = await api.auth.register({
        name: trimmedName,
        email: trimmedEmail,
        password: authPassword,
        ...(turnstileToken ? { turnstile_token: turnstileToken } : {}),
      });
      if (isPendingSignup(res)) {
        pendingSignup = res;
        return;
      }
      await finishAuth(res.user);
    } catch (err) {
      if (submittedMode === 'login') {
        authError = extractErrorMessage(err, 'Sign in failed. Check your email and password.');
        return;
      }
      turnstile?.reset();
      // Cancelled means they left the form while the check was running.
      if (err instanceof TurnstileError && err.reason === 'cancelled') return;
      authError = signupErrorMessage(err, {
        googleEnabled: appState.authProviders.google,
        botCheck: Boolean(turnstileSiteKey),
      });
    } finally {
      authSubmitting = false;
    }
  }

  /** Listens for taps and typing, not focus: tapping an item moves focus here without anyone choosing to sign up. */
  function handleFormUse(): void {
    if (authMode === 'register') signupFormUsed = true;
  }

  async function finishAuth(user: User): Promise<void> {
    authPassword = '';
    pendingSignup = null;
    await onAuthenticated(user);
    await loadShared(token, true);
  }

  async function verifySignup(verificationId: string, code: string): Promise<void> {
    const { user } = await api.auth.verifySignup(verificationId, code);
    await finishAuth(user);
  }

  /** Back to the form with what was typed. After a reload, only the email is still known. */
  function restartSignup(reason = ''): void {
    authEmail = authEmail || (pendingSignup?.email ?? '');
    pendingSignup = null;
    authError = reason;
  }

  async function handleJoinSeat(seatId?: string): Promise<void> {
    if (!currentUser || joiningSeat) return;
    joiningSeat = true;
    joinError = '';
    try {
      const payload = seatId
        ? { member_id: seatId }
        : { display_name: currentUser.name };
      const res = await api.shared.join(token, payload);
      if (res.is_group_member) {
        onEnterGroupExpense(res.group_id, res.expense.id);
        return;
      }
      shared = res;
    } catch (err) {
      joinError = extractErrorMessage(err, 'Could not claim your seat.');
    } finally {
      joiningSeat = false;
    }
  }

  // Changing a claim moves the shares of the viewer and of everyone else on that item. If any of
  // them already paid, the payment stays while the share moves, so ask first.
  function confirmClaimImpact(itemId: string): Promise<boolean> {
    if (!shared) return Promise.resolve(false);
    const { expense, items } = shared;
    const affected = new Set([
      viewerMemberId,
      ...(items.find((it) => it.id === itemId)?.claims ?? []).map((c) => c.member_id),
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

  async function changeClaims(
    itemId: string,
    action: (expenseId: string) => Promise<ItemizedExpenseDetail>,
  ): Promise<void> {
    if (!shared) return;
    const targetExpenseId = shared.expense.id;
    const activeToken = token;
    if (!(await confirmClaimImpact(itemId)) || token !== activeToken) return;

    const seq = ++mutationSeq;
    const isLatest = () => seq === mutationSeq && token === activeToken;
    payStale = true;
    loadError = '';

    const task = mutationQueue.then(() => action(targetExpenseId));
    mutationQueue = task.then(
      () => {},
      () => {},
    );

    try {
      const updated = await task;
      if (isLatest() && shared?.expense.id === targetExpenseId) {
        shared = { ...shared, ...updated };
      }
    } finally {
      // Claim responses don't say what the viewer still has to pay, so re-read it.
      if (isLatest()) {
        answeredSeq = seq;
        void loadShared(activeToken, true);
      }
    }
  }

  async function handleToggleClaim(
    itemId: string,
    memberId: string,
    on: boolean,
    unitIndex?: number | null,
  ): Promise<void> {
    await changeClaims(itemId, (expenseId) =>
      api.itemized.setClaims(expenseId, itemId, {
        member_id: memberId,
        on,
        ...(unitIndex != null ? { unit_index: unitIndex } : {}),
      }),
    );
  }

  async function handleSetClaims(
    itemId: string,
    memberIds: string[],
    unitIndex?: number | null,
    opts?: { all?: boolean },
  ): Promise<void> {
    await changeClaims(itemId, (expenseId) =>
      api.itemized.setClaims(
        expenseId,
        itemId,
        opts?.all
          ? { all: true, ...(unitIndex != null ? { unit_index: unitIndex } : {}) }
          : {
              member_ids: memberIds,
              ...(unitIndex != null ? { unit_index: unitIndex } : {}),
            },
      ),
    );
  }

  async function copyText(text: string, field: string): Promise<void> {
    let copied = false;
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      try {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        copied = document.execCommand('copy');
        document.body.removeChild(ta);
      } catch {
        copied = false;
      }
    }
    if (copied) {
      copiedField = field;
      if (copyTimer) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedField = null;
        copyTimer = null;
      }, 1800);
    }
  }
</script>

<div class={['se-page', isIdentified && 'se-has-foot', payDrawerOpen && 'se-has-drawer']}>
  {#if !shared}
    <!-- Minimal Top Bar only for loading / 404 / error states -->
    <header class="se-topbar">
      <button type="button" class="se-brand" onclick={onGoHome}>
        <BrandMark size="sm" />
      </button>
    </header>
  {/if}

  <main class="se-main">
    {#if loading && !shared}
      <div class="se-state-card">
        <div class="se-spinner" aria-hidden="true"></div>
        <p class="se-state-sub">Loading shared expense…</p>
      </div>
    {:else if notFound}
      <div class="se-state-card">
        <div class="se-state-icon">
          <Icon name="link" size={20} />
        </div>
        <h1 class="se-state-title">This expense link is no longer active</h1>
        <p class="se-state-sub">
          The link may have been reset or the expense was removed. Ask the organizer for a fresh link.
        </p>
        <button type="button" class="btn btn-primary" onclick={onGoHome}>
          Go home
        </button>
      </div>
    {:else if loadError && !shared}
      <div class="se-state-card">
        <div class="se-state-icon se-state-icon-err">
          <Icon name="alert-circle" size={20} />
        </div>
        <h1 class="se-state-title">Unable to load expense</h1>
        <p class="se-state-sub">{loadError}</p>
        <div class="se-state-actions">
          <button
            type="button"
            class="btn btn-primary"
            onclick={() => loadShared(token)}
          >
            Try again
          </button>
          <button type="button" class="btn" onclick={onGoHome}>
            Go home
          </button>
        </div>
      </div>
    {:else if shared}
      <div class="se-card">
        <!-- Unified Compact Top Header -->
        <header class="se-head">
          <div class="se-head-top">
            <h1 class="se-title" title={shared.expense.title}>
              {shared.expense.title}
            </h1>

            {#if currentUser && viewerBadge}
              <span class="se-user-pill" title={currentUser.email}>
                <span
                  class="se-av-xs"
                  style={viewerBadge.style}
                  aria-hidden="true"
                >
                  {viewerBadge.initials}
                </span>
                <span class="se-user-name">{firstName(viewerDisplayName)}</span>
              </span>
            {:else}
              <button
                type="button"
                class="btn btn-sm se-signin-btn"
                onclick={handleNeedIdentity}
              >
                Sign in
              </button>
            {/if}
          </div>

          <div class="se-meta">
            <span class="se-meta-paid">
              {payer ? firstName(payer.display_name) : 'Organizer'} paid
              <span class="mono-num se-meta-amt">
                {formatMinor(shared.summary.total_minor, paidCurrency)}
              </span>
              {#if isForeignFx}
                <span class="mono-num se-meta-fx">
                  (≈ {formatMinor(shared.summary.settle_total_minor, settleCurrency)})
                </span>
              {/if}
            </span>
            <span class="se-meta-dot" aria-hidden="true">·</span>
            <span>{formatExpenseDate(shared.expense.expense_date)}</span>
            {#if shared.group_name}
              <span class="se-meta-dot" aria-hidden="true">·</span>
              <span class="se-meta-group">{shared.group_name}</span>
            {/if}
            {#if canViewReceipt}
              <span class="se-meta-dot" aria-hidden="true">·</span>
              <button
                type="button"
                class="se-receipt-btn"
                onclick={() => expenseItemsRef?.openReceipt()}
              >
                <Icon name="receipt" size={12} />
                <span>Receipt</span>
              </button>
            {/if}
          </div>
        </header>

        <!-- Slim Inline Auth / Seat Bar (disappears once identified) -->
        {#if !currentUser}
          <div
            bind:this={identityBarEl}
            class={['se-identity', identityNudge && 'se-nudge']}
          >
            <div class="se-id-head">
              <div>
                <div class="se-id-title">Sign in to claim your items</div>
                <div class="se-id-sub">
                  You’ll only see this bill, not the group’s other expenses.
                </div>
              </div>
              {#if appState.authProviders.password}
                <div class="se-seg" role="tablist" aria-label="Authentication mode">
                  <button
                    type="button"
                    role="tab"
                    aria-selected={authMode === 'login'}
                    disabled={codeStepBusy}
                    class={[authMode === 'login' && 'se-seg-on']}
                    onclick={() => {
                      authMode = 'login';
                      authError = '';
                    }}
                  >
                    Sign in
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={authMode === 'register'}
                    class={[authMode === 'register' && 'se-seg-on']}
                    onclick={() => {
                      authMode = 'register';
                      authError = '';
                    }}
                  >
                    Create account
                  </button>
                </div>
              {/if}
            </div>

            {#if codeStepVisible && pendingSignup}
              <SignupCodeStep
                bind:this={codeStep}
                bind:pending={pendingSignup}
                bind:busy={codeStepBusy}
                verify={verifySignup}
                onRestart={restartSignup}
                compact
              />
            {:else if appState.authProviders.google}
              <div class="se-oauth-block">
                <GoogleContinueButton
                  compact
                  nextPath={`/e/${encodeURIComponent(token)}`}
                  disabled={authSubmitting}
                />
              </div>
              {#if appState.authProviders.password}
                <div class="se-oauth-divider" aria-hidden="true">
                  <span>or continue with email</span>
                </div>
              {/if}
            {/if}

            {#if appState.authProviders.password && !codeStepVisible}
              <form
                class="se-auth-form"
                onsubmit={handleAuthSubmit}
                onpointerdown={handleFormUse}
                oninput={handleFormUse}
              >
                {#if authMode === 'register'}
                  <input
                    bind:this={authNameInputEl}
                    type="text"
                    class="input"
                    placeholder="Your name"
                    autocomplete="name"
                    bind:value={authName}
                    disabled={authSubmitting}
                    aria-label="Your name"
                  />
                {/if}
                <div class="se-auth-row">
                  <input
                    bind:this={authEmailInputEl}
                    type="email"
                    class="input"
                    placeholder="Email"
                    autocomplete="email"
                    bind:value={authEmail}
                    disabled={authSubmitting}
                    aria-label="Email address"
                  />
                  <input
                    type="password"
                    class="input"
                    placeholder={authMode === 'register' ? 'Password (6+ chars)' : 'Password'}
                    autocomplete={authMode === 'register' ? 'new-password' : 'current-password'}
                    bind:value={authPassword}
                    disabled={authSubmitting}
                    aria-label="Password"
                  />
                </div>
                {#if authError}
                  <div class="se-inline-err" role="alert">{authError}</div>
                {/if}
                <div>
                  {#if authMode === 'register' && signupFormUsed && turnstileSiteKey}
                    <TurnstileCheck bind:this={turnstile} siteKey={turnstileSiteKey} />
                  {/if}
                  <button
                    type="submit"
                    class="btn btn-primary se-auth-submit"
                    disabled={authSubmitting}
                  >
                    {#if authSubmitting}
                      {authMode === 'login' ? 'Signing in…' : 'Creating account…'}
                    {:else}
                      {authMode === 'login' ? 'Sign in' : 'Create account'}
                    {/if}
                  </button>
                </div>
              </form>
            {/if}

            {#if appState.authProviders.google || appState.authProviders.password}
              <div class="se-consent-wrap">
                <LegalLinks variant="consent" compact align="left" newTab />
              </div>
            {/if}
          </div>
        {:else if !viewerMemberId}
          <div
            bind:this={identityBarEl}
            class={['se-identity', identityNudge && 'se-nudge']}
          >
            <div class="se-id-title">Who are you?</div>
            <div class="se-id-sub">
              Pick your name to link your seat, or join as someone new.
            </div>
            <div class="se-seats">
              {#each unclaimedSeats as seat, i (seat.id)}
                {#if i === 0}
                  <button
                    bind:this={firstSeatBtnEl}
                    type="button"
                    class="se-seat"
                    disabled={joiningSeat}
                    onclick={() => handleJoinSeat(seat.id)}
                  >
                    <span
                      class="se-seat-av"
                      style={getSeatBadge(seat).style}
                      aria-hidden="true"
                    >
                      {getSeatBadge(seat).initials}
                    </span>
                    <span>{seat.display_name}</span>
                  </button>
                {:else}
                  <button
                    type="button"
                    class="se-seat"
                    disabled={joiningSeat}
                    onclick={() => handleJoinSeat(seat.id)}
                  >
                    <span
                      class="se-seat-av"
                      style={getSeatBadge(seat).style}
                      aria-hidden="true"
                    >
                      {getSeatBadge(seat).initials}
                    </span>
                    <span>{seat.display_name}</span>
                  </button>
                {/if}
              {/each}

              {#if unclaimedSeats.length === 0}
                <button
                  bind:this={firstSeatBtnEl}
                  type="button"
                  class="se-seat se-seat-new"
                  disabled={joiningSeat}
                  onclick={() => handleJoinSeat()}
                >
                  <Icon name="plus" size={12} />
                  <span>I’m new — join as {currentUser.name}</span>
                </button>
              {:else}
                <button
                  type="button"
                  class="se-seat se-seat-new"
                  disabled={joiningSeat}
                  onclick={() => handleJoinSeat()}
                >
                  <Icon name="plus" size={12} />
                  <span>I’m new — join as {currentUser.name}</span>
                </button>
              {/if}
            </div>
            {#if joinError}
              <div class="se-inline-err" role="alert">{joinError}</div>
            {/if}
          </div>
        {:else}
          <div class="se-section-label">TAP WHAT YOU HAD</div>
        {/if}

        <!-- Unified Receipt Component -->
        <ExpenseItems
          bind:this={expenseItemsRef}
          detail={shared}
          currentMemberId={viewerMemberId}
          canAssignOthers={false}
          canSelfClaim={Boolean(viewerMemberId)}
          variant="sheet"
          hideHeader={true}
          onToggleClaim={handleToggleClaim}
          onSetClaims={handleSetClaims}
          onNeedIdentity={handleNeedIdentity}
        />
      </div>
    {/if}

    <div class="se-legal-foot">
      <LegalLinks variant="footer" compact newTab />
    </div>
  </main>

  <!-- Viewport-Fixed Bottom Share & Payment Bar (when identified) -->
  {#if shared && isIdentified}
    <div class="se-sticky-foot">
      <div class="se-sticky-inner">
        {#if payDrawerOpen && payer && hasPayerPaymentInfo && canPay}
          <div class="se-pay-drawer">
            <div class="se-pay-head">
              <span class="se-pay-title">
                Pay {payer.display_name} via {payerMethodLabel}
              </span>
              <button
                type="button"
                class="se-pay-close"
                aria-label="Close payment details"
                onclick={() => (payDrawerOpen = false)}
              >
                <Icon name="x" size={14} />
              </button>
            </div>

            {#if payerHandle}
              <div class="se-pay-handle-row">
                <span class="se-pay-handle mono-num">{payerHandle}</span>
                <button
                  type="button"
                  class="btn btn-sm"
                  onclick={() => copyText(payerHandle, 'handle')}
                >
                  <Icon
                    name={copiedField === 'handle' ? 'check' : 'copy'}
                    size={12}
                  />
                  <span>{copiedField === 'handle' ? 'Copied' : 'Copy'}</span>
                </button>
              </div>
            {/if}

            <div class="se-pay-actions">
              {#if payerMethod === 'venmo' && venmoUrl}
                <a
                  href={venmoUrl}
                  class="btn btn-primary btn-sm"
                  rel="noopener noreferrer"
                >
                  <span>Open Venmo</span>
                  <Icon name="arrow-right" size={12} />
                </a>
              {:else if payerMethod === 'cashapp' && cashAppUrl}
                <a
                  href={cashAppUrl}
                  target="_blank"
                  class="btn btn-primary btn-sm"
                  rel="noopener noreferrer"
                >
                  <span>Open Cash App</span>
                  <Icon name="arrow-right" size={12} />
                </a>
              {:else if payerMethod === 'etransfer'}
                <button
                  type="button"
                  class="btn btn-sm"
                  onclick={() => copyText(paymentMemo, 'memo')}
                >
                  <Icon
                    name={copiedField === 'memo' ? 'check' : 'copy'}
                    size={12}
                  />
                  <span>
                    {copiedField === 'memo' ? 'Memo copied' : 'Copy memo'}
                  </span>
                </button>
              {/if}

              {#if !isUsdCurrency && (payerMethod === 'venmo' || payerMethod === 'cashapp')}
                <span class="se-pay-note">
                  Enter {formattedRemaining} manually in {payerMethodLabel}
                </span>
              {/if}
            </div>
          </div>
        {/if}

        <div class="se-sfoot">
          <div class="se-sfoot-left">
            <div class="se-f-lbl">
              Your share
              {#if !isViewerPayer && !hasPaidShare && myPaidMinor > 0}
                <span class="se-f-note">· {formatMinor(myPaidMinor, settleCurrency)} paid</span>
              {:else if hasPaidShare && !payStale && myNetMinor > 0}
                <span class="se-f-note">· You're owed {formattedNet}</span>
              {:else if canPay && payer && !hasPayerPaymentInfo}
                <span class="se-f-note">· Pay {firstName(payer.display_name)}</span>
              {/if}
            </div>
            <div class="se-f-amt mono-num">
              {formatMinor(myTotalMinor, paidCurrency)}
            </div>
            <div class="se-f-sub">
              {#if myTotalMinor > 0}
                {#if myExtrasMinor > 0}
                  incl. {formatMinor(myExtrasMinor, paidCurrency)} tax &amp; tip
                {:else if myExtrasMinor < 0}
                  incl. {formatMinor(myExtrasMinor, paidCurrency)} discount
                {:else}
                  incl. tax &amp; tip
                {/if}
              {:else}
                nothing claimed yet
              {/if}
            </div>
          </div>

          <div class="se-sfoot-right">
            {#if isViewerPayer}
              <span class="se-foot-tag">You paid this bill</span>
            {:else if payStale && loadError}
              <button
                type="button"
                class="btn se-pay-btn"
                onclick={() => loadShared(token, true)}
              >
                Couldn't update. Retry
              </button>
            {:else if payStale}
              <button type="button" class="btn se-pay-btn" disabled>Updating…</button>
            {:else if canPay && payer && hasPayerPaymentInfo}
              <button
                type="button"
                class="btn btn-primary se-pay-btn"
                onclick={() => (payDrawerOpen = !payDrawerOpen)}
                aria-expanded={payDrawerOpen}
              >
                <span>Pay {firstName(payer.display_name)} {formattedRemaining}</span>
                <Icon
                  name={payDrawerOpen ? 'chevron-down' : 'arrow-right'}
                  size={13}
                />
              </button>
            {:else if canPay && payer}
              <button
                type="button"
                class={['btn', 'btn-primary', 'se-pay-btn', copiedField === 'amount' && 'se-pay-btn-copied']}
                onclick={() => copyText(formattedRemaining, 'amount')}
              >
                <Icon
                  name={copiedField === 'amount' ? 'check' : 'copy'}
                  size={13}
                  strokeWidth={copiedField === 'amount' ? 2.5 : 1.9}
                />
                <span>
                  {copiedField === 'amount' ? 'Copied' : `Copy ${formattedRemaining}`}
                </span>
              </button>
            {:else if hasPaidShare}
              {@render settledBadge('Paid')}
            {:else if myNetMinor > 0}
              {@render settledBadge(`You're owed ${formattedNet}`)}
            {:else if myNetMinor < 0}
              <span class="se-foot-tag">You owe {formattedNet} in the group overall</span>
            {:else if mySettleMinor > 0}
              {@render settledBadge("You're settled up")}
            {:else}
              <button
                type="button"
                class="btn btn-primary se-pay-btn"
                disabled
              >
                Tap items above
              </button>
            {/if}
          </div>
        </div>
      </div>
    </div>
  {/if}
</div>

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

{#snippet settledBadge(label: string)}
  <span class="se-paid-badge">
    <Icon name="check" size={13} strokeWidth={2.4} />
    <span>{label}</span>
  </span>
{/snippet}

<style>
  .se-page {
    min-height: 100dvh;
    background: var(--bg-sidebar);
    color: var(--ink-primary);
    display: flex;
    flex-direction: column;
  }

  .se-page.se-has-foot {
    padding-bottom: calc(108px + env(safe-area-inset-bottom));
  }

  .se-page.se-has-drawer {
    padding-bottom: calc(220px + env(safe-area-inset-bottom));
  }

  /* ---------- Minimal Error/Loading Top Bar ---------- */
  .se-topbar {
    height: 50px;
    padding: 0 18px;
    background: var(--bg-canvas);
    border-bottom: 1px solid var(--border-hairline);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    position: sticky;
    top: 0;
    z-index: 25;
  }

  .se-brand {
    display: inline-flex;
    align-items: center;
    color: var(--ink-primary);
  }

  /* ---------- Main Stage ---------- */
  .se-main {
    flex: 1;
    width: 100%;
    max-width: 480px;
    margin: 0 auto;
    padding: 20px 14px 28px;
    display: flex;
    flex-direction: column;
  }

  /* ---------- Centered Sheet Card (Desktop) ---------- */
  .se-card {
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: 12px;
    box-shadow: var(--shadow-sm);
    display: flex;
    flex-direction: column;
    overflow: clip;
  }

  /* ---------- Compact Unified Header ---------- */
  .se-head {
    padding: 16px 18px 14px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .se-head-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
  }

  .se-title {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.025em;
    line-height: 1.25;
    color: var(--ink-primary);
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .se-user-pill {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 10px 0 4px;
    border-radius: var(--radius-full);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    max-width: 148px;
    flex-shrink: 0;
  }

  .se-user-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .se-av-xs {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 8.5px;
    font-weight: 600;
    flex-shrink: 0;
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px var(--av-border, solid) var(--av-ring);
  }

  .se-signin-btn {
    flex-shrink: 0;
    height: 30px;
  }

  .se-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 6px;
    margin-top: 6px;
    font-size: 12.5px;
    line-height: 1.4;
    color: var(--ink-secondary);
  }

  .se-meta-paid {
    display: inline-flex;
    align-items: baseline;
    gap: 4px;
    flex-wrap: wrap;
  }

  .se-meta-amt {
    font-weight: 500;
    color: var(--ink-primary);
  }

  .se-meta-fx {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .se-meta-dot {
    color: var(--ink-muted);
  }

  .se-meta-group {
    color: var(--ink-muted);
    max-width: 160px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .se-receipt-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    padding: 1px 6px;
    margin: -1px 0;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    transition: background var(--dur-fast) var(--ease-out);
  }

  .se-receipt-btn:hover {
    background: var(--bg-hover);
  }

  /* ---------- Slim Inline Auth / Seat Bar ---------- */
  .se-identity {
    margin: 12px 16px 4px;
    border: 1px solid var(--border-selected);
    background: var(--bg-selected);
    border-radius: 10px;
    padding: 12px;
  }

  .se-nudge {
    animation: se-nudge 450ms var(--ease-out);
  }

  @keyframes se-nudge {
    0%,
    100% {
      transform: none;
    }
    25% {
      transform: translateX(-4px);
    }
    50% {
      transform: translateX(4px);
    }
    75% {
      transform: translateX(-2px);
    }
  }

  .se-id-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }

  .se-id-title {
    font-weight: 600;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .se-id-sub {
    font-size: 12px;
    color: var(--ink-secondary);
    margin-top: 2px;
  }

  .se-seg {
    display: inline-flex;
    background: rgba(255, 255, 255, 0.72);
    border: 1px solid var(--border-selected);
    border-radius: 7px;
    padding: 2px;
    gap: 2px;
    flex-shrink: 0;
  }

  .se-seg button {
    height: 26px;
    padding: 0 9px;
    border-radius: 5px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) var(--ease-out),
      color var(--dur-fast);
  }

  .se-seg button:hover {
    color: var(--ink-primary);
  }

  .se-seg button.se-seg-on {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .se-oauth-block {
    margin-top: 10px;
  }

  .se-oauth-divider {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 10px 0 2px;
    color: var(--ink-muted);
    font-size: 11px;
  }

  .se-oauth-divider::before,
  .se-oauth-divider::after {
    content: '';
    flex: 1;
    height: 1px;
    background: var(--border-selected);
  }

  .se-auth-form {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 10px;
  }

  .se-auth-row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }

  .se-auth-submit {
    width: 100%;
    height: 36px;
  }

  .se-inline-err {
    font-size: 12px;
    color: var(--neg-ink);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    border-radius: 6px;
    padding: 6px 8px;
    margin-top: 4px;
  }

  /* ---------- Seat Chips ---------- */
  .se-seats {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 10px;
  }

  .se-seat {
    min-height: 36px;
    padding: 0 12px 0 5px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: inline-flex;
    align-items: center;
    gap: 7px;
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    transition:
      border-color var(--dur-fast) var(--ease-out),
      box-shadow var(--dur-fast) var(--ease-out),
      transform var(--dur-fast);
  }

  .se-seat:hover:not(:disabled) {
    border-color: var(--border-strong);
    box-shadow: var(--shadow-xs);
  }

  .se-seat:active:not(:disabled) {
    transform: scale(0.97);
  }

  .se-seat-av {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 9px;
    font-weight: 600;
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px var(--av-border, solid) var(--av-ring);
    flex-shrink: 0;
  }

  .se-seat-new {
    padding: 0 12px;
    color: var(--ink-secondary);
    border-style: dashed;
    border-color: var(--border-strong);
  }

  .se-seat-new:hover:not(:disabled) {
    color: var(--ink-primary);
    border-style: solid;
  }

  /* ---------- Crisp Uppercase Section Label ---------- */
  .se-section-label {
    padding: 14px 18px 6px;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--ink-muted);
    background: var(--bg-canvas);
  }

  /* ---------- Viewport-Fixed Bottom Share Bar ---------- */
  .se-sticky-foot {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 30;
    background: rgba(255, 255, 255, 0.96);
    backdrop-filter: blur(12px);
    -webkit-backdrop-filter: blur(12px);
    border-top: 1px solid var(--border-hairline);
    padding-bottom: calc(12px + env(safe-area-inset-bottom));
    box-shadow: 0 -4px 20px rgba(15, 23, 42, 0.05);
  }

  .se-sticky-inner {
    width: 100%;
    max-width: 480px;
    margin: 0 auto;
  }

  .se-pay-drawer {
    padding: 12px 16px;
    border-bottom: 1px solid var(--border-subtle);
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .se-pay-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .se-pay-title {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .se-pay-close {
    width: 28px;
    height: 28px;
    border-radius: 6px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--ink-secondary);
  }

  .se-pay-close:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .se-pay-handle-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 10px;
    border-radius: 8px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
  }

  .se-pay-handle {
    font-size: 13px;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .se-pay-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }

  .se-pay-note {
    font-size: 11.5px;
    color: var(--ink-secondary);
  }

  .se-sfoot {
    padding: 12px 16px 0;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }

  .se-sfoot-left {
    min-width: 0;
    flex: 1;
  }

  .se-f-lbl {
    font-size: 11.5px;
    color: var(--ink-muted);
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .se-f-note {
    color: var(--ink-secondary);
  }

  .se-f-amt {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1.2;
  }

  .se-f-sub {
    font-size: 11.5px;
    color: var(--ink-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .se-sfoot-right {
    flex-shrink: 0;
  }

  .se-pay-btn {
    min-height: 44px;
    padding: 0 16px;
    font-size: 13.5px;
    font-weight: 500;
    border-radius: 10px;
    white-space: nowrap;
    gap: 6px;
  }

  .se-pay-btn-copied {
    background: var(--pos-ink);
    border-color: var(--pos-ink);
    color: var(--ink-inverse);
  }

  .se-pay-btn-copied:hover:not(:disabled) {
    background: var(--pos-ink);
    border-color: var(--pos-ink);
  }

  .se-paid-badge {
    height: 38px;
    padding: 0 12px;
    border-radius: 9px;
    font-size: 13px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  .se-foot-tag {
    font-size: 12.5px;
    color: var(--ink-secondary);
    font-weight: 500;
  }

  /* ---------- Empty / Loading / 404 State Card ---------- */
  .se-state-card {
    margin-top: 32px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: 12px;
    box-shadow: var(--shadow-sm);
    padding: 32px 24px;
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
  }

  .se-state-icon {
    width: 40px;
    height: 40px;
    border-radius: 10px;
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 2px;
  }

  .se-state-icon-err {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .se-state-title {
    font-size: 15px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .se-state-sub {
    font-size: 12.5px;
    color: var(--ink-secondary);
    max-width: 340px;
    line-height: 1.5;
  }

  .se-state-actions {
    display: flex;
    gap: 8px;
    margin-top: 4px;
  }

  .se-spinner {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    border: 2px solid var(--border-hairline);
    border-top-color: var(--ink-primary);
    animation: se-spin 0.7s linear infinite;
  }

  @keyframes se-spin {
    to {
      transform: rotate(360deg);
    }
  }

  .se-legal-foot {
    padding: 16px 0 8px;
  }

  .se-consent-wrap {
    margin-top: 10px;
  }

  @media (max-width: 767px) {
    .se-seg {
      width: 100%;
    }

    .se-seg button {
      flex: 1;
      height: 44px;
    }

    .se-auth-submit,
    .se-seat {
      min-height: 44px;
    }

    .se-meta {
      row-gap: 8px;
    }

    .se-pay-handle-row {
      min-height: 46px;
    }
  }

  /* ---------- Full-Bleed Native Mobile Sheet (< 640px) ---------- */
  @media (max-width: 639px) {
    .se-page {
      background: var(--bg-canvas);
    }

    .se-main {
      max-width: 100%;
      padding: 0;
    }

    .se-card {
      border: none;
      border-radius: 0;
      box-shadow: none;
      overflow: visible;
    }

    .se-head {
      padding: calc(14px + env(safe-area-inset-top)) 16px 12px;
      position: sticky;
      top: 0;
      z-index: 20;
      background: rgba(255, 255, 255, 0.96);
      backdrop-filter: blur(10px);
      -webkit-backdrop-filter: blur(10px);
    }

    .se-section-label {
      padding: 14px 16px 4px;
    }

    .se-identity {
      margin: 12px 16px 4px;
    }

    .se-auth-row {
      grid-template-columns: 1fr;
    }

    .se-state-card {
      margin: 24px 16px;
    }
  }
</style>
