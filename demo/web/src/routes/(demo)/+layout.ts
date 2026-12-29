import { redirect } from '@sveltejs/kit';
import { i18n } from '$lib/i18n';
import type { LayoutLoad } from './$types';

let started = false;

/** The page's language, once: `?lang=` from a page that links here in one, else the saved choice or the browser's. */
export const load: LayoutLoad = async ({ url }) => {
	if (started) return;
	started = true;
	const lang = url.searchParams.get('lang');
	if (!i18n.isLocale(lang)) return i18n.start();
	// A language that does not load leaves English.
	await i18n.setLocale(lang).catch(() => {});
	// Out of the address, or a reload would undo a choice made on the page.
	const rest = new URL(url);
	rest.searchParams.delete('lang');
	redirect(307, rest.pathname + rest.search);
};
