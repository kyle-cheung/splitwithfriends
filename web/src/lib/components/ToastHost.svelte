<script lang="ts">
  import { flip } from 'svelte/animate';
  import { cubicOut } from 'svelte/easing';
  import { toast } from '../stores/toast.svelte';
  import Icon from './Icon.svelte';

  interface Props {
    bottomOffset?: boolean;
  }

  let { bottomOffset = false }: Props = $props();

  const hoveredIds = new Set<string>();
  const focusedIds = new Set<string>();

  $effect(() => {
    const activeIds = new Set(toast.items.map((item) => item.id));
    for (const id of hoveredIds) {
      if (!activeIds.has(id)) hoveredIds.delete(id);
    }
    for (const id of focusedIds) {
      if (!activeIds.has(id)) focusedIds.delete(id);
    }
  });

  function syncPause(id: string): void {
    if (hoveredIds.has(id) || focusedIds.has(id)) {
      toast.pause(id);
    } else {
      toast.resume(id);
    }
  }

  function handleMouseEnter(id: string): void {
    hoveredIds.add(id);
    syncPause(id);
  }

  function handleMouseLeave(id: string): void {
    hoveredIds.delete(id);
    syncPause(id);
  }

  function handleFocusIn(id: string): void {
    focusedIds.add(id);
    syncPause(id);
  }

  function handleFocusOut(id: string, event: FocusEvent): void {
    const currentTarget = event.currentTarget as HTMLElement | null;
    if (
      currentTarget &&
      event.relatedTarget instanceof Node &&
      currentTarget.contains(event.relatedTarget)
    ) {
      return;
    }
    focusedIds.delete(id);
    syncPause(id);
  }

  function flipDuration(): number {
    if (
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      return 0;
    }
    return 180;
  }
</script>

<div
  class="toast-host {bottomOffset ? 'bottom-offset' : ''}"
  role="region"
  aria-label="Notifications"
  aria-live="polite"
  aria-atomic="false"
