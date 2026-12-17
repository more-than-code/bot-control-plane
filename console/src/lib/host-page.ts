import { error, fail, isHttpError, isRedirect, redirect, type Action, type RequestEvent } from '@sveltejs/kit';
import type { Host, HostAccess, HostEdge, ProcessSample, Project } from '$lib/api-types';
import type { HostPage, MetricChart, ProcessSort, ServiceLink } from '$lib/host-view';
import { hostQuery, MEM_API_SERIES, METRIC_SPECS, withAvailablePercent } from '$lib/host-view';
import { loadAlertSettings, loadHostDisks, saveAlerts } from '$lib/actions/host-alerts';
import { checkDockerUsage } from '$lib/actions/disk-usage';
import { rangeWindow, type RangeKey } from '$lib/ranges';
import { processServiceHref, serviceLabel } from '$lib/service-label';
import { removeAccessAction, setAccessAction } from '$lib/actions/access-actions';
import { actionFailure, apiFetch, apiList, loadFailure } from '$lib/request-api';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { isOrgAdmin } from '$lib/roles';
import { isCatalogHost } from '$lib/catalog';
import {
	parseHost,
	parseHostAccess,
	parseListPayload,
	parseMetricPayload,
	parseProcessSample,
	parseProject,
	parseService,
	parseSnapshot
} from '$lib/shape';
import { isUuid } from '$lib/validate';
import { setEdge } from '$lib/actions/edge-actions';
import { applyHostFile, loadHostFiles, saveHostFile, saveSecretHostFile } from '$lib/actions/host-files';
import { loadAgentUpgrades } from '$lib/actions/agent-upgrade';
import { applyHostPolicy, loadHostPolicy } from '$lib/actions/host-policy';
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

type AccessData = Pick<HostPage, 'org' | 'canManageAccess' | 'accessLoaded' | 'access' | 'accessProjects' | 'accessMessage' | 'edge' | 'edgeMessage'>;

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
		const series = spec.m === 'mem' ? withAvailablePercent(parsed.series) : parsed.series;
		return { m: spec.m, message: null, step: parsed.step, series };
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
		loadAgentUpgrades(event, host.id),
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

/** At most this many session projects are scanned for the host, one host-list page each. Further pages are not followed. */
const HOST_SCAN_PROJECTS = 20;

/**
 * The first of at most 20 session projects whose first host page lists the host with deploy access (a project
 * that can see its services there). Projects in the host's org are checked first.
 */
async function projectForServices(event: LoadEvent, host: Host): Promise<string | null> {
	const inOrg = event.locals.projects.filter((project) => host.org_id != null && project.org_id === host.org_id);
	const others = event.locals.projects.filter((project) => !inOrg.includes(project));
	for (const project of [...inOrg, ...others].slice(0, HOST_SCAN_PROJECTS)) {
		try {
			const payload = await apiFetch(event, `/v1/projects/${project.id}/hosts?limit=200`);
			const parsed = parseListPayload(payload);
			if (!parsed) continue;
			for (const raw of parsed.raw) {
				const item = parseHost(raw);
				if (item?.id === host.id && isCatalogHost(item)) return project.id;
			}
		} catch (err) {
			if (isRedirect(err) || isHttpError(err)) throw err;
		}
	}
	return null;
}

async function readServiceLinks(event: RequestEvent, hostId: string): Promise<Record<string, ServiceLink>> {
	try {
		const parsed = parseListPayload(await apiFetch(event, `/v1/hosts/${hostId}/services`));
		if (!parsed) return {};
		const members = new Set(event.locals.projects.map((project) => project.id));
		const links: Record<string, ServiceLink> = {};
		for (const item of parsed.raw.slice(0, 500)) {
			const service = parseService(item);
			if (!service) continue;
			// Only a catalog copy has a row on the project's Catalog & services tab.
			const href =
				service.project_id && members.has(service.project_id) && service.source === 'owned' && service.catalog_entry
					? processServiceHref(service.project_id, hostId, service.catalog_entry)
					: null;
			links[service.id] = { label: serviceLabel(service), href };
		}
		return links;
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return {};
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
	const [processes, serviceLinks, access] = await Promise.all([readProcesses(event, host.id, processSort), readServiceLinks(event, host.id), accessLoad]);
	return {
		host,
		tab: 'processes',
		range,
		processSort,
		message: null,
		serviceLinks,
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
 * The host's org (for the breadcrumb) and, for org owners and admins, whether they manage access. On the Policy
 * tab (`reads`), also the Edge and Access sections: the edge, the host's access rows and the org's projects, read
 * together. A failure stays in its section and does not replace the page.
 */
async function loadAccess(event: RequestEvent, host: Host, reads: boolean): Promise<AccessData> {
	const org = event.locals.orgs.find((item) => item.id === host.org_id) ?? null;
	const orgView = org ? { id: org.id, name: org.name, role: org.role } : null;
	if (!org || !isOrgAdmin(event.locals.orgs, host.org_id)) return { org: orgView, ...noAccess };
	if (!reads) return { org: orgView, ...noAccess, canManageAccess: true };
	const edgeRead = loadEdge(event, host.id);
	try {
		const [rows, projects, edge] = await Promise.all([
			apiList(event, `/v1/hosts/${host.id}/access`, parseHostAccess),
			apiList(event, `/v1/orgs/${org.id}/projects`, parseProject),
			edgeRead
		]);
		const notes = [
			rows.omitted > 0 ? `${rows.omitted} access ${rows.omitted === 1 ? 'row' : 'rows'} could not be read.` : null,
			projects.omitted > 0 ? `${projects.omitted} ${projects.omitted === 1 ? 'project' : 'projects'} could not be read.` : null
		].filter((note) => note != null);
		return {
			org: orgView,
			canManageAccess: true,
			accessLoaded: true,
			access: rows.items,
			accessProjects: projects.items,
			accessMessage: notes.length > 0 ? notes.join(' ') : null,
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
		if (event.url.searchParams.get('tab') === 'services') {
			const project = await projectForServices(event, host);
			if (project) redirect(303, `/projects/${project}?tab=catalog&catalog.host=${host.id}`);
		}
		// Policy is for org owners and admins; anyone else gets Overview.
		const tab = query.tab === 'policy' && !isOrgAdmin(event.locals.orgs, host.org_id) ? 'overview' : query.tab;
		// Each section has one home (DD 7am4): Edge and Access on Policy, Alerts on Overview. Their reads run
		// alongside the tab's own reads.
		const access = loadAccess(event, host, tab === 'policy');
		const alertsRead = tab === 'overview' ? loadAlertSettings(event, host.id) : Promise.resolve({ alerts: null, alertsMessage: null });
		let page: HostPage;
		if (tab === 'processes') page = await loadProcesses(event, host, query.range, query.processSort, access);
		else if (tab === 'files') page = await loadFiles(event, host, query.range, query.processSort, access);
		else if (tab === 'policy') page = await loadPolicy(event, host, query.range, query.processSort, access);
		else page = await loadOverview(event, host, query.range, query.processSort, access, query.diskPath);
		return present(event, { ...page, ...(await alertsRead), canEditAlerts: isOrgAdmin(event.locals.orgs, host.org_id) && host.revoked_at == null });
	} catch (err) {
		const failure = loadFailure(err);
		return present(event, blank(query.tab, query.range, query.processSort, failure.message));
	}
};

export const actions: Record<string, Action> = {
	setAccess: setAccessAction('access'),
	removeAccess: removeAccessAction('access'),
	setEdge,
	saveAlerts,
	dockerUsage: checkDockerUsage,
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
