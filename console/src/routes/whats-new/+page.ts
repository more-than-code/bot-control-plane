import { browserEvent } from '$lib/browser-event';
import { changelogReleases } from '$lib/changelog-entries';
import { requireUser } from '$lib/request-api';
import type { PageLoad } from './$types';

/** "What's new" (spec-update-awareness §2.4): the releases in CHANGELOG.md, newest first. Signed-in users only. Runs in the browser (spec-console-embedded §9 PR 6b). */
export const load: PageLoad = async ({ parent, url, params }) => {
	requireUser(browserEvent({ url, params, data: await parent() }));
	return { releases: changelogReleases() };
};
