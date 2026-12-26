/**
 * The language of the emails to a person (api-v1 v1.106, docs/spec-email-language.md): the account keeps the one the
 * console shows. It is saved when the account has none yet, and when the person changes it while signed in. Merely
 * opening the console in a browser with another language changes nothing.
 *
 * Returns the function to call with the page's state on every change; `save` failures are not shown.
 */
export function languageKeeper(save: (locale: string) => Promise<unknown>): (signedIn: boolean, saved: string | null, locale: string) => void {
	let shown: string | undefined;
	return (signedIn, saved, locale) => {
		const changed = shown !== undefined && shown !== locale;
		shown = locale;
		if (signedIn && (saved === null || changed)) save(locale).catch(() => {});
	};
}
