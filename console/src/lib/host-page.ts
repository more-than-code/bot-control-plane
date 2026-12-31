import { error, fail, isHttpError, isRedirect, type Action, type RequestEvent } from '@sveltejs/kit';
import type { Host, HostAccess, HostEdge, ProcessSample, Project, ServiceRuntime, ServiceSummary } from '$lib/api-types';
import type { HostPage, MetricChart, ProcessSort, ServiceLink, UnnamedPort } from '$lib/host-view';
import { hostQuery, MEM_API_SERIES, memoryTotal, METRIC_SPECS, withAvailablePercent } from '$lib/host-view';
import { loadAlertSettings, loadHostDisks, saveAlerts } from '$lib/actions/host-alerts';
import { checkDockerUsage } from '$lib/actions/disk-usage';
import { checkHost, cleanImages, removeCopy } from '$lib/actions/host-check';
import { rangeWindow, type RangeKey } from '$lib/ranges';
import { hostServicesHref, processServiceHref, serviceLabel } from '$lib/service-label';
import { removeAccessAction, setAccessAction } from '$lib/actions/access-actions';
import { ApiError, actionFailure, apiFetch, apiList, emptyList, loadFailure, loadList } from '$lib/request-api';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { isOrgAdmin, roleAtLeast } from '$lib/roles';
import { isCatalogHost, programRunBlock, type ProgramRunBlock } from '$lib/catalog';
import { STATUS_READ_LIMIT } from '$lib/catalog-copies';
import { WEB_SERVER_CONTAINER } from '$lib/built-in';
import { parseJobs } from '$lib/jobs';
import { isDeployed, sortHostServices, type HostServiceRow, type HostServicesTab } from '$lib/host-services';
import { entryRef, type ServiceEntryRef } from '$lib/service-actions';
import { unnamedPorts } from '$lib/process-ports';
import { withRuntime } from '$lib/service-runtime';
import { catalogLogs, catalogRestart, catalogRun, catalogStop } from '$lib/actions/catalog-actions';
import { catalogRemove } from '$lib/actions/image-actions';
import { catalogReadiness, hostPolicySnippet } from '$lib/actions/settings-auto';
import { ACTION_PROJECT_PARAM } from '$lib/url';
import {
	parseCatalogEntry,
	parseCatalogList,
	parseHost,
	parseHostAccess,
	parseListPayload,
	parseProcessSample,
	parseProject,
	parseService,
	parseSnapshot
} from '$lib/shape';
import { parseMetricPayload } from '$lib/metric-payload';
import { isUuid } from '$lib/validate';
import { edgeLogs, setEdge } from '$lib/actions/edge-actions';
import { applyHostFile, loadHostFiles, saveHostFile, saveSecretHostFile } from '$lib/actions/host-files';
import { loadAgentUpgrades } from '$lib/actions/agent-upgrade';
import { applyHostPolicy, loadHostPolicy } from '$lib/actions/host-policy';
import { endHostSession, loadSshAccess, sshAccessOff } from '$lib/actions/ssh-actions';
import { parseHostEdge } from '$lib/edge-shape';

/** The load's event: `$lib/browser-event` (spec §12 A7). */
type LoadEvent = RequestEvent & { depends(...deps: `${string}:${string}`[]): void };


function hostId(params: { id?: string }): string {
	if (!params.id || !isUuid(params.id)) error(404, 'Not found');
	return params.id;
}

const noAccess = {
	canManageAccess: false,
	accessLoaded: false,
	access: [] as HostAccess[],
	accessProjects: [] as Project[],
	accessMessage: null as string | null,
	edge: null as HostEdge | null,
	edgeMessage: null as string | null
};

type AccessData = Pick<HostPage, 'org' | 'canManageAccess' | 'accessLoaded' | 'access' | 'accessProjects' | 'accessMessage' | 'accessNotes' | 'edge' | 'edgeMessage'>;

function blank(tab: HostPage['tab'], range: RangeKey, processSort: ProcessSort, message: string): HostPage {
	return {
		host: null,
		org: null,
		tab,
		range,
		processSort,
		message,
		serviceLinks: {},
		metrics: [],
		processes: null,
		processesMessage: null,
		...noAccess
	};
}

