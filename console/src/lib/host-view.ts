import type { AgentUpgrade, Host, HostAccess, HostAlertSettings, HostDisk, HostEdge, OrgRole, Project, ProcessItem, ProcessSample } from './api-types';
import type { HostFilesTab } from './host-files';
import type { HostPolicyTab } from './host-policy';
import type { HostServicesTab } from './host-services';
import { isCatalogHost } from './catalog';
import { parseRange, type RangeKey } from './ranges';
import type { Column } from '@more-than-code/product-kit-web/data-table';

export const METRIC_REFRESH_MS = 30_000;

export const HOST_TABS = ['overview', 'processes', 'services', 'files', 'policy'] as const;
export type HostTab = (typeof HOST_TABS)[number];

export type ProcessSort = 'cpu' | 'memory';

export type MetricFormat = 'percent' | 'rate' | 'load' | 'temp';

export type MetricName = 'cpu' | 'mem' | 'disk' | 'net' | 'diskio' | 'system' | 'temp';

export type MetricSpec = {
	m: MetricName;
	title: string;
	yMin: number | null;
	yMax: number | null;
	format: MetricFormat;
	series: ReadonlyArray<{ name: string; label: string; color: string }>;
};

/** Series names are the api-v1 set. Colors are the existing chart tokens. */
export const METRIC_SPECS: readonly MetricSpec[] = [
	{
		m: 'cpu',
		title: 'CPU',
		yMin: 0,
		yMax: 100,
		format: 'percent',
		series: [{ name: 'usage_percent', label: 'CPU', color: 'var(--chart-1)' }]
	},
	{
		m: 'mem',
		title: 'Memory',
		yMin: 0,
		yMax: 100,
		format: 'percent',
		series: [
			// Used is the warm line; the second line is memory still free to use (Linux "available", not
			// "free"), in green, so a high value never reads as a problem (Joe, 2026-11-24).
			{ name: 'used_percent', label: 'Used', color: 'var(--chart-3)' },
			// Worked out from `available` and `total` (api-v1 v1.49 item 4), see withAvailablePercent.
			{ name: 'available_percent', label: 'Free to use', color: 'var(--chart-5)' }
		]
	},
	{
		m: 'disk',
		title: 'Disk',
		yMin: 0,
		yMax: 100,
		format: 'percent',
		series: [{ name: 'used_percent', label: 'Used', color: 'var(--chart-3)' }]
	},
	{
		m: 'net',
		title: 'Network',
		yMin: 0,
		yMax: null,
		format: 'rate',
		series: [
			{ name: 'rx_bps', label: 'Receive', color: 'var(--chart-1)' },
			{ name: 'tx_bps', label: 'Transmit', color: 'var(--chart-5)' }
		]
	},
	{
		m: 'diskio',
		title: 'Disk IO',
		yMin: 0,
		yMax: null,
		format: 'rate',
		series: [
			{ name: 'read_bps', label: 'Read', color: 'var(--chart-2)' },
			{ name: 'write_bps', label: 'Write', color: 'var(--chart-4)' }
		]
	},
	{
		m: 'system',
		title: 'Load',
		yMin: 0,
		yMax: null,
		format: 'load',
		series: [
			{ name: 'load1', label: 'load1', color: 'var(--chart-5)' },
			{ name: 'load5', label: 'load5', color: 'var(--chart-1)' },
			{ name: 'load15', label: 'load15', color: 'var(--chart-2)' }
		]
	},
	{
		m: 'temp',
		title: 'Temperature',
		yMin: null,
		yMax: null,
		format: 'temp',
		series: [{ name: 'celsius', label: 'Temperature', color: 'var(--chart-4)' }]
	}
];

export type MetricPoint = { t: string; value: number | null };

/** The API series names the memory chart reads; `available_percent` is derived from the last two. */
export const MEM_API_SERIES = ['used_percent', 'available', 'total'] as const;

/**
 * The memory chart series: `used_percent` as sent, plus `available_percent` = available / total × 100 per bucket
 * (a gap when either is missing or total is not positive). The raw byte series are dropped.
 */
export function withAvailablePercent(series: ReadonlyArray<{ name: string; points: MetricPoint[] }>): Array<{ name: string; points: MetricPoint[] }> {
	const used = series.find((item) => item.name === 'used_percent');
	const available = series.find((item) => item.name === 'available');
	const total = series.find((item) => item.name === 'total');
	const out: Array<{ name: string; points: MetricPoint[] }> = used ? [used] : [];
	if (available && total) {
		const totals = new Map(total.points.map((point) => [point.t, point.value]));
		out.push({
			name: 'available_percent',
			points: available.points.map((point) => {
				const whole = totals.get(point.t);
				const value = point.value != null && whole != null && whole > 0 ? (point.value / whole) * 100 : null;
				return { t: point.t, value };
			})
		});
	}
	return out;
}

/** The disk mount of `?disk=`: a non-empty path of at most 1024 characters without control characters, else `/`. */
export function parseDiskPath(value: string | null): string {
	if (value == null || value === '' || value.length > 1024 || /[\u0000-\u001F\u007F]/.test(value)) return '/';
	return value;
}

