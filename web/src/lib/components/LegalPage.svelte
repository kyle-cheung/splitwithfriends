<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Icon from './Icon.svelte';
  import PrivacyContent from './PrivacyContent.svelte';
  import TermsContent from './TermsContent.svelte';
  import { isThirdPartyHost, LEGAL_CONFIG } from '../legal';

  interface Props {
    page: 'terms' | 'privacy';
    onNavigateHome: () => void;
    onNavigateLegal: (page: 'terms' | 'privacy', hash?: string) => void;
  }

  let { page, onNavigateHome, onNavigateLegal }: Props = $props();

  let thirdPartyHost = $state(false);
  let previousTitle = '';

  function scrollToCurrentTarget(): void {
    if (typeof window === 'undefined') return;
    const hash = window.location.hash;
    if (hash && hash.length > 1) {
      const id = decodeURIComponent(hash.slice(1));
      const el = document.getElementById(id);
      if (el) {
        el.scrollIntoView({ behavior: 'auto', block: 'start' });
        return;
      }
    }
    window.scrollTo({ top: 0, behavior: 'auto' });
  }

  onMount(() => {
    previousTitle = document.title;
    thirdPartyHost = isThirdPartyHost();
    void tick().then(scrollToCurrentTarget);

    const handleHashChange = () => {
      scrollToCurrentTarget();
    };
    window.addEventListener('hashchange', handleHashChange);
    return () => {
      window.removeEventListener('hashchange', handleHashChange);
      if (previousTitle) {
        document.title = previousTitle;
      }
    };
  });

  $effect(() => {
    if (typeof document === 'undefined') return;
    document.title =
      page === 'terms'
        ? `Terms of Service · ${LEGAL_CONFIG.productName}`
        : `Privacy Policy · ${LEGAL_CONFIG.productName}`;
    void tick().then(scrollToCurrentTarget);
  });

  function handleHomeClick(e: MouseEvent): void {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    e.preventDefault();
    onNavigateHome();
  }

  function handleSwitchClick(e: MouseEvent, next: 'terms' | 'privacy'): void {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    e.preventDefault();
    if (next === page) {
      if (typeof window !== 'undefined' && window.location.hash) {
        window.history.replaceState({}, '', `/${next}`);
      }
      window.scrollTo({ top: 0, behavior: 'smooth' });
      return;
    }
    onNavigateLegal(next);
  }
</script>

