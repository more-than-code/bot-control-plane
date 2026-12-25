import { fail, type Action, type RequestEvent } from '@sveltejs/kit';
import type { DatabaseRequestView } from '$lib/database-request';
import { t } from '$lib/i18n';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { requestRefusal } from '$lib/request-refusal';
import { isRequestId } from '$lib/request-shape';
import { parseRestoreRequest, RESTORE_REQUEST_TEXT, restoreRequestView, type RestoreRequest } from '$lib/restore-request';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

/**
 * The restore page (api-v1 v1.92), `/restore/[id]`. Signed out, it sends the browser to sign-in and back here. The API
 * answers only the person who asked, in a console session, while they still administer the project.
 */

function requestPath(id: string): string {
	return `/v1/database-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: DatabaseRequestView; request: RestoreRequest | null; message: string | null };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isRequestId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseRestoreRequest(await apiFetch(event, `${requestPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		return { view: restoreRequestView(request.state), request, message: null };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};

async function answer(event: RequestEvent, what: 'approve' | 'decline', body: object) {
	const id = event.params.id ?? '';
	if (!isRequestId(id)) return fail(400, { message: t(RESTORE_REQUEST_TEXT.invalid), stale: true, stepUp: false });
	try {
		await apiFetch(event, `${requestPath(id)}/${what}`, { method: 'POST', body: JSON.stringify(body) });
		return what === 'approve' ? { approved: true as const } : { declined: true as const };
	} catch (err) {
		return requestRefusal(err, RESTORE_REQUEST_TEXT.missing);
	}
}

export const actions: Record<string, Action> = {
	approve: async (event: RequestEvent) => {
		requireUser(event);
		const form = await event.request.formData();
		const services = form.getAll('service').filter((value) => typeof value === 'string');
		return answer(event, 'approve', { name: String(form.get('name') ?? '').trim(), services });
	},
	decline: (event: RequestEvent) => {
		requireUser(event);
		return answer(event, 'decline', {});
	}
};
