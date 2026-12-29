import { error, redirect } from '@sveltejs/kit';
import { ApiError, apiCall, failureMessage, redirectIfSignedOut } from '$lib/api';
import { DATABASE_NAME } from '$lib/database-shape';
import { signinLocation } from '$lib/safe-next';
import { parseSqlOverview, type SqlOverview } from '$lib/sql-shape';
import { isUuid } from '$lib/validate';
import type { PageLoad } from './$types';

// SQL on one database (api-v1 v1.129, docs/spec-sql-runs.md), for the project's owners and admins. Reading this page
// starts nothing on the host.
export const load: PageLoad = async ({ fetch, parent, params, url }) => {
	const layout = await parent();
	if (!layout.user) redirect(303, signinLocation(url));
	if (!isUuid(params.id) || !DATABASE_NAME.test(params.name)) error(404, 'Not Found');
	const project = layout.projects.find((item) => item.id === params.id)?.name ?? null;
	try {
		const overview = parseSqlOverview(await apiCall(fetch, `/v1/projects/${params.id}/databases/${params.name}/sql-runs`));
		return { project, overview, refused: false, message: (overview ? null : 'The API returned an unexpected response.') as string | null };
	} catch (err) {
		redirectIfSignedOut(err, url);
		if (err instanceof ApiError && err.status === 404) error(404, 'Not Found');
		return { project, overview: null as SqlOverview | null, refused: err instanceof ApiError && err.code === 'forbidden', message: failureMessage(err) as string | null };
	}
};
