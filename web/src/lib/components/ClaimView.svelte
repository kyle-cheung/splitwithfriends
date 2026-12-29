<script lang="ts">
  import AuthView from './AuthView.svelte';
  import Icon from './Icon.svelte';
  import ItemizedAllocator, { type AllocatorMember } from './ItemizedAllocator.svelte';
  import ItemizedTotalsSummary from './ItemizedTotalsSummary.svelte';
  import Modal from './Modal.svelte';
  import { api, APIError } from '../api/client';
  import { formatMinor, minorToInputString } from '../currency';
  import { formatQuantityMilli, QUANTITY_SCALE } from '../itemized';
  import {
    appState,
    extractErrorMessage,
    getInitials,
    PAYMENT_METHODS,
  } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    ClaimViewResponse,
    ItemizedMemberShareResponse,
    PaymentMethod,
    ResolveUnallocatedStrategy,
  } from '../types';

  interface Props {
    token: string;
    onNavigateHome?: () => void;
    onOpenInGroup?: (groupId: string, expenseId: string) => void;
  }

  let { token, onNavigateHome, onOpenInGroup }: Props = $props();

  type ClaimErrorKind = 'not_found' | 'expired' | 'revoked' | 'generic';

  let claimData = $state<ClaimViewResponse | null>(null);
  let loading = $state(true);
  let refreshing = $state(false);
  let errorKind = $state<ClaimErrorKind | null>(null);
  let errorMessage = $state('');

  // Identification state (State B)
  let claimingMemberId = $state<string | null>(null);
  let joiningNew = $state(false);
  let displayName = $state('');
  let identifyError = $state('');

  // Interactive claiming / finalization state (State C)
  let mutating = $state(false);
  let finalizing = $state(false);
  let previewExpanded = $state(false);
  let shareBarExpanded = $state(false);

  // Receipt lightbox modal state
  let receiptLightboxOpen = $state(false);
  let receiptZoomed = $state(false);

  // Payment helper copy feedback
  let copiedField = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let loadSeq = 0;

  async function loadClaim(
    claimToken: string,
    opts?: { silent?: boolean },
  ): Promise<void> {
    const seq = ++loadSeq;
    const isSilent = Boolean(opts?.silent && claimData !== null);
    if (isSilent) {
      refreshing = true;
    } else {
      loading = true;
      errorKind = null;
      errorMessage = '';
    }

    try {
      const res = await api.claim.get(claimToken);
      if (seq !== loadSeq) return;
      claimData = res;
      errorKind = null;
      errorMessage = '';
    } catch (err) {
      if (seq !== loadSeq) return;
      if (!isSilent) {
        claimData = null;
      }
      if (err instanceof APIError) {
        if (err.code === 'SHARE_LINK_NOT_FOUND' || err.status === 404) {
          errorKind = 'not_found';
          errorMessage = 'This receipt link does not exist or the URL may be incomplete.';
        } else if (err.code === 'SHARE_LINK_EXPIRED') {
          errorKind = 'expired';
          errorMessage =
            'This receipt link has expired. Ask the person who shared it to create a fresh link.';
        } else if (err.code === 'SHARE_LINK_REVOKED') {
          errorKind = 'revoked';
          errorMessage =
            'The owner disabled this receipt link. Ask them for a new link if you still need access.';
        } else {
          errorKind = 'generic';
          errorMessage = err.message || 'Could not load this receipt right now.';
        }
      } else {
        errorKind = 'generic';
        errorMessage = extractErrorMessage(err, 'Could not load this receipt right now.');
      }
      if (isSilent) {
        toast.error(errorMessage);
      }
    } finally {
      if (seq === loadSeq) {
        loading = false;
        refreshing = false;
      }
    }
  }

  $effect(() => {
    if (token) {
      previewExpanded = false;
      shareBarExpanded = false;
      receiptLightboxOpen = false;
      receiptZoomed = false;
      identifyError = '';
      void loadClaim(token);
    }
  });

  $effect(() => {
    if (appState.user && !displayName) {
      displayName = appState.user.name;
    }
  });

  $effect(() => {
    if (!receiptLightboxOpen) {
      receiptZoomed = false;
    }
  });

  // Derived view models
  let expense = $derived(claimData?.expense ?? null);
  let currency = $derived(expense?.settle_currency ?? 'USD');
  let isFinalized = $derived(expense?.allocation_status === 'finalized');
  let currentMemberId = $derived(claimData?.current_member_id || null);
  let isIdentified = $derived(Boolean(claimData?.authenticated && currentMemberId));

  let allocatorMembers = $derived<AllocatorMember[]>(
    (claimData?.participants ?? []).map((p) => ({
      id: p.id,
      display_name: p.display_name,
    })),
  );

  let myShare = $derived<ItemizedMemberShareResponse | null>(
    claimData && currentMemberId
      ? (claimData.member_shares.find((s) => s.member_id === currentMemberId) ?? null)
      : null,
  );

  let myTotalMinor = $derived(myShare?.total_minor ?? 0);
  let mySubtotalMinor = $derived(myShare?.subtotal_minor ?? 0);
  let myExtrasNetMinor = $derived(
    myShare
      ? myShare.tax_minor + myShare.tip_minor + myShare.fee_minor - myShare.discount_minor
      : 0,
  );
  let isCurrentUserPayer = $derived(
    Boolean(currentMemberId && expense && currentMemberId === expense.paid_by_member_id),
  );

  let canOpenInGroup = $derived(
    Boolean(claimData?.is_full_group_member && claimData?.group_id && expense?.id),
  );

  let previewItems = $derived.by(() => {
    const all = claimData?.items ?? [];
    if (previewExpanded || all.length <= 5) return all;
    return all.slice(0, 5);
  });

  let hiddenPreviewCount = $derived(
    claimData ? Math.max(0, claimData.items.length - previewItems.length) : 0,
  );

  // Payment helper derivations (sanitized & strictly USD-only numeric deep links)
  let payerMethod = $derived<PaymentMethod>(
    claimData?.payer_payment?.payment_method ?? '',
  );
  let payerHandle = $derived((claimData?.payer_payment?.payment_handle ?? '').trim());
  let showPaymentHelper = $derived(
    isIdentified &&
      !isCurrentUserPayer &&
      myTotalMinor > 0 &&
      payerHandle.length > 0 &&
      payerMethod !== 'cash',
  );

  function sanitizePaymentHandle(raw: string, kind: 'venmo' | 'cashapp'): string | null {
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

  let isUsdCurrency = $derived(currency.trim().toUpperCase() === 'USD');
  let cleanVenmoHandle = $derived(payerHandle.replace(/^@+/, ''));
  let cleanCashTag = $derived(payerHandle.replace(/^\$+/, ''));
  let safeVenmoHandle = $derived(sanitizePaymentHandle(payerHandle, 'venmo'));
  let safeCashTag = $derived(sanitizePaymentHandle(payerHandle, 'cashapp'));

  let majorAmountForDeepLink = $derived(
    minorToInputString(Math.max(0, myTotalMinor), currency),
  );

  let paymentMemo = $derived.by(() => {
    if (!claimData || !expense) return '';
    return `${claimData.group_name}: ${expense.title}`;
  });

  let venmoUrl = $derived.by<string | null>(() => {
    if (payerMethod !== 'venmo' || !safeVenmoHandle) return null;
    const base = `venmo://paycharge?txn=pay&recipients=${encodeURIComponent(safeVenmoHandle)}`;
    const amountPart = isUsdCurrency
      ? `&amount=${encodeURIComponent(majorAmountForDeepLink)}`
      : '';
    return `${base}${amountPart}&note=${encodeURIComponent(paymentMemo)}`;
  });

  let cashAppUrl = $derived.by<string | null>(() => {
    if (payerMethod !== 'cashapp' || !safeCashTag) return null;
    const base = `https://cash.app/$${encodeURIComponent(safeCashTag)}`;
    return isUsdCurrency
      ? `${base}/${encodeURIComponent(majorAmountForDeepLink)}`
      : base;
  });

  let formattedPayerHandle = $derived.by(() => {
    if (payerMethod === 'venmo') return `@${cleanVenmoHandle}`;
    if (payerMethod === 'cashapp') return `$${cleanCashTag}`;
    return payerHandle;
  });

  let payerMethodLabel = $derived(
    payerMethod ? (PAYMENT_METHODS[payerMethod]?.label ?? payerMethod) : 'Payment',
  );

  let copyHandleLabel = $derived.by(() => {
    if (payerMethod === 'etransfer') return 'Copy email';
    if (payerMethod === 'cashapp') return 'Copy $Cashtag';
    return 'Copy handle';
  });

  function formatExpenseDate(dateStr: string): string {
    if (!dateStr) return '';
    const match = dateStr.match(/^(\d{4})-(\d{2})-(\d{2})/);
    if (!match) return dateStr;
    const year = Number(match[1]);
    const month = Number(match[2]) - 1;
    const day = Number(match[3]);
    const dt = new Date(Date.UTC(year, month, day));
    if (Number.isNaN(dt.getTime())) return dateStr;
    const nowYear = new Date().getUTCFullYear();
    return new Intl.DateTimeFormat('en-US', {
      month: 'short',
      day: 'numeric',
      ...(year !== nowYear ? { year: 'numeric' } : {}),
      timeZone: 'UTC',
    }).format(dt);
  }

  function formatShareBreakdownLine(share: ItemizedMemberShareResponse | null): string {
    if (!share || (share.subtotal_minor === 0 && share.total_minor === 0)) {
      return isFinalized ? 'No items assigned to you' : 'Tap items above to claim';
    }
    const itemsPart = `Items ${formatMinor(share.subtotal_minor, currency)}`;
    const extrasNet = share.tax_minor + share.tip_minor + share.fee_minor - share.discount_minor;
    if (extrasNet === 0) return itemsPart;

    const labels: string[] = [];
    if (share.tax_minor > 0) labels.push('Tax');
    if (share.tip_minor > 0) labels.push('Tip');
    if (share.fee_minor > 0) labels.push('Fee');
    if (share.discount_minor > 0 && labels.length === 0) labels.push('Discount');

    const labelStr = labels.length > 0 ? labels.join('/') : 'Extras';
    const sign = extrasNet > 0 ? '+' : '-';
    return `${itemsPart} ${sign} ${labelStr} ${formatMinor(Math.abs(extrasNet), currency)}`;
  }

  async function copyText(text: string, key: string): Promise<void> {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const el = document.createElement('textarea');
      el.value = text;
      el.style.position = 'fixed';
      el.style.opacity = '0';
      document.body.appendChild(el);
      el.select();
      document.execCommand('copy');
      document.body.removeChild(el);
    }
    copiedField = key;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copiedField = null;
    }, 1800);
  }

  async function handleAuthenticated(): Promise<void> {
    if (appState.user && !displayName) {
      displayName = appState.user.name;
    }
    await loadClaim(token);
  }

  async function handleClaimSeat(memberId: string, memberName: string): Promise<void> {
    if (claimingMemberId || joiningNew) return;
    claimingMemberId = memberId;
    identifyError = '';
    try {
      const res = await api.claim.identify(token, { claim_member_id: memberId });
      await loadClaim(token, { silent: true });
      toast.success(`Claimed ${res.member.display_name}'s seat — tap your items below`);
    } catch (err) {
      if (err instanceof APIError && err.code === 'SEAT_ALREADY_CLAIMED') {
        identifyError = `${memberName}'s seat was just claimed. Pick another seat or join with your name.`;
        await loadClaim(token, { silent: true });
      } else {
        identifyError = extractErrorMessage(err, `Could not claim ${memberName}'s seat.`);
      }
    } finally {
      claimingMemberId = null;
    }
  }

  async function handleJoinAsSelf(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (claimingMemberId || joiningNew) return;

    const trimmed = displayName.trim();
    if (!trimmed) {
      identifyError = 'Please enter how your name should appear on this receipt.';
      return;
    }

    joiningNew = true;
    identifyError = '';
    try {
      const res = await api.claim.identify(token, { display_name: trimmed });
      await loadClaim(token, { silent: true });
      toast.success(`Welcome, ${res.member.display_name}! Tap items below to claim.`);
    } catch (err) {
      identifyError = extractErrorMessage(err, 'Could not join this receipt.');
    } finally {
      joiningNew = false;
    }
  }

  async function runClaimMutation(
    fn: () => Promise<ClaimViewResponse>,
  ): Promise<void> {
    if (mutating || finalizing) return;
    mutating = true;
    try {
      claimData = await fn();
    } catch (err) {
      if (err instanceof APIError && err.code === 'OVER_ALLOCATED') {
        toast.error(
          'Someone else just claimed part of that item — refreshed with the latest claims.',
        );
        await loadClaim(token, { silent: true });
      } else if (err instanceof APIError && err.code === 'EXPENSE_ALREADY_FINALIZED') {
        toast.info('This receipt was just finalized — showing final shares.');
        await loadClaim(token, { silent: true });
      } else {
        toast.error(extractErrorMessage(err, 'Could not update claim'));
      }
    } finally {
      mutating = false;
    }
  }

  async function handleFinalize(
    strategy: ResolveUnallocatedStrategy,
    fallbackMemberId?: string,
  ): Promise<void> {
    if (finalizing || mutating) return;
    finalizing = true;
    try {
      claimData = await api.claim.finalize(token, {
        resolve_unallocated: strategy,
        ...(fallbackMemberId ? { fallback_member_id: fallbackMemberId } : {}),
      });
      toast.success('Receipt finalized — shares are locked');
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not finalize receipt'));
      await loadClaim(token, { silent: true });
    } finally {
      finalizing = false;
    }
  }

  function handleOpenInGroup(): void {
    if (!claimData?.is_full_group_member || !claimData.group_id || !expense) return;
    onOpenInGroup?.(claimData.group_id, expense.id);
  }
