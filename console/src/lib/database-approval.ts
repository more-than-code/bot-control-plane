import { fail, type Action, type RequestEvent } from '@sveltejs/kit';
import type { DatabaseRequestState, DatabaseRequestView } from '$lib/database-request';
import { databaseRequestView } from '$lib/database-request';
import { t, type TextKey } from '$lib/i18n';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { requestRefusal } from '$lib/request-refusal';
import { isRequestId } from '$lib/request-shape';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

export const fieldTexts = (form: FormData, name: string) => form.getAll(name).filter((value) => typeof value === 'string');

/**
 * The load and the actions of the pages where a restore (`/restore/[id]`, api-v1 v1.92), a move (`/move/[id]`, v1.93)
 * and a copy of a volume (`/copy-volume/[id]`, v1.141) are confirmed with a passkey. `approval` is the body of Approve;
 * a database's is its typed name and the ticked services. Signed out, they send the browser to sign-in and back.
 * The API answers only the person who asked, in a console session, while they still administer the project.
 */
export function databaseApproval<T extends { state: DatabaseRequestState }>(
	parse: (payload: unknown) => T | null,
	text: { missing: TextKey; invalid: TextKey },
	base = '/v1/database-requests',
	approval = (form: FormData): object => ({ name: String(form.get('name') ?? '').trim(), services: fieldTexts(form, 'service') })
) {
	type Loaded = { view: DatabaseRequestView; request: T | null; message: string | null };

	const requestPath = (id: string) => `${base}/${encodeURIComponent(id)}`;

	async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
		if (!isRequestId(id)) return { view: 'invalid', request: null, message: null };
		try {
			const request = parse(await apiFetch(event, `${requestPath(id)}/page`));
			if (!request) return { view: 'error', request: null, message: UNEXPECTED };
			return { view: databaseRequestView(request.state), request, message: null };
		} catch (err) {
			if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
			return { view: 'error', request: null, message: loadFailure(err).message };
		}
	}

	async function answer(event: RequestEvent, what: 'approve' | 'decline', body: object) {
		const id = event.params.id ?? '';
		if (!isRequestId(id)) return fail(400, { message: t(text.invalid), stale: true, stepUp: false });
		try {
			await apiFetch(event, `${requestPath(id)}/${what}`, { method: 'POST', body: JSON.stringify(body) });
			return what === 'approve' ? { approved: true as const } : { declined: true as const };
		} catch (err) {
			return requestRefusal(err, text.missing);
		}
	}

	const load = async (event: RequestEvent) => {
		requireUser(event);
		return present(event, await loadRequest(event, event.params.id ?? ''));
	};

	const actions: Record<string, Action> = {
		approve: async (event: RequestEvent) => {
			requireUser(event);
			return answer(event, 'approve', approval(await event.request.formData()));
		},
		decline: (event: RequestEvent) => {
			requireUser(event);
			return answer(event, 'decline', {});
		}
	};
	return { load, actions };
}
