import type { Column } from '@more-than-code/product-kit-web/data-table';
import type { BuiltInSwitches, Host, HostEdge } from './api-types';
import { byHostName } from './catalog-copies';
import { t, type TextKey } from './i18n';
import { jobCounts, jobKindText, type Job } from './jobs';
import { hostDownNote } from './service-actions';

/**
 * What Deploybot itself runs, listed as Built-in beside what people deployed. It is read only: Deploybot sets its
 * version and settings. A service keeps running, and a person deploys or stops it (docs/spec-builtin-services.md).
 * Jobs start and end by themselves, so they show how the last one went (docs/spec-builtin-jobs.md).
 */
export type BuiltInServiceKey = 'web-server';
export type BuiltInJobsKey = 'database-jobs' | 'file-copy';
export type BuiltInKey = BuiltInServiceKey | BuiltInJobsKey;

/** The web server's container, a name the host agent fixes. */
export const WEB_SERVER_CONTAINER = 'deploybot-edge';

type BuiltIn = {
	name: TextKey;
	about: TextKey;
	/** Other words people search it by. */
	aliases: readonly string[];
	ports: number[];
	/** Its switch in a project (api-v1 v1.152, docs/spec-builtin-switch.md). */
	switch: keyof BuiltInSwitches;
};

/** Everything built in. A new one is one more key, which the type then asks for here. */
export const BUILT_INS: Record<BuiltInKey, BuiltIn> = {
	// 80 and 443 are the web's own ports, which the host agent fixes for the edge.
	'web-server': { name: 'builtin_web', about: 'builtin_web_about', aliases: ['edge', 'caddy', WEB_SERVER_CONTAINER], ports: [80, 443], switch: 'web' },
	'database-jobs': { name: 'builtin_db', about: 'builtin_db_about', aliases: ['postgres'], ports: [], switch: 'database_jobs' },
	'file-copy': { name: 'builtin_copy', about: 'builtin_copy_about', aliases: ['volume'], ports: [], switch: 'file_copy' }
};

/** The `catalog.kind` value of the built-in services. No catalog entry has this kind. */
export const BUILT_IN_KIND = 'built-in';

export type BuiltInState = 'running' | 'starting' | 'stopping' | 'problem' | 'off' | 'noStatus';

/** A built-in service on one host. */
export type BuiltInLine = {
	key: BuiltInServiceKey;
	host: Host;
	state: BuiltInState;
	/** Why the state is what it is, for its tooltip, or ''. */
	detail: string;
	/** What an owner or admin of the organization can do now. */
	action: 'deploy' | 'stop' | null;
	/** Why that action cannot run now. */
	blockedReason: string | null;
	/** Its log can be shown: it is on, on a server that answers and whose agent can send it (api-v1 v1.150). */
	logs: boolean;
	/** The host's own rules (runner.toml) let Deploybot run it. */
	allowed: boolean;
	/** The image the host's agent ships. */
	image: string | null;
};

/** One table row: the service, on the hosts the page shows. */
export type BuiltInServiceRow = { builtIn: BuiltInServiceKey; id: string; lines: BuiltInLine[] };

/** One table row: a project's jobs. Null when they could not be read. */
export type BuiltInJobsRow = { builtIn: BuiltInJobsKey; id: string; jobs: Job[] | null; projectId: string };

export type BuiltInRow = BuiltInServiceRow | BuiltInJobsRow;

/** What the host page knows besides the host itself. */
export type EdgeExtra = { edge?: HostEdge | null; goneAt?: string | null };

const BUILT_IN_STATE = {
	running: { tone: 'up', text: 'copy_running', count: 'copy_count_running' },
	starting: { tone: 'asleep', text: 'builtin_starting', count: 'builtin_count_starting' },
	stopping: { tone: 'asleep', text: 'builtin_stopping', count: 'builtin_count_stopping' },
	problem: { tone: 'down', text: 'builtin_problem', count: 'builtin_count_problem' },
	off: { tone: 'stopped', text: 'builtin_off', count: 'builtin_count_off' },
	noStatus: { tone: 'unknown', text: 'copy_no_status', count: 'copy_count_no_status' }
} as const satisfies Record<BuiltInState, { tone: string; text: TextKey; count: string }>;

