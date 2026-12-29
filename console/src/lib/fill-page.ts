import { fail, isHttpError, isRedirect, type Action, type RequestEvent } from '@sveltejs/kit';
import { ApiError, apiFetch } from '$lib/request-api';
import { formText } from '$lib/form';
import { t } from '$lib/i18n';
import { requireUser } from '$lib/request-api';
import { requestPage } from '$lib/actions/request-page';
import { revealFailedText } from '$lib/env-generate';
import { privateKeyRevealPath, privateSetEntry } from '$lib/private-keys';
import { FILL_TEXT, fillBody, isValueRequestId, parseFillRequest, plainRefusal, withoutValue } from '$lib/fill-request';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

/** The load's event: `$lib/browser-event` (spec §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };

/**
 * The value-request fill page (api-v1 v1.28 items 4–6). Signed out, the hook sends the browser to sign-in
 * and back here. The API answers only the person who asked, in a console session.
 */

const page = requestPage({ prefix: '/v1/value-requests/', parse: parseFillRequest, texts: FILL_TEXT });

/** Page code run in the browser (spec-console-embedded §12 A7): `routes/fill/[id]/+page.ts` runs this load in the browser. */
export const load = (event: LoadEvent) => page.load(event);

export const actions: Record<string, Action> = {
	/** Fill (item 5). The typed value is posted once to the API and never returned. */
	save: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isValueRequestId(id)) return fail(400, { message: t(FILL_TEXT.invalid) });
		const form = await event.request.formData();
		const value = formText(form, 'value');
		const plain = formText(form, 'plain') === '1';
		if (plain && value === '') return fail(400, { message: t(FILL_TEXT.noPlainValue) });
		const parsed = fillBody(formText(form, 'source'), value, formText(form, 'kind'), formText(form, 'length'));
		if (!parsed.ok) return fail(400, { message: parsed.message });
		try {
			const payload = await apiFetch(event, `${page.path(id)}/fill`, { method: 'POST', body: JSON.stringify(parsed.body) });
			const record = payload && typeof payload === 'object' ? (payload as Record<string, unknown>) : null;
			if (record?.state !== 'filled') return fail(502, { message: UNEXPECTED });
			return { saved: true as const, revealPending: record.reveal_pending === true };
		} catch (err) {
			// These leave the request open, so the form stays for another try.
			const refusal = err instanceof ApiError ? plainRefusal(err.msg) : null;
			if (err instanceof ApiError && refusal) return fail(err.status, { message: t(refusal) });
			return page.failure(err, (message) => withoutValue(message, value));
		}
	},

	/** Decline (item 6). */
	decline: (event) => page.decline(event),

	/**
	 * Show a generated value once (v1.27 item 3), for the reveal dialog's own fetch only, as the project
	 * page's revealEnvKey. The project, set and key come from the API, not the form.
	 */
	reveal: async (event: RequestEvent) => {
		requireUser(event);
		const form = await event.request.formData();
		const key = formText(form, 'key');
		const accept = event.request.headers.get('accept') ?? '';
		if (event.request.headers.get('x-sveltekit-action') !== 'true' || !accept.includes('application/json')) {
			return fail(400, { revealError: t('envset_needs_js') });
		}
		const loaded = await page.loadRequest(event, event.params.id ?? '');
		const request = loaded.request;
		if (!request || request.state !== 'filled' || request.key !== key) return fail(404, { revealError: revealFailedText(key) });
		// A private set (`@<entry>`, api-v1 v1.33) is revealed through its entry; the request's `entry` wins over the @ name.
		const privateEntry = request.entry !== '' ? request.entry : privateSetEntry(request.set);
		const isPrivate = request.set.startsWith('@');
		const path = isPrivate
			? privateEntry == null
				? null
				: privateKeyRevealPath(request.project_id, privateEntry, request.key)
			: `/v1/projects/${request.project_id}/env-sets/${encodeURIComponent(request.set)}/keys/${encodeURIComponent(request.key)}/reveal`;
		if (!path) return fail(404, { revealError: revealFailedText(key) });
		try {
			const payload = await apiFetch(event, path, { method: 'POST', body: '{}' });
			const item = payload != null && typeof payload === 'object' ? (payload as Record<string, unknown>) : null;
			if (!item || item.key !== key || typeof item.value !== 'string') return fail(502, { revealError: revealFailedText(key) });
			return { revealed: { key, value: item.value } };
		} catch (err) {
			if (isRedirect(err) || isHttpError(err)) throw err;
			// A conflict (already shown) names the key only; anything else may have used up the one view.
			const answered = err instanceof ApiError && err.code === 'conflict';
			// revealCode lets the dialog ask for the passkey when the project is protected, as revealEnvKey.
			const passkey = err instanceof ApiError && err.code === 'step_up_required';
			return fail(err instanceof ApiError ? err.status : 503, { revealError: answered || passkey ? err.msg : revealFailedText(key), revealCode: passkey ? err.code : '' });
		}
	}
};
