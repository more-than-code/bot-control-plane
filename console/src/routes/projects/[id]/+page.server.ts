import { actions as projectActions } from '$lib/project-page';
import type { Actions } from './$types';

// The page's load and other actions run in the browser (+page.ts, $lib/client-actions). Connect GitHub posts natively
// and sets the GitHub return cookie, so it stays here until the GitHub callback is a console page (spec §12 A2).
export const actions: Actions = { connectGitHub: projectActions.connectGitHub };
