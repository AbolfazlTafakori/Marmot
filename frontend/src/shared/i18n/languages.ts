import type { Locale } from './context';

/** Each language under its own name, as a reader of it looks for it. */
export const LANGUAGE_NAMES: Record<Locale, string> = { fa: 'فارسی', en: 'English' };

export const otherLocale: Record<Locale, Locale> = { fa: 'en', en: 'fa' };