/** Worst first, as the collapsed entry shows them. */
const STATE_ORDER: readonly BuiltInState[] = ['problem', 'noStatus', 'stopping', 'starting', 'off', 'running'];

export function builtInName(key: BuiltInKey): string {
	return t(BUILT_INS[key].name);
}

export function builtInStateBadge(state: BuiltInState): { tone: string; text: string } {
	return { tone: BUILT_IN_STATE[state].tone, text: t(BUILT_IN_STATE[state].text) };
}

function webServerState(host: Host, on: boolean, extra: EdgeExtra): { state: BuiltInState; detail: string } {
	const status = host.edge?.status ?? 'off';
	const said = extra.edge?.detail ?? '';
	if (host.status !== 'online' && (on || status !== 'off')) return { state: 'noStatus', detail: hostDownNote(host.status) };
	if (status === 'error') return { state: 'problem', detail: said || t('builtin_web_error') };
	if (!on) return status === 'off' ? { state: 'off', detail: '' } : { state: 'stopping', detail: '' };
	if (status !== 'applied') return host.programs?.edge?.enabled ? { state: 'starting', detail: said } : { state: 'problem', detail: t('builtin_web_not_allowed') };
	// The host's list can still hold the end of an earlier run until its next report.
	const appliedAt = extra.edge?.applied_at;
	if (extra.goneAt && appliedAt && Date.parse(extra.goneAt) > Date.parse(appliedAt)) return { state: 'problem', detail: t('builtin_web_gone') };
	return { state: 'running', detail: '' };
}

/** The web server on this host, or null when the host is gone or its agent is too old to know it. */
export function webServerLine(host: Host, extra: EdgeExtra = {}): BuiltInLine | null {
	const edge = host.edge;
	const policy = host.programs?.edge;
	if (!edge || host.revoked_at != null || (!policy && !edge.enabled)) return null;
	const { state, detail } = webServerState(host, edge.enabled, extra);
	const action = state === 'starting' || state === 'stopping' ? null : edge.enabled || state === 'problem' ? 'stop' : 'deploy';
	return {
		key: 'web-server',
		host,
		state,
		detail,
		action,
		blockedReason: action && host.status !== 'online' ? hostDownNote(host.status) : null,
		logs: edge.enabled && edge.logs === true && host.status === 'online',
		allowed: policy?.enabled === true,
		image: policy?.image ?? null
	};
}

export function builtInRow(key: BuiltInServiceKey, lines: BuiltInLine[]): BuiltInServiceRow {
	return { builtIn: key, id: `built-in:${key}`, lines };
}

/** The Built-in entry of a project's Catalog & services tab: one line for each of these hosts, by name. */
export function webServerRow(hosts: readonly Host[]): BuiltInServiceRow {
	const lines = hosts.map((host) => webServerLine(host)).filter((line) => line != null);
	return builtInRow('web-server', lines.sort((a, b) => byHostName(a.host.name, b.host.name)));
}

const jobsKeyOf = (job: Job): BuiltInJobsKey => (job.kind === 'copy' ? 'file-copy' : 'database-jobs');

function jobsRow(key: BuiltInJobsKey, projectId: string, jobs: readonly Job[] | null, id: string): BuiltInJobsRow {
	return { builtIn: key, id, projectId, jobs: jobs && jobs.filter((job) => jobsKeyOf(job) === key) };
}

/** The Built-in jobs of a project's Catalog & services tab, there from the start. With a host chosen, only what ran there. */
export function projectJobsRows(projectId: string, jobs: readonly Job[] | null, hostId: string | null = null): BuiltInJobsRow[] {
	const shown = hostId && jobs ? jobs.filter((job) => job.host?.id === hostId || job.to_host?.id === hostId) : jobs;
	const rows = (['database-jobs', 'file-copy'] as const).map((key) => jobsRow(key, projectId, shown, `built-in:${key}`));
	return hostId ? rows.filter((row) => row.jobs != null && row.jobs.length > 0) : rows;
}

/** The Built-in jobs of a host's Services tab: a row for each project that has some there. */
export function hostJobsRows(jobs: readonly Job[]): BuiltInJobsRow[] {
	const keys = [...new Set(jobs.map((job) => `${jobsKeyOf(job)} ${job.project_id}`))].sort();
	return keys.map((both) => {
		const [key, projectId] = both.split(' ') as [BuiltInJobsKey, string];
		return jobsRow(key, projectId, jobs.filter((job) => job.project_id === projectId), `built-in:${key}:${projectId}`);
	});
}

