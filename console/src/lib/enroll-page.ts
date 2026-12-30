import { fail, redirect, type Action, type RequestEvent } from '@sveltejs/kit';
import type { EnrollRequestView, Host } from '$lib/api-types';
import { actionFailure, ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { formText } from '$lib/form';
import { t } from '$lib/i18n';
import en from '$lib/i18n/en/enroll';
import { formGrants, type Grant } from '$lib/project-grants';
import { present } from '$lib/redact';
import { parseEnrollRequest, parseHost } from '$lib/shape';
import { isUuid, normalizeUserCode } from '$lib/validate';

/** The load's event: `$lib/browser-event` (spec-console-embedded §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

/**
 * The line for a decided request. Only an owner or admin of the org it went to
 * gets its org_id, so an approved request without one went to someone else's org:
 * anyone who saw the code could approve it (DD cfv3).
 */
export function decidedEnrollText(request: EnrollRequestView): string {
	if ((request.status === 'approved' || request.status === 'consumed') && !request.org_id) return t('enroll_taken');
	return request.status === 'pending' ? t('enroll_unusable') : t(`enroll_${request.status}`);
}

/** English, for the load: the page translates it where it shows it (`messageText`). */
const BAD_CODE = en.enroll_bad_code;

/** The host once it has joined, for what its own rules allow. The page works without it, so a failed read says nothing. */
async function joinedHost(event: LoadEvent, request: EnrollRequestView): Promise<Host | null> {
	if (!request.org_id || !request.host_id) return null;
	try {
		return parseHost(await apiFetch(event, `/v1/hosts/${request.host_id}`));
	} catch (err) {
		if (err instanceof ApiError) return null;
		throw err;
	}
}

/** Approve a host's enrol request (api-v1 v1.70): `routes/enroll/+page.ts` runs this load in the browser. */
export const load = async (event: LoadEvent) => {
	requireUser(event);
	const raw = event.url.searchParams.get('code');
	if (!raw) return present(event, { request: null, host: null, code: '', message: null });
	const code = normalizeUserCode(raw);
	if (!code) return present(event, { request: null, host: null, code: '', message: BAD_CODE });
	try {
		const request = parseEnrollRequest(await apiFetch(event, `/v1/enroll-requests/${encodeURIComponent(code)}`));
		if (!request) return present(event, { request: null, host: null, code, message: 'The API returned an unexpected response.' });
		return present(event, { request, host: await joinedHost(event, request), code, message: null });
	} catch (err) {
		return present(event, { request: null, host: null, code, message: loadFailure(err).message });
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
	if (!code) return fail(400, present(event, { message: t('enroll_bad_code') }));
	const orgId = formText(form, 'org_id');
	if (!isUuid(orgId)) return fail(400, present(event, { message: t('enroll_pick_org') }));
	const body: { org_id: string; name?: string; grants?: Grant[] } = { org_id: orgId };
	const name = formText(form, 'name').trim();
	if (name) body.name = name;
	const grants = formGrants(form);
	if (!grants) return fail(400, present(event, { message: t('enroll_pick_grant') }));
	if (grants.length > 0) body.grants = grants;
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
	if (!code) return fail(400, present(event, { message: t('enroll_bad_code') }));
	try {
		await apiFetch(event, `/v1/enroll-requests/${encodeURIComponent(code)}/deny`, { method: 'POST', body: '{}' });
		redirect(303, `/enroll?code=${encodeURIComponent(code)}`);
	} catch (err) {
		return actionFailure(event, err);
	}
}

export const actions: Record<string, Action> = { approve, deny };
