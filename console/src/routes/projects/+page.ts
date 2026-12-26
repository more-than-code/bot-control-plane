import { redirect } from '@sveltejs/kit';
import { creatableOrgs } from '$lib/actions/projects';
import { apiList, failureMessage, redirectIfSignedOut } from '$lib/api';
import type { Org } from '$lib/api-types';
import { signinLocation } from '$lib/safe-next';
import { parseProject } from '$lib/shape';
import type { PageLoad } from './$types';

// Ported to the browser (spec-console-embedded §9 PR 3): the page calls /v1 itself; actions are $lib/actions/projects.
export const load: PageLoad = async ({ fetch, parent, url }) => {
	const layout = await parent();
	if (!layout.user) redirect(303, signinLocation(url));
	const all = layout.orgs as Org[];
	// Not `orgs`: page data hides the layout's, whose roles the create action reads (DD 5gvg).
	const projectOrgs = creatableOrgs(all);
	const orgNames: Record<string, string> = Object.fromEntries(all.map((org) => [org.id, org.name]));
	// In an org but admin of none: no New project, only who to ask.
	const askOrgAdmin = projectOrgs.length === 0 && all.length > 0;
	try {
		const list = await apiList(fetch, '/v1/projects', parseProject);
		return { projects: list.items, omitted: list.omitted, truncated: list.truncated, message: null as string | null, projectOrgs, orgNames, askOrgAdmin };
	} catch (err) {
		redirectIfSignedOut(err, url);
		return { projects: [], omitted: 0, truncated: false, message: failureMessage(err) as string | null, projectOrgs, orgNames, askOrgAdmin };
	}
};
