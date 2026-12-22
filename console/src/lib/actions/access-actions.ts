import { fail, isHttpError, isRedirect, redirect, type RequestEvent } from '@sveltejs/kit';
import type { AccessLevel } from '$lib/api-types';
import type { AccessActionData } from '$lib/host-access';
import { ApiError, actionFailure, apiFetch } from '$lib/request-api';
import { formText } from '$lib/form';
import { t } from '$lib/i18n';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { isUuid } from '$lib/validate';
import { backTo } from '$lib/url';

/**
 * Host access and credential writes (api-v1 v1.24 item 3), shared by the host page,
 * the org page and the project Hosts tab ("Leave"). Every access form posts `host_id` and `project_id`; the API
 * decides who may do it.
 */
export function cleanAccessLevel(value: string): AccessLevel | null {
	return value === 'metrics' || value === 'deploy' ? value : null;
}

function refused(event: RequestEvent, scope: string, hostId: string, message: string, status = 400) {
	const data: AccessActionData = { scope, message, accessHostId: hostId, accessConflict: null };
	return fail(status, present(event, data));
}

function failed(event: RequestEvent, scope: string, hostId: string, err: unknown) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	if (!(err instanceof ApiError)) return actionFailure(event, err, scope);
	const status = err.status >= 400 && err.status <= 599 ? err.status : 503;
	return refused(event, scope, hostId, err.msg, status);
}

/** Grant or change a project's level on a host: one upsert (`PUT …/access/{project_id}`). Org admin+. */
export function setAccessAction(scope: string) {
	return async (event: RequestEvent) => {
		requireUser(event);
		const form = await event.request.formData();
		const hostId = formText(form, 'host_id');
		const projectId = formText(form, 'project_id');
		const level = cleanAccessLevel(formText(form, 'level'));
		if (!isUuid(hostId)) return refused(event, scope, '', t('access_bad_host'));
		if (!isUuid(projectId)) return refused(event, scope, hostId, t('access_pick_project'));
		if (!level) return refused(event, scope, hostId, t('access_pick_level'));
		try {
			await apiFetch(event, `/v1/hosts/${hostId}/access/${projectId}`, { method: 'PUT', body: JSON.stringify({ level }) });
		} catch (err) {
			return failed(event, scope, hostId, err);
		}
		redirect(303, backTo(event.url));
	};
}

/**
 * Remove a project's access (org admin+), or leave a host (admin+ of that project). A 409 while the project
 * still has services there comes back as `accessConflict`; only the second confirm sends `reassign=org`. That
 * second confirm is UX only: the API is the authority on who may reassign.
 *
 * `pinToPage`: the project page's Leave, where the posted project must be the page's own project (`params.id`).
 */
export function removeAccessAction(scope: string, options: { pinToPage?: boolean } = {}) {
	return async (event: RequestEvent) => {
		requireUser(event);
		const form = await event.request.formData();
		const hostId = formText(form, 'host_id');
		const projectId = formText(form, 'project_id');
		const reassign = formText(form, 'reassign') === '1';
		if (!isUuid(hostId)) return refused(event, scope, '', t('access_bad_host'));
		if (!isUuid(projectId)) return refused(event, scope, hostId, t('access_bad_project'));
		if (options.pinToPage && projectId !== event.params.id) return refused(event, scope, hostId, t('access_bad_project'));
		const query = reassign ? '?reassign=org' : '';
		try {
			await apiFetch(event, `/v1/hosts/${hostId}/access/${projectId}${query}`, { method: 'DELETE' });
		} catch (err) {
			if (!reassign && err instanceof ApiError && err.code === 'conflict') {
				const data: AccessActionData = { scope, message: err.msg, accessHostId: hostId, accessConflict: { hostId, projectId } };
				return fail(409, present(event, data));
			}
			return failed(event, scope, hostId, err);
		}
		redirect(303, backTo(event.url));
	};
}

/** Revoke a host's credential (org admin+). The agent connection closes for every project that uses it. */
export function revokeCredentialAction(scope: string) {
	return async (event: RequestEvent) => {
		requireUser(event);
		const hostId = formText(await event.request.formData(), 'host_id');
		if (!isUuid(hostId)) return fail(400, present(event, { scope, message: t('access_bad_host') }));
		try {
			await apiFetch(event, `/v1/hosts/${hostId}/credential`, { method: 'DELETE' });
		} catch (err) {
			return actionFailure(event, err, scope);
		}
		redirect(303, backTo(event.url));
	};
}
