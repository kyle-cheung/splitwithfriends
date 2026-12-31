<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PopoverSelect from './PopoverSelect.svelte';
  import { api } from '../api/client';
  import { CURRENCY_OPTIONS } from '../currency';
  import {
    ALL_PAYMENT_METHOD_OPTIONS,
    appState,
    extractErrorMessage,
    getPaymentHandleLabel,
    getPaymentHandlePlaceholder,
  } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type { APIToken, PaymentMethod } from '../types';

  interface Props {
    open: boolean;
    onClose: () => void;
    initialTab?: 'profile' | 'tokens';
  }

  let { open, onClose, initialTab = 'profile' }: Props = $props();

  const AVAILABLE_SCOPES: Array<{ id: string; label: string; desc: string }> = [
    { id: 'read:groups', label: 'read:groups', desc: 'Read groups and members' },
    { id: 'read:balances', label: 'read:balances', desc: 'Read balances, search, and digests' },
    { id: 'write:expenses', label: 'write:expenses', desc: 'Create, edit, and delete expenses' },
    { id: 'write:settlements', label: 'write:settlements', desc: 'Record and void settlements' },
    { id: 'manage:invites', label: 'manage:invites', desc: 'View and rotate invite links' },
    { id: 'manage:groups', label: 'manage:groups', desc: 'Update group defaults and members' },
  ];

  let activeTab = $state<'profile' | 'tokens'>('profile');

  // Profile tab state
  let name = $state('');
  let paymentMethod = $state<PaymentMethod>('');
  let paymentHandle = $state('');
  let defaultCurrency = $state('USD');
  let savingProfile = $state(false);
  let profileError = $state('');

  // API Tokens tab state
  let tokens = $state<APIToken[]>([]);
  let loadingTokens = $state(false);
  let tokensError = $state('');
  let tokenName = $state('');
  let selectedScopes = $state<string[]>(['read:groups', 'read:balances', 'write:expenses']);
  let creatingToken = $state(false);
  let revokingId = $state<string | null>(null);
  let createdPlaintextToken = $state<string | null>(null);
  let copiedToken = $state(false);
  let tokenSaved = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let activeTokens = $derived(tokens.filter((t) => !t.revoked_at));

  let profileDirty = $derived(
    appState.user !== null &&
      (name.trim() !== appState.user.name ||
        paymentMethod !== (appState.user.payment_method ?? '') ||
        paymentHandle.trim() !== (appState.user.payment_handle ?? '') ||
        defaultCurrency !== (appState.user.default_currency || 'USD')),
  );
  // A new token is shown only once, so closing before copying it loses it.
  let dirty = $derived(
    profileDirty || tokenName.trim() !== '' || (createdPlaintextToken !== null && !tokenSaved),
  );

  function syncProfileFromStore(): void {
    if (!appState.user) return;
    name = appState.user.name;
    paymentMethod = appState.user.payment_method ?? '';
    paymentHandle = appState.user.payment_handle ?? '';
    defaultCurrency = appState.user.default_currency || 'USD';
    profileError = '';
  }

  async function loadTokens(): Promise<void> {
    loadingTokens = true;
    tokensError = '';
    try {
      const res = await api.apiTokens.list();
      tokens = res.tokens;
    } catch (err) {
      tokensError = extractErrorMessage(err, 'Could not load API tokens.');
    } finally {
      loadingTokens = false;
    }
  }

  $effect(() => {
    if (!open) return;
    // Only on open: saving the profile replaces `appState.user`, which must not wipe the tokens tab.
    untrack(() => {
      activeTab = initialTab;
      syncProfileFromStore();
      createdPlaintextToken = null;
      copiedToken = false;
      tokenName = '';
      tokensError = '';
      if (initialTab === 'tokens') {
        loadTokens();
      }
    });
  });

  function switchTab(tab: 'profile' | 'tokens'): void {
    activeTab = tab;
    if (tab === 'tokens') {
      loadTokens();
    }
  }

  function handlePaymentMethodSelect(val: string): void {
    paymentMethod = val as PaymentMethod;
    if (!val) {
      paymentHandle = '';
    }
  }

  async function handleSaveProfile(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (savingProfile) return;
    const trimmed = name.trim();
    if (!trimmed) {
      profileError = 'Name cannot be empty.';
      return;
    }
    profileError = '';
    savingProfile = true;
    try {
      await appState.updateProfile({
        name: trimmed,
        payment_method: paymentMethod,
        payment_handle: paymentMethod ? paymentHandle.trim() : '',
        default_currency: defaultCurrency,
      });
      syncProfileFromStore();
    } catch (err) {
      profileError = extractErrorMessage(err, 'Could not update profile.');
    } finally {
      savingProfile = false;
    }
  }

  function toggleScope(scopeId: string): void {
    if (selectedScopes.includes(scopeId)) {
      selectedScopes = selectedScopes.filter((s) => s !== scopeId);
    } else {
      selectedScopes = [...selectedScopes, scopeId];
    }
  }

  async function handleCreateToken(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    if (creatingToken) return;
    const trimmedName = tokenName.trim();
    if (!trimmedName) {
      tokensError = 'Enter a name for this API token.';
      return;
    }
    if (selectedScopes.length === 0) {
      tokensError = 'Select at least one scope.';
      return;
    }

    tokensError = '';
    creatingToken = true;
    try {
      const res = await api.apiTokens.create({
        name: trimmedName,
        scopes: [...selectedScopes],
      });
      createdPlaintextToken = res.plaintext_token;
      copiedToken = false;
      tokenSaved = false;
      tokenName = '';
      tokens = [res.token, ...tokens];
      toast.success(`Created token "${res.token.name}"`);
    } catch (err) {
      tokensError = extractErrorMessage(err, 'Could not create API token.');
    } finally {
      creatingToken = false;
    }
  }

  async function handleCopyPlaintext(): Promise<void> {
    if (!createdPlaintextToken) return;
    try {
      await navigator.clipboard.writeText(createdPlaintextToken);
    } catch {
      const el = document.createElement('textarea');
      el.value = createdPlaintextToken;
      el.style.position = 'fixed';
      el.style.opacity = '0';
      document.body.appendChild(el);
      el.select();
      const copied = document.execCommand('copy');
      document.body.removeChild(el);
      if (!copied) {
        toast.error('Could not copy the token. Select it and copy it yourself.');
        return;
      }
    }
    copiedToken = true;
    tokenSaved = true;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copiedToken = false;
    }, 2000);
    toast.success('API token copied');
  }

  async function handleRevokeToken(token: APIToken): Promise<void> {
    if (revokingId) return;
    revokingId = token.id;
    tokensError = '';
    try {
      await api.apiTokens.revoke(token.id);
      tokens = tokens.filter((t) => t.id !== token.id);
      toast.info(`Revoked "${token.name}"`);
    } catch (err) {
      tokensError = extractErrorMessage(err, 'Could not revoke API token.');
    } finally {
      revokingId = null;
    }
  }

  function formatTimestamp(iso: string | null): string {
    if (!iso) return 'Never used';
    const date = new Date(iso);
    if (Number.isNaN(date.getTime())) return iso;
    return date.toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
    });
  }
