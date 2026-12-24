import { CATALOG_LOGS_PARAM } from './url';

const PORT_NAME = /^port-(\d+)$/;

/** A link's `catalog.q` is capped at 100 Unicode code points. */
const LINK_SEARCH_MAX = 100;

function capSearch(value: string): string {
	const points = [...value];
	if (points.length <= LINK_SEARCH_MAX) return value;
	return points.slice(0, LINK_SEARCH_MAX).join('');
}

/** The port of a listener whose program the agent could not name (`port-<n>`), else null. */
export function unnamedPort(name: string): number | null {
	const port = PORT_NAME.exec(name);
	return port ? Number(port[1]) : null;
}

/**
 * v1.2 label: `display_name`, otherwise a container's `container_name`,
 * otherwise the discovered `name`, unless that name is `port-<n>`,
 * in which case `port <n> · <owner_user>` (or `port <n>`).
 */
export function serviceLabel(service: {
	display_name?: string | null;
	name: string;
	owner_user?: string | null;
	kind?: string | null;
	container_name?: string | null;
}): string {
	const display = service.display_name?.trim() ?? '';
	if (display) return display;
	if (service.kind === 'container') {
		const container = service.container_name?.trim() ?? '';
		if (container) return container;
	}
	const port = unnamedPort(service.name);
	if (port == null) return service.name;
	const owner = service.owner_user?.trim() ?? '';
	return owner ? `port ${port} \u00b7 ${owner}` : `port ${port}`;
}

/** The rename field starts from the display name, or a container's own name so it can be edited. */
export function renameStartValue(service: {
	display_name?: string | null;
	kind?: string | null;
	container_name?: string | null;
}): string {
	if (service.display_name != null) return service.display_name;
	if (service.kind === 'container') return service.container_name ?? '';
	return '';
}

/** The project's Catalog & services tab, narrowed to this host and searched for the catalog entry. */
export function processServiceHref(projectId: string, hostId: string, entry: string): string {
	const params = new URLSearchParams({
		tab: 'catalog',
		'catalog.host': hostId,
		'catalog.q': capSearch(entry)
	});
	return `/projects/${projectId}?${params.toString()}`;
}

/** The host page's Services tab, searched for one service. */
export function hostServicesHref(service: string): string {
	return `?${new URLSearchParams({ tab: 'services', 'services.q': capSearch(service) }).toString()}`;
}

/** `processServiceHref` with `catalog.logs`, so that copy's Logs drawer opens once. */
export function serviceLogsHref(projectId: string, hostId: string, entry: string): string {
	return `${processServiceHref(projectId, hostId, entry)}&${new URLSearchParams({ [CATALOG_LOGS_PARAM]: entry }).toString()}`;
}

/**
 * Show rename when this project's admin+ can edit the row: a project with deploy access edits only its own
 * services (api-v1 v1.24 item 2). An org admin is admin on every project of the org, so the same rule holds.
 */
export function canRenameService(input: { canAdmin: boolean; projectId: string; serviceProjectId: string | null }): boolean {
	return input.canAdmin && input.serviceProjectId === input.projectId;
}
