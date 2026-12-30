import { COUNTRY_CURRENCY } from './currencyData.generated';
import { COUNTRY_TIMEZONES } from './timezoneCountry.generated';

const FALLBACK_CURRENCY = 'USD';

let zoneCountry: Map<string, string> | null = null;

function countryForTimeZone(timeZone: string | undefined): string | null {
  if (!timeZone) return null;
  if (!zoneCountry) {
    zoneCountry = new Map();
    for (const [country, zones] of Object.entries(COUNTRY_TIMEZONES)) {
      for (const zone of zones.split(' ')) zoneCountry.set(zone, country);
    }
  }
  return zoneCountry.get(timeZone) ?? null;
}

function countryForLanguageTag(tag: string): string | null {
  try {
    return new Intl.Locale(tag).region ?? null;
  } catch {
    return null;
  }
}

export interface CurrencySignals {
  timeZone?: string;
  languages?: readonly string[];
}

function browserSignals(): CurrencySignals {
  if (typeof navigator === 'undefined') return {};
  let timeZone: string | undefined;
  try {
    timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  } catch {
    timeZone = undefined;
  }
  const languages = navigator.languages?.length ? navigator.languages : [navigator.language];
  return { timeZone, languages };
}

/**
 * Best guess at the user's home currency. The time zone country wins because it tracks
 * where the device actually is (plenty of Canadians browse in en-US); browser language
 * regions are the fallback (e.g. a UTC time zone), then USD.
 */
export function detectHomeCurrency(signals: CurrencySignals = browserSignals()): string {
  const candidates = [
    countryForTimeZone(signals.timeZone),
    ...(signals.languages ?? []).map(countryForLanguageTag),
  ];
  for (const country of candidates) {
    const currency = country ? COUNTRY_CURRENCY[country] : undefined;
    if (currency) return currency;
  }
  return FALLBACK_CURRENCY;
}