async function loadMetric(
	event: RequestEvent,
	id: string,
	spec: (typeof METRIC_SPECS)[number],
	window: { from: string; to: string },
	diskPath = '/'
): Promise<MetricChart> {
	const params = new URLSearchParams({ m: spec.m, from: window.from, to: window.to });
	// api-v1 v1.49 item 4: the disk chart is one mount.
	if (spec.m === 'disk' && diskPath !== '/') params.set('path', diskPath);
	const names = spec.m === 'mem' ? [...MEM_API_SERIES] : spec.series.map((series) => series.name);
	try {
		const payload = await apiFetch(event, `/v1/hosts/${id}/metrics?${params.toString()}`);
		const parsed = parseMetricPayload(payload, spec.m, names);
		if (!parsed) return { m: spec.m, message: 'The API returned an unexpected response.', step: null, series: [] };
		if (spec.m === 'mem') return { m: spec.m, message: null, step: parsed.step, series: withAvailablePercent(parsed.series), total: memoryTotal(parsed.series) };
		return { m: spec.m, message: null, step: parsed.step, series: parsed.series };
	} catch (err) {
		return { m: spec.m, message: loadFailure(err).message, step: null, series: [] };
	}
}

async function loadOverview(event: LoadEvent, host: Host, range: RangeKey, processSort: ProcessSort, accessLoad: Promise<AccessData>, chosenDisk: string): Promise<HostPage> {
	event.depends('host:metrics');
	const window = rangeWindow(range, Date.now());
	const disksRead = loadHostDisks(event, host.id);
	// Without `?disk=`, a host with exactly one mount charts that mount (it need not be `/`); only the disk chart
	// waits for the mount list.
	const pathRead = event.url.searchParams.has('disk')
		? Promise.resolve(chosenDisk)
		: disksRead.then((list) => (list.length === 1 ? list[0].path : chosenDisk));
	const [metrics, access, upgrades, disks, diskPath] = await Promise.all([
		Promise.all(
			METRIC_SPECS.map(async (spec) => loadMetric(event, host.id, spec, window, spec.m === 'disk' ? await pathRead : chosenDisk))
		),
		accessLoad,
		event.locals.demo ? { items: [], message: null } : loadAgentUpgrades(event, host.id),
		disksRead,
		pathRead
	]);
	return {
		host,
		tab: 'overview',
		range,
		processSort,
		message: null,
		serviceLinks: {},
		metrics,
		disks,
		diskPath,
		processes: null,
		processesMessage: null,
		upgrades: upgrades.items,
		upgradesMessage: upgrades.message,
		...access
	};
}

/** At most this many rows of the host's services list are read. */
const SERVICES_LIMIT = 500;

/** The Services tab, for whoever `GET /v1/hosts/{id}/services` answers: org owners and admins, and projects with `deploy`. */
function canSeeServices(event: RequestEvent, host: Host): boolean {
	return !event.locals.demo && (isOrgAdmin(event.locals.orgs, host.org_id) || isCatalogHost(host));
}

type EntriesRead = { refs: Map<string, ServiceEntryRef>; deleted: Set<string>; failed: boolean };

/**
 * One project's catalog entries with the person's grants on them, for its rows on this host. The list leaves out an
 * entry the person has no grant on, so for a gone row not in it (or a list cut short) the entry itself is read:
 * `not_found` means the entry was deleted.
 */
async function readEntries(event: RequestEvent, projectId: string, rows: readonly ServiceSummary[]): Promise<EntriesRead> {
	const refs = new Map<string, ServiceEntryRef>();
	const deleted = new Set<string>();
	let whole = false;
	try {
		const list = parseCatalogList(await apiFetch(event, `/v1/projects/${projectId}/catalog`));
		if (!list) return { refs, deleted, failed: true };
		for (const entry of list.items) refs.set(entry.name, entryRef(entry));
		whole = !list.truncated && list.omitted === 0;
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return { refs, deleted, failed: true };
	}
	const unlisted = new Set<string>();
	for (const row of rows) {
		if (row.catalog_entry && !refs.has(row.catalog_entry) && (row.gone_at != null || !whole)) unlisted.add(row.catalog_entry);
	}
	await Promise.all(
		[...unlisted].map(async (name) => {
			try {
				const entry = parseCatalogEntry(await apiFetch(event, `/v1/projects/${projectId}/catalog/${encodeURIComponent(name)}`));
				if (entry) refs.set(name, entryRef(entry));
			} catch (err) {
				if (isRedirect(err) || isHttpError(err)) throw err;
				if (err instanceof ApiError && err.status === 404) deleted.add(name);
			}
		})
	);
	return { refs, deleted, failed: false };
}

