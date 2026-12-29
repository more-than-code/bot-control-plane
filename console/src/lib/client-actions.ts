import type { ActionResult } from '@sveltejs/kit';
import type { ClientAction } from './action-result';
import { accountAppsActions } from './actions/account-apps';
import { hostActions } from './actions/host';
import { orgActions, relayActions } from './actions/org';
import { projectActions } from './actions/project';
import { projectsActions } from './actions/projects';
import { signoutActions } from './actions/session';
import { connectActions, consentActions, copyActions, databaseActions, deviceActions, enrollActions, fillActions, fillFileActions, hostApprovalActions, inviteActions, moveActions, removalActions, restoreActions, setupActions, storageLinkActions, volumeCopyActions } from './actions/request-pages';

/**
 * Form actions that run in the browser (spec-console-embedded §4.4). Each entry is a route, as SvelteKit writes it
 * (`/projects/[id]`), and its actions by name (`default` for a bare `?/` or no action). A page's server actions move
 * here; a form without one finds no action (the console has no server).
 */
const ROUTES: Array<[route: string, actions: Record<string, ClientAction>]> = [
	['/projects', projectsActions],
	['/projects/[id]', projectActions],
	['/hosts/[id]', hostActions],
	['/orgs/[id]', orgActions],
	['/orgs/[id]/relay', relayActions],
	['/account/apps', accountAppsActions],
	['/oauth/consent', consentActions],
	['/device', deviceActions],
	['/enroll', enrollActions],
	['/enroll/[id]', hostApprovalActions],
	['/invite/[token]', inviteActions],
	['/connect/[id]', connectActions],
	['/fill/[id]', fillActions],
	['/fill-file/[id]', fillFileActions],
	['/setup/[id]', setupActions],
	['/remove/[id]', removalActions],
	['/copy/[id]', copyActions],
	['/copy-volume/[id]', volumeCopyActions],
	['/backup-storage/[id]', storageLinkActions],
	['/database/[id]', databaseActions],
	['/restore/[id]', restoreActions],
	['/move/[id]', moveActions],
	['/signout', signoutActions]
];

/** The route's params when pathname matches it (`[name]` takes one non-empty segment), else null. */
export function matchRoute(route: string, pathname: string): Record<string, string> | null {
	const want = route.split('/').filter(Boolean);
	const got = pathname.replace(/\/+$/, '').split('/').filter(Boolean);
	if (want.length !== got.length) return null;
	const params: Record<string, string> = {};
	for (let i = 0; i < want.length; i += 1) {
		const part = want[i];
		if (part.startsWith('[') && part.endsWith(']')) {
			let value: string;
			try {
				value = decodeURIComponent(got[i]);
			} catch {
				return null;
			}
			params[part.slice(1, -1)] = value;
		} else if (part !== got[i]) {
			return null;
		}
	}
	return params;
}

/** SvelteKit's action name in a URL: `?/create` is `create`; no `?/…` is `default`. */
export function actionName(url: URL): string {
	for (const key of url.searchParams.keys()) {
		if (key.startsWith('/')) return key.slice(1) || 'default';
	}
	return 'default';
}

/** The client action for a same-origin action URL, bound to its params, or null. */
export function findClientAction(
	url: URL,
	data: Record<string, unknown> = {}
): ((formData: FormData, signal?: AbortSignal) => Promise<ActionResult>) | null {
	if (typeof location !== 'undefined' && url.origin !== location.origin) return null;
	const name = actionName(url);
	for (const [route, actions] of ROUTES) {
		const params = matchRoute(route, url.pathname);
		if (!params) continue;
		const action = Object.hasOwn(actions, name) ? actions[name] : undefined;
		if (!action) return null;
		return (formData, signal) => action({ formData, params, url, data, signal });
	}
	return null;
}
