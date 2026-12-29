import { createI18n } from '@more-than-code/product-kit-web/i18n';
import en from './en';

/** The languages of the page /ask. The page that shows it says which, with `?lang=`; the demo's own page has a language choice ($lib/i18n.ts). */
export const i18n = createI18n({
	key: 'deploybot.ask.locale',
	base: en,
	locales: { 'zh-CN': () => import('./zh-CN'), 'zh-TW': () => import('./zh-TW') },
	kit: { 'zh-TW': () => import('$lib/i18n/kit-zh-TW') }
});
export const t = i18n.t;
