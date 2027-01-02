<script lang="ts">
  import AuthView from './AuthView.svelte';
  import BrandMark from './BrandMark.svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import LegalLinks from './LegalLinks.svelte';
  import PaperBackdrop from './PaperBackdrop.svelte';
  import { api, APIError } from '../api/client';
  import { resolveGroupEmoji } from '../groupEmoji';
  import { appState, extractErrorMessage, getInitials } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type { InvitePreviewResponse } from '../types';

  interface Props {
    token: string;
    onJoined?: (groupId: string) => void;
    onNavigateHome?: () => void;
  }

  let { token, onJoined, onNavigateHome }: Props = $props();

  let preview = $state<InvitePreviewResponse | null>(null);
  let loading = $state(true);
  let loadError = $state('');
  let actionError = $state('');

  let claimingMemberId = $state<string | null>(null);
  let upgradingGuest = $state(false);
  let joiningNew = $state(false);
  let displayName = $state('');
  let addToHistorical = $state(false);

  let existingGuestMemberId = $derived(
    preview && !preview.already_member && preview.existing_guest_member_id
      ? preview.existing_guest_member_id
      : null,
  );

  async function loadPreview(inviteToken: string): Promise<void> {
    loading = true;
    loadError = '';
    actionError = '';
    try {
      const res = await api.join.preview(inviteToken);
      preview = res;
      addToHistorical = res.backfill_eligible_expense_count > 0;
    } catch (err) {
      preview = null;
      addToHistorical = false;
      loadError = extractErrorMessage(
        err,
        'This invite link is invalid or has been rotated.',
      );
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    if (token) {
      loadPreview(token);
    }
  });

  $effect(() => {
    if (appState.user && !displayName) {
      displayName = appState.user.name;
    }
  });

  function navigateToApp(groupId?: string): void {
    try {
      window.history.pushState({}, '', '/');
    } catch {
      // Ignore history API restrictions
    }
    if (groupId && onJoined) {
      onJoined(groupId);
    } else if (onNavigateHome) {
      onNavigateHome();
    } else {
      window.location.href = '/';
    }
  }

  async function handleOpenExistingGroup(): Promise<void> {
    if (!preview) return;
    await appState.loadGroups(preview.group_id);
    navigateToApp(preview.group_id);
  }

  async function handleAuthComplete(): Promise<void> {
    if (appState.user && !displayName) {
      displayName = appState.user.name;
    }
    await loadPreview(token);
  }

  async function handleUpgradeGuestSeat(): Promise<void> {
    if (upgradingGuest || claimingMemberId || joiningNew || !preview || !existingGuestMemberId) {
      return;
    }
    upgradingGuest = true;
    actionError = '';
    try {
      const res = await api.join.join(token, {
        claim_member_id: existingGuestMemberId,
      });
      await appState.loadGroups(res.group.id);
      toast.success(`Joined "${res.group.name}"`);
      navigateToApp(res.group.id);
    } catch (err) {
      actionError = extractErrorMessage(
        err,
        'Could not upgrade your guest seat to full group membership.',
      );
    } finally {
      upgradingGuest = false;
    }
  }

  async function handleClaimSeat(memberId: string, memberName: string): Promise<void> {
    if (upgradingGuest || claimingMemberId || joiningNew || !preview) return;
    claimingMemberId = memberId;
    actionError = '';
    try {
      const res = await api.join.join(token, { claim_member_id: memberId });
      await appState.loadGroups(res.group.id);
      toast.success(`Claimed ${memberName}'s seat in "${res.group.name}"`);
      navigateToApp(res.group.id);
    } catch (err) {
      if (err instanceof APIError && err.code === 'SEAT_MERGE_CONFLICT') {
        actionError =
          err.message ||
          `Cannot merge your guest seat with ${memberName}'s seat because both have overlapping expenses or settlements. Upgrade your existing guest seat instead.`;
      } else {
        actionError = extractErrorMessage(err, `Could not claim ${memberName}'s seat.`);
      }
    } finally {
      claimingMemberId = null;
    }
  }

  async function handleJoinAsNew(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (upgradingGuest || claimingMemberId || joiningNew || !preview) return;

    const trimmedName = displayName.trim();
    if (!trimmedName) {
      actionError = 'Please enter your display name.';
      return;
    }

    joiningNew = true;
    actionError = '';
    try {
      const res = await api.join.join(token, {
        display_name: trimmedName,
        add_to_historical_equal_expenses:
          preview.backfill_eligible_expense_count > 0 ? addToHistorical : false,
      });
      await appState.loadGroups(res.group.id);
      const backfillMsg =
        res.backfilled_expense_count && res.backfilled_expense_count > 0
          ? ` (+${res.backfilled_expense_count} historical expenses)`
          : '';
      toast.success(`Joined "${res.group.name}"${backfillMsg}`);
      navigateToApp(res.group.id);
    } catch (err) {
      actionError = extractErrorMessage(err, 'Could not join this group.');
    } finally {
      joiningNew = false;
    }
  }
