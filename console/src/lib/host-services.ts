import type { Column, Sort } from '@more-than-code/product-kit-web/data-table';
import type { RowMenuItem } from '@more-than-code/product-kit-web/row-menu';
import type { HostStatus, ProjectService, ServiceRuntime } from './api-types';
import type { ProgramRunBlock } from './catalog';
import { t } from './i18n';
import { portsText } from './catalog-copies';
import { copyMenuItems, rowMenuItems, type MenuKey } from './row-menu';
import { hostDownNote, runtimeDetail, serviceControls, type ServiceControls, type ServiceEntryRef } from './service-actions';
import { processServiceHref, serviceLabel } from './service-label';
import type { RowProject } from './url';

/** One row of the host's Services tab: a service on this host, of any project or none. */
export type HostServiceRow = Omit<ProjectService, 'project_name'> & {
	/** Null for a row with no project, and when the project's name could not be read. */
	project_name: string | null;
	/** The row's project when the person can open it: links and actions need it. */
	project: RowProject | null;
	/** The row's catalog entry with the person's grants on it. Null: no grant, or the entry could not be read. */
	entry: ServiceEntryRef | null;
	/** Why Start of a program is refused on this host (`programRunBlock`). */
	runBlock: ProgramRunBlock | null;
	/** Known when the page loads. Containers get theirs from the streamed states. */
	runtime?: ServiceRuntime;
};

/** The Services tab's data. The streamed container states come beside it (`serviceStates`). */
export type HostServicesTab = {
	/** In project, then service name order; rows with no project last. */
	rows: HostServiceRow[];
	/** The list could not be read. */
	message: string | null;
	/** Parts that are missing: rows or catalogs that could not be read, the live state cap. */
	notes: string[];
};

export const NOT_DEPLOYED_BY_DEPLOYBOT = 'Not deployed by Deploybot';
export const UNNAMED_PROJECT = 'Another project';
/** A container of an entry the person has no grant on: its live state is not read. */
export const NO_GRANT_NOTE = 'Live state needs a permission on this catalog entry.';

/** Deploybot runs it for a project's catalog entry. Everything else is only seen on the host. */
export function isDeployed(row: Pick<HostServiceRow, 'source' | 'project_id'>): boolean {
	return row.source === 'owned' && row.project_id != null;
}

/** The Service cell: the entry's name for a deployed row, else the service label. */
export function hostServiceName(row: HostServiceRow): string {
	return isDeployed(row) && row.catalog_entry ? row.catalog_entry : serviceLabel(row);
}

export function hostProjectText(row: HostServiceRow): string {
	return isDeployed(row) ? (row.project_name ?? UNNAMED_PROJECT) : NOT_DEPLOYED_BY_DEPLOYBOT;
}

/** The row's place on its project's Catalog & services tab, or null when the person cannot open the project. */
export function hostServiceHref(row: HostServiceRow): string | null {
	return row.project && row.catalog_entry ? processServiceHref(row.project.id, row.host_id, row.catalog_entry) : null;
}

export function hostKindText(row: HostServiceRow): string {
	if (row.kind === 'container') return 'Container';
	return row.kind === 'systemd' || isDeployed(row) ? 'Program' : 'Process';
}

export const HOST_SERVICE_FILTERS = [
	{ value: 'all', label: 'All' },
	{ value: 'deploybot', label: 'Deployed by Deploybot' },
	{ value: 'other', label: 'Other' }
] as const;
export type HostServiceFilter = (typeof HOST_SERVICE_FILTERS)[number]['value'];

/** `services.show`; anything unknown is All. */
export function hostServiceFilter(value: string): HostServiceFilter {
	return HOST_SERVICE_FILTERS.find((option) => option.value === value)?.value ?? 'all';
}

export function filterHostServices(rows: readonly HostServiceRow[], filter: HostServiceFilter): HostServiceRow[] {
	if (filter === 'all') return [...rows];
	return rows.filter((row) => isDeployed(row) === (filter === 'deploybot'));
}

function plural(count: number, one: string): string {
	return `${count} ${count === 1 ? one : `${one}s`}`;
}

/** "5 services from 2 projects, 1 not deployed by Deploybot", counting only rows that are not gone. */
export function hostServicesSummary(rows: readonly HostServiceRow[]): string {
	const present = rows.filter((row) => row.gone_at == null);
	const deployed = present.filter(isDeployed);
	const projects = new Set(deployed.map((row) => row.project_id));
	const text = `${plural(deployed.length, 'service')} from ${plural(projects.size, 'project')}`;
	return `${text}, ${present.length - deployed.length} not deployed by Deploybot`;
}

function byText(a: string, b: string): number {
	return a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' });
}

/** By project name, with rows Deploybot did not deploy after every project. */
function byProject(a: HostServiceRow, b: HostServiceRow): number {
	return Number(isDeployed(b)) - Number(isDeployed(a)) || byText(hostProjectText(a), hostProjectText(b));
}

/** Project name, then service name; rows Deploybot did not deploy last. */
export function sortHostServices(rows: readonly HostServiceRow[]): HostServiceRow[] {
	return [...rows].sort(
		(a, b) =>
			byProject(a, b) ||
			byText(a.project_id ?? '', b.project_id ?? '') ||
			byText(hostServiceName(a), hostServiceName(b)) ||
			byText(a.id, b.id)
	);
}

export const HOST_SERVICE_SORT: Sort = { key: 'project', dir: 'asc' };

/** The Health cell: `up`, `down` or `unknown` for a row with a health check, else null. */
export function hostHealthStatus(row: HostServiceRow): string | null {
	return row.gone_at == null && row.health?.source ? row.health.status : null;
}