export type MetricChart = {
	m: MetricName;
	message: string | null;
	step: number | null;
	series: Array<{ name: string; points: MetricPoint[] }>;
};

/** Label and link of one process row's service: its project's Catalog & services tab, else this host's Services tab. */
export type ServiceLink = {
	label: string;
	href: string | null;
};

export type HostPage = {
	host: Host | null;
	tab: HostTab;
	range: RangeKey;
	processSort: ProcessSort;
	message: string | null;
	serviceLinks: Record<string, ServiceLink>;
	metrics: MetricChart[];
	processes: ProcessSample | null;
	processesMessage: string | null;
	/** The host's org, when the caller is in it: the breadcrumb and the access section. */
	org: { id: string; name: string; role: OrgRole } | null;
	/** Org owner or admin: the Access section (api-v1 v1.24 item 2). Hidden for everyone else. */
	canManageAccess: boolean;
	/** Both access reads answered; otherwise the section shows only its message. */
	accessLoaded: boolean;
	access: HostAccess[];
	/** The org's projects the access form may grant (it needs their slugs for the runner.toml note). */
	accessProjects: Project[];
	accessMessage: string | null;
	/** The host's edge (api-v1 v1.35 item 2), read for org owners and admins only. */
	edge?: HostEdge | null;
	/** The edge read failed. */
	edgeMessage?: string | null;
	/** The Config files tab (api-v1 v1.44), read only on `tab=files`. */
	files?: HostFilesTab | null;
	/** The Policy tab (api-v1 v1.51), read only on `tab=policy` for org owners and admins. */
	policy?: HostPolicyTab | null;
	/** Org owner or admin, or a member of a project with `deploy` access: the Services tab. */
	canSeeServices?: boolean;
	/** The Services tab (spec-host-services-tab), read only on `tab=services`. */
	services?: HostServicesTab | null;
	/** The host's agent upgrades, newest first (api-v1 v1.48), read only on the Overview tab. */
	upgrades?: AgentUpgrade[];
	/** The upgrade history read failed. */
	upgradesMessage?: string | null;
	/** Resource alert settings (api-v1 v1.49), read for anyone who sees the host. */
	alerts?: HostAlertSettings | null;
	/** The alert settings read failed. */
	alertsMessage?: string | null;
	/** Org owner or admin: the Alerts card can be edited. */
	canEditAlerts?: boolean;
	/** The host's mounts (overview only), for the disk chart picker. */
	disks?: HostDisk[];
	/** The mount the disk chart shows (`?disk=`, default `/`). */
	diskPath?: string;
};

export function parseHostTab(value: string | null): HostTab {
	if (value === 'processes' || value === 'services' || value === 'files' || value === 'policy') return value;
	return 'overview';
}

export function parseProcessSort(value: string | null): ProcessSort {
	return value === 'memory' ? 'memory' : 'cpu';
}

/**
 * API `sort` for the process sample. `processes.sort=cpu|memory` wins.
 * Any other table column still requests `cpu` (the page sorts those rows).
 * With no table sort, the legacy `sort` param is used and unknown values fall back to cpu.
 */
export function processRequestSort(params: URLSearchParams): ProcessSort {
	const tableSort = params.get('processes.sort');
	if (tableSort === 'cpu' || tableSort === 'memory') return tableSort;
	if (tableSort != null && tableSort !== '') return 'cpu';
	return parseProcessSort(params.get('sort'));
}

export function hostQuery(url: URL): { tab: HostTab; range: RangeKey; processSort: ProcessSort; diskPath: string } {
	return {
		tab: parseHostTab(url.searchParams.get('tab')),
		range: parseRange(url.searchParams.get('range')),
		processSort: processRequestSort(url.searchParams),
		diskPath: parseDiskPath(url.searchParams.get('disk'))
	};
}

/** An Overview link that keeps the range and the chosen mount. */
export function overviewHref(range: RangeKey, diskPath: string): string {
	const params = new URLSearchParams({ tab: 'overview', range });
	if (diskPath !== '/') params.set('disk', diskPath);
	return `?${params.toString()}`;
}

export function serviceDomId(serviceId: string): string {
	return `service-${serviceId}`;
}

/** A sample the processes table can show. Null `sampled_at` and no rows is "no sample yet". */
export function hasProcessSample(sample: ProcessSample | null): sample is ProcessSample & { sampled_at: string } {
	return sample != null && sample.sampled_at != null && (sample.items.length > 0 || sample.skipped > 0);
}

/** Hosts the Catalog & services host filter offers: hosts this project has `deploy` access to. */
export function serviceHostReachable(host: Pick<Host, 'access_level'>): boolean {
	return isCatalogHost(host);
}

/** Label shown in the Service column. Empty when the process has no service. */
export function processServiceText(
	row: { service_id: string | null },
	links: Readonly<Record<string, { label: string }>>
): string {
	if (!row.service_id) return '';
	return links[row.service_id]?.label ?? 'service';
}

