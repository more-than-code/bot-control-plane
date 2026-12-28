import { i18n } from '$lib/ask/i18n';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ url }) => {
	const lang = url.searchParams.get('lang');
	// A language that does not load leaves English.
	await i18n.setLocale(i18n.isLocale(lang) ? lang : 'en').catch(() => {});
};
