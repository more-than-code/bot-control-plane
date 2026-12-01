/**
 * A plain cookie the browser writes (spec-console-embedded D6, §12 A8). Renamed from `bot_theme`, which the Node
 * console set HttpOnly, so `document.cookie` can neither read nor replace it.
 */
export const THEME_COOKIE = 'bot_ui_theme';
/** The retired HttpOnly cookie. The Node console moves its value to THEME_COOKIE and clears it (A8). */
export const LEGACY_THEME_COOKIE = 'bot_theme';
export const THEME_MAX_AGE = 31536000;

export const THEME_CHOICES = ['system', 'light', 'dark'] as const;

export type ThemeChoice = (typeof THEME_CHOICES)[number];

/** Allowlisted cookie value. Anything else, including a missing cookie, is system. */
export function parseTheme(value: string | null | undefined): ThemeChoice {
	if (value === 'light' || value === 'dark' || value === 'system') return value;
	return 'system';
}

/** Exactly one marker. Light adds nothing. The raw cookie is never included. */
export function themeMarker(theme: ThemeChoice): string {
	if (theme === 'dark') return ' class="dark"';
	if (theme === 'system') return ' data-theme="system"';
	return '';
}

/** Insert the marker on the first `<html` tag. */
export function applyThemeMarker(html: string, theme: ThemeChoice): string {
	return html.replace('<html', `<html${themeMarker(theme)}`);
}

/** The current cookie, else the retired one (A8), allowlisted. */
export function cookieTheme(current: string | undefined, legacy: string | undefined): ThemeChoice {
	return parseTheme(current ?? legacy);
}

/** The Node console's options when it moves a retired cookie's value over (A8): the same cookie the browser writes. */
export function themeCookieOptions(url: URL): { httpOnly: false; sameSite: 'lax'; path: '/'; maxAge: number; secure: boolean } {
	return { httpOnly: false, sameSite: 'lax', path: '/', maxAge: THEME_MAX_AGE, secure: url.protocol === 'https:' };
}

/** The `document.cookie` string; not HttpOnly, like the time-zone cookie: a preference, not a secret. */
export function themeCookie(theme: ThemeChoice, secure: boolean): string {
	const securePart = secure ? '; Secure' : '';
	return `${THEME_COOKIE}=${theme}; Path=/; Max-Age=${THEME_MAX_AGE}; SameSite=Lax${securePart}`;
}

/** Stores the choice for the next page load. No-op during SSR. */
export function rememberTheme(theme: ThemeChoice): void {
	if (typeof document === 'undefined') return;
	const secure = typeof location !== 'undefined' && location.protocol === 'https:';
	document.cookie = themeCookie(theme, secure);
}

/**
 * The toaster's theme. The `dark` class on <html> is the live state for all three
 * choices (system resolves through app.html), so read it rather than the cookie.
 */
export function toasterTheme(
	root: { classList: { contains(token: string): boolean } } | null | undefined
): 'light' | 'dark' {
	return root?.classList.contains('dark') ? 'dark' : 'light';
}

/** Apply a choice on the document element. No-op during SSR. */
export function applyThemeClass(theme: ThemeChoice): void {
	if (typeof document === 'undefined') return;
	const root = document.documentElement;
	const prefersDark =
		typeof window !== 'undefined' && window.matchMedia('(prefers-color-scheme: dark)').matches;
	root.classList.toggle('dark', theme === 'dark' || (theme === 'system' && prefersDark));
	if (theme === 'system') root.setAttribute('data-theme', 'system');
	else root.removeAttribute('data-theme');
}
