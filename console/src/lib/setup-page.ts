import { fail, isHttpError, isRedirect, type Action, type RequestEvent } from '@sveltejs/kit';
import { ApiError, apiFetch, loadFailure } from '$lib/request-api';
import { t } from '$lib/i18n';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { loadSetupAfter, type SetupAfter } from '$lib/setup-after';
import { isSetupRequestId, isStepId, parseSetupRequest, SETUP_STEPS, SETUP_TEXT, setupView, stepKind, type SetupRequest, type SetupView } from '$lib/setup-request';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

/** The load's event: `$lib/browser-event` (spec §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

/**
 * The setup page (api-v1 v1.76). Signed out, the hook sends the browser to sign-in and back here. The API answers
 * only the person who asked, in a console session, while still owner or admin of the org. Approve runs the ticked
 * steps as that person; nothing runs on its own.
 */

function requestPath(id: string): string {
	return `/v1/setup-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: SetupView; request: SetupRequest | null; message: string | null; after?: SetupAfter };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isSetupRequestId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseSetupRequest(await apiFetch(event, `${requestPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		const view = setupView(request.state);
		// After Approve the story still says what became possible, so it needs the host's facts too.
		if (view !== 'form' && view !== 'approved') return { view, request, message: null };
		return { view, request, message: null, after: await loadSetupAfter(event, request) };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

/** Page code run in the browser (spec-console-embedded §12 A7): `routes/setup/[id]/+page.ts` runs this load in the browser. */
export const load = async (event: LoadEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};

/**
 * A refused Approve or Decline. `not_found` means the request is gone for this person and `conflict` (approved,
 * declined, expired, another Approve running) carries the API's own text; both close the buttons. Anything else
 * keeps them for another try.
 */
function failure(err: unknown) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	if (err instanceof ApiError && err.code === 'not_found') return fail(404, { message: t(SETUP_TEXT.missing), closed: true });
	const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
	const closed = err instanceof ApiError && err.code === 'conflict';
	return fail(status, { message: loadFailure(err).message, closed });
}

/** The ticked steps of the form: ids of known steps only, each once, in the API's order. */
export function tickedSteps(form: FormData): string[] {
	const ticked = [...new Set(form.getAll('step').filter((v): v is string => typeof v === 'string' && isStepId(v)))];
	return SETUP_STEPS.flatMap((name) => ticked.filter((id) => stepKind(id) === name));
}

export const actions: Record<string, Action> = {
	/** Approve: run the ticked steps now, in order, as the signed-in person. */
	approve: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isSetupRequestId(id)) return fail(400, { message: t(SETUP_TEXT.invalid), closed: true });
		const steps = tickedSteps(await event.request.formData());
		try {
			await apiFetch(event, `${requestPath(id)}/approve`, { method: 'POST', body: JSON.stringify({ steps }) });
			return { approved: true as const };
		} catch (err) {
			return failure(err);
		}
	},

	/** Decline. Its form is empty. */
	decline: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isSetupRequestId(id)) return fail(400, { message: t(SETUP_TEXT.invalid), closed: true });
		try {
			await apiFetch(event, `${requestPath(id)}/decline`, { method: 'POST', body: '{}' });
			return { declined: true as const };
		} catch (err) {
			return failure(err);
		}
	}
};