/** `programRunBlock` for one project: with the host's allowlist (org admins see it), the project's slug decides. */
function runBlockFor(host: Host, slug: string | null, entry: ServiceEntryRef | null): ProgramRunBlock | null {
	if (entry?.kind !== 'program') return null;
	const programs = host.programs;
	const listed = programs?.projects != null && slug != null ? programs.projects.includes(slug) : (programs?.project_listed ?? null);
	return programRunBlock({ programs: programs && { ...programs, project_listed: listed } }, entry.secrets);
}

/**
 * What was deployed on the host from a catalog (docs/spec-host-programs-on-processes.md): the host's list, the projects' names, and each
 * project's catalog for the person's grants. Container states stream after the page (`states`).
 */
async function readServices(event: RequestEvent, host: Host): Promise<{ tab: HostServicesTab; states: Promise<Record<string, ServiceRuntime>> }> {
	const orgAdmin = isOrgAdmin(event.locals.orgs, host.org_id);
	const [list, orgProjects, jobs] = await Promise.all([
		apiFetch(event, `/v1/hosts/${host.id}/services`).then(
			(payload) => ({ parsed: parseListPayload(payload), message: 'The API returned an unexpected response.' }),
			(err) => ({ parsed: null, message: loadFailure(err).message })
		),
		orgAdmin ? loadList(event, `/v1/orgs/${host.org_id}/projects`, parseProject) : emptyList<Project>(),
		event.locals.demo ? [] : apiFetch(event, `/v1/hosts/${host.id}/jobs`).then(parseJobs, () => null)
	]);
	if (!list.parsed) return { tab: { rows: [], message: list.message, webServerGoneAt: null, jobs: [], jobProjects: {}, notes: [] }, states: Promise.resolve({}) };
	const readable = list.parsed.raw.slice(0, SERVICES_LIMIT).map(parseService).filter((row) => row != null);
	const omitted = list.parsed.raw.length - readable.length;
	const services = readable.filter(isDeployed);
	const webServerGoneAt = readable.find((row) => row.project_id == null && row.container_name === WEB_SERVER_CONTAINER)?.gone_at ?? null;

	const members = new Map(event.locals.projects.map((project) => [project.id, project]));
	const known = new Map([...orgProjects.items, ...event.locals.projects].map((project) => [project.id, project]));
	const projectIds = [...new Set(services.map((row) => row.project_id))].filter((id) => id != null);
	const entries = new Map(
		await Promise.all(
			projectIds.map(async (id) => [id, await readEntries(event, id, services.filter((row) => row.project_id === id))] as const)
		)
	);

	const rows: HostServiceRow[] = [];
	for (const service of services) {
		const id = service.project_id;
		const read = id ? entries.get(id) : undefined;
		const name = service.catalog_entry;
		// The project page's rule: a gone copy of a deleted entry is not listed.
		if (service.gone_at != null && name && read?.deleted.has(name)) continue;
		const entry = (name && read?.refs.get(name)) || null;
		const project = id ? known.get(id) : undefined;
		const canOpen = id != null && (orgAdmin || members.has(id));
		rows.push({
			...service,
			host_id: host.id,
			host_name: host.name,
			host_status: host.status,
			project_name: project?.name ?? null,
			project: canOpen ? { id, canAdmin: orgAdmin || roleAtLeast(members.get(id)?.role, 'admin'), canOrgAdmin: orgAdmin } : null,
			entry: entry && entry.my_actions.length > 0 ? entry : null,
			runBlock: runBlockFor(host, project?.slug ?? null, entry)
		});
	}
	const jobProjects = Object.fromEntries(
		(jobs ?? []).map(({ project_id: id }) => [id, { name: known.get(id)?.name ?? null, canOpen: orgAdmin || members.has(id) }])
	);
	const withState = withRuntime(event, sortHostServices(rows), (row) => row.entry);
	const failed = [...entries.values()].filter((read) => read.failed).length;
	const notes = [
		omitted > 0 ? { text: 'hsvc_omitted' as const, count: omitted } : null,
		failed > 0 ? { text: 'hsvc_catalogs_failed' as const, count: failed } : null,
		orgProjects.message ? { text: 'hsvc_names_missing' as const, count: 0 } : null,
		jobs == null ? { text: 'job_unread' as const, count: 0 } : null,
		withState.capped ? { text: 'catalog_states_capped' as const, count: STATUS_READ_LIMIT } : null
	].filter((note) => note != null);
	return { tab: { rows: withState.rows, message: null, webServerGoneAt, jobs: jobs ?? [], jobProjects, notes }, states: withState.states };
}

