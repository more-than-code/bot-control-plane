import { createI18n, type MessageKey } from '@more-than-code/product-kit-web/i18n';
import en from './i18n/en';
import { leaveSaved } from './leave-saved';

/**
 * The languages of the demo's page: a first visit follows the browser's language. The choice is kept under the
 * console's name for it (console/src/lib/i18n.ts), so the visitor's console, on this same origin, opens in it too.
 */
export const i18n = createI18n({
	key: 'deploybot_locale',
	base: en,
	locales: { 'zh-CN': () => import('./i18n/zh-CN'), 'zh-TW': () => import('./i18n/zh-TW') },
	kit: { 'zh-TW': () => import('./i18n/kit-zh-TW') },
	detect: true
});
export const t = i18n.t;

/** Shows the language a link asked for. It is not the visitor's own choice, so it is not kept. */
export const showLinked = (locale: typeof i18n.locale) => leaveSaved('deploybot_locale', () => i18n.setLocale(locale));

export type TextKey = MessageKey<typeof en>;
export type Translate = typeof t;

/** A sentence with a link in it, as the text before and after its `{link}`. */
export function aroundLink(key: TextKey): [before: string, after: string] {
	const [before, after = ''] = t(key).split('{link}');
	return [before, after];
}
