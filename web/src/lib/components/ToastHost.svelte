<script lang="ts">
  import { toast, type ToastItem } from '../stores/toast.svelte';
  import Icon from './Icon.svelte';

  async function runAction(item: ToastItem): Promise<void> {
    if (!item.action) return;
    toast.dismiss(item.id);
    await item.action.onClick();
  }
</script>

{#if toast.items.length > 0}
  <div class="toast-host" role="region" aria-label="Notifications" aria-live="polite">
    {#each toast.items as item (item.id)}
      <div class="toast-item variant-{item.variant}" role="status">
        <span class="toast-icon">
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
            onclick={() => runAction(item)}
          >
            {item.action.label}
          </button>
        {/if}

        <button
          type="button"
          class="toast-close"
          aria-label="Dismiss notification"
          onclick={() => toast.dismiss(item.id)}
        >
          <Icon name="x" size={13} />
        </button>
      </div>
    {/each}
  </div>
{/if}

<style>
  .toast-host {
    position: fixed;
    bottom: 18px;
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
  }

  .toast-item {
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
</style>
