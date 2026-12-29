import type { SshAccess } from './ssh-access';
import type { AgentUpgrade, Host, HostAccess, HostAlertSettings, HostDisk, HostEdge, OrgRole, Project, ProcessItem, ProcessSample } from './api-types';
import type { HostFilesTab } from './host-files';
import type { HostPolicyTab } from './host-policy';
import type { HostServicesTab } from './host-services';
import { isCatalogHost } from './catalog';
import { t, type TextKey } from './i18n';
import { parseRange, type RangeKey } from './ranges';
import type { Column } from '@more-than-code/product-kit-web/data-table';

export const METRIC_REFRESH_MS = 30_000;

export const HOST_TABS = ['overview', 'processes', 'services', 'check', 'files', 'policy', 'ssh'] as const;
export type HostTab = (typeof HOST_TABS)[number];

export type ProcessSort = 'cpu' | 'memory';

export type MetricFormat = 'percent' | 'rate' | 'load' | 'temp';

export type MetricName = 'cpu' | 'mem' | 'disk' | 'net' | 'diskio' | 'system' | 'temp';

export type MetricSpec = {
	m: MetricName;
	title: TextKey;
	yMin: number | null;
	yMax: number | null;
	format: MetricFormat;
	/** `label` null: the series' own name is shown. */
	series: ReadonlyArray<{ name: string; label: TextKey | null; color: string }>;
};

