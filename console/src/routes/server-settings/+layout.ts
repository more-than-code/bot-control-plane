import { error, redirect } from '@sveltejs/kit';
import { signinLocation } from '$lib/safe-next';
import type { LayoutLoad } from './$types';

// Server settings (api-v1 v1.102, docs/spec-server-settings-page.md), for the server's owner. Anyone else gets the page
// of an address that does not exist. The load reads nothing: the pages ask for a passkey first, each time they open, and
// a load that ran ahead of a tap (a hovered link) must not ask or use up a challenge.
export const load: LayoutLoad = async ({ parent, url }) => {
	const { user, owner } = await parent();
	if (!user) redirect(303, signinLocation(url));
	if (!owner) error(404, 'Not Found');
	return {};
};
