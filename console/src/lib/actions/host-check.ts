import { fail, isHttpError, isRedirect, type RequestEvent } from '@sveltejs/kit';
import { HOST_CHECK_WAIT_MS, parseHostCheck } from '$lib/host-check';
import { t } from '$lib/i18n';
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
		if (isRedirect(err) || isHttpError(err)) throw err;
		const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
		// The API's host_offline text is "host unavailable"; the tab says what it means here.
		const message = err instanceof ApiError ? (err.code === 'host_offline' ? t('hcheck_offline') : err.msg) : 'The API is unavailable.';
		return fail(status, present(event, { hostCheckMessage: message }));
	}
}
