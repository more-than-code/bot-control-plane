import en from '../src/lib/i18n/en.ts';
import type { TextKey } from '../src/lib/i18n.ts';

/** A page's map of text keys as the English sentences it shows. */
export function said<K extends string>(keys: Record<K, TextKey>): Record<K, string> {
	return Object.fromEntries((Object.entries(keys) as [K, TextKey][]).map(([name, key]) => [name, (en as Record<string, string>)[key]])) as Record<K, string>;
}

/** The API client's sentence for an answer that does not fit the contract; a load and an action carry it in English. */
export const UNEXPECTED = en.api_unexpected;
