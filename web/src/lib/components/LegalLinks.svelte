<script lang="ts">
  interface Props {
    variant: 'consent' | 'footer';
    newTab?: boolean;
    compact?: boolean;
    onNavigateLegal?: (page: 'terms' | 'privacy') => void;
  }

  let {
    variant,
    newTab = false,
    compact = false,
    onNavigateLegal,
  }: Props = $props();

  function handleLinkClick(e: MouseEvent, page: 'terms' | 'privacy'): void {
    if (newTab) return;
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    if (onNavigateLegal) {
      e.preventDefault();
      onNavigateLegal(page);
      return;
    }
    if (typeof window !== 'undefined') {
      e.preventDefault();
      const target = `/${page}`;
      if (window.location.pathname !== target) {
        window.history.pushState({}, '', target);
        window.dispatchEvent(new PopStateEvent('popstate'));
      }
    }
  }
</script>

{#if variant === 'consent'}
  <p class="legal-consent {compact ? 'compact' : ''}">
    By continuing, you confirm you're 18 or older and agree to the
    <a
      class="legal-link"
      href="/terms"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'terms')}
    >Terms</a>.
    See our
    <a
      class="legal-link"
      href="/privacy"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'privacy')}
    >Privacy Policy</a>.
  </p>
{:else}
  <nav class="legal-footer {compact ? 'compact' : ''}" aria-label="Legal">
    <a
      class="legal-link"
      href="/terms"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'terms')}
    >Terms</a>
    <span class="legal-dot" aria-hidden="true">·</span>
    <a
      class="legal-link"
      href="/privacy"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'privacy')}
    >Privacy</a>
  </nav>
{/if}

<style>
  .legal-consent {
    margin: 0 0 12px;
    font-size: 12px;
    line-height: 1.45;
    color: var(--ink-secondary);
  }

  .legal-consent.compact {
    margin-bottom: 10px;
    font-size: 11.5px;
  }

  .legal-footer {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    font-size: 12px;
    line-height: 1.4;
    color: var(--ink-secondary);
  }

  .legal-footer.compact {
    font-size: 11.5px;
  }

  .legal-link {
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
    transition:
      color var(--dur-fast) ease,
      text-decoration-color var(--dur-fast) ease;
  }

  .legal-link:hover {
    color: var(--ink-primary);
    text-decoration-color: var(--ink-primary);
  }

  .legal-link:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
    border-radius: 2px;
  }

  .legal-dot {
    color: var(--border-strong);
    user-select: none;
  }
</style>
