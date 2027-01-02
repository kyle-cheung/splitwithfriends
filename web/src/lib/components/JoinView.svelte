<script lang="ts">
  import { tick } from 'svelte';
  import AuthView from './AuthView.svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import LinkPage from './link/LinkPage.svelte';
  import ReceiptSlip from './link/ReceiptSlip.svelte';
  import { api, APIError } from '../api/client';
  import { resolveGroupEmoji } from '../groupEmoji';
  import { appState, extractErrorMessage, getInitials } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type { GroupMember, InvitePreviewResponse } from '../types';

  interface Props {
    token: string;
    onJoined?: (groupId: string) => void;
    onNavigateHome?: () => void;
  }

  let { token, onJoined, onNavigateHome }: Props = $props();

  let preview = $state<InvitePreviewResponse | null>(null);
  let loading = $state(true);
  /** The invite no longer exists. Anything else that stops it loading is worth retrying. */
  let inviteGone = $state(false);
  let loadFailed = $state(false);
  let actionError = $state('');

  let claimingMemberId = $state<string | null>(null);
  let upgradingGuest = $state(false);
  let joiningNew = $state(false);
  let displayName = $state('');
  let addToHistorical = $state(false);
  /** Someone picked `Join as someone new` from the list of seats. */
  let choseNew = $state(false);

  let stepHeadingEl = $state<HTMLHeadingElement | null>(null);

  let busy = $derived(upgradingGuest || joiningNew || Boolean(claimingMemberId));

  let existingGuestMemberId = $derived(
    preview && !preview.already_member && preview.existing_guest_member_id
      ? preview.existing_guest_member_id
      : null,
  );

  let seats = $derived(preview?.unclaimed_members ?? []);

  /** What a signed-in visitor who isn't in the group yet is doing. */
  let step = $derived.by<'upgrade' | 'pick' | 'name'>(() => {
    if (existingGuestMemberId) return 'upgrade';
    if (seats.length > 0 && !choseNew) return 'pick';
    return 'name';
  });

  let groupEmoji = $derived(
    preview
      ? resolveGroupEmoji({ id: preview.group_id, name: preview.group_name, emoji: preview.emoji })
      : '',
  );

  async function loadPreview(inviteToken: string): Promise<void> {
    loading = true;
    inviteGone = false;
    loadFailed = false;
    actionError = '';
    try {
      const res = await api.join.preview(inviteToken);
      preview = res;
      addToHistorical = res.backfill_eligible_expense_count > 0;
    } catch (err) {
      preview = null;
      addToHistorical = false;
      if (err instanceof APIError && (err.status === 404 || err.status === 410)) {
        inviteGone = true;
      } else {
        loadFailed = true;
      }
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

  /** A step change moves focus to its heading, so a screen reader hears what happened. */
  async function focusStepHeading(): Promise<void> {
    await tick();
    stepHeadingEl?.focus({ preventScroll: true });
  }

  function showStep(chooseNew: boolean): void {
    choseNew = chooseNew;
    actionError = '';
    void focusStepHeading();
  }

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
    void focusStepHeading();
  }

  async function handleUpgradeGuestSeat(): Promise<void> {
    if (busy || !preview || !existingGuestMemberId) return;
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
    if (busy || !preview) return;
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
    if (busy || !preview) return;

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

{#snippet stepHead(title: string, lead?: string)}
  <div class="step-head">
    <h2 bind:this={stepHeadingEl} class="step-title" tabindex="-1">{title}</h2>
    {#if lead}
      <p class="step-lead">{lead}</p>
    {/if}
  </div>
{/snippet}

{#snippet errorLine()}
  {#if actionError}
    <p class="join-error" role="alert">{actionError}</p>
  {/if}
{/snippet}

{#snippet seatRow(member: GroupMember)}
  <li>
    <button
      type="button"
      class="seat"
      disabled={busy}
      aria-busy={claimingMemberId === member.id}
      onclick={() => handleClaimSeat(member.id, member.display_name)}
    >
      <span class="seat-av" aria-hidden="true">{getInitials(member.display_name)}</span>
      <span class="seat-name">{member.display_name}</span>
      {#if claimingMemberId === member.id}
        <span class="seat-status">Joining…</span>
      {:else}
        <span class="seat-chev"><Icon name="chevron-right" size={16} /></span>
      {/if}
    </button>
  </li>
{/snippet}

<LinkPage layout="stack" onGoHome={() => navigateToApp()}>
  {#snippet slip()}
    {#if loading}
      <ReceiptSlip>
        <div class="slip-skeleton" role="status" aria-label="Loading invite">
          <span class="sk sk-eyebrow"></span>
          <span class="sk sk-title"></span>
          <span class="sk sk-meta"></span>
        </div>
      </ReceiptSlip>
    {:else if inviteGone}
      <ReceiptSlip torn="both" title="This invite is no longer active" titleSize="sentence">
        {#snippet headerExtra()}
          <p class="slip-say">It may have been replaced. Ask someone in the group for a new one.</p>
        {/snippet}
      </ReceiptSlip>
    {:else if loadFailed || !preview}
      <ReceiptSlip title="Couldn’t load this invite" titleSize="sentence">
        {#snippet headerExtra()}
          <p class="slip-say">Check your connection and try again.</p>
        {/snippet}
      </ReceiptSlip>
    {:else}
      <ReceiptSlip eyebrow="You’re invited to join" title={preview.group_name}>
        {#snippet headerTop()}
          <div class="slip-emoji" aria-hidden="true">{groupEmoji}</div>
        {/snippet}
        {#snippet headerExtra()}
          <p class="slip-meta">
            {preview!.member_count}
            {preview!.member_count === 1 ? 'member' : 'members'} ·
            <span class="mono-num">{preview!.default_currency}</span>
          </p>
        {/snippet}
      </ReceiptSlip>
    {/if}
  {/snippet}

  {#snippet actions()}
    {#if loading}
      <!-- Nothing to do until the invite loads -->
    {:else if inviteGone}
      <div class="join-cta">
        <GlassButton onclick={() => navigateToApp()}>Go to Receipt Club</GlassButton>
      </div>
    {:else if loadFailed || !preview}
      <div class="join-cta">
        <GlassButton onclick={() => loadPreview(token)}>
          <Icon name="refresh" size={16} />
          <span>Try again</span>
        </GlassButton>
      </div>
    {:else if !appState.user}
      <AuthView
        embedded
        initialMode="register"
        nextPath={`/join/${encodeURIComponent(token)}`}
        heading="Sign in to join"
        registerHeading="Create an account to join"
        onAuthenticated={handleAuthComplete}
      />
    {:else if preview.already_member}
      <section class="step">
        {@render stepHead(
          'You’re already in this group',
          `Signed in as ${appState.user.name}.`,
        )}
        <div class="join-cta">
          <GlassButton onclick={handleOpenExistingGroup}>Open group</GlassButton>
        </div>
      </section>
    {:else if step === 'upgrade'}
      <section class="step">
        {@render stepHead(
          'You already claimed a bill in this group',
          `Join to see all of ${preview.group_name}. Your claims and balances stay the same.`,
        )}
        {@render errorLine()}
        <div class="join-cta">
          <GlassButton disabled={busy} onclick={handleUpgradeGuestSeat}>
            {upgradingGuest ? 'Joining…' : 'Join group'}
          </GlassButton>
        </div>
        {#if seats.length > 0}
          <p class="seat-intro">Or, if you’re one of these people, merge your seat with theirs:</p>
          <ul class="seats" aria-label="Merge with a seat">
            {#each seats as member (member.id)}
              {@render seatRow(member)}
            {/each}
          </ul>
        {/if}
      </section>
    {:else if step === 'pick'}
      <section class="step">
        {@render stepHead(
          'Are you already on this list?',
          'Pick your name to keep the expenses already split with you.',
        )}
        {@render errorLine()}
        <ul class="seats" aria-label="People in the group">
          {#each seats as member (member.id)}
            {@render seatRow(member)}
          {/each}
          <li>
            <button type="button" class="seat" disabled={busy} onclick={() => showStep(true)}>
              <span class="seat-av seat-new" aria-hidden="true"><Icon name="plus" size={14} /></span>
              <span class="seat-name">Join as someone new</span>
              <span class="seat-chev"><Icon name="chevron-right" size={16} /></span>
            </button>
          </li>
        </ul>
      </section>
    {:else}
      <section class="step">
        {#if seats.length > 0}
          {@render stepHead('Join as someone new')}
        {:else}
          {@render stepHead('Confirm your name', 'This is how you’ll appear in the group.')}
        {/if}
        <form class="join-form" onsubmit={handleJoinAsNew} novalidate>
          <label class="field">
            <span class="field-label">Display name</span>
            <input
              class="input join-input"
              type="text"
              bind:value={displayName}
              autocomplete="name"
              maxlength={60}
              required
              disabled={busy}
            />
          </label>

          {#if preview.backfill_eligible_expense_count > 0}
            <label class="backfill">
              <input type="checkbox" bind:checked={addToHistorical} disabled={busy} />
              <span>
                Split the group’s {preview.backfill_eligible_expense_count} earlier equal
                {preview.backfill_eligible_expense_count === 1 ? 'expense' : 'expenses'} with me too
              </span>
            </label>
          {/if}

          {@render errorLine()}

          <div class="join-cta">
            <GlassButton type="submit" disabled={busy}>
              {joiningNew ? 'Joining…' : 'Join group'}
            </GlassButton>
          </div>
        </form>
        {#if seats.length > 0}
          <div class="step-links">
            <button type="button" class="text-link" disabled={busy} onclick={() => showStep(false)}>
              Back to the list
            </button>
          </div>
        {/if}
      </section>
    {/if}
  {/snippet}
</LinkPage>

<style>
  /* Slip */
  .slip-emoji {
    margin-bottom: 10px;
    font-size: 30px;
    line-height: 1;
  }

  .slip-meta {
    margin: 6px 0 0;
    font-size: 13.5px;
    color: var(--ink-secondary);
  }

  .slip-say {
    max-width: 32ch;
    margin: 8px auto 0;
    font-size: 14px;
    line-height: 1.45;
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .slip-skeleton {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    padding: 30px 24px 26px;
  }

  .sk {
    display: block;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
  }

  .sk-eyebrow {
    width: 130px;
    height: 13px;
  }

  .sk-title {
    width: 200px;
    height: 36px;
  }

  .sk-meta {
    width: 110px;
    height: 13px;
  }

  /* Actions on the paper */
  .step-head {
    margin-bottom: var(--link-block-gap, 16px);
    text-align: var(--link-align, center);
  }

  .step-title {
    margin: 0;
    font-family: var(--font-serif);
    font-size: var(--link-heading-size, 27px);
    font-weight: 400;
    line-height: 1.12;
    letter-spacing: -0.015em;
    text-wrap: balance;
    color: var(--ink-primary);
  }

  .step-title:focus {
    outline: none;
  }

  .step-title:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 4px;
    border-radius: 2px;
  }

  .step-lead {
    margin: 4px 0 0;
    font-size: var(--link-lead-size, 13.5px);
    line-height: 1.45;
    color: var(--ink-secondary);
    text-wrap: balance;
  }

  .join-error {
    margin: 0 0 12px;
    font-size: 13px;
    line-height: 1.45;
    color: var(--neg-ink);
    text-align: var(--link-align, center);
    text-wrap: balance;
  }

  .join-form .join-error {
    margin: 0;
  }

  /* One white list on the paper, one row per person */
  .seats {
    margin: 0;
    padding: 0 14px;
    list-style: none;
    background: var(--bg-canvas);
    border-radius: 14px;
    box-shadow: var(--shadow-sm);
    text-align: left;
  }

  .seats li + li {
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
    transition: color var(--dur-fast) ease;
  }

  .seat:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
    border-radius: var(--radius-sm);
  }

  .seat:disabled {
    cursor: default;
  }

  @media (hover: hover) {
    .seat:hover:not(:disabled) {
      color: var(--action-primary);
    }
  }

  .seat-av {
    display: grid;
    place-items: center;
    flex-shrink: 0;
    width: 30px;
    height: 30px;
    border-radius: 50%;
    border: 1px solid var(--border-strong);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 10.5px;
    font-weight: 600;
  }

  .seat-new {
    border-style: dashed;
    background: none;
  }

  .seat-name {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .seat-chev,
  .seat-status {
    display: inline-flex;
    flex-shrink: 0;
    color: var(--ink-muted);
  }

  .seat-status {
    font-size: 13px;
    font-weight: 400;
    color: var(--ink-secondary);
  }

  .seat-intro {
    margin: 22px 0 10px;
    font-size: 13.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
    text-align: var(--link-align, center);
    text-wrap: balance;
  }

  .join-form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 5px;
    text-align: left;
  }

  .field-label {
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .join-input {
    height: 46px;
    padding: 0 13px;
    border-color: var(--border-strong);
    border-radius: 10px;
    background: var(--bg-canvas);
    font-size: 16px;
  }

  .backfill {
    display: flex;
    align-items: flex-start;
    gap: 11px;
    min-height: 44px;
    padding: 8px 0;
    font-size: 13.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
    text-align: left;
    cursor: pointer;
  }

  .backfill input {
    flex-shrink: 0;
    width: 20px;
    height: 20px;
    margin: 0;
    accent-color: var(--action-primary);
    cursor: pointer;
  }

  .join-cta {
    height: 48px;
  }

  .join-form .join-cta {
    margin-top: 4px;
  }

  .join-cta :global(.glass-button) {
    width: 100%;
    height: 100%;
    font-size: 15px;
  }

  .step-links {
    display: flex;
    justify-content: center;
    margin-top: 6px;
  }

  .text-link {
    min-height: 44px;
    padding: 0 3px;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-primary);
    text-decoration: underline;
    text-decoration-color: var(--border-strong);
    text-underline-offset: 3px;
  }

  .text-link:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
    border-radius: 2px;
  }

  @media (forced-colors: active) {
    .seats {
      border: 1px solid CanvasText;
    }
  }
</style>
