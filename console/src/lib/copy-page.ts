import { fail, isHttpError, isRedirect, type Action, type RequestEvent } from '@sveltejs/kit';
import { ApiError, apiFetch, loadFailure } from '$lib/request-api';
import { t } from '$lib/i18n';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { COPY_TEXT, copyView, isCopyRequestId, parseCopyRequest, type CopyRequest, type CopyView } from '$lib/copy-request';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

/**
 * The copy page (api-v1 v1.90). Signed out, the hook sends the browser to sign-in and back here. The API answers only
 * the person who asked, in a console session, while they still hold both rights. It checks the passkey at Approve.
 */

function requestPath(id: string): string {
	return `/v1/copy-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: CopyView; request: CopyRequest | null; message: string | null };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isCopyRequestId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseCopyRequest(await apiFetch(event, `${requestPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		return { view: copyView(request.state), request, message: null };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

/** Page code run in the browser (spec-console-embedded §12 A7): `routes/copy/[id]/+page.ts` runs this load in the browser. */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};

/**
 * A refused Approve or Decline. `stale` says the request or a key changed meanwhile (`conflict`, `not_found`): the page
 * loads again and shows what is true now. `stepUp` asks for the passkey check again.
 */
function failure(err: unknown) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	const code = err instanceof ApiError ? err.code : '';
	if (code === 'not_found') return fail(404, { message: t(COPY_TEXT.missing), stale: true, stepUp: false });
	const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
	return fail(status, { message: loadFailure(err).message, stale: code === 'conflict', stepUp: code === 'step_up_required' });
}

const invalid = () => fail(400, { message: t(COPY_TEXT.invalid), stale: true, stepUp: false });

export const actions: Record<string, Action> = {
	/** Approve: copy the ticked keys now, named by what they are called in the target set. */
	approve: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isCopyRequestId(id)) return invalid();
		const keys = [...new Set((await event.request.formData()).getAll('key').filter((v): v is string => typeof v === 'string'))];
		try {
			await apiFetch(event, `${requestPath(id)}/approve`, { method: 'POST', body: JSON.stringify({ keys }) });
			// The API copies every ticked key or none.
			return { copied: keys.length };
		} catch (err) {
			return failure(err);
		}
	},

	/** Decline. Its form is empty, and it needs no passkey. */
	decline: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isCopyRequestId(id)) return invalid();
		try {
			await apiFetch(event, `${requestPath(id)}/decline`, { method: 'POST', body: '{}' });
			return { declined: true as const };
		} catch (err) {
			return failure(err);
		}
	}
};
