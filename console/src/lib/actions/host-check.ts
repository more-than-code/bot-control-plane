import { fail, isHttpError, isRedirect, type RequestEvent } from '@sveltejs/kit';
import { formText } from '$lib/form';
import { HOST_CHECK_WAIT_MS, IMAGE_CLEANUP_WAIT_MS, parseHostCheck, parseImageResults } from '$lib/host-check';
import { t } from '$lib/i18n';
import { IMAGE_ACTION_WAIT_MS } from '$lib/image-spec';
import { present } from '$lib/redact';
import { ApiError, apiFetch, requireUser } from '$lib/request-api';
import { isUuid } from '$lib/validate';

/** The Check tab's "Check this host" (api-v1 v1.87). The API decides who may; its message goes into the tab's Notice. */
export async function checkHost(event: RequestEvent) {
	requireUser(event);
	const hostId = event.params.id;
	if (!hostId || !isUuid(hostId)) return fail(404, present(event, { hostCheckMessage: t('alert_no_host') }));
	try {
		const hostCheck = parseHostCheck(await apiFetch(event, `/v1/hosts/${hostId}/check`, { method: 'POST' }, HOST_CHECK_WAIT_MS));
		if (!hostCheck) return fail(502, present(event, { hostCheckMessage: 'The API returned an unexpected response.' }));
		return present(event, { hostCheck });
	} catch (err) {
		return refusal(event, err, 'hostCheckMessage');
	}
}

function refusal(event: RequestEvent, err: unknown, key: 'hostCheckMessage' | 'hostCleanupMessage') {
	if (isRedirect(err) || isHttpError(err)) throw err;
	const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
	// The API's host_offline text is "host unavailable"; the tab says what it means here.
	const message = err instanceof ApiError ? (err.code === 'host_offline' ? t('hcheck_offline') : err.msg) : 'The API is unavailable.';
	return fail(status, present(event, { [key]: message }));
}

/** Deletes the ticked images (api-v1 v1.89). The API checks each id and the host's own switch again. */
export async function cleanImages(event: RequestEvent) {
	requireUser(event);
	const hostId = event.params.id;
	if (!hostId || !isUuid(hostId)) return fail(404, present(event, { hostCleanupMessage: t('alert_no_host') }));
	const ids = formText(await event.request.formData(), 'ids').split(' ').filter(Boolean);
	try {
		const payload = await apiFetch(event, `/v1/hosts/${hostId}/cleanup/images`, { method: 'POST', body: JSON.stringify({ ids }) }, IMAGE_CLEANUP_WAIT_MS);
		const imageResults = parseImageResults(payload);
		if (!imageResults) return fail(502, present(event, { hostCleanupMessage: 'The API returned an unexpected response.' }));
		return present(event, { imageResults });
	} catch (err) {
		return refusal(event, err, 'hostCleanupMessage');
	}
}

/** Removes the previous copy a deleted entry left on the host (api-v1 v1.79 and v1.86). */
export async function removeCopy(event: RequestEvent) {
	requireUser(event);
	const hostId = event.params.id;
	const form = await event.request.formData();
	const project = formText(form, 'project_id');
	const entry = formText(form, 'entry');
	if (!hostId || !isUuid(hostId) || !isUuid(project) || !entry) return fail(404, present(event, { hostCleanupMessage: t('alert_no_host') }));
	try {
		await apiFetch(
			event,
			`/v1/projects/${project}/hosts/${hostId}/services/${encodeURIComponent(entry)}/remove`,
			{ method: 'POST', body: JSON.stringify({ idempotency_key: formText(form, 'idempotency_key') }) },
			IMAGE_ACTION_WAIT_MS
		);
		return present(event, { copyRemoved: formText(form, 'container') });
	} catch (err) {
		return refusal(event, err, 'hostCleanupMessage');
	}
}