/** Series names are the api-v1 set. Colors are the existing chart tokens. */
export const METRIC_SPECS: readonly MetricSpec[] = [
	{
		m: 'cpu',
		title: 'chart_cpu',
		yMin: 0,
		yMax: 100,
		format: 'percent',
		series: [{ name: 'usage_percent', label: 'chart_cpu', color: 'var(--chart-1)' }]
	},
	{
		m: 'mem',
		title: 'chart_memory',
		yMin: 0,
		yMax: 100,
		format: 'percent',
		series: [
			// Used is the warm line; the second line is memory still free to use (Linux "available", not
			// "free"), in green, so a high value never reads as a problem (Joe, 2026-11-24).
			{ name: 'used_percent', label: 'chart_used', color: 'var(--chart-3)' },
			// Worked out from `available` and `total` (api-v1 v1.49 item 4), see withAvailablePercent.
			{ name: 'available_percent', label: 'chart_free', color: 'var(--chart-5)' }
		]
	},
	{
		m: 'disk',
		title: 'chart_disk',
		yMin: 0,
		yMax: 100,
		format: 'percent',
		series: [{ name: 'used_percent', label: 'chart_used', color: 'var(--chart-3)' }]
	},
	{
		m: 'net',
		title: 'chart_network',
		yMin: 0,
		yMax: null,
		format: 'rate',
		series: [
			{ name: 'rx_bps', label: 'chart_receive', color: 'var(--chart-1)' },
			{ name: 'tx_bps', label: 'chart_transmit', color: 'var(--chart-5)' }
		]
	},
	{
		m: 'diskio',
		title: 'chart_disk_io',
		yMin: 0,
		yMax: null,
		format: 'rate',
		series: [
			{ name: 'read_bps', label: 'chart_read', color: 'var(--chart-2)' },
			{ name: 'write_bps', label: 'chart_write', color: 'var(--chart-4)' }
		]
	},
	{
		m: 'system',
		title: 'chart_load',
		yMin: 0,
		yMax: null,
		format: 'load',
		series: [
			{ name: 'load1', label: null, color: 'var(--chart-5)' },
			{ name: 'load5', label: null, color: 'var(--chart-1)' },
			{ name: 'load15', label: null, color: 'var(--chart-2)' }
		]
	},
	{
		m: 'temp',
		title: 'chart_temperature',
		yMin: null,
		yMax: null,
		format: 'temp',
		series: [{ name: 'celsius', label: 'chart_temperature', color: 'var(--chart-4)' }]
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

/** The newest `total` of the memory series: the host's memory size, or null with no reading in the range. */
export function memoryTotal(series: ReadonlyArray<{ name: string; points: MetricPoint[] }>): number | null {
	const points = series.find((item) => item.name === 'total')?.points ?? [];
	return points.findLast((point) => point.value != null && point.value > 0)?.value ?? null;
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
	/** Memory only: the size in the newest reading of the range, in bytes. */
	total?: number | null;
};

/**
 * The host sends no disk read and write counters: its disk IO chart is empty while its CPU chart is not. The CPU
 * reading is also a difference between two samples, so a host that has just joined has neither. Two CPU values are
 * asked for, since one can stand alone after a gap.
 */
export function diskIoNotReported(metrics: readonly MetricChart[]): boolean {
	const values = (m: MetricName) => {
		const chart = metrics.find((item) => item.m === m);
		if (!chart || chart.message) return null;
		return chart.series.reduce((sum, series) => sum + series.points.filter((point) => point.value != null).length, 0);
	};
	return values('diskio') === 0 && (values('cpu') ?? 0) >= 2;
}

/**
 * One process row's service. A deployed one links to its project's Catalog & services tab, else this host's Services
 * tab; a program Deploybot did not deploy is on neither and has no link.
 */
export type ServiceLink = {
	label: string;
	href: string | null;
	/** Its listening ports; none once it is gone. */
	ports: number[];
};

/** A listening port whose program the agent cannot name, and the user that holds it. */
export type UnnamedPort = { port: number; user: string | null };

/** A sentence the load asks the page to show: its text and its count. */
export type PageNote = { text: TextKey; count: number };

export type HostPage = {
	host: Host | null;
	tab: HostTab;
	range: RangeKey;
	processSort: ProcessSort;
	message: string | null;
	serviceLinks: Record<string, ServiceLink>;
	/** Processes tab: ports in use by a program the agent cannot name. */
	unnamedPorts?: UnnamedPort[];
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
	/** Access rows and projects that were left out: the sentences are made where they show. */
	accessNotes?: PageNote[];
	/** The host's edge (api-v1 v1.35 item 2), read for org owners and admins only. */
	edge?: HostEdge | null;
	/** Who can get in over SSH (api-v1 v1.135), read on every tab for org owners and admins. */
	ssh?: SshAccess | null;
	/** That read failed. */
	sshMessage?: string | null;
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
	if (value === 'processes' || value === 'services' || value === 'check' || value === 'files' || value === 'policy' || value === 'ssh') return value;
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

/** What the charts will show once a tapped range or mount has loaded. Null when no such tap is loading. */
export function pendingCharts(current: URL, to: URL | null): { range: RangeKey; diskPath: string } | null {
	if (!to || to.pathname !== current.pathname) return null;
	const now = hostQuery(current);
	const next = hostQuery(to);
	if (now.tab !== 'overview' || next.tab !== 'overview') return null;
	if (now.range === next.range && now.diskPath === next.diskPath) return null;
	return { range: next.range, diskPath: next.diskPath };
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
	return links[row.service_id]?.label ?? t('proc_a_service');
}

/** The processes table's columns; the Service value comes from the label map, the Ports value from `processPorts`. */
export function processColumns(links: Readonly<Record<string, { label: string }>> = {}, ports: ReadonlyMap<number, string> = new Map()): Column<ProcessItem>[] {
	return [
	{ key: 'pid', label: t('proc_pid'), numeric: true, sortable: true, searchable: true, value: (row) => row.pid },
	{ key: 'process', label: t('proc_process'), sortable: true, searchable: true, phoneTitle: true, value: (row) => row.process_name },
	{
		key: 'service',
		label: t('catalog_service'),
		sortable: true,
		searchable: true,
		value: (row) => processServiceText(row, links),
		class: 'whitespace-normal'
	},
	{ key: 'ports', label: t('hsvc_ports'), searchable: true, value: (row) => ports.get(row.pid) ?? '' },
	{ key: 'user', label: t('proc_user'), sortable: true, searchable: true, value: (row) => row.user },
	{ key: 'command', label: t('catalog_command'), sortable: true, searchable: true, value: (row) => row.cmdline ?? '', class: 'whitespace-normal' },
	{ key: 'cpu', label: t('proc_cpu'), numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.cpu_usage },
	{ key: 'rss', label: t('proc_rss'), numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.memory_rss },
	{ key: 'memory', label: t('proc_memory'), numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.memory_usage },
	{ key: 'threads', label: t('proc_threads'), numeric: true, sortable: true, searchable: false, firstDir: 'desc', value: (row) => row.num_threads },
	{ key: 'started', label: t('proc_started'), sortable: true, searchable: false, value: (row) => row.started_at }
];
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
	const projects = programs?.projects == null ? t('hpage_not_reported') : programs.projects.length === 0 ? t('hpage_none') : programs.projects.join(t('common_list_separator'));
	// No policy from the agent at all: nothing is known about programs or images either.
	if (programs == null) return t('hpage_policy_line', { programs: t('hpage_not_reported'), images: t('hpage_not_reported'), projects });
	const onOff = (value: boolean) => t(value ? 'alert_state_on' : 'alert_state_off');
	return t('hpage_policy_line', { programs: onOff(programs.enabled), images: onOff(programs.images), projects });
}

/** The host page "Shared networks" item: one line per network, or a status when there are none. */
/**
 * The host page "Private address" item (api-v1 v1.83): `100.101.102.103 (tailscale0)`, the address private ports are
 * published on. Null when the host's root did not open private ports or the agent did not say.
 */
export function hostPrivateAddress(host: Pick<Host, 'programs'>): { line: string; address: string | null } | null {
	const ports = host.programs?.private_ports ?? null;
	if (ports == null || ports.interface === '') return null;
	if (ports.address === '') return { line: t('hpage_private_none', { interface: ports.interface }), address: null };
	return { line: t('hpage_private_line', { address: ports.address, interface: ports.interface }), address: ports.address };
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
				const { name, subnet } = network;
				if (network.projects == null) return t('hpage_network_line', { name, subnet });
				const projects = network.projects.length === 0 ? t('hpage_no_projects') : network.projects.join(t('common_list_separator'));
				return t('hpage_network_projects', { name, subnet, projects });
			})
		};
	}
	const policyShown = hostPolicyLine(host) != null;
	if (!policyShown) return null;
	return { status: shared == null ? 'not reported' : 'none' };
}

