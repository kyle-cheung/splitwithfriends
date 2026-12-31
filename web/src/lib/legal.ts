/**
 * Centralized legal & operator metadata for Receipt Club's public /terms and /privacy pages.
 */

export type ActiveAIProvider = 'gemini' | 'openai' | 'both';

export interface LegalConfig {
  productName: string;
  operatorLegalName: string;
  contactEmail: string;
  domain: string;
  effectiveDate: string;
  governingLaw: string;
  courtLocation: string;
  hostingRegion: string;
  logRetention: string;
  backupRetention: string;
  /** Set to 'gemini', 'openai', or 'both' to match the AI provider(s) active in production. */
  activeAIProvider: ActiveAIProvider;
  /** Set to true if the production domain is proxied through Cloudflare. */
  cloudflareProxied: boolean;
  /** Set to true if Cloudflare Web Analytics is enabled for the production domain. */
  cloudflareWebAnalytics: boolean;
}

export const LEGAL_CONFIG: LegalConfig = {
  productName: 'Receipt Club',
  operatorLegalName: 'Kyle Cheung',
  contactEmail: 'support@receiptclub.app',
  domain: 'receiptclub.app',
  effectiveDate: 'December 31, 2026',
  governingLaw: 'California, United States',
  courtLocation: 'San Francisco, California',
  hostingRegion: 'United States (Railway US West)',
  logRetention: 'up to 30 days (Railway plan default)',
  backupRetention: 'up to 7 days',
  activeAIProvider: 'both',
  cloudflareProxied: true,
  cloudflareWebAnalytics: true,
};

const PLACEHOLDER_RE = /\[[A-Z_]{4,}\]/;

export function isPlaceholderValue(value: string): boolean {
  return !value.trim() || PLACEHOLDER_RE.test(value);
}

/**
 * Returns the configured hostname (lowercased, without scheme or path) if `domain`
 * has been populated with a real domain instead of a launch placeholder.
 */
export function getConfiguredHostname(domain: string = LEGAL_CONFIG.domain): string | null {
  if (isPlaceholderValue(domain)) return null;
  const trimmed = domain.trim().toLowerCase();
  try {
    const url = trimmed.includes('://') ? new URL(trimmed) : new URL(`https://${trimmed}`);
    return url.hostname || null;
  } catch {
    return null;
  }
}

/**
 * Returns true only when LEGAL_CONFIG.domain is a real configured domain and the
 * current page is being served from a different non-local hostname (e.g. a third-party
 * self-hosted deployment of this open-source repo).
 */
export function isThirdPartyHost(): boolean {
  if (typeof window === 'undefined') return false;
  const officialHost = getConfiguredHostname();
  if (!officialHost) return false;

  const currentHost = window.location.hostname.trim().toLowerCase();
  if (
    !currentHost ||
    currentHost === officialHost ||
    currentHost === 'localhost' ||
    currentHost === '127.0.0.1' ||
    currentHost === '::1' ||
    currentHost === '[::1]'
  ) {
    return false;
  }
  return true;
}

export function getAIProviderDisplayName(provider: ActiveAIProvider = LEGAL_CONFIG.activeAIProvider): string {
  switch (provider) {
    case 'gemini':
      return 'Google (Gemini API)';
    case 'openai':
      return 'OpenAI';
    default:
      return 'Google (Gemini API) or OpenAI';
  }
}

export function getContactMailto(subject?: string): string | null {
  if (isPlaceholderValue(LEGAL_CONFIG.contactEmail)) return null;
  const email = LEGAL_CONFIG.contactEmail.trim();
  if (!subject) return `mailto:${email}`;
  return `mailto:${email}?subject=${encodeURIComponent(subject)}`;
}
