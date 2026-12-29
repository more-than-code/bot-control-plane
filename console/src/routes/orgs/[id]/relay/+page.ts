import { error, redirect } from '@sveltejs/kit';
import type { Host } from '$lib/api-types';
import { apiCall, failureMessage, redirectIfSignedOut } from '$lib/api';
import { record } from '$lib/database-shape';
import { parseRelaySetup, type RelaySetup } from '$lib/relay-setup';
import { signinLocation } from '$lib/safe-next';
import { parseHost } from '$lib/shape';
import { isUuid } from '$lib/validate';
import type { PageLoad } from './$types';

// The SSH relay (api-v1 v1.135, docs/spec-ssh-relay.md), for the server's owner in an organization they own. Anyone
// else gets the page of an address that does not exist.
export const load: PageLoad = async ({ depends, fetch, params, parent, url }) => {
	depends('org:relay');
	const { user, owner, orgs } = await parent();
	if (!user) redirect(303, signinLocation(url));
	const org = orgs.find((item) => item.id === params.id);
	if (!owner || !isUuid(params.id) || org?.role !== 'owner') error(404, 'Not Found');
	const none = { org: { id: org.id, name: org.name }, setup: null as RelaySetup | null, hosts: [] as Host[], message: null as string | null };
	try {
		const [setup, list] = await Promise.all([apiCall(fetch, `/v1/orgs/${org.id}/relay`), apiCall(fetch, `/v1/orgs/${org.id}/hosts`)]);
		const items = Array.isArray(list) ? list : record(list)?.items;
		const hosts = (Array.isArray(items) ? items : []).map(parseHost).filter((host): host is Host => host != null && host.status !== 'revoked');
		const parsed = parseRelaySetup(setup);
		return parsed ? { ...none, setup: parsed, hosts } : { ...none, message: 'The API returned an unexpected response.' };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { ...none, message: failureMessage(err) };
	}
};
