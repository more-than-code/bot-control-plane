import { fail, redirect, type Action, type RequestEvent } from '@sveltejs/kit';
import type { EnrollRequestView } from '$lib/api-types';
import { actionFailure, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { formText } from '$lib/form';
import { present } from '$lib/redact';
import { parseEnrollRequest } from '$lib/shape';
import { isUuid, normalizeUserCode } from '$lib/validate';

/** The load's event: `$lib/browser-event` (spec-console-embedded §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

const STATUS_TEXT: Record<string, string> = {
	approved: 'Approved. The host collects its credential in a few seconds.',
	consumed: 'This host is enrolled.',
	denied: 'This request was denied. To try again, run the enrol command on the host again.',
	expired: 'This request has expired. Run the enrol command on the host again to get a new link.'
};

/** Same words as the API's conflict answer (DD cfv3). */
export const ENROLL_TAKEN = 'This host was already approved by someone else. If you did not, run install.sh remove and enrol again.';

/**
 * The line for a decided request. Only an owner or admin of the org it went to
 * gets its org_id, so an approved request without one went to someone else's org:
 * anyone who saw the code could approve it (DD cfv3).
 */
export function decidedEnrollText(request: EnrollRequestView): string {
	if ((request.status === 'approved' || request.status === 'consumed') && !request.org_id) return ENROLL_TAKEN;
	return STATUS_TEXT[request.status] ?? 'This request cannot be used.';
}

const BAD_CODE = 'That code is not valid. Check the code the host printed and try again.';

/** Approve a host's enrol request (api-v1 v1.70): `routes/enroll/+page.ts` runs this load in the browser. */
export const load = async (event: LoadEvent) => {
	requireUser(event);
	const raw = event.url.searchParams.get('code');
	if (!raw) return present(event, { request: null, code: '', message: null });
	const code = normalizeUserCode(raw);
	if (!code) return present(event, { request: null, code: '', message: BAD_CODE });
	try {
		const request = parseEnrollRequest(await apiFetch(event, `/v1/enroll-requests/${encodeURIComponent(code)}`));
		if (!request) return present(event, { request: null, code, message: 'The API returned an unexpected response.' });
		return present(event, { request, code, message: null });
	} catch (err) {
		return present(event, { request: null, code, message: loadFailure(err).message });
	}
};

/** The form's code, which must match the page's ?code= when there is one. */
function formCode(event: RequestEvent, form: FormData): string | null {
	const code = normalizeUserCode(formText(form, 'code'));
	const query = event.url.searchParams.get('code');
	if (!code || (query && normalizeUserCode(query) !== code)) return null;
	return code;
}

async function approve(event: RequestEvent) {
	requireUser(event);
	const form = await event.request.formData();
	const code = formCode(event, form);
	if (!code) return fail(400, present(event, { message: BAD_CODE }));
	const orgId = formText(form, 'org_id');
	if (!isUuid(orgId)) return fail(400, present(event, { message: 'Choose the organization the host joins.' }));
	const body: { org_id: string; name?: string; grant?: { project_id: string; level: string } } = { org_id: orgId };
	const name = formText(form, 'name').trim();
	if (name) body.name = name;
	const project = formText(form, 'grant_project_id');
	if (project) {
		const level = formText(form, 'grant_level') || 'deploy';
		if (!isUuid(project) || (level !== 'deploy' && level !== 'metrics')) {
			return fail(400, present(event, { message: 'Choose a project and an access level.' }));
		}
		body.grant = { project_id: project, level };
	}
	try {
		await apiFetch(event, `/v1/enroll-requests/${encodeURIComponent(code)}/approve`, { method: 'POST', body: JSON.stringify(body) });
		redirect(303, `/enroll?code=${encodeURIComponent(code)}`);
	} catch (err) {
		return actionFailure(event, err);
	}
}

async function deny(event: RequestEvent) {
	requireUser(event);
	const form = await event.request.formData();
	const code = formCode(event, form);
	if (!code) return fail(400, present(event, { message: BAD_CODE }));
	try {
		await apiFetch(event, `/v1/enroll-requests/${encodeURIComponent(code)}/deny`, { method: 'POST', body: '{}' });
		redirect(303, `/enroll?code=${encodeURIComponent(code)}`);
	} catch (err) {
		return actionFailure(event, err);
	}
}

export const actions: Record<string, Action> = { approve, deny };
