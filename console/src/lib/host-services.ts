import type { Column, Sort } from '@more-than-code/product-kit-web/data-table';
import type { RowMenuItem } from '@more-than-code/product-kit-web/row-menu';
import type { HostStatus, ProjectService, ServiceRuntime, ServiceSummary } from './api-types';
import type { ProgramRunBlock } from './catalog';
import type { PageNote } from './host-view';
import { t } from './i18n';
import type { Job } from './jobs';
import { portsText } from './catalog-copies';
import { copyMenuItems, rowMenuItems, type MenuKey } from './row-menu';
import { hostDownNote, runtimeDetail, serviceControls, type ServiceControls, type ServiceEntryRef } from './service-actions';
import { processServiceHref, serviceLabel } from './service-label';
import type { RowProject } from './url';

/** One row of the host's Services tab: a container or program deployed on this host from a project's catalog entry. */
export type HostServiceRow = Omit<ProjectService, 'project_name'> & {
	/** Null when the project's name could not be read. */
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
	/** In project, then service name order; projects without a name last. */
	rows: HostServiceRow[];
	/** The list could not be read. */
	message: string | null;
	/** When the web server's container was last found gone from the host (`webServerLine`). Null: it is there, or was never seen. */
	webServerGoneAt: string | null;
	/** Deploybot's own jobs on this host, of the projects the person can see. */
	jobs: Job[];
	/** Those projects by id: the name, when it could be read, and whether the person can open the project. */
	jobProjects: Record<string, { name: string | null; canOpen: boolean }>;
	/** Parts that are missing: rows or catalogs that could not be read, the live state cap. */
	notes: PageNote[];
};

/** Deployed from a project's catalog entry: the only rows the Services tab lists. Other programs are on Processes. */
export function isDeployed(row: Pick<ServiceSummary, 'source' | 'project_id'>): boolean {
	return row.source === 'owned' && row.project_id != null;
}

/** The Service cell: the entry's name, else the service label. */
export function hostServiceName(row: HostServiceRow): string {
	return row.catalog_entry || serviceLabel(row);
}

export function hostProjectText(row: HostServiceRow): string {
	return row.project_name ?? t('hsvc_other_project');
}

/** The row's place on its project's Catalog & services tab, or null when the person cannot open the project. */
export function hostServiceHref(row: HostServiceRow): string | null {
	return row.project && row.catalog_entry ? processServiceHref(row.project.id, row.host_id, row.catalog_entry) : null;
}

export function hostKindText(row: HostServiceRow): string {
	return row.kind === 'container' ? t('disk_container') : t('catalog_kind_program');
}

/** "5 services from 2 projects", counting only rows that are not gone. */
export function hostServicesSummary(rows: readonly HostServiceRow[]): string {
	const present = rows.filter((row) => row.gone_at == null);
	const projects = new Set(present.map((row) => row.project_id));
	return t('hsvc_summary', {
		services: t('hsvc_count', { count: present.length }),
		projects: t('hsvc_projects', { count: projects.size })
	});
}

function byText(a: string, b: string): number {
	return a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' });
}

/** By project name, with unnamed projects after the named ones. The load sorts with it, so it reads no shown text. */
function byProject(a: HostServiceRow, b: HostServiceRow): number {
	return Number(a.project_name == null) - Number(b.project_name == null) || byText(a.project_name ?? '', b.project_name ?? '');
}

/** Project name, then service name. */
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
export function hostServiceColumns(): Column<HostServiceRow>[] {
	return [
	{ key: 'service', label: t('catalog_service'), value: hostServiceName, searchValue: (row) => `${hostServiceName(row)}\n${serviceLabel(row)}\n${row.container_name ?? ''}`, sortable: true, phoneTitle: true },
	{ key: 'project', label: t('common_project'), value: hostProjectText, compare: byProject, sortable: true },
	{ key: 'kind', label: t('catalog_kind'), value: hostKindText, sortable: true },
	{ key: 'state', label: t('disk_state') },
	{ key: 'health', label: t('hsvc_health'), value: hostHealthStatus, searchable: false },
	{ key: 'ports', label: t('hsvc_ports'), value: (row) => portsText(row.ports) },
	{ key: 'actions', label: t('common_actions'), srLabel: true }
];
}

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
 * The State cell. `runtime` null: still being read. Only a row whose entry the person has a grant on has a live state.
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
	const gone = { ...state(t('hsvc_gone_since'), 'unknown'), goneSince: row.gone_at };
	if (row.host_status !== 'online') return state(t('copy_no_status'), 'unknown', hostDownNote(row.host_status));
	if (row.entry == null) {
		if (row.gone_at != null) return gone;
		return row.kind === 'container' ? state(t('copy_no_status'), 'unknown', t('hsvc_no_grant')) : state(t('copy_running'), 'up');
	}
	if (runtime == null) return { ...state('', 'unknown'), loading: true };
	const detail = runtimeDetail(runtime, row.host_status) ?? '';
	const restarts = runtime.restarts != null && runtime.restarts > 0 ? runtime.restarts : null;
	switch (runtime.state) {
		case 'running':
			return { ...state(t('copy_running'), 'up', detail), restarts };
		case 'restarting':
			return { ...state(t('hsvc_restarting'), 'down', detail), restarts };
		case 'paused':
			return { ...state(t('hsvc_paused'), 'stopped', detail), restarts };
		case 'stopped':
			return { ...state(t('copy_stopped'), 'stopped', detail), restarts };
		case 'missing':
			return state(t('hsvc_missing'), 'stopped', detail);
		default:
			return row.gone_at != null ? gone : state(t('copy_no_status'), 'unknown', t('copy_sentence', { text: t('copy_no_status_tip') }));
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
	if (href) items.push({ key: 'project', label: t('hsvc_open_project'), href });
	if (canRemoveContainer(row)) {
		items.push({ key: 'remove', label: t('hsvc_remove'), destructive: true, disabledReason: removeBlock(row.host_status, runtime), onselect: on.remove });
	}
	return items;
}

export function removeContainerMessage(row: HostServiceRow): string {
	return t('hsvc_remove_confirm', { host: row.host_name, project: hostProjectText(row) });
}
