<script lang="ts">
  import { onMount } from 'svelte';
  import GlassButton from '../glass/GlassButton.svelte';
  import LogoMark from '../LogoMark.svelte';
  import LegalLinks from '../LegalLinks.svelte';
  import {
    FAQ_TITLE,
    FAQS,
    HERO_CTA_LABEL,
    HOW_IT_WORKS,
    HOW_IT_WORKS_TITLE,
  } from '../../landing/content';
  import { attachPaperGrain } from '../../landing/grain';
  import { LEGAL_CONFIG } from '../../legal';
  import { interceptLinkClick } from '../../navigation';

  interface Props {
    onNavigateHome: () => void;
    onStartAuth: (mode: 'login' | 'register') => void;
  }

  let { onNavigateHome, onStartAuth }: Props = $props();

  let grainCanvas = $state<HTMLCanvasElement | null>(null);

  onMount(() => {
    window.scrollTo({ top: 0, behavior: 'auto' });
    return grainCanvas ? attachPaperGrain(grainCanvas) : undefined;
  });
</script>

<div class="how">
  <canvas bind:this={grainCanvas} class="how-grain" aria-hidden="true"></canvas>

  <div class="how-inner">
    <header class="how-top">
      <a class="how-wordmark" href="/" onclick={(e) => interceptLinkClick(e, onNavigateHome)}>
        <LogoMark />{LEGAL_CONFIG.productName}
      </a>
      <a
        class="how-signin"
        href="/login"
        onclick={(e) => interceptLinkClick(e, () => onStartAuth('login'))}
      >
        Sign in
      </a>
    </header>

    <main>
      <h1>{HOW_IT_WORKS_TITLE}</h1>
      <ol class="how-steps">
        {#each HOW_IT_WORKS as step (step.title)}
          <li>
            <h2>{step.title}</h2>
            <p>{step.body}</p>
          </li>
        {/each}
      </ol>

      <div class="how-cta">
        <GlassButton onclick={() => onStartAuth('register')}>{HERO_CTA_LABEL}</GlassButton>
      </div>

      <section aria-labelledby="faq-title">
        <h2 id="faq-title" class="how-section-title">{FAQ_TITLE}</h2>
        {#each FAQS as faq (faq.question)}
          <div class="how-faq">
            <h3>{faq.question}</h3>
            <p>{faq.answer}</p>
          </div>
        {/each}
      </section>
    </main>

    <footer class="how-foot">
      <LegalLinks variant="footer" />
    </footer>
  </div>
</div>

<style>
  .how {
    position: relative;
    min-height: 100dvh;
    background: #eef0f3;
    color: var(--ink-primary);
  }

  .how-grain {
    position: fixed;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
    image-rendering: pixelated;
  }

  .how-inner {
    position: relative;
    max-width: 1080px;
    margin: 0 auto;
    padding: 34px 32px calc(24px + env(safe-area-inset-bottom, 0px));
  }

  .how-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .how-wordmark {
    display: inline-flex;
    align-items: center;
    gap: 0.3em;
    font-family: var(--font-serif);
    font-size: 34px;
    line-height: 1;
    letter-spacing: -0.02em;
  }

  .how-signin {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    margin-right: -14px;
    padding: 0 14px;
    font-size: 13.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition: color 150ms ease;
  }

  .how-signin:hover {
    color: var(--ink-primary);
  }

  h1,
  .how-section-title {
    font-family: var(--font-serif);
    font-weight: 400;
    line-height: 1;
    letter-spacing: -0.024em;
  }

  h1 {
    margin: clamp(44px, 9vh, 88px) 0 clamp(26px, 4vh, 40px);
    font-size: clamp(46px, 7vw, 76px);
  }

  .how-section-title {
    margin: clamp(64px, 11vh, 104px) 0 26px;
    font-size: clamp(34px, 4.4vw, 48px);
  }

  .how-steps h2,
  h3 {
    font-size: 17px;
    font-weight: 600;
    line-height: 1.35;
    letter-spacing: -0.014em;
  }

  p {
    font-size: 16px;
    line-height: 1.55;
    letter-spacing: -0.006em;
    color: #374151;
    text-wrap: pretty;
  }

  .how-steps {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 40px;
    list-style: none;
    counter-reset: step;
  }

  .how-steps li {
    counter-increment: step;
    padding-top: 18px;
    border-top: 1px solid rgba(17, 24, 39, 0.16);
  }

  .how-steps li::before {
    content: counter(step);
    display: block;
    margin-bottom: 14px;
    font-family: var(--font-mono);
    font-size: 13px;
    color: var(--ink-secondary);
  }

  .how-steps p {
    margin-top: 6px;
  }

  .how-cta {
    height: 50px;
    margin-top: 36px;
  }

  .how-cta :global(button) {
    height: 100%;
    padding: 0 26px;
    font-size: 15.5px;
  }

  .how-faq {
    display: grid;
    grid-template-columns: 1fr 1.4fr;
    gap: 40px;
    padding: 20px 0;
    border-top: 1px solid rgba(17, 24, 39, 0.12);
  }

  .how-foot {
    margin-top: 64px;
  }

  @media (max-width: 760px) {
    .how-inner {
      padding: 16px 20px calc(20px + env(safe-area-inset-bottom, 0px));
    }

    .how-wordmark {
      font-size: 28px;
    }

    .how-steps {
      grid-template-columns: 1fr;
      gap: 22px;
    }

    .how-steps li {
      display: grid;
      grid-template-columns: 28px 1fr;
    }

    .how-steps li::before {
      grid-row: span 2;
      margin: 0;
      line-height: 23px;
    }

    .how-faq {
      grid-template-columns: 1fr;
      gap: 6px;
      padding: 18px 0;
    }

    .how-foot :global(.legal-link) {
      min-height: 44px;
    }
  }
</style>
