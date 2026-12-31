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

export const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;

export type AmountParseErrorCode =
  | 'required'
  | 'invalid_format'
  | 'negative'
  | 'excess_decimals'
  | 'too_large';

export interface AmountParseResult {
  minor: number | null;
  errorCode: AmountParseErrorCode | null;
  errorMessage: string | null;
}

export interface ParseAmountInputOptions {
  allowBlank?: boolean;
  maxMinor?: number;
}

function stripOptionalCurrencyPrefix(trimmed: string, info: CurrencyInfo): string {
  const sym = info.symbol.trim();
  if (sym && trimmed.startsWith(sym)) {
    return trimmed.slice(sym.length).trimStart();
  }
  if (info.symbol.includes('$') && trimmed.startsWith('$')) {
    return trimmed.slice(1).trimStart();
  }
  return trimmed;
}

function isValidWholeDigits(wholePart: string): boolean {
  return (
    wholePart === '' ||
    /^\d+$/.test(wholePart) ||
    /^\d{1,3}(,\d{3})+$/.test(wholePart)
  );
}

/**
 * Strictly parse a user-entered non-negative monetary decimal string into
 * integer minor units using exact BigInt arithmetic (zero floating-point drift),
 * returning a typed error code and concise inline error message on failure.
 * Matches backend ParseAmountToMinor semantics while optionally allowing a single
 * leading currency symbol and standard thousand-grouped commas.
 */
export function parseAmountInput(
  raw: string,
  currency: string,
  opts: ParseAmountInputOptions = {},
): AmountParseResult {
  const trimmed = raw.trim();
  if (!trimmed) {
    if (opts.allowBlank) {
      return { minor: 0, errorCode: null, errorMessage: null };
    }
    return { minor: null, errorCode: 'required', errorMessage: 'Enter an amount' };
  }

  const info = getCurrencyInfo(currency);
  const s = stripOptionalCurrencyPrefix(trimmed, info);
  if (!s) {
    return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
  }

  // Reject explicit signs, scientific notation, whitespace, or any unexpected symbols.
  if (s.startsWith('-')) {
    return { minor: null, errorCode: 'negative', errorMessage: 'Must be 0 or more' };
  }
  if (s.startsWith('+')) {
    return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
  }

  const firstDot = s.indexOf('.');
  let wholePart = s;
  let fracPart = '';

  if (firstDot !== -1) {
    // Reject multiple decimal points.
    if (s.indexOf('.', firstDot + 1) !== -1) {
      return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
    }

    wholePart = s.slice(0, firstDot);
    fracPart = s.slice(firstDot + 1);

    if (wholePart === '' && fracPart === '') {
      return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
    }
    if (!isValidWholeDigits(wholePart)) {
      return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
    }
    if (fracPart.length > 0 && !/^\d+$/.test(fracPart)) {
      return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
    }

    // Reject decimal points entirely for 0-decimal currencies (e.g. VND, JPY),
    // and enforce at most info.decimals ASCII digits after the decimal point.
    if (info.decimals === 0) {
      return {
        minor: null,
        errorCode: 'excess_decimals',
        errorMessage: `Remove decimals for ${info.code}`,
      };
    }
    if (fracPart.length > info.decimals) {
      return {
        minor: null,
        errorCode: 'excess_decimals',
        errorMessage: `Up to ${info.decimals} ${info.decimals === 1 ? 'decimal' : 'decimals'} for ${info.code}`,
      };
    }
  } else if (wholePart === '' || !isValidWholeDigits(wholePart)) {
    return { minor: null, errorCode: 'invalid_format', errorMessage: 'Enter a valid amount' };
  }

  const wholeDigits = wholePart.includes(',') ? wholePart.replace(/,/g, '') : wholePart;
  const wholeBig = wholeDigits ? BigInt(wholeDigits) : 0n;
  const paddedFrac = info.decimals > 0 ? fracPart.padEnd(info.decimals, '0') : '';
  const fracBig = paddedFrac ? BigInt(paddedFrac) : 0n;
  const scale = 10n ** BigInt(info.decimals);
  const minorBig = wholeBig * scale + fracBig;

  const maxMinor = opts.maxMinor ?? MAX_AMOUNT_MINOR;
  if (minorBig > BigInt(maxMinor) || minorBig > BigInt(Number.MAX_SAFE_INTEGER)) {
    return { minor: null, errorCode: 'too_large', errorMessage: 'Amount is too large' };
  }

  return { minor: Number(minorBig), errorCode: null, errorMessage: null };
}

/**
 * Strictly parse a user-entered non-negative monetary decimal string (or number)
 * into integer minor units using exact BigInt arithmetic (zero floating-point drift).
 * Matches backend ParseAmountToMinor semantics while optionally allowing a single
 * leading currency symbol and standard thousand-grouped commas.
 * Returns null if the input is empty, negative, or invalid.
 */
export function parseToMinor(input: string | number, currency: string): number | null {
  let raw: string;
  if (typeof input === 'number') {
    if (!Number.isFinite(input) || input < 0) return null;
    raw = String(input);
    if (raw.includes('e') || raw.includes('E')) return null;
  } else {
    raw = input;
  }

  return parseAmountInput(raw, currency, { maxMinor: Number.MAX_SAFE_INTEGER }).minor;
}

/**
 * Normalize an amount input string when switching to `targetCurrency` while
 * preserving the printed face value (never re-scaling minor units by 100x).
 *
 * - Blank strings are returned unchanged.
 * - If the input has more fractional digits than `targetCurrency` supports and
 *   every excess digit is `'0'` (e.g. `"12.00"` -> JPY, `"12.500"` -> USD),
 *   the trailing zero fractional digits (and `.` for 0-decimal currencies) are stripped.
 * - If any excess fractional digit is non-zero (e.g. `"12.50"` -> JPY, `"12.125"` -> USD),
 *   the input string is left untouched so the field is flagged inline by `parseAmountInput`.
 */
export function normalizeAmountInputForCurrency(
  raw: string,
  targetCurrency: string,
): string {
  const trimmed = raw.trim();
  if (!trimmed) {
    return raw;
  }

  const firstDot = trimmed.indexOf('.');
  if (firstDot === -1 || trimmed.indexOf('.', firstDot + 1) !== -1) {
    return raw;
  }

  const intPart = trimmed.slice(0, firstDot);
  const fracPart = trimmed.slice(firstDot + 1);
  if (!isValidWholeDigits(intPart)) {
    return raw;
  }
  if (fracPart.length > 0 && !/^\d+$/.test(fracPart)) {
    return raw;
  }
  if (intPart === '' && fracPart === '') {
    return raw;
  }

  const targetDecimals = getCurrencyInfo(targetCurrency).decimals;
  if (targetDecimals === 0) {
    if (fracPart === '' || /^0+$/.test(fracPart)) {
      return intPart || '0';
    }
    return raw;
  }

  if (fracPart.length > targetDecimals) {
    const kept = fracPart.slice(0, targetDecimals);
    const excess = fracPart.slice(targetDecimals);
    if (/^0+$/.test(excess)) {
      return `${intPart}.${kept}`;
    }
    return raw;
  }

  return raw;
}
