import { apiCall, isSignedOut } from './api';
import { clearOpenStorage, visitStorage } from './catalog-open';
import { browserPrefs } from './desktop-notify';
import { signOutCleanup } from './problem-alerts';
import { signinLocation } from './safe-next';
import { STORAGE_PARAMS } from './storage-link';
import { forgetTerminal } from './terminal-key';

/** Signing out also forgets which catalog entries were open in this tab, its alert keys, the desktop notifications choice and the keys of its terminals. Every way to sign out calls it. */
export function forgetTab(): void {
	clearOpenStorage(visitStorage());
	signOutCleanup(visitStorage(), browserPrefs());
	forgetTerminal();
}

/** The parameters that name an approve page's request. The rest (`?github=`, an action name) belongs to the old visit. */
const REQUEST_PARAMS = ['code', 'request', ...STORAGE_PARAMS];

/** Sign-in, then back to the same approve page. */
export function switchLocation(url: URL): string {
	const next = new URL(url.pathname, url.origin);
	for (const name of REQUEST_PARAMS) {
		const value = url.searchParams.get(name);
		if (value !== null) next.searchParams.set(name, value);
	}
	return signinLocation(next);
}

/**
 * Ends the session, then answers where to sign in as someone else. Throws when the API did not end it: going on would
 * bring the person back to the page in the same account. A session that is already gone is ended.
 */
export async function switchAccount(fetchFn: typeof fetch, url: URL): Promise<string> {
	try {
		await apiCall(fetchFn, '/auth/signout', { method: 'POST' });
	} catch (err) {
		if (!isSignedOut(err)) throw err;
	}
	forgetTab();
	return switchLocation(url);
}