</script>

<div class="join-shell">
  <PaperBackdrop />
  <div class="join-container">
    <!-- Subtle brand bar -->
    <div class="join-brand">
      <BrandMark size="md" />
    </div>

    {#if loading}
      <div class="join-card join-state">
        <div class="skeleton-pill"></div>
        <div class="skeleton-title"></div>
        <div class="skeleton-sub"></div>
      </div>
    {:else if loadError || !preview}
      <div class="join-card join-state">
        <span class="state-icon error">
          <Icon name="alert-circle" size={18} />
        </span>
        <h1 class="state-heading">Invite link unavailable</h1>
        <p class="state-copy">
          {loadError || 'This invite link is invalid or has expired.'}
        </p>
        <div class="join-cta">
          <GlassButton onclick={() => navigateToApp()}>
            Go to Receipt Club
          </GlassButton>
        </div>
      </div>
    {:else}
      <!-- Group Preview Header Card -->
      <section class="join-card preview-card" aria-label="Group invitation">
        <div class="invite-eyebrow">You're invited to join</div>
        <h1 class="preview-group-name">
          <span class="preview-group-emoji" aria-hidden="true">
            {resolveGroupEmoji({
              id: preview.group_id,
              name: preview.group_name,
              emoji: preview.emoji,
            })}
          </span>
          <span>{preview.group_name}</span>
        </h1>
        <div class="preview-meta">
          <span class="meta-pill">
            <Icon name="users" size={12} />
            <span>
              {preview.member_count} {preview.member_count === 1 ? 'member' : 'members'}
            </span>
          </span>
          <span class="meta-pill mono-num">
            <Icon name="globe" size={12} />
            <span>Default {preview.default_currency}</span>
          </span>
        </div>
      </section>

      {#if !appState.user}
        <!-- Inline AuthView when signed out -->
        <div class="join-auth-wrap">
          <AuthView
            embedded
            initialMode="register"
            nextPath={`/join/${encodeURIComponent(token)}`}
            subtitle="Sign in or create an account to join {preview.group_name}"
            onAuthenticated={handleAuthComplete}
          />
        </div>
      {:else if preview.already_member}
        <!-- Already a member -->
        <section class="join-card join-state">
          <span class="state-icon success">
            <Icon name="check-circle" size={18} />
          </span>
          <h2 class="state-heading">You're already in this group</h2>
          <p class="state-copy">
            Signed in as <strong>{appState.user.name}</strong>. Jump straight into {preview.group_name}.
          </p>
          <div class="join-cta">
            <GlassButton onclick={handleOpenExistingGroup}>
              <span>Open group</span>
              <Icon name="arrow-right" size={14} />
            </GlassButton>
          </div>
        </section>
      {:else}
        <!-- Signed in & not yet a member -->
        <section class="join-card join-options-card">
          {#if actionError}
            <div class="join-error" role="alert">
              <Icon name="alert-circle" size={14} />
              <span>{actionError}</span>
            </div>
          {/if}

          <!-- Option 0: Upgrade existing expense_only guest seat -->
          {#if existingGuestMemberId}
            <div class="option-block">
              <div class="option-head">
                <h2 class="option-title">You already claimed a shared bill in this group</h2>
                <p class="option-sub">
                  Upgrade your guest seat for full access to {preview.group_name} while keeping all your existing claims and balances.
                </p>
              </div>

              <div class="join-cta">
                <GlassButton
                  disabled={upgradingGuest || Boolean(claimingMemberId) || joiningNew}
                  onclick={handleUpgradeGuestSeat}
                >
                  {upgradingGuest
                    ? 'Upgrading your seat...'
                    : 'Join group (upgrade your guest seat)'}
                </GlassButton>
              </div>
            </div>

            {#if preview.unclaimed_members.length > 0}
              <div class="or-divider" aria-hidden="true">
                <span>or merge with another unclaimed seat</span>
              </div>
            {/if}
          {/if}

          <!-- Option 1: Claim existing placeholder seat -->
          {#if preview.unclaimed_members.length > 0}
            <div class="option-block">
              <div class="option-head">
                <h2 class="option-title">Are you already on this list?</h2>
                <p class="option-sub">
                  Claim your placeholder seat to inherit any expenses already split with you.
                </p>
              </div>

              <div class="seat-list">
                {#each preview.unclaimed_members as member (member.id)}
                  <button
                    type="button"
                    class="seat-card"
                    disabled={upgradingGuest || Boolean(claimingMemberId) || joiningNew}
                    onclick={() => handleClaimSeat(member.id, member.display_name)}
                  >
                    <span class="seat-avatar">{getInitials(member.display_name)}</span>
                    <span class="seat-copy">
                      <span class="seat-title">
                        {claimingMemberId === member.id
                          ? `Claiming ${member.display_name}'s seat...`
                          : `Claim ${member.display_name}'s seat`}
                      </span>
                      <span class="seat-desc">Inherit existing expenses</span>
                    </span>
                    <span class="seat-arrow">
                      <Icon name="arrow-right" size={14} />
                    </span>
                  </button>
                {/each}
              </div>
            </div>

            {#if !existingGuestMemberId}
              <div class="or-divider" aria-hidden="true">
                <span>or join as a new member</span>
              </div>
            {/if}
          {/if}

          <!-- Option 2: Join as new member (hidden when upgrading existing guest seat) -->
          {#if !existingGuestMemberId}
            <form class="option-block" onsubmit={handleJoinAsNew} novalidate>
              {#if preview.unclaimed_members.length === 0}
                <div class="option-head">
                  <h2 class="option-title">Join {preview.group_name}</h2>
                  <p class="option-sub">
                    Confirm how your name should appear in this group.
                  </p>
                </div>
              {/if}

              <div class="field">
                <label class="field-label" for="join-display-name">Display name</label>
                <input
                  id="join-display-name"
                  class="input join-input"
                  type="text"
                  bind:value={displayName}
                  placeholder="Your name"
                  maxlength={60}
                  required
                  disabled={upgradingGuest || joiningNew || Boolean(claimingMemberId)}
                />
              </div>

              {#if preview.backfill_eligible_expense_count > 0}
                <label class="backfill-card">
                  <input
                    type="checkbox"
                    class="backfill-check"
                    bind:checked={addToHistorical}
                    disabled={upgradingGuest || joiningNew || Boolean(claimingMemberId)}
                  />
                  <span class="backfill-copy">
                    <span class="backfill-title">
                      Add me to {preview.backfill_eligible_expense_count} historical "split equally with group"
                      {preview.backfill_eligible_expense_count === 1 ? 'expense' : 'expenses'}
                    </span>
                    <span class="backfill-desc">
                      Recalculates equal group shares so past group expenses include you.
                    </span>
                  </span>
                </label>
              {/if}

              <div class="join-cta">
                <GlassButton
                  type="submit"
                  disabled={upgradingGuest || joiningNew || Boolean(claimingMemberId)}
                >
                  {joiningNew ? 'Joining group...' : 'Join group'}
                </GlassButton>
              </div>
            </form>
          {/if}
        </section>
      {/if}
    {/if}

    <div class="join-legal-foot">
      <LegalLinks variant="footer" newTab />
    </div>
  </div>
</div>

<style>
  .join-shell {
    min-height: 100%;
    background: var(--bg-cream);
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    padding: 24px 16px 40px;
  }

  .join-container {
    position: relative;
    width: 100%;
    max-width: 440px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .join-brand {
    display: flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 4px;
  }

  .join-card {
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-lg);
    padding: 20px;
    box-shadow: var(--shadow-xs);
  }

  .preview-card {
    text-align: center;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
  }

  .invite-eyebrow {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: 0.01em;
  }

  .preview-group-name {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.025em;
    color: var(--ink-primary);
    line-height: 1.25;
  }

  .preview-group-emoji {
    font-size: 21px;
    line-height: 1;
    flex-shrink: 0;
  }

  .preview-meta {
    display: flex;
    align-items: center;
    justify-content: center;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 2px;
  }

  .meta-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 24px;
    padding: 0 9px;
    border-radius: var(--radius-full);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
  }

  .join-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 10px;
    padding: 26px 22px;
  }

  .state-icon {
    width: 38px;
    height: 38px;
    border-radius: var(--radius-full);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .state-icon.success {
    background: var(--pos-bg);
    border: 1px solid var(--pos-border);
    color: var(--pos-ink);
  }

  .state-icon.error {
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--neg-ink);
  }

  .state-heading {
    font-size: 15px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .state-copy {
    font-size: 12.5px;
    color: var(--ink-secondary);
    line-height: 1.5;
    max-width: 320px;
  }

  .join-auth-wrap {
    width: 100%;
  }

  .join-options-card {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .join-error {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 9px 10px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--neg-border);
    background: var(--neg-bg);
    color: var(--neg-ink);
    font-size: 12px;
  }

  .option-block {
    display: flex;
    flex-direction: column;
    gap: 11px;
  }

  .option-head {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .option-title {
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink-primary);
    letter-spacing: -0.01em;
  }

  .option-sub {
    font-size: 12px;
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .seat-list {
    display: flex;
    flex-direction: column;
    gap: 7px;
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
    width: 32px;
    height: 32px;
    border-radius: 50%;
    background: var(--bg-subtle);
    border: 1px dashed var(--border-strong);
    color: var(--ink-secondary);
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

  .join-input {
    height: 36px;
  }

  .backfill-card {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    cursor: pointer;
    transition: border-color var(--dur-fast) ease, background var(--dur-fast) ease;
  }

  .backfill-card:hover {
    border-color: var(--border-strong);
  }

  .backfill-check {
    width: 16px;
    height: 16px;
    margin-top: 2px;
    accent-color: var(--action-primary);
    flex-shrink: 0;
    cursor: pointer;
  }

  .backfill-copy {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .backfill-title {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1.35;
  }

  .backfill-desc {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.4;
  }

  /* Same size and shape as the account form's button on this page */
  .join-cta {
    width: 100%;
    height: 48px;
  }

  .join-cta :global(button) {
    width: 100%;
    height: 100%;
    padding: 0 12px;
    font-size: 15px;
  }

  .join-legal-foot {
    margin-top: 6px;
  }

  /* Loading skeletons */
  .skeleton-pill {
    width: 90px;
    height: 14px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
  }

  .skeleton-title {
    width: 200px;
    height: 22px;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
  }

  .skeleton-sub {
    width: 150px;
    height: 16px;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
  }

  @media (max-width: 767px) {
    .join-shell {
      justify-content: flex-start;
      padding-top: 20px;
    }

    .seat-card {
      min-height: 54px;
    }

    .join-input {
      height: 44px;
      font-size: 14px;
    }

    .backfill-check {
      width: 20px;
      height: 20px;
    }
  }
</style>