/** State is not sortable: it changes as the container states stream in. A field with a blank value is left out on a phone. */
export const HOST_SERVICE_COLUMNS: Column<HostServiceRow>[] = [
	{ key: 'service', label: 'Service', value: hostServiceName, searchValue: (row) => `${hostServiceName(row)}\n${serviceLabel(row)}\n${row.container_name ?? ''}`, sortable: true, phoneTitle: true },
	{ key: 'project', label: 'Project', value: hostProjectText, compare: byProject, sortable: true },
	{ key: 'kind', label: 'Kind', value: hostKindText, sortable: true },
	{ key: 'state', label: 'State' },
	{ key: 'health', label: 'Health', value: hostHealthStatus, searchable: false },
	{ key: 'ports', label: 'Ports', value: (row) => portsText(row.ports) },
	{ key: 'actions', label: 'Actions', srLabel: true }
];

export type HostServiceState = {
	/** `loading`: still being read. `goneSince`: show the time after the text. */
	text: string;
	tone: 'up' | 'down' | 'stopped' | 'unknown';
	loading: boolean;
	goneSince: string | null;
	/** Restarts so far, when Docker has restarted the container. */
	restarts: number | null;
	/** The badge's tooltip. */
	detail: string;
};

/**
 * The State cell. `runtime` null: still being read. Only a deployed row whose entry the person has a grant on has a
 * live state; the services report does not say more than "seen" about the others.
 */
export function hostServiceState(row: HostServiceRow, runtime: ServiceRuntime | null): HostServiceState {
	const state = (text: string, tone: HostServiceState['tone'], detail = ''): HostServiceState => ({
		text,
		tone,
		loading: false,
		goneSince: null,
		restarts: null,
		detail
	});
	const gone = { ...state('Gone since', 'unknown'), goneSince: row.gone_at };
	if (!isDeployed(row)) return row.gone_at != null ? gone : state('Seen', 'unknown');
	if (row.host_status !== 'online') return state('No status', 'unknown', hostDownNote(row.host_status));
	if (row.entry == null) {
		if (row.gone_at != null) return gone;
		return row.kind === 'container' ? state('No status', 'unknown', NO_GRANT_NOTE) : state('Running', 'up');
	}
	if (runtime == null) return { ...state('', 'unknown'), loading: true };
	const detail = runtimeDetail(runtime, row.host_status) ?? '';
	const restarts = runtime.restarts != null && runtime.restarts > 0 ? runtime.restarts : null;
	switch (runtime.state) {
		case 'running':
			return { ...state('Running', 'up', detail), restarts };
		case 'restarting':
			return { ...state('Restarting', 'down', detail), restarts };
		case 'paused':
			return { ...state('Paused', 'stopped', detail), restarts };
		case 'stopped':
			return { ...state('Stopped', 'stopped', detail), restarts };
		case 'missing':
			return state('Missing', 'stopped', detail);
		default:
			return row.gone_at != null ? gone : state('No status', 'unknown', t('copy_sentence', { text: t('copy_no_status_tip') }));
	}
}

/** The row's Start, Stop, Restart and Logs, by the person's grants. Null: none. 'checking': its state is still being read. */
export function hostServiceControls(row: HostServiceRow, runtime: ServiceRuntime | null): ServiceControls | 'checking' | null {
	if (row.entry == null || row.project == null) return null;
	if (row.host_status === 'online' && runtime == null) return 'checking';
	return serviceControls(row.entry, row.host_status, runtime ?? { state: 'unknown', restarts: null }, row.runBlock && t(row.runBlock));
}

/** Remove container: image entries only, with the entry's `deploy` grant. */
export function canRemoveContainer(row: HostServiceRow): boolean {
	return row.project != null && row.entry?.kind === 'image' && row.entry.my_actions.includes('deploy');
}

function removeBlock(status: HostStatus, runtime: ServiceRuntime | null): string | null {
	if (status !== 'online') return hostDownNote(status);
	return runtime?.state === 'missing' ? t('copy_no_container') : null;
}

/** The "⋯" menu: Open in project and Remove container; below `sm` also Start or Stop, Restart and Logs. Empty: no menu. */
export function hostServiceMenu(
	row: HostServiceRow,
	runtime: ServiceRuntime | null,
	on: { action: (key: MenuKey) => void; remove: () => void }
): RowMenuItem[] {
	const controls = hostServiceControls(row, runtime);
	const live = controls === 'checking' ? null : controls;
	const name = hostServiceName(row);
	const items: RowMenuItem[] = rowMenuItems(
		copyMenuItems({
			entry: name,
			host: row.host_name,
			state:
				live && (live.stateAction || live.blockedReason)
					? { action: live.stateAction === 'stop' ? 'stop' : 'run', disabledReason: live.stateAction ? null : live.blockedReason }
					: null,
			restart: live?.restart ?? false,
			logs: live?.logs ?? false,
			health: null,
			rename: false,
			label: name
		}),
		on.action
	);
	const href = hostServiceHref(row);
	if (href) items.push({ key: 'project', label: 'Open in project', href });
	if (canRemoveContainer(row)) {
		items.push({ key: 'remove', label: 'Remove container', destructive: true, disabledReason: removeBlock(row.host_status, runtime), onselect: on.remove });
	}
	return items;
}

export function removeContainerMessage(row: HostServiceRow): string {
	return `Removes the container from ${row.host_name}. The entry stays in ${hostProjectText(row)}'s catalog. Volumes are kept.`;
}
