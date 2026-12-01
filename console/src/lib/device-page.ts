import { fail, redirect, type Action, type RequestEvent } from '@sveltejs/kit';
import { actionFailure, apiFetch, loadFailure } from '$lib/request-api';
import { formText } from '$lib/form';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { parseDevice } from '$lib/shape';
import { normalizeUserCode } from '$lib/validate';

/** The load's event: in the browser `$lib/browser-event`, on the Node console SvelteKit's (spec §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

/** Shared by the browser and the Node console (spec-console-embedded §12 A7): `routes/device/+page.ts` runs this load in the browser. */
export const load = async (event: LoadEvent) => {
	requireUser(event);
	const raw = event.url.searchParams.get('code');
	if (!raw) return present(event, { device: null, code: '', message: null });
	const code = normalizeUserCode(raw);
	if (!code) {
		return present(event, { device: null, code: '', message: 'That device code is not valid. Check the code and try again.' });
	}
	try {
		const device = parseDevice(await apiFetch(event, `/v1/auth/device/${encodeURIComponent(code)}`));
		if (!device) {
			return present(event, { device: null, code, message: 'The API returned an unexpected response.' });
		}
		return present(event, { device, code, message: null });
	} catch (err) {
		const failure = loadFailure(err);
		return present(event, { device: null, code, message: failure.message });
	}
};

async function decide(event: RequestEvent, action: 'approve' | 'deny') {
	requireUser(event);
	const form = await event.request.formData();
	const code = normalizeUserCode(formText(form, 'code'));
	const query = event.url.searchParams.get('code');
	const queryCode = query ? normalizeUserCode(query) : null;
	if (!code || (query && queryCode !== code)) {
		return fail(400, present(event, { message: 'That device code is not valid. Check the code and try again.' }));
	}
	try {
		await apiFetch(event, `/v1/auth/device/${encodeURIComponent(code)}/${action}`, { method: 'POST' });
		redirect(303, `/device?code=${encodeURIComponent(code)}`);
	} catch (err) {
		return actionFailure(event, err);
	}
}

export const actions: Record<string, Action> = {
	approve: (event) => decide(event, 'approve'),
	deny: (event) => decide(event, 'deny')
};
