import { redirect } from '@sveltejs/kit';
import { signinLocation } from '$lib/safe-next';
import type { PageLoad } from './$types';

// Where the setup page of the approval site brings a new relay's line, after the # (docs/spec-ssh-relay-setup.md).
export const load: PageLoad = async ({ parent, url }) => {
	const { user, orgs } = await parent();
	if (!user) redirect(303, signinLocation(url));
	return { own: orgs.filter((org) => org.role === 'owner') };
};
