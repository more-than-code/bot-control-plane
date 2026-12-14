/**
 * The theme's browser storage key (the kit's `createTheme` and the `data-key` of `static/theme-init.js`).
 * Before the kit theme (product-kit web/v0.5.0) the console kept the choice in the `bot_ui_theme` cookie.
 */
export const THEME_KEY = 'deploybot.theme';

/** The old cookie, read once by `adoptLegacyTheme`. Remove both once browsers have moved over. */
export const LEGACY_THEME_COOKIE = 'bot_ui_theme';

type ThemeStore = Pick<Storage, 'getItem' | 'setItem'>;

/**
 * Copies a light or dark choice from the old cookie to the kit's storage key when nothing is saved there yet, then clears
 * the cookie, so a person keeps the theme they picked. Runs before `createTheme` reads the key. Outside the
 * browser, or with storage turned off, it does nothing.
 */
export function adoptLegacyTheme(storage: ThemeStore | null, doc: { cookie: string } | null): void {
	if (!storage || !doc) return;
	const match = /(?:^|;\s*)bot_ui_theme=([^;]*)/.exec(doc.cookie);
	if (!match) return;
	const value = match[1];
	try {
		if (storage.getItem(THEME_KEY) === null && (value === 'light' || value === 'dark')) storage.setItem(THEME_KEY, value);
	} catch {
		return; // Storage refused: keep the cookie for the next load.
	}
	doc.cookie = `${LEGACY_THEME_COOKIE}=; Path=/; Max-Age=0; SameSite=Lax`;
}
