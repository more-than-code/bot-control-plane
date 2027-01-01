import { SAVE_TARGETS_MAX, type SaveChange, type SaveTarget } from '@more-than-code/product-kit-web/approval';
import type { Project } from './api-types';
import { ApiError, apiCall, failureMessage } from './api';
import { joinNames } from './env-precedence';
import { messageText, t } from './i18n';
import { HOUR_START, HOUR_TEXT, hourText, logDays, parseLogLimit, type LogLimit } from './log-limit';
import { visibleName } from './request-shape';
import { roleAtLeast } from './roles';
import { isUuid } from './validate';

/**
 * `/save/log-limit?days=30&hour=3&project=…&project=…` (docs/spec-save-pages.md): one limit by age for the logs of one or
 * several projects. Anyone can make such a link, so every value is checked here and again by the API, and nothing is
 * saved over a limit the person did not see.
 */
export type LogLimitLink = { days: number | null; hour: number | null; projects: string[] };

/** What is set now: null for no limit, undefined when it could not be read. */
export type SavedLimit = LogLimit | null | undefined;

/** One project of the link. `may` says whether this person can save there. */
export type LogLimitPlace = { id: string; name: string | null; protected: boolean; may: 'save' | 'role' | 'missing'; saved: SavedLimit };

/** Any value missing, given twice or out of range makes the whole link invalid; a project named twice counts once. */
export function parseLogLimitLink(params: URLSearchParams): LogLimitLink | 'many' | null {
	const days = params.getAll('days');
	const hour = params.getAll('hour');
	const projects = [...new Set(params.getAll('project').map((id) => id.toLowerCase()))];
	const off = days[0] === 'off';
	const count = off ? null : logDays(days[0] ?? '');
	if (days.length !== 1 || (!off && count === null)) return null;
	if (hour.length > 1 || (hour.length === 1 && (off || !HOUR_TEXT.test(hour[0])))) return null;
	if (projects.length === 0 || !projects.every(isUuid)) return null;
	if (projects.length > SAVE_TARGETS_MAX) return 'many';
	return { days: count, hour: hour.length === 1 ? Number(hour[0]) : null, projects };
}

/** Who may save, from the person's own list of projects. Nothing is read from the API for a project they can't change. */
export function logLimitPlace(id: string, projects: readonly Project[]): LogLimitPlace {
	const project = projects.find((item) => item.id === id);
	if (!project) return { id, name: null, protected: false, may: 'missing', saved: undefined };
	return { id, name: project.name, protected: project.protected === true, may: roleAtLeast(project.role, 'admin') ? 'save' : 'role', saved: undefined };
}

/** The limit a place gets. Without an hour in the link it keeps its own; an hour that stays keeps its time zone, as in Settings. */
export function nextLimit(link: LogLimitLink, saved: SavedLimit, zone: string): LogLimit | null {
	if (link.days === null) return null;
	const hour = link.hour ?? saved?.hour ?? HOUR_START;
	return { days: link.days, hour, tz: saved?.hour === hour ? saved.tz : zone };
}

/** An unread limit is the same as nothing, not even as another unread one. */
export function sameLimit(a: SavedLimit, b: SavedLimit): boolean {
	if (a === undefined || b === undefined) return false;
	return a === null || b === null ? a === b : a.days === b.days && a.hour === b.hour && a.tz === b.tz;
}

const pauseText = ({ hour, tz }: { hour: number; tz: string }) => t('save_log_at', { hour: hourText(hour), zone: tz });
const daysText = (limit: { days: number } | null) => (limit ? t('save_log_after', { count: limit.days }) : t('loglimit_none'));

function nowText(saved: SavedLimit): string | null {
	if (saved === undefined) return null;
	return saved ? t('loglimit_said', { count: saved.days, hour: `${hourText(saved.hour)} (${saved.tz})` }) : t('loglimit_none');
}

export function placeName(place: LogLimitPlace): string {
	return place.name === null ? t('save_unknown_project', { id: place.id.slice(0, 8) }) : visibleName(place.name);
}