</script>

<Modal
  {open}
  {onClose}
  title="Settings"
  size="lg"
  mobile="sheet"
  {dirty}
  busy={savingProfile || creatingToken}
>
  <div class="settings-wrap">
    <!-- Tabs -->
    <div class="settings-tabs" role="tablist" aria-label="Settings sections">
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'profile'}
        class="tab-btn {activeTab === 'profile' ? 'active' : ''}"
        onclick={() => switchTab('profile')}
      >
        <Icon name="user" size={13} />
        <span>Profile & Payment Method</span>
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'tokens'}
        class="tab-btn {activeTab === 'tokens' ? 'active' : ''}"
        onclick={() => switchTab('tokens')}
      >
        <Icon name="key" size={13} />
        <span>Agent API Tokens</span>
      </button>
    </div>

    {#if activeTab === 'profile'}
      <form id="settings-profile-form" class="panel" onsubmit={handleSaveProfile} novalidate>
        {#if profileError}
          <div class="alert-error" role="alert">
            <Icon name="alert-circle" size={14} />
            <span>{profileError}</span>
          </div>
        {/if}

        <div class="field">
          <label class="field-label" for="set-name">Display name</label>
          <input
            id="set-name"
            class="input"
            type="text"
            bind:value={name}
            maxlength={80}
            required
            disabled={savingProfile}
          />
        </div>

        {#if appState.user}
          <div class="field">
            <span class="field-label">Email</span>
            <div class="readonly-value">{appState.user.email}</div>
          </div>
        {/if}

        <div class="field">
          <span class="field-label">Default currency</span>
          <PopoverSelect
            options={CURRENCY_OPTIONS}
            value={defaultCurrency}
            onSelect={(code) => (defaultCurrency = code)}
            searchable
            ariaLabel="Default currency"
            disabled={savingProfile}
            class="set-select-full"
          />
          <p class="field-help">New groups you create start in this currency.</p>
        </div>

        <div class="divider"></div>

        <div class="field">
          <span class="field-label">Default payment method</span>
          <PopoverSelect
            options={ALL_PAYMENT_METHOD_OPTIONS}
            value={paymentMethod}
            onSelect={handlePaymentMethodSelect}
            placeholder="None"
            ariaLabel="Default payment method"
            disabled={savingProfile}
            class="set-select-full"
          />
          <p class="field-help">
            Shown to friends when they settle up with you across your groups.
          </p>
        </div>

        {#if paymentMethod}
          <div class="field">
            <label class="field-label" for="set-handle">
              {getPaymentHandleLabel(paymentMethod)}
            </label>
            <input
              id="set-handle"
              class="input"
              type="text"
              bind:value={paymentHandle}
              placeholder={getPaymentHandlePlaceholder(paymentMethod)}
              maxlength={120}
              disabled={savingProfile}
            />
          </div>
        {/if}

        <div class="panel-actions">
          <button type="submit" class="btn btn-primary" disabled={savingProfile}>
            {savingProfile ? 'Saving...' : 'Save profile'}
          </button>
        </div>

        <div class="settings-legal-row">
          <a href="/terms" target="_blank" rel="noopener noreferrer">Terms</a>
          <span class="settings-legal-dot" aria-hidden="true">·</span>
          <a href="/privacy" target="_blank" rel="noopener noreferrer">Privacy</a>
          <span class="settings-legal-dot" aria-hidden="true">·</span>
          <a href="/privacy#your-choices" target="_blank" rel="noopener noreferrer">
            Delete account or request your data
          </a>
        </div>
      </form>
    {:else}
      <div class="panel">
        <div class="api-intro">
          <p class="api-intro-text">
            Create scoped personal access tokens for AI agents, scripts, and automation using Bearer authentication.
          </p>
          <a
            class="openapi-link"
            href="/api/v1/openapi.json"
            target="_blank"
            rel="noopener noreferrer"
          >
            <Icon name="globe" size={12} />
            <span>/api/v1/openapi.json</span>
          </a>
        </div>

        {#if tokensError}
          <div class="alert-error" role="alert">
            <Icon name="alert-circle" size={14} />
            <span>{tokensError}</span>
          </div>
        {/if}

        <!-- One-time Plaintext Token Banner -->
        {#if createdPlaintextToken}
          <div class="token-reveal" role="status">
            <div class="token-reveal-head">
              <div class="token-reveal-title">
                <Icon name="shield" size={14} />
                <span>Copy your new API token now</span>
              </div>
              <button
                type="button"
                class="btn-icon"
                aria-label="Dismiss token banner"
                onclick={() => (createdPlaintextToken = null)}
              >
                <Icon name="x" size={13} />
              </button>
            </div>
            <p class="token-reveal-note">
              For security, this plaintext token won't be shown again after you close this banner.
            </p>
            <div class="token-reveal-bar">
              <code class="token-code mono-num">{createdPlaintextToken}</code>
              <button
                type="button"
                class="btn btn-sm btn-primary copy-token-btn {copiedToken ? 'copied' : ''}"
                onclick={handleCopyPlaintext}
              >
                <Icon name={copiedToken ? 'check' : 'copy'} size={12} />
                <span>{copiedToken ? 'Copied!' : 'Copy'}</span>
              </button>
            </div>
          </div>
        {/if}

        <!-- Create Token Form -->
        <form class="create-token-card" onsubmit={handleCreateToken} novalidate>
          <div class="field">
            <label class="field-label" for="tok-name">New token name</label>
            <input
              id="tok-name"
              class="input"
              type="text"
              bind:value={tokenName}
              placeholder="e.g. Claude Agent, Trip CLI"
              maxlength={80}
              disabled={creatingToken}
            />
          </div>

          <div class="field">
            <span class="field-label">Scopes</span>
            <div class="scope-grid">
              {#each AVAILABLE_SCOPES as scope (scope.id)}
                <label class="scope-option {selectedScopes.includes(scope.id) ? 'checked' : ''}">
                  <input
                    type="checkbox"
                    checked={selectedScopes.includes(scope.id)}
                    disabled={creatingToken}
                    onchange={() => toggleScope(scope.id)}
                  />
                  <span class="scope-text">
                    <span class="scope-id mono-num">{scope.label}</span>
                    <span class="scope-desc">{scope.desc}</span>
                  </span>
                </label>
              {/each}
            </div>
          </div>

          <div class="create-token-footer">
            <button
              type="submit"
              class="btn btn-primary"
              disabled={creatingToken || !tokenName.trim() || selectedScopes.length === 0}
            >
              <Icon name="plus" size={13} />
              <span>{creatingToken ? 'Creating...' : 'Create token'}</span>
            </button>
          </div>
        </form>

        <!-- Active Tokens List -->
        <div class="tokens-section">
          <div class="tokens-head">
            <span class="field-label">Active tokens ({activeTokens.length})</span>
            {#if loadingTokens}
              <span class="text-muted loading-text">Refreshing...</span>
            {/if}
          </div>

          {#if !loadingTokens && activeTokens.length === 0}
            <div class="tokens-empty">
              No active API tokens yet. Create one above to connect an agent or script.
            </div>
          {:else}
            <div class="token-list">
              {#each activeTokens as token (token.id)}
                <div class="token-row">
                  <div class="token-main">
                    <div class="token-name-line">
                      <span class="token-name">{token.name}</span>
                      <span class="token-last-used">
                        Last used: {formatTimestamp(token.last_used_at)}
                      </span>
                    </div>
                    <div class="token-scopes">
                      {#each token.scopes as scope (scope)}
                        <span class="scope-pill mono-num">{scope}</span>
                      {/each}
                    </div>
                  </div>
                  <button
                    type="button"
                    class="btn btn-sm revoke-btn"
                    disabled={revokingId === token.id}
                    onclick={() => handleRevokeToken(token)}
                  >
                    <Icon name="trash" size={12} />
                    <span>{revokingId === token.id ? 'Revoking...' : 'Revoke'}</span>
                  </button>
                </div>
              {/each}
            </div>
          {/if}
        </div>
      </div>
    {/if}
  </div>

  {#snippet footer({ close })}
    <button type="button" class="btn" disabled={savingProfile || creatingToken} onclick={close}>Close</button>
  {/snippet}
</Modal>

<style>
  .settings-wrap {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }

  .settings-tabs {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 3px;
    background: var(--bg-subtle);
    border-radius: var(--radius-md);
  }

  .tab-btn {
    flex: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    height: 30px;
    padding: 0 10px;
    border-radius: var(--radius-sm);
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .tab-btn:hover:not(.active) {
    color: var(--ink-primary);
  }

  .tab-btn.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .panel {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .alert-error {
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

  .field {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .field-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .field-help {
    font-size: 11.5px;
    color: var(--ink-muted);
    line-height: 1.4;
  }

  .readonly-value {
    min-height: 32px;
    padding: 4px 10px;
    display: flex;
    align-items: center;
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-subtle);
    color: var(--ink-secondary);
    font-size: 12.5px;
    overflow-wrap: anywhere;
  }

  .divider {
    height: 1px;
    background: var(--border-subtle);
    margin: 2px 0;
  }

  .panel :global(.set-select-full) {
    width: 100%;
    height: 34px;
  }

  .panel-actions {
    display: flex;
    justify-content: flex-end;
    padding-top: 4px;
  }

  /* Agent API Tokens Tab */
  .api-intro {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
  }

  .api-intro-text {
    font-size: 12px;
    color: var(--ink-secondary);
    flex: 1;
    min-width: 200px;
    line-height: 1.45;
  }

  .openapi-link {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-family: var(--font-mono);
    font-size: 11px;
    font-weight: 500;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease;
  }

  .openapi-link:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .token-reveal {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--pos-border);
    background: var(--pos-bg);
  }

  .token-reveal-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .token-reveal-title {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12.5px;
    font-weight: 600;
    color: var(--pos-ink);
  }

  .token-reveal-note {
    font-size: 11.5px;
    color: var(--ink-secondary);
  }

  .token-reveal-bar {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .token-code {
    flex: 1;
    min-width: 0;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    border: 1px solid var(--pos-border);
    color: var(--ink-primary);
    font-size: 11.5px;
    overflow-x: auto;
    white-space: nowrap;
  }

  .copy-token-btn.copied {
    background: var(--pos-ink);
    border-color: var(--pos-ink);
  }

  .create-token-card {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 13px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
  }

  .scope-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px;
  }

  .scope-option {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 7px 9px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    cursor: pointer;
    transition: background var(--dur-fast) ease, border-color var(--dur-fast) ease;
  }

  .scope-option:hover {
    background: var(--bg-sidebar);
  }

  .scope-option.checked {
    background: var(--bg-selected);
    border-color: var(--border-selected);
  }

  .scope-option input {
    margin-top: 2px;
    accent-color: var(--action-primary);
    cursor: pointer;
  }

  .scope-text {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  .scope-id {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .scope-desc {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.3;
  }

  .create-token-footer {
    display: flex;
    justify-content: flex-end;
  }

  .tokens-section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .tokens-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .loading-text {
    font-size: 11.5px;
  }

  .tokens-empty {
    padding: 16px 12px;
    text-align: center;
    border-radius: var(--radius-md);
    border: 1px dashed var(--border-hairline);
    color: var(--ink-muted);
    font-size: 12px;
  }

  .token-list {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    overflow: hidden;
  }

  .token-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-subtle);
  }

  .token-row:last-child {
    border-bottom: none;
  }

  .token-main {
    display: flex;
    flex-direction: column;
    gap: 5px;
    min-width: 0;
    flex: 1;
  }

  .token-name-line {
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }

  .token-name {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .token-last-used {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .token-scopes {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .scope-pill {
    font-size: 10.5px;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
  }

  .revoke-btn {
    color: var(--neg-ink);
    border-color: var(--neg-border);
    background: var(--neg-bg);
    flex-shrink: 0;
  }

  .revoke-btn:hover:not(:disabled) {
    background: #ffe4e6;
    border-color: #fda4af;
    color: var(--neg-ink);
  }

  .settings-legal-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 7px;
    padding-top: 12px;
    margin-top: 4px;
    border-top: 1px solid var(--border-subtle);
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .settings-legal-row a {
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
  }

  .settings-legal-row a:hover {
    color: var(--ink-primary);
    text-decoration-color: var(--ink-primary);
  }

  .settings-legal-dot {
    color: var(--border-strong);
    user-select: none;
  }

  @media (max-width: 767px) {
    .scope-grid {
      grid-template-columns: 1fr;
    }

    .tab-btn {
      height: 44px;
      font-size: 12px;
    }

    .panel :global(.input),
    .panel :global(.set-select-full),
    .panel-actions .btn,
    .create-token-footer .btn {
      height: 44px;
    }

    .token-row {
      flex-direction: column;
      align-items: stretch;
    }

    .revoke-btn {
      height: 38px;
    }

    .settings-legal-row {
      row-gap: 0;
      padding-top: 4px;
    }

    .settings-legal-row a {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      min-width: 44px;
      min-height: 44px;
    }
  }
</style>
