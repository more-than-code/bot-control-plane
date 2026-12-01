import { actions as connectActions } from '$lib/connect-page';
import type { Actions } from './$types';

// The load and Decline run in the browser (+page.ts, $lib/client-actions). Continue sets the GitHub return cookies and
// redirects natively, so it stays here until the GitHub callback is a console page (spec §12 A2).
export const actions: Actions = { continue: connectActions.continue };