async function loadServices(
	services: Promise<{ tab: HostServicesTab }>,
	host: Host,
	range: RangeKey,
	processSort: ProcessSort,
	accessLoad: Promise<AccessData>
): Promise<HostPage> {
	const [read, access] = await Promise.all([services, accessLoad]);
	return {
		host,
		tab: 'services',
		range,
		processSort,
		message: null,
		serviceLinks: {},
		metrics: [],
		processes: null,
		processesMessage: null,
		services: read.tab,
		...access
	};
}

type ProcessServices = { links: Record<string, ServiceLink>; unnamed: UnnamedPort[] };

const NO_SERVICES: ProcessServices = { links: {}, unnamed: [] };

/** The host's services for the Processes tab. A failed read leaves the processes without service names and ports. */
async function readProcessServices(event: RequestEvent, host: Host): Promise<ProcessServices> {
	try {
		const parsed = parseListPayload(await apiFetch(event, `/v1/hosts/${host.id}/services`));
		if (!parsed) return NO_SERVICES;
		const members = new Set(event.locals.projects.map((project) => project.id));
		const links: Record<string, ServiceLink> = {};
		const services = parsed.raw.slice(0, SERVICES_LIMIT).map(parseService).filter((row) => row != null);
		for (const service of services) {
			const label = serviceLabel(service);
			let href: string | null = null;
			if (isDeployed(service)) {
				href =
					service.project_id && members.has(service.project_id) && service.catalog_entry
						? processServiceHref(service.project_id, host.id, service.catalog_entry)
						: hostServicesHref(label);
			}
			links[service.id] = { label, href, ports: service.gone_at == null ? service.ports : [] };
		}
		return { links, unnamed: unnamedPorts(services) };
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return NO_SERVICES;
	}
}

async function readProcesses(event: RequestEvent, id: string, sort: ProcessSort): Promise<{ sample: ProcessSample | null; message: string | null }> {
	try {
		const payload = await apiFetch(event, `/v1/hosts/${id}/processes?sort=${sort}&limit=200`);
		const sample = parseProcessSample(payload);
		if (!sample) return { sample: null, message: 'The API returned an unexpected response.' };
		return { sample, message: null };
	} catch (err) {
		return { sample: null, message: loadFailure(err).message };
	}
}

async function loadProcesses(event: RequestEvent, host: Host, range: RangeKey, processSort: ProcessSort, accessLoad: Promise<AccessData>): Promise<HostPage> {
	const [processes, services, access] = await Promise.all([readProcesses(event, host.id, processSort), canSeeServices(event, host) ? readProcessServices(event, host) : NO_SERVICES, accessLoad]);
	return {
		host,
		tab: 'processes',
		range,
		processSort,
		message: null,
		serviceLinks: services.links,
		unnamedPorts: services.unnamed,
		metrics: [],
		processes: processes.sample,
		processesMessage: processes.message,
		...access
	};
}

/** Config files (api-v1 v1.44): the list for anyone who sees the host; content, keys and actions for org owners and admins. */
async function loadFiles(event: LoadEvent, host: Host, range: RangeKey, processSort: ProcessSort, accessLoad: Promise<AccessData>): Promise<HostPage> {
	const canEdit = isOrgAdmin(event.locals.orgs, host.org_id);
	const [files, access] = await Promise.all([loadHostFiles(event, host, canEdit), accessLoad]);
	return {
		host,
		tab: 'files',
		range,
		processSort,
		message: null,
		serviceLinks: {},
		metrics: [],
		processes: null,
		processesMessage: null,
		files,
		...access
	};
}