</script>

<div class="claim-shell {isIdentified ? 'has-sticky-bar' : ''}">
  <div class="claim-container">
    <!-- Top Brand Bar -->
    <header class="claim-topbar">
      <div class="claim-brand">
        <span class="brand-mark" aria-hidden="true">
          <Icon name="scale" size={13} strokeWidth={2.1} />
        </span>
        <span class="brand-name">SplitWithFriends</span>
      </div>

      {#if canOpenInGroup && claimData}
        <button
          type="button"
          class="open-group-btn"
          onclick={handleOpenInGroup}
        >
          <span class="open-group-text">Open in {claimData.group_name}</span>
          <Icon name="arrow-right" size={13} />
        </button>
      {:else if claimData?.authenticated && appState.user}
        <div class="user-chip" title="Signed in as {appState.user.name}">
          <span class="user-chip-avatar">{getInitials(appState.user.name)}</span>
          <span class="user-chip-name">{appState.user.name}</span>
        </div>
      {/if}
    </header>

    {#if loading}
      <!-- Skeleton Loading State -->
      <div class="claim-card skeleton-card" role="status" aria-label="Loading receipt">
        <div class="sk-row">
          <div class="sk-pill"></div>
          <div class="sk-pill wide"></div>
        </div>
        <div class="sk-title"></div>
        <div class="sk-sub"></div>
      </div>

      <div class="claim-card skeleton-card">
        <div class="sk-item"></div>
        <div class="sk-item"></div>
        <div class="sk-item short"></div>
      </div>
    {:else if errorKind || !claimData || !expense}
      <!-- Distinct Error States -->
      <section class="claim-card state-card" aria-live="polite">
        <span class="state-icon {errorKind === 'expired' ? 'warn' : 'error'}">
          <Icon
            name={errorKind === 'expired' ? 'alert-triangle' : 'alert-circle'}
            size={19}
          />
        </span>

        <h1 class="state-heading">
          {#if errorKind === 'not_found'}
            Link not found
          {:else if errorKind === 'expired'}
            This receipt link has expired
          {:else if errorKind === 'revoked'}
            This receipt link was revoked
          {:else}
            Couldn't load receipt
          {/if}
        </h1>

        <p class="state-copy">
          {errorMessage || 'This receipt link is unavailable.'}
        </p>

        <div class="state-actions">
          {#if errorKind === 'generic'}
            <button
              type="button"
              class="btn btn-primary claim-cta"
              onclick={() => void loadClaim(token)}
            >
              <Icon name="refresh" size={14} />
              <span>Retry</span>
            </button>
          {/if}

          {#if onNavigateHome}
            <button
              type="button"
              class="btn {errorKind === 'generic' ? '' : 'btn-primary'} claim-cta"
              onclick={onNavigateHome}
            >
              Go to SplitWithFriends
            </button>
          {/if}
        </div>
      </section>
    {:else}
      <!-- Receipt Header Card -->
      <section class="claim-card receipt-head-card" aria-label="Receipt summary">
        <div class="rh-badges">
          <span class="rh-group-pill" title={claimData.group_name}>
            <Icon name="receipt" size={11} />
            <span class="rh-group-pill-text">{claimData.group_name}</span>
          </span>

          {#if isFinalized}
            <span class="rh-status-badge finalized">
              <Icon name="check" size={11} strokeWidth={2.4} />
              <span>Finalized</span>
            </span>
          {:else if claimData.progress.unallocated_items === 0}
            <span class="rh-status-badge ready">
              <Icon name="check-circle" size={11} />
              <span>All items claimed · awaiting finalization</span>
            </span>
          {:else}
            <span class="rh-status-badge open">
              Claiming open · {claimData.progress.unallocated_items}
              {claimData.progress.unallocated_items === 1 ? 'item' : 'items'} left
            </span>
          {/if}
        </div>

        <div class="rh-main">
          <div class="rh-title-block">
            <h1 class="rh-title">{expense.title}</h1>
            <div class="rh-meta">
              {#if expense.expense_date}
                <span>{formatExpenseDate(expense.expense_date)}</span>
                <span class="rh-dot" aria-hidden="true">·</span>
              {/if}
              <span>Paid by <strong>{expense.paid_by_name}</strong></span>
            </div>
          </div>

          <div class="rh-total-block">
            <span class="rh-total mono-num">
              {formatMinor(expense.settle_amount_minor, currency)}
            </span>
            <span class="rh-currency mono-num">{currency}</span>
          </div>
        </div>

        {#if claimData.receipt_image_url}
          <div class="rh-receipt-row">
            <button
              type="button"
              class="receipt-thumb-btn"
              onclick={() => (receiptLightboxOpen = true)}
            >
              <img
                src={claimData.receipt_image_url}
                alt="Receipt thumbnail for {expense.title}"
                class="receipt-thumb-img"
                loading="lazy"
              />
              <span class="receipt-thumb-copy">
                <span class="receipt-thumb-title">View receipt</span>
                <span class="receipt-thumb-sub">Tap to inspect original photo</span>
              </span>
              <span class="receipt-thumb-icon" aria-hidden="true">
                <Icon name="image" size={15} />
              </span>
            </button>
          </div>
        {/if}
      </section>

      <!-- STATE A: Signed Out -->
      {#if !claimData.authenticated}
        <!-- Read-Only Receipt Preview Card -->
        <section class="claim-card preview-items-card" aria-label="Receipt items preview">
          <div class="section-head">
            <h2 class="section-title">
              Items on this receipt
              <span class="section-count mono-num">({claimData.items.length})</span>
            </h2>
            <span class="preview-ro-pill">Preview</span>
          </div>

          {#if claimData.items.length === 0}
            <p class="empty-items-copy">No line items listed yet.</p>
          {:else}
            <ul class="preview-item-list">
              {#each previewItems as item (item.id)}
                <li class="preview-item-row">
                  <div class="preview-item-left">
                    {#if item.quantity_milli !== QUANTITY_SCALE}
                      <span class="preview-qty mono-num">
                        {formatQuantityMilli(item.quantity_milli)}×
                      </span>
                    {/if}
                    <span class="preview-desc">{item.description}</span>
                  </div>
                  <span class="preview-amt mono-num">
                    {formatMinor(item.amount_minor, currency)}
                  </span>
                </li>
              {/each}
            </ul>

            {#if hiddenPreviewCount > 0}
              <button
                type="button"
                class="preview-expand-btn"
                onclick={() => (previewExpanded = true)}
              >
                Show {hiddenPreviewCount} more {hiddenPreviewCount === 1 ? 'item' : 'items'}
              </button>
            {:else if claimData.items.length > 5 && previewExpanded}
              <button
                type="button"
                class="preview-expand-btn"
                onclick={() => (previewExpanded = false)}
              >
                Show fewer items
              </button>
            {/if}

            <div class="preview-totals">
              <div class="preview-total-line">
                <span>Subtotal</span>
                <span class="mono-num">{formatMinor(expense.subtotal_minor, currency)}</span>
              </div>
              {#if expense.tax_minor > 0}
                <div class="preview-total-line">
                  <span>Tax</span>
                  <span class="mono-num">{formatMinor(expense.tax_minor, currency)}</span>
                </div>
              {/if}
              {#if expense.tip_minor > 0}
                <div class="preview-total-line">
                  <span>Tip</span>
                  <span class="mono-num">{formatMinor(expense.tip_minor, currency)}</span>
                </div>
              {/if}
              {#if expense.fee_minor > 0}
                <div class="preview-total-line">
                  <span>Fees</span>
                  <span class="mono-num">{formatMinor(expense.fee_minor, currency)}</span>
                </div>
              {/if}
              {#if expense.discount_minor > 0}
                <div class="preview-total-line">
                  <span>Discount</span>
                  <span class="text-pos mono-num">
                    -{formatMinor(expense.discount_minor, currency)}
                  </span>
                </div>
              {/if}
            </div>
          {/if}
        </section>

        <!-- Embedded AuthView -->
        <div class="claim-auth-wrap">
          <AuthView
            embedded
            initialMode="register"
            subtitle="Sign in or create a free account to claim your items on {expense.title}"
            onAuthenticated={handleAuthenticated}
          />
        </div>

      <!-- STATE B: Signed In, Not Yet Identified -->
      {:else if !currentMemberId}
        <section class="claim-card identify-card" aria-label="Identify yourself">
          <div class="identify-head">
            <h2 class="identify-title">Who are you on this receipt?</h2>
            <p class="identify-sub">
              {#if claimData.unclaimed_members.length > 0}
                Tap your name if you're already listed, or join with your own name below.
              {:else}
                Confirm your display name to start claiming your items on this receipt.
              {/if}
            </p>
          </div>

          {#if identifyError}
            <div class="claim-alert-error" role="alert">
              <Icon name="alert-circle" size={14} />
              <span>{identifyError}</span>
            </div>
          {/if}

          {#if claimData.unclaimed_members.length > 0}
            <div class="seat-list">
              {#each claimData.unclaimed_members as member (member.id)}
                <button
                  type="button"
                  class="seat-card"
                  disabled={Boolean(claimingMemberId) || joiningNew}
                  onclick={() => void handleClaimSeat(member.id, member.display_name)}
                >
                  <span class="seat-avatar">{getInitials(member.display_name)}</span>
                  <span class="seat-copy">
                    <span class="seat-title">
                      {claimingMemberId === member.id
                        ? `Claiming ${member.display_name}'s seat…`
                        : `Claim seat: ${member.display_name}`}
                    </span>
                    <span class="seat-desc">Keep any items already assigned to this name</span>
                  </span>
                  <span class="seat-arrow" aria-hidden="true">
                    <Icon name="arrow-right" size={14} />
                  </span>
                </button>
              {/each}
            </div>

            <div class="or-divider" aria-hidden="true">
              <span>or</span>
            </div>
          {/if}

          <form class="identify-form" onsubmit={handleJoinAsSelf} novalidate>
            <div class="field">
              <label class="field-label" for="claim-display-name">Display name</label>
              <input
                id="claim-display-name"
                class="input claim-input"
                type="text"
                bind:value={displayName}
                placeholder="Your name"
                maxlength={60}
                required
                disabled={joiningNew || Boolean(claimingMemberId)}
              />
            </div>

            <button
              type="submit"
              class="btn btn-primary claim-cta"
              disabled={joiningNew || Boolean(claimingMemberId)}
            >
              {#if joiningNew}
                Joining receipt…
              {:else if claimData.unclaimed_members.length > 0}
                I'm someone else — join as {displayName.trim() || appState.user?.name || 'me'}
              {:else}
                Continue as {displayName.trim() || appState.user?.name || 'me'}
              {/if}
            </button>
          </form>
        </section>

      <!-- STATE C: Signed In & Identified — 1-Tap Collaborative Claiming -->
      {:else}
        <!-- Line Items Section -->
        <section class="claim-section" aria-label="Claim your items">
          <div class="claim-section-bar">
            <div class="claim-section-title-wrap">
              <h2 class="section-title">
                {isFinalized ? 'Finalized items' : 'Tap what you had'}
              </h2>
              <span class="section-sub mono-num">
                {claimData.progress.total_items - claimData.progress.unallocated_items}/{claimData.progress.total_items} claimed
              </span>
            </div>

            <button
              type="button"
              class="refresh-btn"
              disabled={refreshing || mutating || finalizing}
              aria-label="Refresh claims"
              title="Refresh latest claims"
              onclick={() => void loadClaim(token, { silent: true })}
            >
              <Icon name="refresh" size={13} class={refreshing ? 'spin' : ''} />
              <span>{refreshing ? 'Syncing…' : 'Refresh'}</span>
            </button>
          </div>

          <div class="claim-allocator-wrap">
            <ItemizedAllocator
              items={claimData.items}
              members={allocatorMembers}
              {currency}
              {currentMemberId}
              mode="self-claim"
              readonly={isFinalized}
              busy={mutating || finalizing}
              onToggleSelfClaim={(itemId) =>
                runClaimMutation(() =>
                  api.claim.allocate(token, { action: 'toggle_self', item_id: itemId }),
                )}
              onCreateAllocation={(itemId, quantityMilli, memberIds) =>
                runClaimMutation(() =>
                  api.claim.allocate(token, {
                    item_id: itemId,
                    quantity_milli: quantityMilli,
                    member_ids: memberIds,
                  }),
                )}
              onJoinAllocation={(allocationId) =>
                runClaimMutation(() =>
                  api.claim.updateAllocation(token, allocationId, { action: 'join' }),
                )}
              onLeaveAllocation={(allocationId) =>
                runClaimMutation(() =>
                  api.claim.updateAllocation(token, allocationId, { action: 'leave' }),
                )}
              onUpdateAllocation={(allocationId, quantityMilli, memberIds) =>
                runClaimMutation(() =>
                  api.claim.updateAllocation(token, allocationId, {
                    quantity_milli: quantityMilli,
                    member_ids: memberIds,
                  }),
                )}
              onDeleteAllocation={(allocationId) =>
                runClaimMutation(() =>
                  api.claim.deleteAllocation(token, allocationId),
                )}
            />
          </div>
        </section>

        <!-- Totals & Live Shares Summary -->
        <section class="claim-section" aria-label="Receipt breakdown">
          <ItemizedTotalsSummary
            {currency}
            subtotalMinor={expense.subtotal_minor}
            taxMinor={expense.tax_minor}
            tipMinor={expense.tip_minor}
            feeMinor={expense.fee_minor}
            discountMinor={expense.discount_minor}
            totalMinor={expense.settle_amount_minor}
            extraChargeMode={expense.extra_charge_mode}
            memberShares={claimData.member_shares}
            unallocatedTotalMinor={claimData.progress.unallocated_total_minor}
            isComplete={claimData.progress.is_complete}
            allocationStatus={expense.allocation_status}
            {currentMemberId}
            readonly={true}
          />
        </section>

        <!-- Creator Finalization Card -->
        {#if claimData.can_finalize && !isFinalized}
          <section class="claim-card finalize-card" aria-label="Finalize receipt">
            <div class="finalize-head">
              <span class="finalize-eyebrow">Receipt host controls</span>
              <h2 class="finalize-title">
                {claimData.progress.unallocated_items === 0
                  ? 'Ready to finalize'
                  : 'Resolve remaining & finalize'}
              </h2>
            </div>

            {#if claimData.progress.unallocated_items === 0}
              <p class="finalize-copy">
                All items are claimed. Finalize to lock everyone's exact share and update balances.
              </p>
              <button
                type="button"
                class="btn btn-primary claim-cta"
                disabled={finalizing || mutating}
                onclick={() => void handleFinalize('none')}
              >
                <Icon name="check-circle" size={15} />
                <span>{finalizing ? 'Finalizing…' : 'Finalize expense'}</span>
              </button>
            {:else}
              <p class="finalize-copy warn">
                {claimData.progress.unallocated_items}
                {claimData.progress.unallocated_items === 1 ? 'item still has' : 'items still have'}
                unclaimed quantity
                {#if claimData.progress.unallocated_total_minor > 0}
                  (<span class="mono-num">{formatMinor(claimData.progress.unallocated_total_minor, currency)}</span>)
                {/if}.
                Finish claiming above, or resolve the remainder now:
              </p>
              <div class="finalize-actions">
                <button
                  type="button"
                  class="btn btn-primary claim-cta"
                  disabled={finalizing || mutating}
                  onclick={() => void handleFinalize('split_equally')}
                >
                  {finalizing ? 'Finalizing…' : 'Split remaining equally'}
                </button>
                <button
                  type="button"
                  class="btn claim-cta"
                  disabled={finalizing || mutating}
                  onclick={() =>
                    void handleFinalize('assign_to_member', expense.paid_by_member_id)}
                >
                  Assign remaining to {expense.paid_by_name}
                </button>
              </div>
            {/if}
          </section>
        {/if}

        <!-- Payer Payment Helper Card -->
        {#if showPaymentHelper}
          <section class="claim-card pay-card" aria-label="Payment details">
            <div class="pay-head">
              <div class="pay-title-wrap">
                <h2 class="pay-title">Pay {expense.paid_by_name}</h2>
                <span class="pay-amount mono-num">
                  {formatMinor(myTotalMinor, currency)}
                </span>
              </div>
              <span class="pay-status-chip {isFinalized ? 'finalized' : 'provisional'}">
                {isFinalized ? 'Finalized share' : 'Provisional until finalized'}
              </span>
            </div>

            <div class="pay-handle-box">
              <div class="pay-handle-meta">
                <span class="pay-method-badge">{payerMethodLabel}</span>
                <span class="pay-handle mono-num">{formattedPayerHandle}</span>
              </div>

              <div class="pay-actions">
                {#if payerMethod === 'venmo' && venmoUrl}
                  <a href={venmoUrl} class="btn btn-primary pay-btn">
                    Open Venmo
                  </a>
                {:else if payerMethod === 'cashapp' && cashAppUrl}
                  <a
                    href={cashAppUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    class="btn btn-primary pay-btn"
                  >
                    Open Cash App
                  </a>
                {/if}

                <button
                  type="button"
                  class="btn pay-btn"
                  onclick={() => void copyText(formattedPayerHandle, 'handle')}
                >
                  <Icon name={copiedField === 'handle' ? 'check' : 'copy'} size={13} />
                  <span>{copiedField === 'handle' ? 'Copied' : copyHandleLabel}</span>
                </button>
              </div>

              {#if (payerMethod === 'venmo' || payerMethod === 'cashapp') && !isUsdCurrency}
                <div class="pay-note warn">
                  <Icon name="info" size={13} />
                  <span>
                    Currency is {currency} — enter the converted USD amount in
                    {payerMethod === 'venmo' ? 'Venmo' : 'Cash App'}.
                  </span>
                </div>
              {/if}

              {#if (payerMethod === 'venmo' && !venmoUrl) || (payerMethod === 'cashapp' && !cashAppUrl)}
                <div class="pay-note warn">
                  <Icon name="alert-circle" size={13} />
                  <span>Handle contains unsupported characters for a direct app link.</span>
                </div>
              {/if}

              {#if payerMethod === 'etransfer'}
                <div class="pay-memo-row">
                  <span class="pay-memo-label">Memo:</span>
                  <span class="pay-memo-text">{paymentMemo}</span>
                  <button
                    type="button"
                    class="pay-memo-copy"
                    onclick={() => void copyText(paymentMemo, 'memo')}
                  >
                    {copiedField === 'memo' ? 'Copied' : 'Copy'}
                  </button>
                </div>
              {/if}
            </div>
          </section>
        {/if}
      {/if}
    {/if}
  </div>

  <!-- Sticky Mobile Bottom Share Bar (State C) -->
  {#if isIdentified && claimData && expense}
    <div class="sticky-share-dock" role="region" aria-label="Your share summary">
      <div class="sticky-share-inner">
        {#if shareBarExpanded && myShare && myTotalMinor > 0}
          <div class="sticky-breakdown">
            <div class="sb-line">
              <span>Claimed items</span>
              <span class="mono-num">{formatMinor(mySubtotalMinor, currency)}</span>
            </div>
            {#if myShare.tax_minor > 0}
              <div class="sb-line">
                <span>Tax ({expense.extra_charge_mode === 'equal' ? 'equal' : 'proportional'})</span>
                <span class="mono-num">+{formatMinor(myShare.tax_minor, currency)}</span>
              </div>
            {/if}
            {#if myShare.tip_minor > 0}
              <div class="sb-line">
                <span>Tip</span>
                <span class="mono-num">+{formatMinor(myShare.tip_minor, currency)}</span>
              </div>
            {/if}
            {#if myShare.fee_minor > 0}
              <div class="sb-line">
                <span>Fees</span>
                <span class="mono-num">+{formatMinor(myShare.fee_minor, currency)}</span>
              </div>
            {/if}
            {#if myShare.discount_minor > 0}
              <div class="sb-line">
                <span>Discount</span>
                <span class="text-pos mono-num">-{formatMinor(myShare.discount_minor, currency)}</span>
              </div>
            {/if}
          </div>
        {/if}

        <button
          type="button"
          class="sticky-share-trigger"
          aria-expanded={shareBarExpanded}
          onclick={() => {
            if (myShare && myTotalMinor > 0) {
              shareBarExpanded = !shareBarExpanded;
            }
          }}
        >
          <div class="sticky-left">
            <div class="sticky-label-row">
              <span class="sticky-label">Your share</span>
              <span class="sticky-chip {isFinalized ? 'finalized' : 'provisional'}">
                {isFinalized ? 'Finalized' : 'Provisional'}
              </span>
              {#if isCurrentUserPayer}
                <span class="sticky-payer-chip">You paid</span>
              {/if}
            </div>
            <div class="sticky-sub-row">
              <span class="sticky-sub mono-num">
                {formatShareBreakdownLine(myShare)}
              </span>
              {#if myShare && myTotalMinor > 0 && myExtrasNetMinor !== 0}
                <Icon
                  name={shareBarExpanded ? 'chevron-down' : 'chevron-up'}
                  size={12}
                  class="sticky-chev"
                />
              {/if}
            </div>
          </div>

          <div class="sticky-right">
            <span class="sticky-total mono-num">
              {formatMinor(myTotalMinor, currency)}
            </span>
          </div>
        </button>
      </div>
    </div>
  {/if}

  <!-- Receipt Image Lightbox Modal -->
  {#if claimData?.receipt_image_url && expense}
    <Modal
      open={receiptLightboxOpen}
      onClose={() => (receiptLightboxOpen = false)}
      size="lg"
      title={expense.title}
      subtitle="Original receipt photo"
    >
      {#snippet headerExtra()}
        <button
          type="button"
          class="btn btn-sm"
          onclick={() => (receiptZoomed = !receiptZoomed)}
        >
          {receiptZoomed ? 'Fit' : 'Zoom 2×'}
        </button>
      {/snippet}

      <div class="lightbox-stage {receiptZoomed ? 'zoomed' : ''}">
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <img
          src={claimData.receipt_image_url}
          alt="Original receipt for {expense.title}"
          class="lightbox-img"
          onclick={() => (receiptZoomed = !receiptZoomed)}
        />
      </div>
    </Modal>
  {/if}
</div>

<style>
  .claim-shell {
    min-height: 100%;
    width: 100%;
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 16px 14px 40px;
  }

  .claim-shell.has-sticky-bar {
    padding-bottom: calc(108px + env(safe-area-inset-bottom, 0px));
  }

  .claim-container {
    width: 100%;
    max-width: 520px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  /* Top Brand Bar */
  .claim-topbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    min-height: 36px;
    padding: 2px 2px 4px;
  }

  .claim-brand {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
  }

  .brand-mark {
    width: 22px;
    height: 22px;
    border-radius: var(--radius-sm);
    background: var(--action-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .brand-name {
    font-size: 13.5px;
    font-weight: 600;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
  }

  .open-group-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 30px;
    max-width: 230px;
    padding: 0 10px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .open-group-btn:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .open-group-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .user-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    max-width: 180px;
    padding: 0 9px 0 4px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
  }

  .user-chip-avatar {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: var(--bg-subtle);
    color: var(--ink-primary);
    font-size: 10px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .user-chip-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* Base Card */
  .claim-card {
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    padding: 16px;
    box-shadow: var(--shadow-xs);
    min-width: 0;
  }

  /* Skeleton Loading */
  .skeleton-card {
    display: flex;
    flex-direction: column;
    gap: 10px;
    animation: claimPulse 1.4s ease-in-out infinite;
  }

  .sk-row {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .sk-pill {
    width: 84px;
    height: 20px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
  }

  .sk-pill.wide {
    width: 140px;
  }

  .sk-title {
    width: 68%;
    height: 22px;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
  }

  .sk-sub {
    width: 46%;
    height: 14px;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
  }

  .sk-item {
    width: 100%;
    height: 44px;
    border-radius: var(--radius-md);
    background: var(--bg-subtle);
  }

  .sk-item.short {
    width: 75%;
  }

  @keyframes claimPulse {
    0%,
    100% {
      opacity: 0.6;
    }
    50% {
      opacity: 1;
    }
  }

  /* Error States */
  .state-card {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 10px;
    padding: 28px 20px;
  }

  .state-icon {
    width: 40px;
    height: 40px;
    border-radius: var(--radius-full);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .state-icon.error {
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
  }

  .state-icon.warn {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  .state-heading {
    font-size: 16px;
    font-weight: 600;
    letter-spacing: -0.02em;
    color: var(--ink-primary);
  }

  .state-copy {
    font-size: 13px;
    color: var(--ink-secondary);
    line-height: 1.5;
    max-width: 340px;
  }

  .state-actions {
    width: 100%;
    max-width: 280px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 4px;
  }

  /* Receipt Header Card */
  .receipt-head-card {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .rh-badges {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 6px;
  }

  .rh-group-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    max-width: 220px;
    padding: 0 8px;
    border-radius: var(--radius-full);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
  }

  .rh-group-pill-text {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .rh-status-badge {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-height: 22px;
    padding: 2px 8px;
    border-radius: var(--radius-full);
    font-size: 11px;
    font-weight: 600;
    line-height: 1.3;
  }

  .rh-status-badge.open {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  .rh-status-badge.ready {
    background: var(--bg-selected);
    border: 1px solid var(--border-selected);
    color: var(--focus-ring);
  }

  .rh-status-badge.finalized {
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
  }

  .rh-main {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
  }

  .rh-title-block {
    min-width: 0;
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .rh-title {
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.025em;
    color: var(--ink-primary);
    line-height: 1.25;
    overflow-wrap: anywhere;
  }

  .rh-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    font-size: 12.5px;
    color: var(--ink-secondary);
  }

  .rh-meta strong {
    font-weight: 500;
    color: var(--ink-primary);
  }

  .rh-dot {
    color: var(--ink-muted);
  }

  .rh-total-block {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    flex-shrink: 0;
    gap: 1px;
  }

  .rh-total {
    font-size: 20px;
    font-weight: 600;
    color: var(--ink-primary);
    line-height: 1.15;
  }

  .rh-currency {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }

  /* Receipt Thumbnail Trigger */
  .rh-receipt-row {
    padding-top: 10px;
    border-top: 1px solid var(--border-subtle);
  }

  .receipt-thumb-btn {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 10px 7px 7px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    text-align: left;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease;
  }

  .receipt-thumb-btn:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .receipt-thumb-img {
    width: 36px;
    height: 36px;
    border-radius: var(--radius-xs);
    object-fit: cover;
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    flex-shrink: 0;
  }

  .receipt-thumb-copy {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .receipt-thumb-title {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .receipt-thumb-sub {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .receipt-thumb-icon {
    color: var(--ink-secondary);
    display: inline-flex;
    flex-shrink: 0;
  }

  /* State A: Signed-out Preview */
  .preview-items-card {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .section-title {
    font-size: 13px;
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--ink-primary);
  }

  .section-count {
    font-weight: 500;
    color: var(--ink-muted);
    margin-left: 3px;
  }

  .preview-ro-pill {
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-full);
    padding: 1px 7px;
  }

  .empty-items-copy {
    font-size: 12.5px;
    color: var(--ink-muted);
  }

  .preview-item-list {
    list-style: none;
    display: flex;
    flex-direction: column;
    border-top: 1px solid var(--border-subtle);
  }

  .preview-item-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border-subtle);
    font-size: 12.5px;
  }

  .preview-item-left {
    display: flex;
    align-items: baseline;
    gap: 6px;
    min-width: 0;
    flex: 1;
  }

  .preview-qty {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    border-radius: var(--radius-xs);
    padding: 0 5px;
    flex-shrink: 0;
  }

  .preview-desc {
    color: var(--ink-primary);
    overflow-wrap: anywhere;
  }

  .preview-amt {
    font-weight: 500;
    color: var(--ink-primary);
    flex-shrink: 0;
  }

  .preview-expand-btn {
    align-self: flex-start;
    font-size: 12px;
    font-weight: 500;
    color: var(--focus-ring);
    padding: 2px 0;
  }

  .preview-expand-btn:hover {
    text-decoration: underline;
  }

  .preview-totals {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding-top: 4px;
  }

  .preview-total-line {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .claim-auth-wrap {
    width: 100%;
  }

  /* State B: Identify Card */
  .identify-card {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .identify-head {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .identify-title {
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
  }

  .identify-sub {
    font-size: 12.5px;
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .claim-alert-error {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
    line-height: 1.4;
  }

  .seat-list {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .seat-card {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    text-align: left;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .seat-card:hover:not(:disabled) {
    background: var(--bg-sidebar);
    border-color: var(--border-strong);
    box-shadow: var(--shadow-xs);
  }

  .seat-avatar {
    width: 34px;
    height: 34px;
    border-radius: 50%;
    background: var(--bg-subtle);
    border: 1px dashed var(--border-strong);
    color: var(--ink-primary);
    font-size: 11px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .seat-copy {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .seat-title {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow-wrap: anywhere;
  }

  .seat-desc {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .seat-arrow {
    color: var(--ink-muted);
    display: inline-flex;
    flex-shrink: 0;
  }

  .seat-card:hover .seat-arrow {
    color: var(--ink-primary);
  }

  .or-divider {
    display: flex;
    align-items: center;
    gap: 10px;
    color: var(--ink-muted);
    font-size: 11.5px;
  }

  .or-divider::before,
  .or-divider::after {
    content: '';
    flex: 1;
    height: 1px;
    background: var(--border-hairline);
  }

  .identify-form {
    display: flex;
    flex-direction: column;
    gap: 11px;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .field-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .claim-input {
    height: 38px;
  }

  .claim-cta {
    width: 100%;
    min-height: 38px;
    height: auto;
    padding: 8px 14px;
    font-size: 13px;
    white-space: normal;
    text-align: center;
  }

  /* State C: Claiming Section */
  .claim-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }

  .claim-section-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 0 2px;
  }

  .claim-section-title-wrap {
    display: inline-flex;
    align-items: baseline;
    gap: 8px;
  }

  .section-sub {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .refresh-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .refresh-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .refresh-btn :global(.spin) {
    animation: claimSpin 750ms linear infinite;
  }

  @keyframes claimSpin {
    from {
      transform: rotate(0deg);
    }
    to {
      transform: rotate(360deg);
    }
  }

  /* Creator Finalization Card */
  .finalize-card {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .finalize-head {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .finalize-eyebrow {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }

  .finalize-title {
    font-size: 14px;
    font-weight: 600;
    color: var(--ink-primary);
    letter-spacing: -0.01em;
  }

  .finalize-copy {
    font-size: 12.5px;
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .finalize-copy.warn {
    color: var(--warn-ink);
  }

  .finalize-actions {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  /* Payer Payment Helper Card */
  .pay-card {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .pay-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }

  .pay-title-wrap {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .pay-title {
    font-size: 14px;
    font-weight: 600;
    color: var(--ink-primary);
    letter-spacing: -0.01em;
  }

  .pay-amount {
    font-size: 16px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .pay-status-chip {
    display: inline-flex;
    align-items: center;
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-full);
    font-size: 11px;
    font-weight: 500;
    white-space: nowrap;
  }

  .pay-status-chip.finalized {
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
  }

  .pay-status-chip.provisional {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  .pay-handle-box {
    padding: 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .pay-handle-meta {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 6px;
  }

  .pay-method-badge {
    font-size: 11px;
    font-weight: 600;
    color: var(--ink-secondary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-full);
    padding: 2px 8px;
  }

  .pay-handle {
    font-size: 13px;
    font-weight: 600;
    color: var(--ink-primary);
    word-break: break-all;
  }

  .pay-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .pay-btn {
    flex: 1 1 130px;
    min-height: 36px;
    height: auto;
    padding: 6px 12px;
    font-size: 12.5px;
  }

  .pay-note {
    display: flex;
    align-items: flex-start;
    gap: 6px;
    padding-top: 8px;
    border-top: 1px solid var(--border-hairline);
    font-size: 11.5px;
    line-height: 1.4;
  }

  .pay-note.warn {
    color: var(--warn-ink);
  }

  .pay-note :global(svg) {
    flex-shrink: 0;
    margin-top: 2px;
  }

  .pay-memo-row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding-top: 8px;
    border-top: 1px solid var(--border-hairline);
    font-size: 11.5px;
    min-width: 0;
  }

  .pay-memo-label {
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .pay-memo-text {
    color: var(--ink-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    flex: 1;
    min-width: 0;
  }

  .pay-memo-copy {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding: 3px 8px;
    border-radius: var(--radius-xs);
    flex-shrink: 0;
  }

  .pay-memo-copy:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Sticky Bottom Share Bar */
  .sticky-share-dock {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: var(--z-bulkbar);
    display: flex;
    justify-content: center;
    padding: 0 12px;
    pointer-events: none;
  }

  .sticky-share-inner {
    width: 100%;
    max-width: 520px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-bottom: none;
    border-radius: 14px 14px 0 0;
    box-shadow: 0 -6px 24px -6px rgba(15, 23, 42, 0.12), 0 -1px 4px rgba(15, 23, 42, 0.05);
    padding-bottom: env(safe-area-inset-bottom, 0px);
    pointer-events: auto;
    overflow: hidden;
  }

  .sticky-breakdown {
    padding: 10px 16px 8px;
    background: var(--bg-sidebar);
    border-bottom: 1px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .sb-line {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .sticky-share-trigger {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 12px 16px;
    text-align: left;
    min-height: 62px;
  }

  .sticky-left {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
    flex: 1;
  }

  .sticky-label-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }

  .sticky-label {
    font-size: 13px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .sticky-chip {
    font-size: 10.5px;
    font-weight: 600;
    padding: 1px 7px;
    border-radius: var(--radius-full);
    line-height: 1.45;
  }

  .sticky-chip.finalized {
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
  }

  .sticky-chip.provisional {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
  }

  .sticky-payer-chip {
    font-size: 10.5px;
    font-weight: 500;
    padding: 1px 6px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .sticky-sub-row {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
  }

  .sticky-sub {
    font-size: 11.5px;
    color: var(--ink-secondary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .sticky-sub-row :global(.sticky-chev) {
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .sticky-right {
    flex-shrink: 0;
  }

  .sticky-total {
    font-size: 20px;
    font-weight: 600;
    color: var(--ink-primary);
    line-height: 1.1;
  }

  /* Receipt Lightbox */
  .lightbox-stage {
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-sidebar);
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    overflow: auto;
    max-height: 72dvh;
    padding: 8px;
  }

  .lightbox-stage.zoomed {
    align-items: flex-start;
    justify-content: flex-start;
  }

  .lightbox-img {
    display: block;
    max-width: 100%;
    max-height: 68dvh;
    height: auto;
    border-radius: var(--radius-sm);
    cursor: zoom-in;
  }

  .lightbox-stage.zoomed .lightbox-img {
    max-width: none;
    max-height: none;
    width: 190%;
    cursor: zoom-out;
  }

  /* Mobile Ergonomics (< 768px): >= 44px touch targets & zero horizontal overflow */
  @media (max-width: 767px) {
    .claim-shell {
      padding: 12px 12px 32px;
    }

    .claim-shell.has-sticky-bar {
      padding-bottom: calc(116px + env(safe-area-inset-bottom, 0px));
    }

    .claim-card {
      padding: 14px;
    }

    .open-group-btn {
      min-height: 36px;
      max-width: 200px;
    }

    .receipt-thumb-btn {
      min-height: 52px;
    }

    .seat-card {
      min-height: 56px;
    }

    .claim-input,
    .claim-cta,
    .pay-btn {
      min-height: 44px;
      font-size: 14px;
    }

    .refresh-btn {
      min-height: 36px;
      padding: 0 11px;
      font-size: 12px;
    }

    .claim-allocator-wrap :global(.ia-claim-btn),
    .claim-allocator-wrap :global(.ia-split-more-btn),
    .claim-allocator-wrap :global(.ia-quick-claim-unit),
    .claim-allocator-wrap :global(.ia-open-builder-btn) {
      min-height: 44px;
      font-size: 13.5px;
    }

    .claim-allocator-wrap :global(.ia-chip) {
      min-height: 40px;
      padding: 0 13px;
      font-size: 13px;
    }

    .claim-allocator-wrap :global(.ia-slice-pill) {
      min-height: 36px;
      padding: 0 12px;
    }

    .sticky-share-dock {
      padding: 0;
    }

    .sticky-share-inner {
      border-left: none;
      border-right: none;
      border-radius: 14px 14px 0 0;
    }
  }
</style>
