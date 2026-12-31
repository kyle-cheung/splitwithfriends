import type { Plugin } from 'vite';
import {
  FAQ_TITLE,
  FAQS,
  HERO_HEADLINE,
  HERO_SUBCOPY,
  HOW_IT_WORKS,
  HOW_IT_WORKS_DESCRIPTION,
  HOW_IT_WORKS_PAGE_TITLE,
  HOW_IT_WORKS_PATH,
  HOW_IT_WORKS_TITLE,
  LANDING_DESCRIPTION,
  LANDING_TITLE,
} from './src/lib/landing/content';
import { LEGAL_CONFIG } from './src/lib/legal';

const SITE_URL = `https://${LEGAL_CONFIG.domain}/`;
const HEAD_SLOT = '<!--landing-head-->';
const BODY_SLOT = '<!--landing-body-->';

type PageKey = '/' | '/how-it-works' | 'other';

function pageKey(url: string): PageKey {
  const path = url.replace(/[?#].*$/, '').replace(/\/+$/, '') || '/';
  return path === '/' || path === '/how-it-works' ? path : 'other';
}

/**
 * Every route shares one index.html, so each page's version is wrapped in `<!--page KEY-->` markers and the
 * Go server keeps only the one being requested (see pageBlock in internal/api/spa.go).
 */
function pageBlock(key: PageKey, html: string): string {
  return `<!--page ${key}-->${html}<!--/page-->`;
}

function escapeHtml(text: string): string {
  return text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

function jsonLd(data: Record<string, unknown>): string {
  const json = JSON.stringify({ '@context': 'https://schema.org', ...data }).replaceAll('<', '\\u003c');
  return `<script type="application/ld+json">${json}</script>`;
}

function headTags(rawTitle: string, rawDescription: string): string {
  const title = escapeHtml(rawTitle);
  const description = escapeHtml(rawDescription);
  return [
    `<title>${title}</title>`,
    `<meta name="description" content="${description}" />`,
    `<meta property="og:type" content="website" />`,
    `<meta property="og:site_name" content="${escapeHtml(LEGAL_CONFIG.productName)}" />`,
    `<meta property="og:title" content="${title}" />`,
    `<meta property="og:description" content="${description}" />`,
    `<meta property="og:image" content="${SITE_URL}og.png" />`,
    `<meta property="og:image:width" content="1200" />`,
    `<meta property="og:image:height" content="630" />`,
    `<meta property="og:image:alt" content="${escapeHtml(HERO_HEADLINE)}" />`,
    `<meta name="twitter:card" content="summary_large_image" />`,
  ].join('\n    ');
}

function headHtml(key: PageKey): string {
  const homeTags = headTags(LANDING_TITLE, LANDING_DESCRIPTION);
  switch (key) {
    case '/':
      return homeTags + jsonLd({
        '@type': 'WebApplication',
        name: LEGAL_CONFIG.productName,
        url: SITE_URL,
        description: LANDING_DESCRIPTION,
        applicationCategory: 'FinanceApplication',
        operatingSystem: 'Any',
        browserRequirements: 'Requires JavaScript',
        offers: { '@type': 'Offer', price: '0', priceCurrency: 'USD' },
      });
    case '/how-it-works':
      return headTags(HOW_IT_WORKS_PAGE_TITLE, HOW_IT_WORKS_DESCRIPTION) + jsonLd({
        '@type': 'FAQPage',
        mainEntity: FAQS.map(({ question, answer }) => ({
          '@type': 'Question',
          name: question,
          acceptedAnswer: { '@type': 'Answer', text: answer },
        })),
      });
    case 'other':
      return homeTags;
  }
}

function bodyHtml(key: PageKey): string {
  if (key === 'other') return '';
  const content =
    key === '/'
      ? [
          `<h1>${escapeHtml(HERO_HEADLINE)}</h1>`,
          `<p>${escapeHtml(HERO_SUBCOPY)}</p>`,
          `<p>${escapeHtml(LANDING_DESCRIPTION)}</p>`,
        ]
      : [
          `<h1>${escapeHtml(HOW_IT_WORKS_TITLE)}</h1>`,
          `<ol>${HOW_IT_WORKS.map(
            (s) => `<li><strong>${escapeHtml(s.title)}.</strong> ${escapeHtml(s.body)}</li>`,
          ).join('')}</ol>`,
          `<h2>${escapeHtml(FAQ_TITLE)}</h2>`,
          ...FAQS.map((f) => `<h3>${escapeHtml(f.question)}</h3><p>${escapeHtml(f.answer)}</p>`),
        ];
  return [
    `<main class="static-landing">`,
    `<p><a href="/">${escapeHtml(LEGAL_CONFIG.productName)}</a></p>`,
    ...content,
    `<p><a href="${HOW_IT_WORKS_PATH}">${escapeHtml(HOW_IT_WORKS_TITLE)}</a> <a href="/signup">Sign up</a> <a href="/terms">Terms</a> <a href="/privacy">Privacy</a></p>`,
    `</main>`,
  ].join('\n      ');
}

const PAGE_KEYS: readonly PageKey[] = ['/', '/how-it-works', 'other'];

/** Fills the two landing slots in index.html, in dev and in the production build. */
export function landingHtml(): Plugin {
  return {
    name: 'landing-html',
    transformIndexHtml: {
      order: 'pre',
      handler(html, ctx) {
        if (!html.includes(HEAD_SLOT) || !html.includes(BODY_SLOT)) {
          throw new Error('index.html is missing a landing slot');
        }
        // The dev server knows the route, so it can pick the version itself. A build keeps them all.
        const render = (fill: (key: PageKey) => string): string =>
          ctx.server
            ? fill(pageKey(ctx.originalUrl ?? '/'))
            : PAGE_KEYS.map((key) => pageBlock(key, fill(key))).join('');
        // Replacer functions, because "$" in the copy is special in replacement strings
        return html
          .replace(HEAD_SLOT, () => render(headHtml))
          .replace(BODY_SLOT, () => render(bodyHtml));
      },
    },
  };
}
