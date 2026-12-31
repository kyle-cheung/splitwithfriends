import type { PopoverSelectOption } from './components/PopoverSelect.svelte';
import { CURRENCY_DATA } from './currencyData.generated';

export interface CurrencyInfo {
  code: string;
  name: string;
  symbol: string;
  decimals: number;
}

/** Every supported currency, keyed by ISO code (generated from internal/domain). */
export const CURRENCIES: Record<string, CurrencyInfo> = Object.fromEntries(
  CURRENCY_DATA.map((c) => [c.code, { ...c }]),
);

export const CURRENCY_LIST: CurrencyInfo[] = Object.values(CURRENCIES);

/** PopoverSelect options for every currency, searchable by code, name ("yen"), or symbol. */
export const CURRENCY_OPTIONS: PopoverSelectOption[] = CURRENCY_LIST.map((c) => ({
  value: c.code,
  label: c.code,
  sublabel: c.name,
  badge: c.symbol !== c.code ? c.symbol : undefined,
}));

export function isSupportedCurrency(code: string | null | undefined): boolean {
  return !!code && Object.hasOwn(CURRENCIES, code.trim().toUpperCase());
}

export function getCurrencyInfo(code: string): CurrencyInfo {
  const upper = (code || 'USD').trim().toUpperCase();
  return (
    CURRENCIES[upper] ?? {
      code: upper,
      name: upper,
      symbol: upper,
      decimals: 2,
    }
  );
}

/**
 * Symbol as printed before a number: "$" and "₹" stay tight, letter symbols get a
 * space ("CHF ", "Rp "). Mirrors symbolNeedsSpace in internal/domain/currency.go.
 */
export function symbolPrefix(info: CurrencyInfo): string {
  return /\p{Sc}$/u.test(info.symbol) ? info.symbol : `${info.symbol} `;
}

/** Empty-input placeholder with the currency's decimal places ("0", "0.00", "0.000"). */
export function amountPlaceholder(code: string): string {
  const { decimals } = getCurrencyInfo(code);
  return decimals > 0 ? `0.${'0'.repeat(decimals)}` : '0';
}

export interface FormatMinorOptions {
  signed?: boolean;
  showCode?: boolean;
}

// One formatter per decimal count: building an Intl.NumberFormat is far slower than using one.
const numberFormats = new Map<string, Intl.NumberFormat>();

function numberFormat(decimals: number): Intl.NumberFormat {
  const key = String(decimals);
  let format = numberFormats.get(key);
  if (!format) {
    format = new Intl.NumberFormat('en-US', {
      minimumFractionDigits: decimals,
      maximumFractionDigits: decimals,
    });
    numberFormats.set(key, format);
  }
  return format;
}

/**
 * Format an integer minor-unit amount (e.g. 1250 USD -> "$12.50", 50000 VND -> "₫50,000").
 */
export function formatMinor(
  minor: number,
  currency: string,
  options: FormatMinorOptions = {},
): string {
  const info = getCurrencyInfo(currency);
  const safeMinor = Number.isFinite(minor) ? Math.trunc(minor) : 0;
  const factor = Math.pow(10, info.decimals);
  const absMajor = Math.abs(safeMinor) / factor;

  const formattedNumber = numberFormat(info.decimals).format(absMajor);

  const sign = safeMinor < 0 ? '-' : options.signed && safeMinor > 0 ? '+' : '';
  const suffix = options.showCode ? ` ${info.code}` : '';
  return `${sign}${symbolPrefix(info)}${formattedNumber}${suffix}`;
}

/**
 * Convert integer minor units to an unformatted numeric string suitable for form inputs.
 */
export function minorToInputString(minor: number, currency: string): string {
  const info = getCurrencyInfo(currency);
  const safeMinor = Number.isFinite(minor) ? Math.trunc(minor) : 0;
  if (info.decimals === 0) {
    return String(safeMinor);
  }
  const factor = Math.pow(10, info.decimals);
  const sign = safeMinor < 0 ? '-' : '';
  const absMinor = Math.abs(safeMinor);
  const whole = Math.floor(absMinor / factor);
  const frac = String(absMinor % factor).padStart(info.decimals, '0');
  return `${sign}${whole}.${frac}`;
}

/**
 * Strictly parse a user-entered non-negative monetary decimal string (or number)
 * into integer minor units using exact BigInt arithmetic (zero floating-point drift).
 * Matches backend ParseAmountToMinor semantics while optionally allowing a single
 * leading currency symbol and standard thousand-grouped commas.
 * Returns null if the input is empty, negative, or invalid.
 */
export function parseToMinor(input: string | number, currency: string): number | null {
  const info = getCurrencyInfo(currency);

  let raw: string;
  if (typeof input === 'number') {
    if (!Number.isFinite(input) || input < 0) return null;
    raw = String(input);
    if (raw.includes('e') || raw.includes('E')) return null;
  } else {
    raw = input;
  }

  let s = raw.trim();
  if (!s) return null;

  // Optionally strip a single leading currency symbol matching this currency.
  const sym = info.symbol.trim();
  if (sym && s.startsWith(sym)) {
    s = s.slice(sym.length).trimStart();
  } else if (info.symbol.includes('$') && s.startsWith('$')) {
    s = s.slice(1).trimStart();
  }

  if (!s) return null;

  // Reject explicit signs, scientific notation, whitespace, or any unexpected symbols.
  if (s.startsWith('-') || s.startsWith('+')) {
    return null;
  }

  const firstDot = s.indexOf('.');
  let wholePart = s;
  let fracPart = '';

  if (firstDot !== -1) {
    // Reject multiple decimal points.
    if (s.indexOf('.', firstDot + 1) !== -1) {
      return null;
    }
    // Reject decimal points entirely for 0-decimal currencies (e.g. VND, JPY).
    if (info.decimals === 0) {
      return null;
    }

    wholePart = s.slice(0, firstDot);
    fracPart = s.slice(firstDot + 1);

    // Allow a trailing decimal point (e.g. "3212." -> ".00") when wholePart is present,
    // while enforcing at most info.decimals ASCII digits after the decimal point.
    if (fracPart.length > info.decimals) {
      return null;
    }
    if (fracPart.length > 0 && !/^\d+$/.test(fracPart)) {
      return null;
    }
  }

  if (wholePart === '' && fracPart === '') {
    return null;
  }

  let wholeDigits = '';
  if (wholePart !== '') {
    // Accept either plain digits or standard 3-digit thousand-grouped commas (e.g. 1,234,567).
    if (/^\d+$/.test(wholePart)) {
      wholeDigits = wholePart;
    } else if (/^\d{1,3}(,\d{3})+$/.test(wholePart)) {
      wholeDigits = wholePart.replace(/,/g, '');
    } else {
      return null;
    }
  }

  const wholeBig = wholeDigits ? BigInt(wholeDigits) : 0n;
  const paddedFrac = info.decimals > 0 ? fracPart.padEnd(info.decimals, '0') : '';
  const fracBig = paddedFrac ? BigInt(paddedFrac) : 0n;
  const scale = 10n ** BigInt(info.decimals);
  const minorBig = wholeBig * scale + fracBig;

  if (minorBig > BigInt(Number.MAX_SAFE_INTEGER)) {
    return null;
  }

  return Number(minorBig);
}
