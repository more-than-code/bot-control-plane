import type { ActionResult } from '@sveltejs/kit';
import { copyGitHubReturn, type ReturnTab } from './github-return';
import { isGitHubAuthorizeUrl } from './settings-auto';

export const CONNECT_TAB_BLOCKED = 'The browser blocked the new tab. Allow pop-ups for this site, or use Settings → Registries.';
const CONNECT_FAILED = 'Could not start Connect GitHub.';

type Tab = Pick<Window, 'close' | 'location' | 'opener'> & ReturnTab;

/**
 * Connect GitHub from the Image field (DD 6he4). The console has no server, so a plain form post in a new tab got
 * "method not allowed". The tab opens on the click (so no pop-up blocker stops it), the `connectGitHub` client action
 * asks the API for GitHub's authorize URL, and the tab goes there; the drawer keeps its unsaved edit. The return
 * target the action keeps in this tab's storage is copied to the new tab, where the callback page reads it.
 * Returns null on success, else the line to show.
 */
export async function connectGitHubInNewTab(
	action: string,
	post: (action: string, formData: FormData) => Promise<ActionResult>,
	open: () => Tab | null = () => window.open('', '_blank')
): Promise<string | null> {
	const tab = open();
	if (!tab) return CONNECT_TAB_BLOCKED;
	tab.opener = null;
	let result: ActionResult;
	try {
		result = await post(action, new FormData());
	} catch {
		result = { type: 'error', error: null };
	}
	if (result.type === 'redirect' && isGitHubAuthorizeUrl(result.location)) {
		copyGitHubReturn(tab);
		tab.location.href = result.location;
		return null;
	}
	tab.close();
	const message = result.type === 'failure' ? result.data?.message : undefined;
	return typeof message === 'string' && message !== '' ? message : CONNECT_FAILED;
}
