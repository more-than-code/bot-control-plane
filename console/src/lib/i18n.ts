import { createI18n, type MessageKey, type MessageValues } from '@more-than-code/product-kit-web/i18n';
import en from './i18n/en';

/**
 * The console's languages (docs/spec-console-i18n.md), on the kit's `createI18n`: English is the base and the
 * default, and each other language is a table under `./i18n/` that downloads when it is chosen. Every text a person
 * reads comes from `t()`, called where it is shown or inside a function, never at a module's top level.
 */
export const i18n = createI18n({
	key: 'deploybot_locale',
	base: en,
	locales: { 'zh-CN': () => import('./i18n/zh-CN'), 'zh-TW': () => import('./i18n/zh-TW') },
	// The kit has its own text in Simplified Chinese; the Traditional is kept here.
	kit: { 'zh-TW': () => import('./i18n/zh-TW/kit') },
	regions: { en: 'en-NZ' },
	// A first visit follows the browser's language; a choice in the language menu is kept and wins.
	detect: true
});

export const t = i18n.t;
export type TextKey = MessageKey<typeof en>;

let started: Promise<void> | undefined;

/**
 * Applies the saved language, or the browser's on a first visit, once per page load. The root layout's load waits for it; a later run of that load
 * (every `invalidateAll`) must not read the saved choice again, or a browser with storage off would lose the choice made on this page.
 */
export function startLanguage(): Promise<void> {
	return (started ??= i18n.start());
}

const HAN = /\p{Script=Han}/u;

/** `lang` for a text that may be the API's English (an error's `msg`): "en" when the page is in another language. */
export function textLang(text: string | null | undefined): 'en' | undefined {
	return i18n.locale === 'en' || !text || HAN.test(text) ? undefined : 'en';
}

/** The sentences the API client, SvelteKit and the page loads put into errors and page data, in English whatever the language. */
const OWN_MESSAGES = [
	'api_unavailable',
	'api_timeout',
	'api_unexpected',
	'api_rejected',
	'api_failed',
	'api_sign_in',
	'auth_unavailable',
	'shell_no_route',
	'shell_internal_error',
	'enroll_bad_code',
	'device_bad_code',
	'github_note_connected',
	'github_note_expired',
	'github_note_scope',
	'github_note_failed',
	'github_note_forbidden',
	'github_note_denied',
	'github_note_off',
	'github_note_revoke_failed',
	'grant_expired',
	'grant_refused',
	// The API's own sentence (`ErrRequestWithdrawn` there), the same words in English.
	'req_withdrawn_open'
] as const;

/**
 * A failure's message as a page shows it. The console's own sentences travel in English (a load must not call `t()`,
 * its text would not follow the language) and are translated here, where they are shown; the API's text stays as it is.
 */
export function messageText(message: string): string {
	const key = OWN_MESSAGES.find((name) => en[name] === message);
	return key ? t(key) : message;
}

export type TextPart = { text: string; name: null } | { text: null; name: string };

/**
 * A sentence with markup in it (a link, a `<code>`), as parts in the language's own order: the page draws a part
 * that has a `name`, and shows the others as text. `values` fills the names that are plain text.
 */
export function textParts(key: TextKey, values: MessageValues = {}): TextPart[] {
	return t(key)
		.split(/\{(\w+)\}/)
		.map((piece, index): TextPart => {
			if (index % 2 === 0) return { text: piece, name: null };
			return Object.hasOwn(values, piece) ? { text: String(values[piece]), name: null } : { text: null, name: piece };
		})
		.filter((part) => part.text !== '');
}
