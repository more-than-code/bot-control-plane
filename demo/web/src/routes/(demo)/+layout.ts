import { i18n, showLinked } from '$lib/i18n';
import type { LayoutLoad } from './$types';

let started = false;

/** The page's language, once: `?lang=` from a page that links here in one, else the visitor's choice or the browser's. */
export const load: LayoutLoad = async ({ url }) => {
	if (started) return;
	started = true;
	const lang = url.searchParams.get('lang');
	if (!lang || !i18n.isLocale(lang)) return i18n.start();
	// A language that does not load leaves English.
	await showLinked(lang).catch(() => {});
};