/** Policy (api-v1 v1.51): org owners and admins only; anyone else gets Overview. */
async function loadPolicy(event: LoadEvent, host: Host, range: RangeKey, processSort: ProcessSort, accessLoad: Promise<AccessData>): Promise<HostPage> {
	event.depends('host:policy');
	const [policy, access] = await Promise.all([loadHostPolicy(event, host), accessLoad]);
	return {
		host,
		tab: 'policy',
		range,
		processSort,
		message: null,
		serviceLinks: {},
		metrics: [],
		processes: null,
		processesMessage: null,
		policy,
		...access
	};
}

/**
 * Check (api-v1 v1.87) and SSH access: org owners and admins only; anyone else gets Overview. Check reads nothing until
 * the person presses the button, and SSH access is read on every tab.
 */
async function loadCheck(tab: 'check' | 'ssh', host: Host, range: RangeKey, processSort: ProcessSort, accessLoad: Promise<AccessData>): Promise<HostPage> {
	return {
		host,
		tab,
		range,
		processSort,
		message: null,
		serviceLinks: {},
		metrics: [],
		processes: null,
		processesMessage: null,
		...(await accessLoad)
	};
}

/** The host's edge (api-v1 v1.35 item 2), for org owners and admins. A failure stays in the Edge section. */
async function loadEdge(event: RequestEvent, hostId: string): Promise<{ edge: HostEdge | null; edgeMessage: string | null }> {
	try {
		const edge = parseHostEdge(await apiFetch(event, `/v1/hosts/${hostId}/edge`));
		return edge ? { edge, edgeMessage: null } : { edge: null, edgeMessage: 'The API returned an unexpected response.' };
	} catch (err) {
		return { edge: null, edgeMessage: loadFailure(err).message };
	}
}

/**
 * The host's org (for the breadcrumb) and, for org owners and admins, whether they manage access. The Services tab
 * also gets the edge, for its built-in web server. The Policy tab gets the Edge and Access sections: the edge, the host's access rows and the org's projects, read
 * together. A failure stays in its section and does not replace the page.
 */
async function loadAccess(event: RequestEvent, host: Host, tab: HostPage['tab']): Promise<AccessData> {
	const org = event.locals.orgs.find((item) => item.id === host.org_id) ?? null;
	const orgView = org ? { id: org.id, name: org.name, role: org.role, personal: org.personal === true, account: org.account ?? null } : null;
	if (!org || !isOrgAdmin(event.locals.orgs, host.org_id)) return { org: orgView, ...noAccess };
	if (tab === 'services') return { org: orgView, ...noAccess, canManageAccess: true, ...(await loadEdge(event, host.id)) };
	if (tab !== 'policy') return { org: orgView, ...noAccess, canManageAccess: true };
	const edgeRead = loadEdge(event, host.id);
	try {
		const [rows, projects, edge] = await Promise.all([
			apiList(event, `/v1/hosts/${host.id}/access`, parseHostAccess),
			apiList(event, `/v1/orgs/${org.id}/projects`, parseProject),
			edgeRead
		]);
		const notes = [
			rows.omitted > 0 ? { text: 'hpage_access_omitted' as const, count: rows.omitted } : null,
			projects.omitted > 0 ? { text: 'hpage_projects_omitted' as const, count: projects.omitted } : null
		].filter((note) => note != null);
		return {
			org: orgView,
			canManageAccess: true,
			accessLoaded: true,
			access: rows.items,
			accessProjects: projects.items,
			accessMessage: null,
			accessNotes: notes,
			...edge
		};
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		// The table and the grant form need both reads; without them only the message shows.
		return { org: orgView, ...noAccess, canManageAccess: true, accessMessage: loadFailure(err).message, ...(await edgeRead) };
	}
}

/**
 * The host page (`/hosts/[id]`), run in the browser (spec-console-embedded §12 A7):
 * `routes/hosts/[id]/+page.ts` runs this load in the browser, and `$lib/client-actions` runs these actions there.
 */
