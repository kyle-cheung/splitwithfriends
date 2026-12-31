<script lang="ts">
  interface Props {
    variant: 'consent' | 'footer';
    newTab?: boolean;
    compact?: boolean;
    align?: 'center' | 'left';
    onNavigateLegal?: (page: 'terms' | 'privacy') => void;
  }

  let {
    variant,
    newTab = false,
    compact = false,
    align = 'center',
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
  <p class="legal-consent {compact ? 'compact' : ''} {align === 'left' ? 'align-left' : ''}">
    By continuing, you acknowledge that you understand and agree to the
    <a
      class="legal-link"
      href="/terms"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'terms')}
    >Terms &amp; Conditions</a>
    and
    <a
      class="legal-link"
      href="/privacy"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'privacy')}
    >Privacy Policy</a>.
  </p>
{:else}
  <nav
    class="legal-footer {compact ? 'compact' : ''} {align === 'left' ? 'align-left' : ''}"
    aria-label="Legal"
  >
    <a
      class="legal-link"
      href="/terms"
      target={newTab ? '_blank' : undefined}
      rel={newTab ? 'noopener noreferrer' : undefined}
      onclick={(e) => handleLinkClick(e, 'terms')}
    >Terms</a>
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
    margin: 0 auto;
    max-width: 372px;
    font-size: 12px;
    line-height: 1.5;
    color: var(--ink-secondary);
    text-align: center;
    text-wrap: balance;
  }

  .legal-consent.compact {
    max-width: none;
    font-size: 11.5px;
  }

  .legal-consent.align-left {
    margin: 0;
    text-align: left;
  }

  .legal-footer {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0;
    font-size: 13px;
    line-height: 1.4;
    color: var(--ink-secondary);
  }

  .legal-footer.align-left {
    justify-content: flex-start;
  }

  .legal-footer.compact {
    font-size: 12px;
  }

  .legal-consent .legal-link {
    white-space: nowrap;
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
    transition:
      color var(--dur-fast) ease,
      text-decoration-color var(--dur-fast) ease;
  }

  .legal-consent .legal-link:hover {
    color: var(--ink-primary);
    text-decoration-color: var(--ink-primary);
  }

  .legal-footer .legal-link {
    display: inline-flex;
    align-items: center;
    min-height: 32px;
    padding: 0 10px;
    color: var(--ink-secondary);
    text-decoration: none;
    transition:
      color var(--dur-fast) ease,
      text-decoration-color var(--dur-fast) ease;
  }

  .legal-footer .legal-link:hover {
    color: var(--ink-primary);
    text-decoration: underline;
    text-underline-offset: 3px;
    text-decoration-color: var(--ink-primary);
  }

  @media (max-width: 767px) {
    .legal-footer .legal-link {
      min-height: 44px;
    }
  }

  .legal-link:focus-visible {
    outline: 2px solid var(--focus-ring);
    outline-offset: 2px;
    border-radius: 3px;
  }
</style>
