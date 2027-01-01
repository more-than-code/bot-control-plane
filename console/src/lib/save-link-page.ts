import { SAVE_TARGETS_MAX } from '@more-than-code/product-kit-web/approval';
import type { RequestEvent } from '@sveltejs/kit';
import { loadAlertSettings } from './actions/host-alerts';
import { ApiError, apiFetch, loadFailure, requireUser } from './request-api';
import { parseLogLimit } from './log-limit';
import { isOrgAdmin } from './roles';
import { parseAlertsLink, type AlertsLink, type AlertsPlace } from './save-alerts';
import { logLimitPlace, parseLogLimitLink, type LogLimitLink, type LogLimitPlace } from './save-log-limit';
import { parseHost } from './shape';

/** The loads of the pages under `/save/` (docs/spec-save-pages.md). Opening one only reads; `message` is in English, the page translates it. */
type Closed = { view: 'invalid' | 'many' | 'missing' | 'error'; message: string | null };

const closed = (view: Closed['view'], message: string | null = null): Closed => ({ view, message });

export async function loadLogLimitLink(event: RequestEvent): Promise<Closed | { view: 'open'; link: LogLimitLink; places: LogLimitPlace[] }> {
	requireUser(event);
	const link = parseLogLimitLink(event.url.searchParams);
	if (!link || link === 'many') return closed(link ?? 'invalid');
	const places = link.projects.map((id) => logLimitPlace(id, event.locals.projects));
	if (places.every((place) => place.may === 'missing')) return closed('missing');
	const read = async (place: LogLimitPlace): Promise<LogLimitPlace> => {
		if (place.may !== 'save') return place;
		try {
			return { ...place, saved: parseLogLimit(await apiFetch(event, `/v1/projects/${place.id}/log-limit`))?.log_limit };
		} catch (err) {
			loadFailure(err); // a sign-in redirect goes on; any other failure shows as "could not be read"
			return place;
		}
	};
	return { view: 'open', link, places: await Promise.all(places.map(read)) };
}

export async function loadAlertsLink(event: RequestEvent): Promise<Closed | { view: 'open'; link: AlertsLink; place: AlertsPlace; org: { id: string; name: string } }> {
	requireUser(event);
	const link = parseAlertsLink(event.url.searchParams);
	if (!link) return closed('invalid');
	try {
		const host = parseHost(await apiFetch(event, `/v1/hosts/${link.host}`));
		if (!host) return closed('error', 'The API returned an unexpected response.');
		const org = event.locals.orgs.find((item) => item.id === host.org_id);
		const may = org && isOrgAdmin(event.locals.orgs, org.id) ? 'save' : 'role';
		const saved = may === 'save' ? ((await loadAlertSettings(event, host.id)).alerts ?? undefined) : undefined;
		return { view: 'open', link, place: { id: host.id, name: host.name, may, saved }, org: { id: org?.id ?? '', name: org?.name ?? '' } };
	} catch (err) {
		const { message } = loadFailure(err);
		return err instanceof ApiError && (err.status === 404 || err.status === 403) ? closed('missing') : closed('error', message);
	}
}

/** For the text that names it: the most projects one link takes. */
export const PROJECTS_MAX = SAVE_TARGETS_MAX;
