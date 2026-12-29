<script lang="ts">
  import { tick, untrack } from 'svelte';
  import ExpenseItems from './ExpenseItems.svelte';
  import Icon from './Icon.svelte';
  import { APIError, api } from '../api/client';
  import { formatMinor, minorToInputString } from '../currency';
  import {
    extractErrorMessage,
    getInitials,
    getPaymentMethodLabel,
  } from '../stores/app.svelte';
  import type { GroupMember, SharedExpenseResponse, User } from '../types';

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

  interface MemberAvatarTheme {
    bg: string;
    ink: string;
    ring: string;
  }

  const MEMBER_AVATAR_PALETTE: MemberAvatarTheme[] = [
    { bg: '#eff6ff', ink: '#1d4ed8', ring: '#bfdbfe' },
    { bg: '#ecfdf5', ink: '#047857', ring: '#a7f3d0' },
    { bg: '#f5f3ff', ink: '#6d28d9', ring: '#ddd6fe' },
    { bg: '#fffbeb', ink: '#b45309', ring: '#fde68a' },
    { bg: '#ecfeff', ink: '#0e7490', ring: '#a5f3fc' },
    { bg: '#fdf2f8', ink: '#be185d', ring: '#fbcfe8' },
    { bg: '#eef2ff', ink: '#4338ca', ring: '#c7d2fe' },
    { bg: '#f0fdfa', ink: '#0f766e', ring: '#99f6e4' },
  ];

  function avatarThemeStyle(seed: string): string {
    let hash = 0;
    for (let i = 0; i < seed.length; i++) {
      hash = (hash * 31 + seed.charCodeAt(i)) | 0;
    }
    const t = MEMBER_AVATAR_PALETTE[Math.abs(hash) % MEMBER_AVATAR_PALETTE.length];
    return `--av-bg:${t.bg};--av-ink:${t.ink};--av-ring:${t.ring};`;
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
  let shared = $state<SharedExpenseResponse | null>(null);
  let loading = $state(true);
  let notFound = $state(false);
  let loadError = $state('');
  let reqSeq = 0;
  let loadedToken = '';

  // Inline Auth card state
  let authMode = $state<'login' | 'register'>('login');
  let authName = $state('');
  let authEmail = $state('');
  let authPassword = $state('');
  let authSubmitting = $state(false);
  let authError = $state('');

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

  // Pay helper drawer in sticky bottom bar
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
    const isNewToken = activeToken !== loadedToken;
    if (!silent || isNewToken) {
      loading = true;
    }
    notFound = false;
    loadError = '';

    try {
      const res = await api.shared.get(activeToken);
      if (seq !== reqSeq) return;
      loadedToken = activeToken;

      if (res.is_group_member) {
        onEnterGroupExpense(res.group_id, res.expense.id);
        return;
      }

      shared = res;
    } catch (err) {
      if (seq !== reqSeq) return;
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
    const isSilent = untrack(() => Boolean(shared && loadedToken === activeToken));
    void untrack(() => loadShared(activeToken, isSilent));
  });

  // Derived view models
  let payer = $derived.by<GroupMember | null>(() => {
    if (!shared) return null;
    return (
      shared.members.find((m) => m.id === shared?.expense.paid_by_member_id) ??
      null
    );
  });

  let unclaimedSeats = $derived.by<GroupMember[]>(() => {
    if (!shared) return [];
    return shared.members.filter((m) => !m.user_id);
  });

  let viewerMemberId = $derived(shared?.viewer_member_id ?? null);
  let viewerMember = $derived.by<GroupMember | null>(() => {
    if (!shared || !viewerMemberId) return null;
    return shared.members.find((m) => m.id === viewerMemberId) ?? null;
  });

  let isIdentified = $derived(Boolean(currentUser && viewerMemberId));

  let paidCurrency = $derived(
    shared?.expense.paid_currency || shared?.expense.settle_currency || 'USD',
  );
  let settleCurrency = $derived(
    shared?.expense.settle_currency || paidCurrency,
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
  let mySettledMinor = $derived(mySplit?.settled_minor ?? 0);
  let myRemainingMinor = $derived(Math.max(0, mySettleMinor - mySettledMinor));
  let isViewerPayer = $derived(
    Boolean(viewerMemberId && shared?.expense.paid_by_member_id === viewerMemberId),
  );
  let isViewerFullyPaid = $derived(
    !isViewerPayer && mySettleMinor > 0 && mySettledMinor >= mySettleMinor,
  );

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
      if (authMode === 'register') {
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

    authSubmitting = true;
    try {
      const res =
        authMode === 'login'
          ? await api.auth.login({
              email: trimmedEmail,
              password: authPassword,
            })
          : await api.auth.register({
              name: trimmedName,
              email: trimmedEmail,
              password: authPassword,
            });
      authPassword = '';
      await onAuthenticated(res.user);
      await loadShared(token, true);
    } catch (err) {
      authError = extractErrorMessage(
        err,
        authMode === 'login'
          ? 'Sign in failed. Check your email and password.'
          : 'Could not create your account.',
      );
    } finally {
      authSubmitting = false;
    }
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

  async function handleToggleClaim(
    itemId: string,
    memberId: string,
    on: boolean,
    unitIndex?: number | null,
  ): Promise<void> {
    if (!shared) return;
    const updated = await api.itemized.setClaims(shared.expense.id, itemId, {
      member_id: memberId,
      on,
      ...(unitIndex != null ? { unit_index: unitIndex } : {}),
    });
    shared = {
      ...shared,
      ...updated,
    };
  }

  async function handleSetClaims(
    itemId: string,
    memberIds: string[],
    unitIndex?: number | null,
  ): Promise<void> {
    if (!shared) return;
    const updated = await api.itemized.setClaims(shared.expense.id, itemId, {
      member_ids: memberIds,
      ...(unitIndex != null ? { unit_index: unitIndex } : {}),
    });
    shared = {
      ...shared,
      ...updated,
    };
  }

  async function copyText(text: string, field: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      copiedField = field;
      if (copyTimer) clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedField = null;
        copyTimer = null;
      }, 1800);
    } catch {
      // Clipboard may be unavailable in restricted contexts.
    }
  }
