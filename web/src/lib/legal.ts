/**
 * Centralized legal & operator metadata for Receipt Club's public /terms and /privacy pages.
 *
 * Replace every `[PLACEHOLDER]` below before public launch, then run:
 *   grep -rnE '\[[A-Z_]{4,}\]' web/src/lib/legal.ts web/src/lib/components/TermsContent.svelte web/src/lib/components/PrivacyContent.svelte
 * to confirm zero placeholders remain.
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
  /** Set to 'gemini' or 'openai' to name only the AI provider active in production. */
  activeAIProvider: ActiveAIProvider;
  /** Set to true if the production domain is proxied through Cloudflare. */
  cloudflareProxied: boolean;
}

export const LEGAL_CONFIG: LegalConfig = {
  productName: 'Receipt Club',
  operatorLegalName: '[OPERATOR_LEGAL_NAME]',
  contactEmail: '[CONTACT_EMAIL]',
  domain: '[DOMAIN]',
  effectiveDate: '[EFFECTIVE_DATE]',
  governingLaw: '[GOVERNING_LAW]',
  courtLocation: '[COURT_LOCATION]',
  hostingRegion: '[HOSTING_REGION]',
  logRetention: '[LOG_RETENTION]',
  backupRetention: '[BACKUP_RETENTION]',
  activeAIProvider: 'both',
  cloudflareProxied: false,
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