export function logLimitTarget(link: LogLimitLink, place: LogLimitPlace, zone: string): SaveTarget {
	const target = { key: place.id, name: placeName(place) };
	if (place.may === 'missing') return { ...target, state: 'refused', reason: t('save_why_no_project') };
	if (place.may === 'role') return { ...target, state: 'refused', reason: t('save_why_project') };
	return { ...target, now: nowText(place.saved), state: sameLimit(place.saved, nextLimit(link, place.saved, zone)) ? 'same' : 'ready' };
}

/**
 * The hour a link gives several projects. One that has this hour in another time zone keeps its zone (`nextLimit`), so it
 * is named with it: the page says what is saved for each.
 */
function sharedHour(link: LogLimitLink, hour: number, places: readonly LogLimitPlace[], zone: string): string {
	const open = places.filter(({ may }) => may === 'save').map((place) => ({ place, tz: nextLimit(link, place.saved, zone)?.tz ?? zone }));
	const shared = open.length === 0 || open.some(({ tz }) => tz === zone) ? zone : open[0].tz;
	const others = open.filter(({ tz }) => tz !== shared).map(({ place, tz }) => t('save_log_zone', { project: placeName(place), zone: tz }));
	const at = pauseText({ hour, tz: shared });
	return others.length === 0 ? at : t('save_log_at_but', { at, projects: joinNames(others) });
}

/** For one project only what changes there, with its value now; for several what is the same for all. */
export function logLimitChanges(link: LogLimitLink, places: readonly LogLimitPlace[], zone: string): SaveChange[] {
	const days = { key: 'days', label: t('save_log_days'), next: link.days === null ? t('loglimit_none') : t('save_log_after', { count: link.days }) };
	const hour = { key: 'hour', label: t('save_log_hour') };
	if (places.length > 1) {
		if (link.days === null) return [days];
		const next = link.hour === null ? t('save_log_hour_kept', { hour: hourText(HOUR_START), zone }) : sharedHour(link, link.hour, places, zone);
		return [days, { ...hour, next }];
	}
	const { may, saved } = places[0];
	const next = nextLimit(link, saved, zone);
	if (may !== 'save') return [days];
	const now = saved === undefined ? null : daysText(saved);
	const pause = next && { ...hour, next: pauseText(next) };
	if (saved === undefined) return [{ ...days, now }, ...(pause ? [{ ...pause, now }] : [])];
	if (!saved || !pause) return [{ ...days, now }, ...(pause ? [pause] : [])];
	const later = next.hour !== saved.hour || next.tz !== saved.tz;
	return [...(next.days !== saved.days || !later ? [{ ...days, now }] : []), ...(later ? [{ ...pause, now: pauseText(saved) }] : [])];
}

export function logLimitTitle(link: LogLimitLink, places: readonly LogLimitPlace[]): string {
	const values = { project: placeName(places[0]), projects: places.length, count: link.days ?? 0 };
	if (places.length > 1) return t(link.days === null ? 'save_log_title_off_many' : 'save_log_title_many', values);
	return t(link.days === null ? 'save_log_title_off' : 'save_log_title', values);
}

/** The project's Settings with the same change filled in. */
export function logLimitSettings(link: LogLimitLink, place: LogLimitPlace): string {
	const hour = link.hour === null ? '' : `&log.hour=${link.hour}`;
	return `/projects/${place.id}?tab=settings&log.days=${link.days ?? 'off'}${hour}#log-limit`;
}

/** How one save went, with the limit that is there now when the person has to look at it again. */
export type Outcome<Saved> = Pick<SaveTarget, 'state' | 'reason'> & { saved?: Saved };

/** Reads the limit once more and saves only over the one the person saw. */
export async function saveLogLimit(fetchFn: typeof fetch, link: LogLimitLink, place: LogLimitPlace, zone: string): Promise<Outcome<SavedLimit>> {
	const path = `/v1/projects/${place.id}/log-limit`;
	try {
		const view = parseLogLimit(await apiCall(fetchFn, path));
		if (!view) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
		const saved = view.log_limit;
		const next = nextLimit(link, saved, zone);
		if (sameLimit(saved, next)) return { state: 'same', saved };
		if (!sameLimit(saved, place.saved)) return { state: 'changed', saved };
		await apiCall(fetchFn, path, { method: 'PUT', body: next ?? { days: null } });
		return { state: 'saved' };
	} catch (err) {
		return { state: 'failed', reason: messageText(failureMessage(err)) };
	}
}