>
  {#each toast.items as item (item.id)}
    <div
      class="toast-slot"
      animate:flip={{ duration: flipDuration, easing: cubicOut }}
    >
      <div
        class={[
          'toast-item',
          `variant-${item.variant}`,
          item.durationMs > 0 && 'has-progress',
          item.paused && 'is-paused',
          item.exiting && 'is-exiting',
        ]}
        role={item.variant === 'error' ? 'alert' : 'status'}
        onmouseenter={() => handleMouseEnter(item.id)}
        onmouseleave={() => handleMouseLeave(item.id)}
        onfocusin={() => handleFocusIn(item.id)}
        onfocusout={(event) => handleFocusOut(item.id, event)}
      >
        <span class="toast-icon" aria-hidden="true">
          {#if item.variant === 'success'}
            <Icon name="check-circle" size={14} />
          {:else if item.variant === 'error'}
            <Icon name="alert-circle" size={14} />
          {:else if item.variant === 'warning'}
            <Icon name="alert-circle" size={14} />
          {:else}
            <Icon name="info" size={14} />
          {/if}
        </span>

        <span class="toast-msg">{item.message}</span>

        {#if item.action}
          <button
            type="button"
            class="toast-action"
            tabindex={item.exiting ? -1 : undefined}
            aria-label={item.action.label}
            aria-keyshortcuts={item.action.shortcut}
            onclick={() => toast.runAction(item)}
          >
            {#if item.action.icon}
              <Icon name={item.action.icon} size={16} />
            {:else}
              {item.action.label}
            {/if}
          </button>
        {/if}

        <button
          type="button"
          class="toast-close"
          aria-label="Dismiss notification"
          tabindex={item.exiting ? -1 : undefined}
          onclick={() => toast.dismiss(item.id)}
        >
          <Icon name="x" size={13} />
        </button>

        {#if item.durationMs > 0}
          <span
            class="toast-progress"
            aria-hidden="true"
            style="--toast-duration: {item.durationMs}ms"
          ></span>
        {/if}
      </div>
    </div>
  {/each}
</div>

<style>
  .toast-host {
    position: fixed;
    bottom: calc(18px + env(safe-area-inset-bottom, 0px));
    left: 50%;
    transform: translateX(-50%);
    z-index: var(--z-toast);
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    width: max-content;
    max-width: calc(100vw - 24px);
    pointer-events: none;
    transition: bottom 150ms var(--ease-out);
  }

  .toast-host.bottom-offset {
    bottom: calc(76px + env(safe-area-inset-bottom, 0px));
  }

  .toast-slot {
    display: flex;
    justify-content: center;
    max-width: 100%;
    pointer-events: none;
  }

  .toast-item {
    position: relative;
    overflow: hidden;
    pointer-events: auto;
    display: inline-flex;
    align-items: center;
    gap: 9px;
    min-height: 36px;
    max-width: 100%;
    padding: 7px 10px 7px 12px;
    border-radius: var(--radius-md);
    background: var(--ink-primary);
    color: var(--ink-inverse);
    font-size: 12.5px;
    font-weight: 500;
    box-shadow: var(--shadow-modal);
    border: 1px solid rgba(255, 255, 255, 0.08);
    animation: toastIn 150ms var(--ease-out);
  }

  .toast-item.has-progress {
    padding-bottom: 8px;
  }

  .toast-item.is-exiting {
    pointer-events: none;
    animation: toastOut 180ms cubic-bezier(0.4, 0, 1, 1) forwards;
  }

  .toast-icon {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
    color: #9ca3af;
  }

  .variant-success .toast-icon {
    color: #34d399;
  }

  .variant-error .toast-icon {
    color: #fb7185;
  }

  .variant-warning .toast-icon {
    color: #fbbf24;
  }

  .toast-msg {
    line-height: 1.35;
    word-break: break-word;
  }

  .toast-action {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    padding: 3px 7px;
    border-radius: var(--radius-xs);
    color: #93c5fd;
    font-size: 12px;
    font-weight: 600;
    flex-shrink: 0;
    transition: background var(--dur-fast) ease;
  }

  .toast-action:hover {
    background: rgba(255, 255, 255, 0.12);
  }

  .toast-close {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 22px;
    height: 22px;
    border-radius: var(--radius-xs);
    color: #9ca3af;
    flex-shrink: 0;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .toast-close:hover {
    background: rgba(255, 255, 255, 0.12);
    color: #ffffff;
  }

  .toast-action:focus-visible,
  .toast-close:focus-visible {
    outline: 2px solid rgba(147, 197, 253, 0.85);
    outline-offset: 1px;
  }

  .toast-progress {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 2px;
    background: rgba(255, 255, 255, 0.32);
    transform-origin: left center;
    pointer-events: none;
    will-change: transform;
    animation: toastCountdown var(--toast-duration, 4000ms) linear forwards;
  }

  .variant-success .toast-progress {
    background: rgba(52, 211, 153, 0.45);
  }

  .variant-error .toast-progress {
    background: rgba(251, 113, 133, 0.48);
  }

  .variant-warning .toast-progress {
    background: rgba(251, 191, 36, 0.45);
  }

  .toast-item.is-paused .toast-progress,
  .toast-item.is-exiting .toast-progress {
    animation-play-state: paused;
  }

  @keyframes toastIn {
    from {
      opacity: 0;
      transform: translateY(8px) scale(0.97);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  @keyframes toastOut {
    from {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
    to {
      opacity: 0;
      transform: translateY(4px) scale(0.97);
    }
  }

  @keyframes toastCountdown {
    from {
      transform: scaleX(1);
    }
    to {
      transform: scaleX(0);
    }
  }

  @keyframes toastInReduced {
    from {
      opacity: 0;
    }
    to {
      opacity: 1;
    }
  }

  @keyframes toastOutReduced {
    from {
      opacity: 1;
    }
    to {
      opacity: 0;
    }
  }

  @keyframes toastInTop {
    from {
      opacity: 0;
      transform: translateY(-8px) scale(0.97);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  @keyframes toastOutTop {
    from {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
    to {
      opacity: 0;
      transform: translateY(-4px) scale(0.97);
    }
  }

  @media (max-width: 767px) {
    .toast-host,
    .toast-host.bottom-offset {
      top: calc(var(--header-height, 56px) + 8px + env(safe-area-inset-top, 0px));
      bottom: auto;
    }

    .toast-item,
    .toast-item.has-progress {
      padding: 0 0 0 12px;
      gap: 0;
      animation: toastInTop 150ms var(--ease-out);
    }

    .toast-msg {
      padding: 8px 6px 8px 9px;
    }

    .toast-action,
    .toast-close {
      min-width: 44px;
      min-height: 44px;
    }

    .toast-item.is-exiting {
      animation: toastOutTop 180ms cubic-bezier(0.4, 0, 1, 1) forwards;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .toast-host {
      transition: none;
    }

    .toast-item {
      animation: toastInReduced 120ms ease-out;
    }

    .toast-item.is-exiting {
      animation: toastOutReduced 120ms ease-in forwards;
    }
  }
</style>
