import { fail, isHttpError, isRedirect, redirect, type RequestEvent } from '@sveltejs/kit';
import type { HostAlertSettings, HostDisk } from '$lib/api-types';
import { ALERT_FIELDS, alertFieldValid, alertSettingsFromForm, DEFAULT_ALERT_SETTINGS } from '$lib/host-alerts';
import { t } from '$lib/i18n';
import { ApiError, apiFetch, loadFailure } from '$lib/request-api';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { isRecord, parseListPayload } from '$lib/shape';
import { isUuid } from '$lib/validate';
import { backTo } from '$lib/url';

/** Host resource alerts (api-v1 v1.49): settings, mounts and the save action. Allowlist parsers. */

const CONTROL = /[\u0000-\u001F\u007F]/;
/** The API's own cap (store.MaxHostDisks), so the console never drops a mount the API sent. */
const DISK_CAP = 200;

export function parseAlertSettings(value: unknown): HostAlertSettings | null {
	if (!isRecord(value) || typeof value.alerts_enabled !== 'boolean') return null;
	const out: HostAlertSettings = { ...DEFAULT_ALERT_SETTINGS, alerts_enabled: value.alerts_enabled };
	for (const field of ALERT_FIELDS) {
		const raw = value[field.name] ?? null;
		if (!alertFieldValid(field, raw)) return null;
		out[field.name] = raw;
	}
	return out;
}

function bytesOrNull(value: unknown): number | null {
	return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null;
}

/**
 * `GET /v1/hosts/{id}/disks`: mounts that parse, at most 200 (the API's cap), sorted by the API. Null when not a list. Each keeps
 * its newest sizes and time (api-v1 v1.59 item 1); a missing or unusable one is null.
 */
export function parseHostDisks(payload: unknown): HostDisk[] | null {
	const page = parseListPayload(payload);
	if (!page) return null;
	const out: HostDisk[] = [];
	for (const item of page.raw.slice(0, DISK_CAP)) {
		if (!isRecord(item) || typeof item.path !== 'string' || typeof item.fstype !== 'string') continue;
		if (item.path === '' || item.path.length > 1024 || CONTROL.test(item.path) || item.fstype.length > 64 || CONTROL.test(item.fstype)) continue;
		const pct = item.used_percent;
		out.push({
			path: item.path,
			fstype: item.fstype,
			total: bytesOrNull(item.total),
			used: bytesOrNull(item.used),
			used_percent: typeof pct === 'number' && Number.isFinite(pct) && pct >= 0 && pct <= 100 ? pct : null,
			at: typeof item.at === 'string' && !Number.isNaN(Date.parse(item.at)) ? item.at : null
		});
	}
	return out;
}

export async function loadAlertSettings(event: RequestEvent, hostId: string): Promise<{ alerts: HostAlertSettings | null; alertsMessage: string | null }> {
	try {
		const alerts = parseAlertSettings(await apiFetch(event, `/v1/hosts/${hostId}/alert-settings`));
		return alerts ? { alerts, alertsMessage: null } : { alerts: null, alertsMessage: 'The API returned an unexpected response.' };
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return { alerts: null, alertsMessage: loadFailure(err).message };
	}
}

/** The host's mounts for the disk chart picker. A failure leaves the picker out (the chart shows /). */
export async function loadHostDisks(event: RequestEvent, hostId: string): Promise<HostDisk[]> {
	try {
		return parseHostDisks(await apiFetch(event, `/v1/hosts/${hostId}/disks`)) ?? [];
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return [];
	}
}

/** The Alerts card's Save (org owners and admins; the API decides). */
export async function saveAlerts(event: RequestEvent) {
	requireUser(event);
	const hostId = event.params.id;
	if (!hostId || !isUuid(hostId)) return fail(404, present(event, { alertsMessage: t('alert_no_host') }));
	const built = alertSettingsFromForm(await event.request.formData());
	if (!built.ok) return fail(400, present(event, { alertsMessage: built.message, alertsField: built.field }));
	try {
		await apiFetch(event, `/v1/hosts/${hostId}/alert-settings`, { method: 'PUT', body: JSON.stringify(built.settings) });
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
		const message = err instanceof ApiError ? err.msg : t('api_unavailable');
		return fail(status, present(event, { alertsMessage: message }));
	}
	redirect(303, backTo(event.url));
}
