import { error, isHttpError, isRedirect, redirect, type RequestEvent } from '@sveltejs/kit';
import { ApiError, apiFetch, requireUser } from '$lib/request-api';
import en from '$lib/i18n/en';
import { isRecord } from '$lib/shape';
import { isConnectRequestId } from '$lib/connect-request';
import { isUuid } from '$lib/validate';
import { githubFailureCode, GITHUB_NOTES, type GitHubNoteCode } from '$lib/settings-auto';
import { rememberGitHubReturn, takeGitHubReturn } from '$lib/github-return';

const OAUTH_CODE = /^[\x21-\x7E]{1,512}$/;
const STATE = /^[A-Za-z0-9_-]{43}$/;

/**
 * GitHub returns here after Connect GitHub (api-v1 v1.29 item 3). The code and state go to the API, which checks the
 * state is this user's and unused; the browser then returns to the project's Settings → Registries with a short
 * `?github=` code. The token never reaches the console. A Connect GitHub started from chat (api-v1 v1.31) returns to
 * its connect page `/connect/<id>` instead: the id comes from the API answer, or from the kept return target on a
 * failure. That id also rides in the callback body (api-v1 v1.39 item 1), so the API can record a failure on that
 * request. Since spec-console-embedded §12 A2 this is a console page: the return target comes from this tab's storage
 * ($lib/github-return), not cookies, and `routes/auth/github/callback/+page.ts` runs it in the browser.
 */
export async function githubCallback(event: RequestEvent): Promise<{ passkey: true }> {
	requireUser(event);
	const { project, connect } = takeGitHubReturn();
	function back(code: GitHubNoteCode, id: string = project): never {
		if (connect !== '') redirect(303, `/connect/${connect}?github=${code}`);
		if (!isUuid(id)) error(400, en[GITHUB_NOTES[code].text]);
		redirect(303, `/projects/${id}?tab=settings&github=${code}#registries`);
	}

	const params = event.url.searchParams;
	if (params.get('error')) back('denied');
	const code = params.get('code') ?? '';
	const state = params.get('state') ?? '';
	if (!OAUTH_CODE.test(code) || !STATE.test(state)) back('expired');

	let payload: unknown;
	try {
		const body = connect !== '' ? { code, state, connect_request_id: connect } : { code, state };
		payload = await apiFetch(event, '/v1/auth/github/callback', { method: 'POST', body: JSON.stringify(body) });
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		// A protected project (api-v1 v1.103): the API has not used the code. The page asks for the passkey and comes back.
		if (err instanceof ApiError && err.code === 'step_up_required') {
			rememberGitHubReturn(project, connect);
			return { passkey: true };
		}
		if (err instanceof ApiError) back(githubFailureCode(err.code, err.msg));
		console.error('bot api request failed');
		back('failed');
	}
	const projectId = isRecord(payload) && typeof payload.project_id === 'string' ? payload.project_id : '';
	// The request the API bound to this state wins over the kept target.
	const requestId = isRecord(payload) ? payload.connect_request_id : undefined;
	if (isConnectRequestId(requestId)) redirect(303, `/connect/${requestId}?github=connected`);
	back('connected', isUuid(projectId) ? projectId : project);
}
