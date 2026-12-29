<script lang="ts">
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { api } from '../api/client';
  import { extractErrorMessage } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type { ExpenseShareLink } from '../types';

  interface Props {
    expenseId: string;
    activeCount?: number;
    disabled?: boolean;
    onLinksChanged?: (activeCount: number) => void;
  }

  let {
    expenseId,
    activeCount = 0,
    disabled = false,
    onLinksChanged,
  }: Props = $props();

  const EXPIRY_OPTIONS: PopoverSelectOption[] = [
    { value: '168', label: '7 days' },
    { value: '336', label: '14 days' },
    { value: '720', label: '30 days' },
    { value: '0', label: 'Never expires' },
  ];

  let open = $state(false);
  let loading = $state(false);
  let creating = $state(false);
  let revokingId = $state<string | null>(null);
  let links = $state<ExpenseShareLink[]>([]);
  let expiryHours = $state('336');
  let popoverStyle = $state('');
  let copiedId = $state<string | null>(null);

  let triggerEl = $state<HTMLButtonElement | null>(null);
  let panelEl = $state<HTMLDivElement | null>(null);

  let activeLinks = $derived(links.filter((l) => l.active));
  let displayedCount = $derived(links.length > 0 || open ? activeLinks.length : activeCount);

  function portal(node: HTMLElement): () => void {
    document.body.appendChild(node);
    return () => {
      if (node.parentNode) node.parentNode.removeChild(node);
    };
  }

  function buildFullClaimUrl(link: ExpenseShareLink): string {
    if (typeof window !== 'undefined') {
      return `${window.location.origin}/claim/${link.token}`;
    }
    return link.share_url || `/claim/${link.token}`;
  }

  async function copyUrl(link: ExpenseShareLink): Promise<void> {
    const url = buildFullClaimUrl(link);
    try {
      await navigator.clipboard.writeText(url);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = url;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
    copiedId = link.id;
    toast.success('Claim link copied');
    setTimeout(() => {
      if (copiedId === link.id) copiedId = null;
    }, 1800);
  }

  function formatExpiry(expiresAt?: string | null): string {
    if (!expiresAt) return 'Never expires';
    const d = new Date(expiresAt);
    if (Number.isNaN(d.getTime())) return 'Expires soon';
    return `Expires ${d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' })}`;
  }

  async function loadLinks(): Promise<void> {
    loading = true;
    try {
      const res = await api.shareLinks.list(expenseId);
      links = res.share_links ?? [];
      onLinksChanged?.(links.filter((l) => l.active).length);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not load share links'));
    } finally {
      loading = false;
    }
  }

  async function handleCreateLink(): Promise<void> {
    if (creating) return;
    creating = true;
    try {
      const hours = Number.parseInt(expiryHours, 10);
      const created = await api.shareLinks.create(
        expenseId,
        Number.isFinite(hours) ? hours : 336,
      );
      links = [created, ...links];
      onLinksChanged?.(links.filter((l) => l.active).length);
      await copyUrl(created);
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not create share link'));
    } finally {
      creating = false;
    }
  }

  async function handleRevokeLink(link: ExpenseShareLink): Promise<void> {
    if (revokingId) return;
    revokingId = link.id;
    try {
      await api.shareLinks.revoke(expenseId, link.id);
      links = links.filter((l) => l.id !== link.id);
      onLinksChanged?.(links.filter((l) => l.active).length);
      toast.info('Share link revoked');
    } catch (err) {
      toast.error(extractErrorMessage(err, 'Could not revoke share link'));
    } finally {
      revokingId = null;
    }
  }

  function updatePosition(): void {
    if (!triggerEl || typeof window === 'undefined') return;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    if (vw < 768) {
      popoverStyle = '';
      return;
    }
    const rect = triggerEl.getBoundingClientRect();
    const width = Math.min(340, vw - 16);
    const estHeight = panelEl?.offsetHeight || 280;
    const spaceBelow = vh - rect.bottom - 12;
    const spaceAbove = rect.top - 12;
    const placeAbove = spaceBelow < estHeight && spaceAbove > spaceBelow;
    const top = placeAbove
      ? Math.max(8, rect.top - estHeight - 6)
      : Math.min(vh - estHeight - 8, rect.bottom + 6);
    const left = Math.max(8, Math.min(vw - width - 8, rect.right - width));
    popoverStyle = `top:${Math.round(top)}px;left:${Math.round(left)}px;width:${Math.round(width)}px;`;
  }

  async function toggleOpen(): Promise<void> {
    if (disabled) return;
    open = !open;
    if (open) {
      await tick();
      updatePosition();
      await loadLinks();
      await tick();
      updatePosition();
    }
  }

  function close(): void {
    open = false;
    triggerEl?.focus({ preventScroll: true });
  }

  $effect(() => {
    if (!open) return;

    const handlePointerDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (panelEl?.contains(target) || triggerEl?.contains(target)) return;
      if (target instanceof Element && target.closest('.ps-menu')) return;
      open = false;
    };

    const handleKeydown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (document.querySelector('.ps-menu')) return;
        e.preventDefault();
        e.stopPropagation();
        close();
      }
    };

    const handleReposition = () => updatePosition();

    document.addEventListener('mousedown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeydown, true);
    window.addEventListener('resize', handleReposition, { passive: true });
    window.addEventListener('scroll', handleReposition, true);

    return () => {
      document.removeEventListener('mousedown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeydown, true);
      window.removeEventListener('resize', handleReposition);
      window.removeEventListener('scroll', handleReposition, true);
    };
  });
