import { readCookie } from './cookies';

/**
 * A plain cookie the browser writes (spec-console-embedded D6, §12 A8). Renamed from `bot_theme`, which the Node
 * console set HttpOnly, so `document.cookie` can neither read nor replace it. `static/theme-init.js` reads it
 * before the first paint.
 */
export const THEME_COOKIE = 'bot_ui_theme';
export const THEME_MAX_AGE = 31536000;

export const THEME_CHOICES = ['system', 'light', 'dark'] as const;

export type ThemeChoice = (typeof THEME_CHOICES)[number];

/** Allowlisted cookie value. Anything else, including a missing cookie, is system. */
export function parseTheme(value: string | null | undefined): ThemeChoice {
	if (value === 'light' || value === 'dark' || value === 'system') return value;
	return 'system';
}

/** The `document.cookie` string; not HttpOnly, like the time-zone cookie: a preference, not a secret. */
export function themeCookie(theme: ThemeChoice, secure: boolean): string {
	const securePart = secure ? '; Secure' : '';
	return `${THEME_COOKIE}=${theme}; Path=/; Max-Age=${THEME_MAX_AGE}; SameSite=Lax${securePart}`;
}

/** The saved choice (system when none). */
export function savedTheme(): ThemeChoice {
	return parseTheme(readCookie(THEME_COOKIE));
}

/** Stores the choice for the next page load. No-op outside the browser. */
export function rememberTheme(theme: ThemeChoice): void {
	if (typeof document === 'undefined') return;
	const secure = typeof location !== 'undefined' && location.protocol === 'https:';
	document.cookie = themeCookie(theme, secure);
}

/**
 * The toaster's theme. The `dark` class on <html> is the live state for all three
 * choices (system resolves through static/theme-init.js), so read it rather than the cookie.
 */
export function toasterTheme(
	root: { classList: { contains(token: string): boolean } } | null | undefined
): 'light' | 'dark' {
	return root?.classList.contains('dark') ? 'dark' : 'light';
}

/** Apply a choice on the document element. No-op outside the browser. */
export function applyThemeClass(theme: ThemeChoice): void {
	if (typeof document === 'undefined') return;
	const root = document.documentElement;
	const prefersDark =
		typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches;
	root.classList.toggle('dark', theme === 'dark' || (theme === 'system' && prefersDark));
	if (theme === 'system') root.setAttribute('data-theme', 'system');
	else root.removeAttribute('data-theme');
}