export function isJobs(row: BuiltInRow): row is BuiltInJobsRow {
	return 'jobs' in row;
}

/** What the collapsed entry of jobs says: the counts, or that nothing is set up or was read. */
export function jobsSummary(row: BuiltInJobsRow): { tone: string; text: string }[] {
	if (row.jobs == null) return [{ tone: 'unknown', text: t('copy_no_status') }];
	if (row.builtIn === 'database-jobs' && row.jobs.length === 0) return [{ tone: 'unknown', text: t('builtin_db_none') }];
	return jobCounts(row.jobs);
}

export function isBuiltIn(row: object): row is BuiltInRow {
	return 'builtIn' in row;
}

/** A line is still on its way: the page then reads the host again soon. */
export function builtInChanging(lines: readonly BuiltInLine[]): boolean {
	return lines.some((line) => line.state === 'starting' || line.state === 'stopping');
}

/** The state counts, worst first: "1 problem", "2 running". */
export function builtInCounts(lines: readonly BuiltInLine[]): { tone: string; text: string }[] {
	return STATE_ORDER.flatMap((state) => {
		const count = lines.filter((line) => line.state === state).length;
		return count > 0 ? [{ tone: BUILT_IN_STATE[state].tone, text: t(BUILT_IN_STATE[state].count, { count }) }] : [];
	});
}

/** What a search finds it by. */
export function builtInSearchText(row: BuiltInRow): string {
	return [builtInName(row.builtIn), ...BUILT_INS[row.builtIn].aliases, t('builtin_kind'), ...insideTexts(row)].join('\n');
}

/** The hosts, and for jobs also what they are about, which show only once the entry is open. */
function insideTexts(row: BuiltInRow): string[] {
	if (!isJobs(row)) return row.lines.map((line) => line.host.name);
	return (row.jobs ?? []).flatMap((job) => [jobKindText(job.kind), job.name, job.from, job.host?.name ?? '', job.to_host?.name ?? '']);
}

/** A search that names something inside the entry, such as a host, opens it, as it does for the others. */
export function builtInInsideFound(row: BuiltInRow, q: string): boolean {
	const needle = q.trim().toLowerCase();
	return needle !== '' && insideTexts(row).some((text) => text.toLowerCase().includes(needle));
}

/**
 * A table's columns with built-in rows among its own. `text` is a built-in row's value in a column (null has none,
 * which sorts last), and the first column carries what a search finds it by. Where a column has an order of its own,
 * built-in rows come after all others in it.
 */
export function builtInColumns<Row extends object>(columns: readonly Column<Row>[], text: (key: string, row: BuiltInRow) => string | null): Column<Row | BuiltInRow>[] {
	return columns.map((column, index) => {
		const { value, searchValue, compare, ...rest } = column;
		const search = searchValue ?? value;
		return {
			...rest,
			...(value ? { value: (row: Row | BuiltInRow) => (isBuiltIn(row) ? text(column.key, row) : value(row as Row)) } : {}),
			...(search ? { searchValue: (row: Row | BuiltInRow) => (isBuiltIn(row) ? (index === 0 ? builtInSearchText(row) : (text(column.key, row) ?? '')) : String(search(row as Row) ?? '')) } : {}),
			...(compare
				? { compare: (a: Row | BuiltInRow, b: Row | BuiltInRow) => (isBuiltIn(a) || isBuiltIn(b) ? Number(isBuiltIn(a)) - Number(isBuiltIn(b)) : compare(a as Row, b as Row)) }
				: {})
		};
	});
}

/** Where a person allows it in the host's own rules: the host's Policy tab, with that change ready to apply. */
export function edgePolicyHref(hostId: string): string {
	return `/hosts/${encodeURIComponent(hostId)}?tab=policy&policy.edge=on`;
}

/** The host page's `edgeLogs` action, from any page. */
export function edgeLogsUrl(hostId: string): string {
	return `/hosts/${encodeURIComponent(hostId)}?/edgeLogs`;
}

/** The host page's `setEdge` action, from any page. */
export function setEdgeUrl(hostId: string): string {
	return `/hosts/${encodeURIComponent(hostId)}?/setEdge`;
}