<div class="legal-page">
  <header class="legal-header">
    <div class="legal-header-inner">
      <a class="legal-brand" href="/" onclick={handleHomeClick}>
        <span class="legal-brand-mark" aria-hidden="true">
          <Icon name="scale" size={14} strokeWidth={2.1} />
        </span>
        <span class="legal-brand-name">{LEGAL_CONFIG.productName}</span>
      </a>

      <nav class="legal-nav" aria-label="Legal documents">
        <a
          class="legal-nav-link {page === 'terms' ? 'active' : ''}"
          href="/terms"
          aria-current={page === 'terms' ? 'page' : undefined}
          onclick={(e) => handleSwitchClick(e, 'terms')}
        >
          Terms
        </a>
        <a
          class="legal-nav-link {page === 'privacy' ? 'active' : ''}"
          href="/privacy"
          aria-current={page === 'privacy' ? 'page' : undefined}
          onclick={(e) => handleSwitchClick(e, 'privacy')}
        >
          Privacy
        </a>
      </nav>
    </div>
  </header>

  <main class="legal-main">
    {#if thirdPartyHost}
      <div class="self-hosted-banner" role="note">
        <Icon name="info" size={15} />
        <p>
          This copy of {LEGAL_CONFIG.productName} is run by someone else. The policy below covers only
          <strong>{LEGAL_CONFIG.domain}</strong>. Ask this site's operator about theirs.
        </p>
      </div>
    {/if}

    {#if page === 'terms'}
      <TermsContent onNavigatePrivacy={(hash) => onNavigateLegal('privacy', hash)} />
    {:else}
      <PrivacyContent onNavigateTerms={(hash) => onNavigateLegal('terms', hash)} />
    {/if}

    <footer class="legal-page-foot">
      <a class="legal-back-link" href="/" onclick={handleHomeClick}>
        <Icon name="chevron-left" size={13} />
        <span>Back to {LEGAL_CONFIG.productName}</span>
      </a>
    </footer>
  </main>
</div>

<style>
  .legal-page {
    min-height: 100vh;
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }

  .legal-header {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    height: 56px;
    background: rgba(255, 255, 255, 0.94);
    backdrop-filter: blur(8px);
    border-bottom: 1px solid var(--border-hairline);
  }

  .legal-header-inner {
    max-width: 728px;
    height: 100%;
    margin: 0 auto;
    padding: 0 24px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }

  .legal-brand {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--ink-primary);
    text-decoration: none;
  }

  .legal-brand-mark {
    width: 24px;
    height: 24px;
    border-radius: var(--radius-sm);
    background: var(--action-primary);
    color: var(--ink-inverse);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .legal-brand-name {
    font-size: 14px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }

  .legal-nav {
    display: flex;
    align-items: center;
    gap: 18px;
  }

  .legal-nav-link {
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    text-decoration: none;
    padding: 4px 0;
    border-bottom: 2px solid transparent;
    transition:
      color var(--dur-fast) ease,
      border-color var(--dur-fast) ease;
  }

  .legal-nav-link:hover {
    color: var(--ink-primary);
  }

  .legal-nav-link.active {
    color: var(--ink-primary);
    border-bottom-color: var(--ink-primary);
  }

  .legal-main {
    max-width: 728px;
    margin: 0 auto;
    padding: 40px 24px 72px;
  }

  .self-hosted-banner {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 12px 14px;
    margin-bottom: 28px;
    border-radius: var(--radius-md);
    border: 1px solid var(--warn-border);
    background: var(--warn-bg);
    color: var(--ink-primary);
    font-size: 13.5px;
    line-height: 1.5;
  }

  .self-hosted-banner :global(.ic) {
    color: var(--warn-ink);
    flex-shrink: 0;
    margin-top: 2px;
  }

  .self-hosted-banner p {
    margin: 0;
  }

  .legal-main :global(.legal-doc) {
    font-size: 15px;
    line-height: 1.65;
    color: var(--ink-primary);
  }

  .legal-main :global(.legal-title-block) {
    margin-bottom: 24px;
  }

  .legal-main :global(.legal-doc h1) {
    margin: 0 0 6px;
    font-size: 28px;
    font-weight: 650;
    letter-spacing: -0.025em;
    line-height: 1.2;
    color: var(--ink-primary);
  }

  .legal-main :global(.legal-effective) {
    margin: 0;
    font-size: 13.5px;
    color: var(--ink-secondary);
  }

  .legal-main :global(.legal-doc h2) {
    margin: 34px 0 12px;
    font-size: 18px;
    font-weight: 600;
    letter-spacing: -0.015em;
    line-height: 1.35;
    color: var(--ink-primary);
    scroll-margin-top: 76px;
  }

  .legal-main :global(.legal-doc h3) {
    margin: 22px 0 8px;
    font-size: 15.5px;
    font-weight: 600;
    line-height: 1.4;
    color: var(--ink-primary);
    scroll-margin-top: 76px;
  }

  .legal-main :global(.legal-doc p) {
    margin: 0 0 14px;
  }

  .legal-main :global(.legal-doc ul) {
    margin: 0 0 16px;
    padding-left: 22px;
  }

  .legal-main :global(.legal-doc li) {
    margin-bottom: 7px;
  }

  .legal-main :global(.legal-doc li:last-child) {
    margin-bottom: 0;
  }

  .legal-main :global(.legal-doc a) {
    color: var(--ink-primary);
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
  }

  .legal-main :global(.legal-doc a:hover) {
    text-decoration-color: var(--ink-primary);
  }

  .legal-main :global(.legal-doc code) {
    font-family: var(--font-mono);
    font-size: 13px;
    padding: 1px 5px;
    border-radius: var(--radius-xs);
    background: var(--bg-subtle);
    color: var(--ink-primary);
  }

  .legal-main :global(.legal-summary) {
    margin: 22px 0 28px;
    padding: 16px 18px;
    border-radius: var(--radius-md);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
  }

  .legal-main :global(.legal-summary-title) {
    margin: 0 0 10px;
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .legal-main :global(.legal-summary ul) {
    margin-bottom: 10px;
    font-size: 14px;
  }

  .legal-main :global(.legal-summary ul:last-child) {
    margin-bottom: 0;
  }

  .legal-main :global(.legal-summary-note) {
    margin: 0;
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .legal-main :global(.table-wrap) {
    width: 100%;
    overflow-x: auto;
    -webkit-overflow-scrolling: touch;
    margin: 14px 0 18px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
  }

  .legal-main :global(.table-wrap table) {
    width: 100%;
    min-width: 480px;
    border-collapse: collapse;
    font-size: 14px;
    line-height: 1.55;
  }

  .legal-main :global(.table-wrap th),
  .legal-main :global(.table-wrap td) {
    text-align: left;
    vertical-align: top;
    padding: 10px 12px;
    border-bottom: 1px solid var(--border-hairline);
  }

  .legal-main :global(.table-wrap tr:last-child td) {
    border-bottom: none;
  }

  .legal-main :global(.table-wrap th) {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-secondary);
    background: var(--bg-sidebar);
  }

  .legal-main :global(.legal-contact) {
    color: var(--ink-secondary);
  }

  .legal-page-foot {
    margin-top: 48px;
    padding-top: 20px;
    border-top: 1px solid var(--border-hairline);
  }

  .legal-back-link {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    text-decoration: none;
  }

  .legal-back-link:hover {
    color: var(--ink-primary);
  }

  @media (max-width: 640px) {
    .legal-header-inner {
      padding: 0 16px;
    }

    .legal-main {
      padding: 28px 16px 56px;
    }

    .legal-main :global(.legal-doc h1) {
      font-size: 24px;
    }
  }

  @media print {
    .legal-header,
    .legal-page-foot,
    .self-hosted-banner {
      display: none;
    }

    .legal-main {
      max-width: none;
      padding: 0;
    }

    .legal-main :global(.table-wrap) {
      overflow: visible;
      border-color: #d1d5db;
    }

    .legal-main :global(.table-wrap table) {
      min-width: 0;
    }
  }
</style>
