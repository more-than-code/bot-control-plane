/**
 * The Deploy drawer's Deploy log view (api-v1 v1.67, spec docs/spec-deploy-log-view.md): the stored reason and log
 * tail of one finished deploy, opened from a History row's "Show log" or a `catalog.deploy` link (the bell).
 */
import { isCatalogName } from './catalog';
import { t } from './i18n';
import en from './i18n/en';
import { isUuid } from './validate';

/** `catalog.deploy`: a deploy id; it opens the Deploy log view of `catalog.q`'s entry on `catalog.host`. */
export const CATALOG_DEPLOY_PARAM = 'catalog.deploy';

/** An outcome as words inside a sentence: "rolled back". One this console does not know keeps the API's word. */
export function outcomeText(outcome: string): string {
	const key = `status_${outcome}`;
	return (key in en ? t(key as keyof typeof en) : outcome).replaceAll('_', ' ');
}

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
	if (lines == null) return t('deploy_log_forbidden');
	return lines.length === 0 ? t('deploy_log_empty') : null;
}