</script>

<button
  bind:this={triggerEl}
  type="button"
  class="btn btn-sm esp-trigger {open ? 'open' : ''}"
  aria-haspopup="dialog"
  aria-expanded={open}
  {disabled}
  onclick={() => void toggleOpen()}
>
  <Icon name="share" size={12} />
  <span>Share claim link</span>
  {#if displayedCount > 0}
    <span class="esp-count mono-num">{displayedCount}</span>
  {/if}
</button>

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    {@attach portal}
    class="esp-mobile-backdrop"
    onclick={(e) => {
      if (e.target === e.currentTarget) close();
    }}
  ></div>

  <div
    {@attach portal}
    bind:this={panelEl}
    class="esp-popover"
    style={popoverStyle}
    role="dialog"
    aria-label="Share expense claim link"
  >
    <div class="esp-head">
      <div class="esp-head-copy">
        <span class="esp-title">Share claim link</span>
        <span class="esp-sub">
          Friends can claim only items on this receipt — other group expenses stay private.
        </span>
      </div>
      <button
        type="button"
        class="btn-icon"
        aria-label="Close share popover"
        onclick={close}
      >
        <Icon name="x" size={14} />
      </button>
    </div>

    <div class="esp-create-row">
      <div class="esp-expiry-wrap">
        <PopoverSelect
          options={EXPIRY_OPTIONS}
          value={expiryHours}
          onSelect={(val) => {
            expiryHours = val;
          }}
          compact
          ariaLabel="Link expiration"
          minWidth={132}
        />
      </div>
      <button
        type="button"
        class="btn btn-sm btn-primary esp-create-btn"
        disabled={creating}
        onclick={() => void handleCreateLink()}
      >
        <Icon name="link" size={12} />
        <span>{creating ? 'Creating...' : 'Create & copy link'}</span>
      </button>
    </div>

    <div class="esp-list-wrap">
      {#if loading && activeLinks.length === 0}
        <div class="esp-state">Loading links…</div>
      {:else if activeLinks.length === 0}
        <div class="esp-state">
          No active claim links yet. Create one to send to friends.
        </div>
      {:else}
        <div class="esp-list">
          {#each activeLinks as link (link.id)}
            <div class="esp-link-row">
              <div class="esp-link-meta">
                <span class="esp-link-url mono-num" title={buildFullClaimUrl(link)}>
                  /claim/{link.token.slice(0, 12)}…
                </span>
                <span class="esp-link-exp">{formatExpiry(link.expires_at)}</span>
              </div>

              <div class="esp-link-actions">
                <button
                  type="button"
                  class="btn btn-sm esp-copy-btn"
                  onclick={() => void copyUrl(link)}
                >
                  <Icon name={copiedId === link.id ? 'check' : 'copy'} size={12} />
                  <span>{copiedId === link.id ? 'Copied' : 'Copy'}</span>
                </button>
                <button
                  type="button"
                  class="btn-icon esp-revoke-btn"
                  title="Revoke link"
                  aria-label="Revoke share link"
                  disabled={revokingId === link.id}
                  onclick={() => void handleRevokeLink(link)}
                >
                  <Icon name="trash" size={13} />
                </button>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .esp-trigger {
    gap: 5px;
  }

  .esp-trigger.open {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .esp-count {
    font-size: 10.5px;
    padding: 0 5px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    line-height: 1.5;
  }

  :global(.esp-mobile-backdrop) {
    display: none;
  }

  :global(.esp-popover) {
    position: fixed;
    z-index: var(--z-popover);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    box-shadow: var(--shadow-popover);
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  :global(.esp-head) {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 8px;
    padding: 11px 12px 10px;
    border-bottom: 1px solid var(--border-subtle);
  }

  :global(.esp-head-copy) {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  :global(.esp-title) {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  :global(.esp-sub) {
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.4;
  }

  :global(.esp-create-row) {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-subtle);
    background: var(--bg-sidebar);
  }

  :global(.esp-expiry-wrap) {
    flex-shrink: 0;
  }

  :global(.esp-create-btn) {
    flex: 1;
  }

  :global(.esp-list-wrap) {
    padding: 8px 12px 12px;
    max-height: 220px;
    overflow-y: auto;
  }

  :global(.esp-state) {
    padding: 10px 4px;
    font-size: 11.5px;
    color: var(--ink-muted);
    text-align: center;
  }

  :global(.esp-list) {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  :global(.esp-link-row) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 7px 8px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
  }

  :global(.esp-link-meta) {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 1px;
  }

  :global(.esp-link-url) {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  :global(.esp-link-exp) {
    font-size: 10.5px;
    color: var(--ink-muted);
  }

  :global(.esp-link-actions) {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex-shrink: 0;
  }

  :global(.esp-revoke-btn) {
    color: var(--ink-muted);
  }

  :global(.esp-revoke-btn:hover:not(:disabled)) {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  @media (max-width: 767px) {
    :global(.esp-mobile-backdrop) {
      display: block;
      position: fixed;
      inset: 0;
      z-index: calc(var(--z-popover) - 1);
      background: rgba(17, 24, 39, 0.34);
    }

    :global(.esp-popover) {
      left: 10px !important;
      right: 10px !important;
      bottom: 12px !important;
      top: auto !important;
      width: auto !important;
      border-radius: var(--radius-lg);
    }

    :global(.esp-create-btn),
    :global(.esp-copy-btn) {
      min-height: 36px;
    }

    :global(.esp-revoke-btn) {
      width: 36px;
      height: 36px;
    }
  }
</style>
