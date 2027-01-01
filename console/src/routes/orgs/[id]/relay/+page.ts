import { error, isHttpError, redirect } from '@sveltejs/kit';
import type { Host } from '$lib/api-types';
import { apiCall, failureMessage, redirectIfSignedOut } from '$lib/api';
import { record } from '$lib/database-shape';
import { parseRelaySetup, type RelaySetup } from '$lib/relay-setup';
import { signinLocation } from '$lib/safe-next';
import { parseHost } from '$lib/shape';
import { isUuid } from '$lib/validate';
import type { PageLoad } from './$types';

// The SSH relay (docs/spec-ssh-relay.md, spec-ssh-relay-setup.md), for the organization's owner: once there is one, and
// where they may set one up (api-v1 v1.156), or hosts still trust one that they had (v1.158). Anyone else gets the page of an address that does not exist.
export const load: PageLoad = async ({ depends, fetch, params, parent, url }) => {
	depends('org:relay');
	const { user, owner, orgs } = await parent();
	if (!user) redirect(303, signinLocation(url));
	const org = orgs.find((item) => item.id === params.id);
	if (!isUuid(params.id) || org?.role !== 'owner') error(404, 'Not Found');
	const asked = url.searchParams.get('guide') === '1';
	const none = { org, asked, setup: null as RelaySetup | null, hosts: [] as Host[], message: null as string | null };
	try {
		const [setup, list] = await Promise.all([apiCall(fetch, `/v1/orgs/${org.id}/relay`), apiCall(fetch, `/v1/orgs/${org.id}/hosts`)]);
		const items = Array.isArray(list) ? list : record(list)?.items;
		const hosts = (Array.isArray(items) ? items : []).map(parseHost).filter((host): host is Host => host != null && host.status !== 'revoked');
		const parsed = parseRelaySetup(setup);
		if (!parsed) return { ...none, message: 'The API returned an unexpected response.' };
		if (!owner && !parsed.relay && !parsed.may_set_up && parsed.left_hosts.length === 0) error(404, 'Not Found');
		return { ...none, setup: parsed, hosts };
	} catch (err) {
		if (isHttpError(err)) throw err;
		redirectIfSignedOut(err, url);
		return { ...none, message: failureMessage(err) };
	}
};