export const load = async (event: LoadEvent) => {
	requireUser(event);
	const id = hostId(event.params);
	const query = hostQuery(event.url);
	try {
		const host = parseHost(await apiFetch(event, `/v1/hosts/${id}`));
		if (!host) return present(event, blank(query.tab, query.range, query.processSort, 'The API returned an unexpected response.'));
		const servicesShown = canSeeServices(event, host);
		// Policy, Check and SSH access are for org owners and admins, Services for whoever its route answers; anyone else gets Overview.
		const refused = ((query.tab === 'policy' || query.tab === 'check' || query.tab === 'ssh') && !isOrgAdmin(event.locals.orgs, host.org_id)) || (query.tab === 'services' && !servicesShown);
		// The public demo shows its server's Overview only: the other tabs would show other visitors' apps.
		const tab = refused || event.locals.demo ? 'overview' : query.tab;
		// Each section has one home (DD 7am4): Edge and Access on Policy, Alerts on Overview. Their reads run
		// alongside the tab's own reads.
		const access = loadAccess(event, host, tab);
		const alertsRead = tab === 'overview' && !event.locals.demo ? loadAlertSettings(event, host.id) : Promise.resolve({ alerts: null, alertsMessage: null });
		const sshRead = !event.locals.demo && isOrgAdmin(event.locals.orgs, host.org_id) ? loadSshAccess(event, host.id) : Promise.resolve({ ssh: null, sshMessage: null });
		const servicesRead = tab === 'services' ? readServices(event, host) : null;
		let page: HostPage;
		if (servicesRead) page = await loadServices(servicesRead, host, query.range, query.processSort, access);
		else if (tab === 'processes') page = await loadProcesses(event, host, query.range, query.processSort, access);
		else if (tab === 'check' || tab === 'ssh') page = await loadCheck(tab, host, query.range, query.processSort, access);
		else if (tab === 'files') page = await loadFiles(event, host, query.range, query.processSort, access);
		else if (tab === 'policy') page = await loadPolicy(event, host, query.range, query.processSort, access);
		else page = await loadOverview(event, host, query.range, query.processSort, access, query.diskPath);
		return {
			...present(event, {
				...page,
				...(await alertsRead),
				...(await sshRead),
				canEditAlerts: isOrgAdmin(event.locals.orgs, host.org_id) && host.revoked_at == null,
				canSeeServices: servicesShown
			}),
			// Stays a promise: present() would turn it into a plain object.
			serviceStates: (await servicesRead)?.states
		};
	} catch (err) {
		const failure = loadFailure(err);
		return present(event, blank(query.tab, query.range, query.processSort, failure.message));
	}
};

/** A project page's catalog action, run for the project the Services tab's action URL names (`catalogActionUrl`). */
function forProject(action: (event: RequestEvent) => unknown): Action {
	return (event) => {
		const id = event.url.searchParams.get(ACTION_PROJECT_PARAM);
		if (!id || !isUuid(id)) error(404, 'Not found');
		return action({ ...event, params: { ...event.params, id } }) as ReturnType<Action>;
	};
}

export const actions: Record<string, Action> = {
	catalogRun: forProject(catalogRun),
	catalogStop: forProject(catalogStop),
	catalogRestart: forProject(catalogRestart),
	catalogLogs: forProject(catalogLogs),
	catalogRemove: forProject(catalogRemove),
	catalogReadiness: forProject(catalogReadiness),
	hostPolicySnippet: forProject(hostPolicySnippet),
	setAccess: setAccessAction('access'),
	removeAccess: removeAccessAction('access'),
	setEdge,
	edgeLogs,
	endHostSession,
	sshAccessOff,
	saveAlerts,
	dockerUsage: checkDockerUsage,
	check: checkHost,
	cleanImages,
	removeCopy,
	saveFile: saveHostFile,
	saveSecretFile: saveSecretHostFile,
	applyFile: applyHostFile,
	applyPolicy: applyHostPolicy,
	snapshot: async (event: RequestEvent) => {
		requireUser(event);
		const id = hostId(event.params);
		try {
			const snapshot = parseSnapshot(await apiFetch(event, `/v1/hosts/${id}/snapshot`, { method: 'POST' }));
			if (!snapshot) return fail(502, present(event, { message: 'The API returned an unexpected response.' }));
			return present(event, { snapshot });
		} catch (err) {
			return actionFailure(event, err);
		}
	}
};
