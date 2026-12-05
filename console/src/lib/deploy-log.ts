/**
 * The Deploy drawer's Deploy log view (api-v1 v1.67, spec docs/spec-deploy-log-view.md): the stored reason and log
 * tail of one finished deploy, opened from a History row's "Show log" or a `catalog.deploy` link (the bell).
 */
import { isCatalogName } from './catalog';
import { isUuid } from './validate';

/** `catalog.deploy`: a deploy id; it opens the Deploy log view of `catalog.q`'s entry on `catalog.host`. */
export const CATALOG_DEPLOY_PARAM = 'catalog.deploy';

export const DEPLOY_NOT_FOUND = 'That deploy was not found.';
export const DEPLOY_LOG_EMPTY = 'No log lines were stored for this deploy.';
export const DEPLOY_LOG_FORBIDDEN = 'You need the logs or deploy permission to see this log.';

/** A finished History row can show its stored log; a running one cannot. */
export function canShowLog(row: { outcome: string }): boolean {
	return row.outcome !== 'in_flight';
}

/** What a `catalog.deploy` link asks for, or null when any part is missing or malformed (the link is ignored). */
export function deployLogRequest(search: URLSearchParams): { entry: string; hostId: string; deployId: string } | null {
	const deployId = search.get(CATALOG_DEPLOY_PARAM) ?? '';
	const hostId = search.get('catalog.host') ?? '';
	const entry = search.get('catalog.q') ?? '';
	if (!isUuid(deployId) || !isUuid(hostId) || !isCatalogName(entry)) return null;
	return { entry, hostId, deployId };
}

/** The current URL without `catalog.deploy`; every other param stays. */
export function withoutDeployLog(url: URL): string {
	const params = new URLSearchParams(url.searchParams);
	params.delete(CATALOG_DEPLOY_PARAM);
	const qs = params.toString();
	return qs ? `${url.pathname}?${qs}` : url.pathname;
}

/** The sentence under the lines: none when there are lines. */
export function deployLogNote(lines: readonly string[] | null): string | null {
	if (lines == null) return DEPLOY_LOG_FORBIDDEN;
	return lines.length === 0 ? DEPLOY_LOG_EMPTY : null;
}