export const PROCESS_COLUMNS: Column<ProcessItem>[] = [
	{ key: 'pid', label: 'PID', numeric: true, sortable: true, searchable: true, value: (row) => row.pid },
	{ key: 'process', label: 'Process', sortable: true, searchable: true, phoneTitle: true, value: (row) => row.process_name },
	{
		key: 'service',
		label: 'Service',
		sortable: true,
		searchable: true,
		value: (row) => (row.service_id ? 'service' : ''),
		class: 'whitespace-normal'
	},
	{ key: 'user', label: 'User', sortable: true, searchable: true, value: (row) => row.user },
	{ key: 'command', label: 'Command', sortable: true, searchable: true, value: (row) => row.cmdline ?? '', class: 'whitespace-normal' },
	{ key: 'cpu', label: 'CPU %', numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.cpu_usage },
	{ key: 'rss', label: 'RSS', numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.memory_rss },
	{ key: 'memory', label: 'Mem %', numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.memory_usage },
	{ key: 'threads', label: 'Threads', numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.num_threads },
	{ key: 'started', label: 'Started', sortable: true, searchable: false, value: (row) => row.started_at }
];

/** Process columns with the Service search and sort value taken from the label map. */
export function processColumns(links: Readonly<Record<string, { label: string }>>): Column<ProcessItem>[] {
	return PROCESS_COLUMNS.map((column) =>
		column.key === 'service' ? { ...column, value: (row) => processServiceText(row, links) } : column
	);
}

/** One time axis. A series missing a timestamp, or a null value, is a gap. */
export function alignSeries(series: ReadonlyArray<{ points: readonly MetricPoint[] }>): {
	times: string[];
	columns: Array<Array<number | null>>;
} {
	const times: string[] = [];
	const seen = new Set<string>();
	for (const item of series) {
		for (const point of item.points) {
			if (seen.has(point.t)) continue;
			seen.add(point.t);
			times.push(point.t);
		}
	}
	times.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
	const columns = series.map((item) => {
		const byTime = new Map(item.points.map((point) => [point.t, point.value]));
		return times.map((t) => (byTime.has(t) ? (byTime.get(t) ?? null) : null));
	});
	return { times, columns };
}

/**
 * The host page "Host policy" line (spec-projects-gate-programs §3.4): `Programs on, Images off, Projects: a, b`.
 * The project list is present only for org owners and admins (api-v1 v1.24 item 1, amended); the line shows when
 * it is, or when the API sent the caller `access` (an org admin whose agent did not report a list: "not reported").
 * Null for any other caller.
 */
export function hostPolicyLine(host: Pick<Host, 'access' | 'programs'>): string | null {
	if (host.programs?.projects == null && host.access == null) return null;
	const programs = host.programs;
	const projects = programs?.projects == null ? 'not reported' : programs.projects.length === 0 ? 'none' : programs.projects.join(', ');
	// No policy from the agent at all: nothing is known about programs or images either.
	if (programs == null) return `Programs not reported, Images not reported, Projects: ${projects}`;
	const onOff = (value: boolean) => (value ? 'on' : 'off');
	return `Programs ${onOff(programs.enabled)}, Images ${onOff(programs.images)}, Projects: ${projects}`;
}

/** The host page "Shared networks" item: one line per network, or a status when there are none. */
/**
 * The host page "Private address" item (api-v1 v1.83): `100.101.102.103 (tailscale0)`, the address private ports are
 * published on. Null when the host's root did not open private ports or the agent did not say.
 */
export function hostPrivateAddress(host: Pick<Host, 'programs'>): { line: string; address: string | null } | null {
	const ports = host.programs?.private_ports ?? null;
	if (ports == null || ports.interface === '') return null;
	if (ports.address === '') return { line: `none (${ports.interface} has no address)`, address: null };
	return { line: `${ports.address} (${ports.interface})`, address: ports.address };
}

export type HostSharedNetworks = { networks: string[] } | { status: 'none' | 'not reported' };

/**
 * The host page "Shared networks" item (api-v1 v1.25): one line per network, `dd (10.200.10.0/24): daikou,
 * defect-drainer`, with members only when the API sent them (org owners and admins; "no projects" when empty).
 * With no networks to list, "none" or "not reported" shows only where the Host policy line shows (see
 * hostPolicyLine), because only then may the caller see the whole policy; otherwise null.
 */
export function hostSharedNetworks(host: Pick<Host, 'access' | 'programs'>): HostSharedNetworks | null {
	const shared = host.programs?.shared_networks ?? null;
	if (shared != null && shared.length > 0) {
		return {
			networks: shared.map((network) => {
				const head = `${network.name} (${network.subnet})`;
				if (network.projects == null) return head;
				return `${head}: ${network.projects.length === 0 ? 'no projects' : network.projects.join(', ')}`;
			})
		};
	}
	const policyShown = hostPolicyLine(host) != null;
	if (!policyShown) return null;
	return { status: shared == null ? 'not reported' : 'none' };
}