</script>

<div class="se-page">
  <!-- Minimal Top Bar -->
  <header class="se-topbar">
    <button type="button" class="se-brand" onclick={onGoHome}>
      <span class="se-logo" aria-hidden="true">S</span>
      <span class="se-brand-name">SplitWithFriends</span>
    </button>

    <div class="se-topbar-right">
      {#if currentUser}
        <span class="se-user-pill" title={currentUser.email}>
          <span
            class="se-av-xs"
            style={avatarThemeStyle(currentUser.id)}
            aria-hidden="true"
          >
            {getInitials(currentUser.name)}
          </span>
          <span class="se-user-name">{currentUser.name}</span>
        </span>
      {:else if !notFound}
        <button
          type="button"
          class="btn btn-sm"
          onclick={handleNeedIdentity}
        >
          Sign in
        </button>
      {/if}
    </div>
  </header>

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
        <!-- Context Strip -->
        <div class="se-card-context">
          <span class="se-ctx-group">{shared.group_name}</span>
          {#if payer}
            <span class="se-ctx-dot" aria-hidden="true">·</span>
            <span class="se-ctx-by">{firstName(payer.display_name)} shared this bill</span>
          {/if}
        </div>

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
                  You’ll only see this bill, not the rest of the group.
                </div>
              </div>
              <div class="se-seg" role="tablist" aria-label="Authentication mode">
                <button
                  type="button"
                  role="tab"
                  aria-selected={authMode === 'login'}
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
            </div>

            <form class="se-auth-form" onsubmit={handleAuthSubmit}>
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
              <div class="se-auth-foot">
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
                      style={avatarThemeStyle(seat.id)}
                      aria-hidden="true"
                    >
                      {getInitials(seat.display_name)}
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
                      style={avatarThemeStyle(seat.id)}
                      aria-hidden="true"
                    >
                      {getInitials(seat.display_name)}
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
          <div class="se-tapwhat">
            <Icon name="check-circle" size={14} class="se-tapwhat-ic" />
            <strong>Tap what you had</strong>
            <span>
              · tap any row to claim as {firstName(viewerMember?.display_name ?? currentUser.name)}
            </span>
          </div>
        {/if}

        <!-- Unified Receipt Component -->
        <ExpenseItems
          detail={shared}
          currentMemberId={viewerMemberId}
          canAssignOthers={false}
          canSelfClaim={Boolean(viewerMemberId)}
          variant="sheet"
          onToggleClaim={handleToggleClaim}
          onSetClaims={handleSetClaims}
          onNeedIdentity={handleNeedIdentity}
        />

        <!-- Sticky Bottom Share & Payment Bar (when identified) -->
        {#if isIdentified}
          <div class="se-sticky-foot">
            {#if payDrawerOpen && payer && hasPayerPaymentInfo && myRemainingMinor > 0}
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
                    <Icon name="x" size={13} />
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
                      Enter {formatMinor(myRemainingMinor, settleCurrency)} manually in {payerMethodLabel}
                    </span>
                  {/if}
                </div>
              </div>
            {/if}

            <div class="se-sfoot">
              <div class="se-sfoot-left">
                <div class="se-f-lbl">Your share</div>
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
                {:else if isViewerFullyPaid}
                  <span class="se-paid-badge">
                    <Icon name="check" size={13} strokeWidth={2.4} />
                    <span>Paid {payer ? firstName(payer.display_name) : ''}</span>
                  </span>
                {:else if myRemainingMinor > 0 && payer && hasPayerPaymentInfo}
                  <button
                    type="button"
                    class="btn btn-primary se-pay-btn"
                    onclick={() => (payDrawerOpen = !payDrawerOpen)}
                    aria-expanded={payDrawerOpen}
                  >
                    <span>Pay {firstName(payer.display_name)}</span>
                    <Icon
                      name={payDrawerOpen ? 'chevron-down' : 'arrow-right'}
                      size={13}
                    />
                  </button>
                {:else if myRemainingMinor > 0 && payer}
                  <span class="se-foot-tag">
                    Owe {firstName(payer.display_name)}
                  </span>
                {:else}
                  <button
                    type="button"
                    class="btn btn-primary se-pay-btn"
                    disabled
                  >
                    Tap what you had
                  </button>
                {/if}
              </div>
            </div>
          </div>
        {/if}
      </div>
    {/if}
  </main>
</div>

<style>
  .se-page {
    min-height: 100dvh;
    background: var(--bg-sidebar);
    color: var(--ink-primary);
    display: flex;
    flex-direction: column;
  }

  /* ---------- Top Bar ---------- */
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
    gap: 8px;
    font-weight: 600;
    font-size: 13.5px;
    color: var(--ink-primary);
  }

  .se-logo {
    width: 20px;
    height: 20px;
    border-radius: 5px;
    background: var(--ink-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 11px;
    font-weight: 700;
  }

  .se-topbar-right {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .se-user-pill {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    height: 28px;
    padding: 0 10px 0 4px;
    border-radius: var(--radius-full);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    max-width: 180px;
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
    font-size: 8px;
    font-weight: 600;
    flex-shrink: 0;
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px solid var(--av-ring);
  }

  /* ---------- Main Stage ---------- */
  .se-main {
    flex: 1;
    width: 100%;
    max-width: 480px;
    margin: 0 auto;
    padding: 20px 14px 36px;
    display: flex;
    flex-direction: column;
  }

  /* ---------- Centered Card ---------- */
  .se-card {
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: 12px;
    box-shadow: var(--shadow-sm);
    display: flex;
    flex-direction: column;
    overflow: clip;
  }

  .se-card-context {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 11px 18px;
    font-size: 12px;
    color: var(--ink-secondary);
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .se-ctx-group {
    font-weight: 600;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .se-ctx-dot {
    color: var(--ink-muted);
  }

  .se-ctx-by {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* ---------- Slim Inline Auth / Seat Bar ---------- */
  .se-identity {
    margin: 12px 12px 0;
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
    height: 24px;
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

  .se-auth-foot {
    display: flex;
    justify-content: flex-end;
  }

  .se-auth-submit {
    width: 100%;
    height: 32px;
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
    gap: 6px;
    margin-top: 10px;
  }

  .se-seat {
    height: 30px;
    padding: 0 11px 0 4px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: inline-flex;
    align-items: center;
    gap: 7px;
    font-size: 12.5px;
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
    width: 22px;
    height: 22px;
    border-radius: 50%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 8.5px;
    font-weight: 600;
    background: var(--av-bg);
    color: var(--av-ink);
    border: 1px solid var(--av-ring);
    flex-shrink: 0;
  }

  .se-seat-new {
    padding: 0 11px;
    color: var(--ink-secondary);
    border-style: dashed;
    border-color: var(--border-strong);
  }

  .se-seat-new:hover:not(:disabled) {
    color: var(--ink-primary);
    border-style: solid;
  }

  /* ---------- Tap Hint ---------- */
  .se-tapwhat {
    margin: 12px 12px 0;
    padding: 9px 12px;
    border-radius: 10px;
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    color: var(--ink-primary);
    flex-wrap: wrap;
  }

  .se-tapwhat :global(.se-tapwhat-ic) {
    color: var(--pos-ink);
  }

  .se-tapwhat strong {
    font-weight: 600;
  }

  .se-tapwhat span {
    color: var(--ink-muted);
  }

  /* ---------- Sticky Bottom Share Bar ---------- */
  .se-sticky-foot {
    position: sticky;
    bottom: 0;
    z-index: 15;
    background: rgba(255, 255, 255, 0.96);
    backdrop-filter: blur(8px);
    border-top: 1px solid var(--border-hairline);
  }

  .se-pay-drawer {
    padding: 10px 16px;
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
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .se-pay-close {
    width: 22px;
    height: 22px;
    border-radius: 5px;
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
    padding: 6px 8px;
    border-radius: 6px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
  }

  .se-pay-handle {
    font-size: 12.5px;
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
    padding: 12px 16px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }

  .se-sfoot-left {
    min-width: 0;
  }

  .se-f-lbl {
    font-size: 11px;
    color: var(--ink-muted);
    font-weight: 500;
  }

  .se-f-amt {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.02em;
    line-height: 1.2;
  }

  .se-f-sub {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .se-sfoot-right {
    flex-shrink: 0;
  }

  .se-pay-btn {
    height: 36px;
    padding: 0 14px;
    font-size: 13px;
    border-radius: 8px;
  }

  .se-paid-badge {
    height: 34px;
    padding: 0 12px;
    border-radius: 8px;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--pos-ink);
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  .se-foot-tag {
    font-size: 12px;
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

  @media (max-width: 480px) {
    .se-main {
      padding: 12px 10px 28px;
    }

    .se-auth-row {
      grid-template-columns: 1fr;
    }
  }
</style>
