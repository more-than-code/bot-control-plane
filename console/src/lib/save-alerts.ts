import type { SaveChange, SaveTarget } from '@more-than-code/product-kit-web/approval';
import { parseAlertSettings } from './actions/host-alerts';
import type { HostAlertSettings } from './api-types';
import { ApiError, apiCall, failureMessage } from './api';
import { ALERT_FIELDS, ALERT_LINK_PARAMS, alertFieldValid, alertValueText } from './host-alerts';
import { messageText, t } from './i18n';
import { visibleName } from './request-shape';
import type { Outcome } from './save-log-limit';
import { isUuid } from './validate';

/**
 * `/save/alerts?host=…&enabled=off&mem=10&disk=95&cpu=default` (docs/spec-save-pages.md): the alert settings of one host
 * that a link changes. All others stay as they are when the person saves.
 */
export type AlertsLink = { host: string; values: Partial<HostAlertSettings> };

/** Undefined when it could not be read. */
export type SavedAlerts = HostAlertSettings | undefined;
export type AlertsPlace = { id: string; name: string; may: 'save' | 'role'; saved: SavedAlerts };

/** The parameter of each threshold is the one of the Alerts card, without its "alerts." */
const param = (name: keyof typeof ALERT_LINK_PARAMS) => ALERT_LINK_PARAMS[name].slice('alerts.'.length);

/** Any value given twice or out of range makes the whole link invalid, and so does a link that changes nothing. */
export function parseAlertsLink(params: URLSearchParams): AlertsLink | null {
	const host = params.getAll('host');
	if (host.length !== 1 || !isUuid(host[0])) return null;
	const values: Partial<HostAlertSettings> = {};
	const enabled = params.getAll('enabled');
	if (enabled.length > 1 || (enabled.length === 1 && enabled[0] !== 'on' && enabled[0] !== 'off')) return null;
	if (enabled.length === 1) values.alerts_enabled = enabled[0] === 'on';
	for (const field of ALERT_FIELDS) {
		const raw = params.getAll(param(field.name));
		if (raw.length === 0) continue;
		const value = raw[0] === 'default' ? null : /^\d{1,3}$/.test(raw[0]) ? Number(raw[0]) : NaN;
		if (raw.length > 1 || !alertFieldValid(field, value)) return null;
		values[field.name] = value;
	}
	return Object.keys(values).length > 0 ? { host: host[0].toLowerCase(), values } : null;
}

const same = (a: HostAlertSettings, b: HostAlertSettings) => a.alerts_enabled === b.alerts_enabled && ALERT_FIELDS.every(({ name }) => a[name] === b[name]);
const switchText = (on: boolean) => t(on ? 'alert_state_on' : 'alert_state_off');

export function alertsTarget(link: AlertsLink, place: AlertsPlace): SaveTarget {
	const target = { key: place.id, name: visibleName(place.name) };
	if (place.may === 'role') return { ...target, state: 'refused', reason: t('save_why_host') };
	return { ...target, state: place.saved && same(place.saved, { ...place.saved, ...link.values }) ? 'same' : 'ready' };
}

/** The values of the link that differ from what is set, or all of them when none does. */
export function alertsChanges(link: AlertsLink, place: AlertsPlace): SaveChange[] {
	const { values } = link;
	const { may, saved } = place;
	const changes: Array<SaveChange & { differs: boolean }> = [];
	const now = (text: (from: HostAlertSettings) => string) => (may === 'role' ? {} : { now: saved ? text(saved) : null });
	if (values.alerts_enabled !== undefined) {
		const next = values.alerts_enabled;
		changes.push({ key: 'enabled', label: t('alert_title'), ...now((from) => switchText(from.alerts_enabled)), next: switchText(next), differs: saved?.alerts_enabled !== next });
	}
	for (const field of ALERT_FIELDS) {
		const next = values[field.name];
		if (next === undefined) continue;
		const text = (from: Partial<HostAlertSettings>) => alertValueText(from as HostAlertSettings, field);
		changes.push({ key: param(field.name), label: t(field.label), ...now(text), next: text(values), differs: !saved || saved[field.name] !== next });
	}
	const differing = changes.filter((change) => change.differs);
	return (differing.length > 0 ? differing : changes).map(({ differs: _, ...change }) => change);
}

export function alertsTitle(link: AlertsLink, place: AlertsPlace): string {
	const host = visibleName(place.name);
	if (link.values.alerts_enabled === false) return t('save_alerts_title_off', { host });
	return t(link.values.alerts_enabled && Object.keys(link.values).length === 1 ? 'save_alerts_title_on' : 'save_alerts_title', { host });
}

/** The host's Alerts card with the same change filled in. */
export function alertsSettings(link: AlertsLink): string {
	const query = new URLSearchParams();
	if (link.values.alerts_enabled !== undefined) query.set('alerts.enabled', link.values.alerts_enabled ? 'on' : 'off');
	for (const { name } of ALERT_FIELDS) {
		const value = link.values[name];
		if (value !== undefined) query.set(ALERT_LINK_PARAMS[name], value === null ? 'default' : String(value));
	}
	return `/hosts/${link.host}?${query}#alerts`;
}

/** Reads the settings once more, saves only over the ones the person saw, and keeps every value the link does not name. */
export async function saveAlertsLink(fetchFn: typeof fetch, link: AlertsLink, place: AlertsPlace): Promise<Outcome<SavedAlerts>> {
	const path = `/v1/hosts/${place.id}/alert-settings`;
	try {
		const saved = parseAlertSettings(await apiCall(fetchFn, path));
		if (!saved) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
		const next = { ...saved, ...link.values };
		if (same(saved, next)) return { state: 'same', saved };
		if (!place.saved || !same(saved, place.saved)) return { state: 'changed', saved };
		await apiCall(fetchFn, path, { method: 'PUT', body: next });
		return { state: 'saved' };
	} catch (err) {
		return { state: 'failed', reason: messageText(failureMessage(err)) };
	}
}
