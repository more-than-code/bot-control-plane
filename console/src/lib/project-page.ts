import { error, fail, isHttpError, isRedirect, redirect, type Action, type RequestEvent } from '@sveltejs/kit';
import type { CatalogEntry, Changer, EnvSet, Host, Invite, Member, OrgMember, ProjectFile, ProjectServiceRow, Registry, ServiceRuntime } from '$lib/api-types';
import { catalogForCaller } from '$lib/catalog';
import { COPIES_MAX_PAGES, COPIES_PAGE_LIMIT, groupCopies } from '$lib/catalog-copies';
import {
	HEALTH_CHECK_LIMIT,
	UNREAD_HEALTH_CHECKS,
	CHECKS_NEED_API,
	dockerCheckFromEntry,
	draftsFromForm,
	fieldForHealthMessage,
	healthCheckPayload,
	payloadHasConfirmation,
	probeRequestBody,
	validateHealthChecks
} from '$lib/health-checks';
import {
	entryHostIndex,
	entryRef,
	notRunningPairs,
	ownerEntry,
	type NotRunningPair,
	type ServiceEntryRef
} from '$lib/service-actions';
import { withRuntime } from '$lib/service-runtime';
import type { ProjectScope } from '$lib/project-action';
import { ApiError, actionFailure, apiFetch, emptyList, loadFailure, loadList, type ListLoad } from '$lib/request-api';
import {
	catalogClone,
	catalogCreate,
	catalogDelete,
	catalogLogs,
	catalogParse,
	catalogPermissions,
	catalogPermissionsRead,
	catalogRestart,
	catalogRun,
	catalogStop,
	catalogUpdate
} from '$lib/actions/catalog-actions';
import {
	catalogConfirm,
	catalogDeploy,
	catalogDeploys,
	catalogDeployLog,
	catalogEnvSets,
	catalogFiles,
	catalogImageDigest,
	catalogImageTags,
	catalogRemove,
	catalogRollback,
	deleteEnvSet,
	deleteProjectFile,
	deleteRegistry,
	loadProjectSettings,
	readEnvSets,
	putEnvKey,
	revealEnvKey,
	revealPrivateKey,
	regenerateEnvKey,
	regeneratePrivateKey,
	deleteEnvKey,
	makeEnvKeysSecret,
	mergeEnvSet,
	saveEnvSet,
	saveProjectFile,
	saveRegistry,
	viewProjectFile
} from '$lib/actions/image-actions';
import { backupDatabase, databaseRuns, moveDatabase, removeDatabase, restoreDatabase, saveDatabase, testDatabase } from '$lib/actions/database-actions';
import { parseDatabase, parseItems, type Database } from '$lib/database-shape';
import { parseJobs, type Job } from '$lib/jobs';
import { parseLogLimit, type LogLimitView } from '$lib/log-limit';
import { firstSteps, type FirstStepsState } from '$lib/first-steps';
import { formText } from '$lib/form';
import { catalogRoutes, catalogRoutesConfirm, catalogRoutesSave } from '$lib/actions/edge-actions';
import { catalogPrivateKeys, catalogReadiness, connectGitHub, githubRefused, hostPolicySnippet, imageAccess, networkSnippet } from '$lib/actions/settings-auto';
import { githubNoteCode, type GitHubNoteCode, type GitHubRefused } from '$lib/settings-auto';
import { catalogImageVersionDelete, catalogImageVersions } from '$lib/actions/image-versions';
import { requireUser } from '$lib/request-api';
import { parseCandidate, type Candidate } from '$lib/project-people';
import { parseViewedEntry, parseViewedCopy, parseViewedHost, parseViewedRoute, viewedEntryRef, type ViewedEntry, type ViewedCopy, type ViewedHost, type ViewedRoute } from '$lib/viewed-project';
import { present } from '$lib/redact';
import { isOrgAdmin, orgRoleOf, roleAtLeast, uiRole } from '$lib/roles';
import { removeAccessAction, revokeCredentialAction } from '$lib/actions/access-actions';
import {
	isRecord,
	parseCatalogList,
	parseCreatedInvite,
	parseHealthChecks,
	parseHost,
	parseInvite,
	parseChangers,
	parseMember,
	parseOrgMember,
	parseProbe,
	parseProject,
	parseProjectService,
	parseService,
	parseServicePage
} from '$lib/shape';
import { cleanDisplayName, cleanName, cleanRole, isUuid } from '$lib/validate';
import { backTo, servicesTabTarget } from '$lib/url';
import { t } from '$lib/i18n';


function projectId(params: { id?: string }): string {
	if (!params.id || !isUuid(params.id)) error(404, 'Not found');
	return params.id;
}

function invalid(event: RequestEvent, scope: ProjectScope, message: string) {
	return fail(400, present(event, { scope, message }));
}

function tabOf(value: string | null, canAdmin: boolean): ProjectScope {
	if (value === 'settings') return canAdmin ? 'settings' : 'hosts';
	if (value === 'members') return 'members';
	if (value === 'databases') return 'databases';
	// `services` is the old Services tab, now part of Catalog & services.
	if (value === 'catalog' || value === 'services') return 'catalog';
	// Anything else lands on Hosts, including an old `?tab=tokens` link.
	return 'hosts';
}

/** Deploybot's own jobs, for the Built-in entries. A failed read is null: those entries say so, and the rest of the tab stands. */
async function loadJobs(event: RequestEvent, id: string): Promise<Job[] | null> {
	return apiFetch(event, `/v1/projects/${id}/jobs`).then(parseJobs, () => null);
}

async function loadDatabases(event: RequestEvent, id: string): Promise<{ items: Database[]; omitted: number; message: string | null }> {
	try {
		const list = parseItems(await apiFetch(event, `/v1/projects/${id}/databases`), parseDatabase);
		return list ? { ...list, message: null } : { items: [], omitted: 0, message: 'The API returned an unexpected response.' };
	} catch (err) {
		return { items: [], omitted: 0, message: loadFailure(err).message };
	}
}

type CopiesLoad = {
	/** Running copies by catalog entry name, in host-name order (see `groupCopies`). */
	copies: Record<string, ProjectServiceRow[]>;
	/**
	 * True only when every services page was read and every row parsed. "Not deployed yet." needs it,
	 * so a failed, capped or partly unreadable list never claims an entry has no copy.
	 */
	copiesComplete: boolean;
	copiesOmitted: number;
	copiesMessage: string | null;
	/** More copies than the page reads (`COPIES_MAX_PAGES`). */
	copiesCapped: boolean;
	/** More container copies than `STATUS_READ_LIMIT`: the rest show an unknown state. */
	statusCapped: boolean;
	/** Programs that never ran on a host that can run them. */
	notRunning: NotRunningPair[];
	/** False when the services index needed for `notRunning` could not be read whole. */
	notRunningKnown: boolean;
	/**
	 * Service id to container state, read with catalog status after the page renders (streamed).
	 * Copies waiting for it show "checking…". Never rejects.
	 */
	serviceStates: Promise<Record<string, ServiceRuntime>>;
};

const noCopies: CopiesLoad = {
	copies: {},
	copiesComplete: true,
	copiesOmitted: 0,
	copiesMessage: null,
	copiesCapped: false,
	statusCapped: false,
	notRunning: [],
	notRunningKnown: true,
	serviceStates: Promise.resolve({})
};

type CopyRowsRead<Row = ProjectServiceRow> = {
	/** Every parsed row of this project, before grouping. */
	rows: Row[];
	omitted: number;
	/** Every page was read and every row parsed. */
	complete: boolean;
	/** More pages than `COPIES_MAX_PAGES`. */
	capped: boolean;
	message: string | null;
};

/**
 * This project's Deploybot services with their health checks (api-v1 v1.18), following `next_cursor` for
 * at most `COPIES_MAX_PAGES` pages of `COPIES_PAGE_LIMIT`.
 */
/** Who can change the project, for Settings, Protection. Null on a failure, which that card says. */
async function readChangers(event: RequestEvent, projectId: string): Promise<Changer[] | null> {
	try {
		return parseChangers(await apiFetch(event, `/v1/projects/${projectId}/members?limit=200`));
	} catch (err) {
		if (isRedirect(err)) throw err;
		return null;
	}
}

/** Null on a failure: the card then says so. */
async function readLogLimit(event: RequestEvent, projectId: string): Promise<LogLimitView | null> {
	try {
		return parseLogLimit(await apiFetch(event, `/v1/projects/${projectId}/log-limit`));
	} catch (err) {
		if (isRedirect(err)) throw err;
		return null;
	}
}

/** Null on a failure: the Hosts tab then looks as it does for a project in use. */
async function readFirstSteps(event: RequestEvent, projectId: string): Promise<FirstStepsState | null> {
	try {
		return firstSteps(parseCatalogList(await apiFetch(event, `/v1/projects/${projectId}/catalog`)));
	} catch (err) {
		if (isRedirect(err)) throw err;
		return null;
	}
}

function readCopyRows(event: RequestEvent, projectId: string): Promise<CopyRowsRead> {
	return readServicePages(event, projectId, (item) => {
		const row = parseProjectService(item);
		if (!row) return null;
		// api-v1 v1.18: checks come with the list row; an older API omits the key.
		if (!isRecord(item) || !Object.hasOwn(item, 'health_checks')) return { ...row, checks: [], checksMessage: CHECKS_NEED_API };
		const checks = parseHealthChecks(item.health_checks);
		return { ...row, checks: checks ?? [], checksMessage: checks ? null : UNREAD_HEALTH_CHECKS };
	});
}

async function readServicePages<Row extends { id: string; project_id: string | null }>(
	event: RequestEvent,
	projectId: string,
	parse: (item: unknown) => Row | null
): Promise<CopyRowsRead<Row>> {
	const rows: Row[] = [];
	// Cursor pages can repeat a row (offset paging while services change): keep the first.
	const seen = new Set<string>();
	let omitted = 0;
	let cursor: string | null = null;
	try {
		for (let pageNo = 0; pageNo < COPIES_MAX_PAGES; pageNo += 1) {
			const params = new URLSearchParams({ view: 'deploybot', include: 'health_checks', limit: String(COPIES_PAGE_LIMIT) });
			if (cursor != null) params.set('cursor', cursor);
			const page = parseServicePage(await apiFetch(event, `/v1/projects/${projectId}/services?${params.toString()}`));
			if (!page) return { rows, omitted, complete: false, capped: false, message: 'The API returned an unexpected response.' };
			for (const item of page.raw) {
				// Another project's service on this project's hosts is never a copy here, so it cannot
				// count as left out (and so cannot hide the "not running yet" rows), even when malformed.
				if (isRecord(item) && typeof item.project_id === 'string' && item.project_id !== projectId) continue;
				const row = parse(item);
				if (!row) {
					omitted += 1;
					continue;
				}
				if (row.project_id !== projectId || seen.has(row.id)) continue;
				seen.add(row.id);
				rows.push(row);
			}
			cursor = page.nextCursor;
			if (cursor == null) return { rows, omitted, complete: omitted === 0, capped: false, message: null };
		}
		return { rows, omitted, complete: false, capped: true, message: null };
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return { rows: [], omitted: 0, complete: false, capped: false, message: loadFailure(err).message };
	}
}

/**
 * The running copies of the listed entries, grouped by entry, plus the programs that never ran on a host
 * and the streamed container states. Needs the host list and the catalog, so it waits for both.
 */
async function loadCopies(
	event: RequestEvent,
	projectId: string,
	hosts: Host[],
	catalog: CatalogEntry[],
	read: CopyRowsRead,
	canAdmin: boolean
): Promise<CopiesLoad> {
	const failed = read.message != null && !read.capped;
	if (failed) return { ...noCopies, copiesComplete: false, notRunningKnown: false, copiesMessage: read.message };
	const entries = catalog.map(entryRef).filter((entry) => entry.my_actions.length > 0);
	const listed = groupCopies(read.rows, projectId, catalog);
	// Entry order, then host order: the status read cap keeps the first ones.
	const flat = catalog.flatMap((entry) => listed[entry.name] ?? []);
	const checked = canAdmin ? withDockerChecks(flat, catalog) : flat;
	const withState = withRuntime(event, checked, (row) => ownerEntry(row, projectId, entries));
	const byId = new Map(withState.rows.map((row) => [row.id, row]));
	const copies: Record<string, ProjectServiceRow[]> = {};
	for (const [name, rows] of Object.entries(listed)) copies[name] = rows.map((row) => byId.get(row.id) ?? row);
	return {
		copies,
		copiesComplete: read.complete,
		copiesOmitted: read.omitted,
		copiesMessage: read.message,
		copiesCapped: read.capped,
		statusCapped: withState.capped,
		notRunning: read.complete ? notRunningPairs(entries, hosts, entryHostIndex(read.rows)) : [],
		notRunningKnown: read.complete || !entries.some((entry) => entry.kind === 'program' && entry.my_actions.includes('run')),
		serviceStates: withState.states
	};
}

/**
 * Admin only (the dialog's edit gate), for copies that report Docker health. The catalog is the tab's
 * one read (first page only, on purpose: an entry beyond it is not listed). A failed read lists no copies.
 */
function withDockerChecks(copies: ProjectServiceRow[], catalog: CatalogEntry[]): ProjectServiceRow[] {
	if (!copies.some((row) => row.health?.source === 'docker')) return copies;
	const entries = new Map(catalog.map((entry) => [entry.name, entry]));
	return copies.map((row) =>
		row.health?.source === 'docker' ? { ...row, dockerCheck: dockerCheckFromEntry(entries.get(row.catalog_entry ?? '')) } : row
	);
}

/** What a person sees of a project that is only open to their organization (`$lib/viewed-project`). */
type Viewed = {
	hosts: ListLoad<ViewedHost>;
	entries: ListLoad<ViewedEntry>;
	routes: ListLoad<ViewedRoute>;
	/** Running copies by entry name, as on the full tab. */
	copies: Record<string, ViewedCopy[]>;
	copiesMessage: string | null;
	copiesOmitted: number;
	copiesCapped: boolean;
	statusCapped: boolean;
};

/** The hosts and the catalog of such a project. The states stream after the page, as on the full tab. */
async function loadViewed(event: RequestEvent, id: string, tab: ProjectScope): Promise<{ viewed: Viewed; serviceStates: CopiesLoad['serviceStates'] }> {
	const catalog = tab === 'catalog';
	const [hosts, entries, routes, read] = await Promise.all([
		tab === 'members' ? emptyList<ViewedHost>() : loadList(event, `/v1/projects/${id}/hosts`, parseViewedHost),
		catalog ? loadList(event, `/v1/projects/${id}/catalog`, parseViewedEntry) : emptyList<ViewedEntry>(),
		catalog ? loadList(event, `/v1/projects/${id}/routes`, parseViewedRoute) : emptyList<ViewedRoute>(),
		catalog
			? readServicePages(event, id, parseViewedCopy)
			: ({ rows: [], omitted: 0, complete: true, capped: false, message: null } satisfies CopyRowsRead<ViewedCopy>)
	]);
	const entryOf = new Map(entries.items.map((entry) => [entry.name, viewedEntryRef(entry)]));
	const listed = groupCopies(read.rows, id, entries.items);
	const withState = withRuntime(event, Object.values(listed).flat(), (row) => entryOf.get(row.catalog_entry ?? '') ?? null);
	return {
		viewed: {
			hosts,
			entries,
			routes,
			copies: groupCopies(withState.rows, id, entries.items),
			copiesMessage: read.message,
			copiesOmitted: read.omitted,
			copiesCapped: read.capped,
			statusCapped: withState.capped
		},
		serviceStates: withState.states
	};
}

const empty = {
	viewed: null as Viewed | null,
	project: null,
	message: null as string | null,
	tab: 'hosts' as ProjectScope,
	canAdmin: false,
	canOwner: false,
	canProtect: false,
	changers: null as Changer[] | null,
	logLimit: null as LogLimitView | null,
	steps: null as FirstStepsState | null,
	hosts: [],
	hostsOmitted: 0,
	hostsTruncated: false,
	hostsMessage: null as string | null,
	members: [],
	membersOmitted: 0,
	membersTruncated: false,
	membersMessage: null as string | null,
	canOrgAdmin: false,
	orgMembers: [] as OrgMember[],
	orgMembersMessage: null as string | null,
	candidates: [] as Candidate[],
	candidatesMessage: null as string | null,
	invites: [] as Invite[],
	invitesOmitted: 0,
	invitesTruncated: false,
	invitesMessage: null as string | null,
	catalog: [] as CatalogEntry[],
	catalogOmitted: 0,
	catalogTruncated: false,
	catalogMessage: null as string | null,
	envSets: [] as EnvSet[],
	envSetsMessage: null as string | null,
	files: [] as ProjectFile[],
	filesMessage: null as string | null,
	registries: [] as Registry[],
	registriesMessage: null as string | null,
	githubConnect: false,
	githubNote: null as GitHubNoteCode | null,
	...noCopies
};

/**
 * The project page (`/projects/[id]`), run in the browser (spec-console-embedded §12 A7):
 * `routes/projects/[id]/+page.ts` runs this load in the browser, and `$lib/client-actions` runs these actions there.
 * `connectGitHub` keeps its return target ($lib/github-return) for the GitHub callback page (§12 A2, PR 6c).
 */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	// Old Services tab links (bookmarks, other pages) land on Catalog & services with their params mapped.
	const legacy = servicesTabTarget(event.url);
	if (legacy && event.request.method === 'GET') redirect(303, legacy);
	// The Hosts tab's created-token card polls this key while it waits for the new host.
	const id = projectId(event.params);
	let project;
	try {
		project = parseProject(await apiFetch(event, `/v1/projects/${id}`));
	} catch (err) {
		return present(event, { ...empty, userId: event.locals.user?.id ?? null, message: loadFailure(err).message });
	}
	const userId = event.locals.user?.id ?? null;
	if (!project) return present(event, { ...empty, userId, message: 'The API returned an unexpected response.' });

	const localsRole = event.locals.projects.find((item) => item.id === project.id)?.role ?? null;
	const role = uiRole(localsRole, project.role);
	const canAdmin = roleAtLeast(role, 'admin');
	const canOwner = roleAtLeast(role, 'owner');
	const demo = event.locals.demo === true;
	if (project.via === 'visibility') {
		const asked = tabOf(event.url.searchParams.get('tab'), false);
		const tab = asked === 'databases' ? 'hosts' : asked;
		const [{ viewed, serviceStates }, people, orgPeople] = await Promise.all([
			loadViewed(event, id, tab),
			tab === 'members' ? loadList(event, `/v1/projects/${id}/members`, parseMember) : emptyList<Member>(),
			tab === 'members' && project.org_id ? loadList(event, `/v1/orgs/${project.org_id}/members`, parseOrgMember) : emptyList<OrgMember>()
		]);
		return {
			...present(event, {
				...empty,
				project,
				userId,
				tab,
				viewed,
				members: people.items,
				membersOmitted: people.omitted,
				membersTruncated: people.truncated,
				membersMessage: people.message,
				orgMembers: orgPeople.items,
				orgMembersMessage: orgPeople.message
			}),
			serviceStates
		};
	}
	const asked = event.url.searchParams.get('tab');
	// A visitor of the public demo is a viewer with a Settings page to look at, and starts at the app.
	const tab = demo ? (asked === 'settings' || asked === 'hosts' ? asked : 'catalog') : tabOf(asked, canAdmin);
	// Hosts belong to the org: only its owners and admins add hosts or revoke credentials.
	const orgId = project.org_id;
	const canOrgAdmin = isOrgAdmin(event.locals.orgs, orgId);
	const orgRole = orgRoleOf(event.locals.orgs, orgId);
	// In the person's own account there is nobody else to list or to pick (api-v1 v1.126).
	const shared = orgRole !== null && !event.locals.orgs.some((org) => org.id === orgId && org.personal);
	const canProtect = canOwner || orgRole === 'owner';

	// Each tab loads only what it shows, and independent calls run together.
	// The copies on the Catalog & services tab wait for the host list and the catalog, because grouping and
	// the row actions need both.
	// Settings reads the hosts for its Networks card (spec-agent-usability-1 H2).
	const hostsLoad =
		// Members says what a person added to a project with a server can see there.
		tab === 'hosts' || tab === 'catalog' || (tab === 'members' && canAdmin) || ((tab === 'settings' || tab === 'databases') && canAdmin)
			? loadList(event, `/v1/projects/${id}/hosts`, parseHost)
			: Promise.resolve(emptyList<Host>());
	// Settings reads the catalog too: each card's "Used by" note and the refused-login badge (api-v1 v1.29).
	const catalogRead = tab === 'catalog' || (tab === 'settings' && canAdmin) ? loadCatalog(event, id, canOwner) : Promise.resolve(null);
	const copiesLoad =
		tab === 'catalog'
			? Promise.all([hostsLoad, catalogRead, readCopyRows(event, id)]).then(([list, listed, read]) =>
					listed && listed.catalogMessage == null
						? loadCopies(event, id, list.items, listed.catalog, read, canAdmin)
						: noCopies
				)
			: Promise.resolve(noCopies);
	const [hostList, memberList, inviteList, copiesData, catalogLoad, settings, databaseList, secretSets, changers, steps, orgPeople, candidateList, jobs, logLimit] = await Promise.all([
		hostsLoad,
		tab === 'members' || (tab === 'catalog' && !demo) ? loadList(event, `/v1/projects/${id}/members`, parseMember) : emptyList<Member>(),
		tab === 'members' && canAdmin ? loadList(event, `/v1/projects/${id}/invites`, parseInvite) : emptyList<Invite>(),
		copiesLoad,
		catalogRead,
		tab === 'settings' && canAdmin ? loadProjectSettings(event, id) : null,
		tab === 'databases' ? loadDatabases(event, id) : null,
		// The form's choice of which secret holds the connection URL.
		(tab === 'databases' && canAdmin) || (tab === 'settings' && demo) ? readEnvSets(event, id) : null,
		// Settings, Protection: a failure stays in its card.
		tab === 'settings' && canProtect && !demo ? readChangers(event, id) : null,
		// First steps, on the Hosts tab. Only a project admin sees every entry, so nobody else is told that none was deployed.
		tab === 'hosts' && canAdmin ? readFirstSteps(event, id) : null,
		tab === 'members' && shared ? loadList(event, `/v1/orgs/${orgId}/members`, parseOrgMember) : emptyList<OrgMember>(),
		tab === 'members' && shared && canAdmin ? loadList(event, `/v1/projects/${id}/member-candidates`, parseCandidate) : emptyList<Candidate>(),
		tab === 'catalog' && !demo ? loadJobs(event, id) : null,
		tab === 'settings' && canAdmin && !demo ? readLogLimit(event, id) : null
	]);

	const hosts = hostList.items;
	const hostsOmitted = hostList.omitted;
	const hostsTruncated = hostList.truncated;
	const hostsMessage = hostList.message;
	const members = memberList.items;
	const membersOmitted = memberList.omitted;
	const membersTruncated = memberList.truncated;
	const membersMessage = memberList.message;
	const invites = inviteList.items;
	const invitesOmitted = inviteList.omitted;
	const invitesTruncated = inviteList.truncated;
	const invitesMessage = inviteList.message;
	const catalog = catalogLoad?.catalog ?? [];
	const catalogOmitted = catalogLoad?.catalogOmitted ?? 0;
	const catalogTruncated = catalogLoad?.catalogTruncated ?? false;
	const catalogMessage = catalogLoad?.catalogMessage ?? null;
	const envSets = settings?.envSets ?? secretSets?.items ?? [];
	const envSetsMessage = settings?.envSetsMessage ?? secretSets?.message ?? null;
	const files = settings?.files ?? [];
	const filesMessage = settings?.filesMessage ?? null;
	const registries = settings?.registries ?? [];
	const registriesMessage = settings?.registriesMessage ?? null;
	// The refused-login badge streams: its registry lookups never hold up the tab.
	const refused: Promise<GitHubRefused> =
		tab === 'settings' && canAdmin ? githubRefused(event, id, registries, catalog).catch(() => false) : Promise.resolve(false);

	// The streamed states stay a promise: present() would turn it into a plain object.
	const { serviceStates, ...copyData } = copiesData;
	return {
		...present(event, {
			viewed: null,
			project,
			userId,
			message: null,
			tab,
			canAdmin,
			canOwner,
			canProtect,
			changers,
			logLimit,
			steps,
			canOrgAdmin,
			hosts,
			hostsOmitted,
			hostsTruncated,
			hostsMessage,
			members,
			membersOmitted,
			membersTruncated,
			membersMessage,
			orgMembers: orgPeople.items,
			orgMembersMessage: orgPeople.message,
			candidates: candidateList.items,
			candidatesMessage: candidateList.message,
			invites,
			invitesOmitted,
			invitesTruncated,
			invitesMessage,
			catalog,
			catalogOmitted,
			catalogTruncated,
			catalogMessage,
			jobs,
			databases: databaseList?.items ?? [],
			databasesOmitted: databaseList?.omitted ?? 0,
			databasesMessage: databaseList?.message ?? null,
			envSets,
			envSetsMessage,
			files,
			filesMessage,
			registries,
			registriesMessage,
			githubConnect: settings?.githubConnect ?? false,
			githubNote: githubNoteCode(event.url.searchParams.get('github')),
			...copyData
		}),
		serviceStates,
		githubRefused: refused
	};
};

/**
 * The catalog list. One entry's permissions are not read here: the Permissions drawer reads them on demand through
 * the `catalogPermissionsRead` action, so opening or closing it does not re-run this load.
 */
async function loadCatalog(event: RequestEvent, id: string, canOwner: boolean) {
	const listed = await apiFetch(event, `/v1/projects/${id}/catalog`).then(
		(payload) => ({ parsed: parseCatalogList(payload), message: null }),
		(err) => ({ parsed: null, message: loadFailure(err).message })
	);
	const failed = listed.message ?? (listed.parsed ? null : 'The API returned an unexpected response.');
	if (failed || !listed.parsed) {
		return { catalog: [], catalogOmitted: 0, catalogTruncated: false, catalogMessage: failed };
	}
	return {
		catalog: catalogForCaller(listed.parsed.items, canOwner),
		catalogOmitted: listed.parsed.omitted,
		catalogTruncated: listed.parsed.truncated,
		catalogMessage: null
	};
}

const INVITE_EXPIRY_SEC: Record<string, number> = {
	'86400': 86400,
	'604800': 604800,
	'2592000': 2592000
};

const INVITE_USES: Record<string, number> = {
	'1': 1,
	'5': 5,
	'25': 25
};

function inviteInvalid(event: RequestEvent, message: string) {
	return fail(400, present(event, { scope: 'members' as const, inviteMessage: message }));
}

function inviteFailure(event: RequestEvent, err: unknown) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	if (!(err instanceof ApiError)) console.error('bot api request failed');
	const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
	const message = err instanceof ApiError ? err.msg : 'The API is unavailable.';
	return fail(status, present(event, { scope: 'members' as const, inviteMessage: message }));
}

function keptName(event: RequestEvent, serviceId: string, typed: string, status: number, message: string) {
	return fail(status, present(event, { scope: 'catalog', message, renameServiceId: serviceId, displayName: typed }));
}

function healthFieldFailure(
	event: RequestEvent,
	serviceId: string,
	status: number,
	field: string,
	index: number | null,
	message: string
) {
	// Field text stays in the dialog. `message` would also become the section banner.
	return fail(status, present(event, {
		scope: 'catalog' as const,
		healthServiceId: serviceId,
		healthField: field,
		healthIndex: index,
		healthMessage: message
	}));
}

/** Editor probe failures stay on the row. `field` null is the row notice; a field is the control error. */
function editorProbeFailure(
	event: RequestEvent,
	serviceId: string,
	status: number,
	index: number | null,
	message: string,
	field: string | null
) {
	return fail(status, present(event, {
		scope: 'catalog' as const,
		editorProbe: true,
		probeServiceId: serviceId,
		probeIndex: index,
		probeMessage: field == null ? message : null,
		healthServiceId: serviceId,
		healthField: field,
		healthIndex: field == null ? null : index,
		healthMessage: field == null ? null : message
	}));
}

function probeRowIndex(raw: string): number | null {
	if (!/^(0|[1-9]\d{0,5})$/.test(raw)) return null;
	const value = Number(raw);
	if (!Number.isSafeInteger(value) || value < 0 || value > HEALTH_CHECK_LIMIT) return null;
	return value;
}

/** Lets the shape check accept this port before the service is read. An unusable port matches nothing. */
function shapePorts(port: string): number[] {
	if (!/^(0|[1-9]\d{0,5})$/.test(port)) return [];
	const value = Number(port);
	if (!Number.isSafeInteger(value) || value < 1 || value > 65535) return [];
	return [value];
}

async function replaceHealthChecks(event: RequestEvent, serviceId: string, form: FormData) {
	if (!isUuid(serviceId)) return invalid(event, 'catalog', t('copy_bad_service'));
	const read = draftsFromForm(form);
	if (!read.ok) return healthFieldFailure(event, serviceId, 400, read.field, read.index, read.message);
	try {
		const detail = parseService(await apiFetch(event, `/v1/services/${serviceId}`));
		if (!detail) {
			return healthFieldFailure(event, serviceId, 502, 'form', null, 'The API returned an unexpected response.');
		}
		const issue = validateHealthChecks(read.drafts, detail.ports)[0];
		if (issue) return healthFieldFailure(event, serviceId, 400, issue.field, issue.index, issue.message);
		const saved = await apiFetch(event, `/v1/services/${serviceId}/health-checks`, {
			method: 'PUT',
			body: JSON.stringify({ checks: healthCheckPayload(read.drafts) })
		});
		if (payloadHasConfirmation(saved)) {
			return healthFieldFailure(event, serviceId, 409, 'form', null, t('check_needs_confirmation'));
		}
		const dest = new URL(backTo(event.url), event.url.origin);
		const qs = dest.searchParams.toString();
		redirect(303, qs ? `${dest.pathname}?${qs}` : dest.pathname);
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		if (err instanceof ApiError && err.code === 'bad_request') {
			return healthFieldFailure(event, serviceId, err.status, fieldForHealthMessage(err.msg), null, err.msg);
		}
		if (err instanceof ApiError) {
			return healthFieldFailure(event, serviceId, err.status, 'form', null, err.msg);
		}
		return actionFailure(event, err, 'catalog');
	}
}

async function renameService(event: RequestEvent, serviceId: string, form: FormData) {
	if (!isUuid(serviceId)) return invalid(event, 'catalog', t('copy_bad_service'));
	const typed = formText(form, 'display_name');
	const clearing = formText(form, 'clear') === '1';
	let body: { display_name: string | null };
	if (clearing) {
		body = { display_name: null };
	} else {
		const name = cleanDisplayName(typed);
		if (!name) return keptName(event, serviceId, typed, 400, t('copy_bad_name'));
		body = { display_name: name };
	}
	try {
		await apiFetch(event, `/v1/services/${serviceId}`, { method: 'PATCH', body: JSON.stringify(body) });
		const dest = new URL(backTo(event.url), event.url.origin);
		const qs = dest.searchParams.toString();
		redirect(303, qs ? `${dest.pathname}?${qs}` : dest.pathname);
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		if (err instanceof ApiError && (err.code === 'conflict' || err.code === 'bad_request' || err.code === 'forbidden')) {
			return keptName(event, serviceId, typed, err.status, err.msg);
		}
		return actionFailure(event, err, 'catalog');
	}
}

export const actions: Record<string, Action> = {
	saveDatabase,
	removeDatabase,
	backupDatabase,
	testDatabase,
	restoreDatabase,
	moveDatabase,
	databaseRuns,
	catalogCreate,
	catalogUpdate,
	catalogDelete,
	catalogClone,
	catalogParse,
	catalogRun,
	catalogStop,
	catalogRestart,
	catalogLogs,
	catalogPermissions,
	catalogPermissionsRead,
	catalogDeploy,
	catalogRollback,
	catalogRemove,
	catalogConfirm,
	catalogDeploys,
	catalogDeployLog,
	catalogEnvSets,
	catalogFiles,
	catalogImageTags,
	catalogImageDigest,
	catalogImageVersions,
	catalogImageVersionDelete,
	saveEnvSet,
	mergeEnvSet,
	putEnvKey,
	revealEnvKey,
	revealPrivateKey,
	regenerateEnvKey,
	regeneratePrivateKey,
	deleteEnvKey,
	makeEnvKeysSecret,
	deleteEnvSet,
	saveProjectFile,
	viewProjectFile,
	deleteProjectFile,
	saveRegistry,
	deleteRegistry,
	connectGitHub,
	imageAccess,
	catalogReadiness,
	hostPolicySnippet,
	networkSnippet,
	catalogPrivateKeys,
	catalogRoutes,
	catalogRoutesSave,
	catalogRoutesConfirm,
	askRevoke: async (event: RequestEvent) => {
		requireUser(event);
		projectId(event.params);
		const hostId = formText(await event.request.formData(), 'host_id');
		if (!isUuid(hostId)) return invalid(event, 'hosts', t('access_bad_host'));
		return present(event, { scope: 'hosts', confirmHostId: hostId });
	},

	revokeCredential: revokeCredentialAction('hosts'),

	leaveAccess: removeAccessAction('hosts', { pinToPage: true }),

	createInvite: async (event: RequestEvent) => {
		requireUser(event);
		const id = projectId(event.params);
		const form = await event.request.formData();
		const role = cleanRole(formText(form, 'role'));
		const expires = INVITE_EXPIRY_SEC[formText(form, 'expires_in_sec')];
		const maxUses = INVITE_USES[formText(form, 'max_uses')];
		if (!role) return inviteInvalid(event, t('member_pick_role'));
		if (!expires) return inviteInvalid(event, t('invite_bad_expiry'));
		if (!maxUses) return inviteInvalid(event, t('invite_bad_uses'));
		try {
			const created = parseCreatedInvite(
				await apiFetch(event, `/v1/projects/${id}/invites`, {
					method: 'POST',
					body: JSON.stringify({ role, expires_in_sec: expires, max_uses: maxUses })
				}),
				event.url.origin
			);
			if (!created) {
				return fail(502, present(event, { scope: 'members' as const, inviteMessage: 'The API returned an unexpected response.' }));
			}
			// Stay on this response so the url is shown once. A reload is a GET and drops it.
			return present(event, { scope: 'members' as const, inviteUrl: created.url, inviteRole: created.role });
		} catch (err) {
			return inviteFailure(event, err);
		}
	},

	revokeInvite: async (event: RequestEvent) => {
		requireUser(event);
		const id = projectId(event.params);
		const inviteId = formText(await event.request.formData(), 'invite_id');
		if (!isUuid(inviteId)) return invalid(event, 'members', t('invite_invalid'));
		try {
			await apiFetch(event, `/v1/projects/${id}/invites/${inviteId}`, { method: 'DELETE' });
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'members');
		}
	},

	transfer: async (event: RequestEvent) => {
		requireUser(event);
		const id = projectId(event.params);
		const userId = formText(await event.request.formData(), 'user_id');
		if (!isUuid(userId)) return invalid(event, 'members', t('member_pick_error'));
		try {
			await apiFetch(event, `/v1/projects/${id}/transfer-ownership`, {
				method: 'POST',
				body: JSON.stringify({ user_id: userId })
			});
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'members');
		}
	},

	rename: async (event: RequestEvent) => {
		requireUser(event);
		const id = projectId(event.params);
		const form = await event.request.formData();
		const serviceId = formText(form, 'service_id');
		if (serviceId !== '') return renameService(event, serviceId, form);
		const name = cleanName(formText(form, 'name'));
		if (!name) return invalid(event, 'settings', t('psettings_bad_name'));
		try {
			await apiFetch(event, `/v1/projects/${id}`, { method: 'PATCH', body: JSON.stringify({ name }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'settings');
		}
	},

	probe: async (event: RequestEvent) => {
		requireUser(event);
		projectId(event.params);
		const form = await event.request.formData();
		const serviceId = formText(form, 'service_id');
		const checkId = formText(form, 'check_id');
		if (!isUuid(serviceId)) {
			return fail(400, present(event, { scope: 'catalog', message: t('check_invalid') }));
		}
		// Saved rows still post only check_id. The editor posts protocol, port, and path.
		if (checkId !== '') {
			if (!isUuid(checkId)) {
				return fail(400, present(event, { scope: 'catalog', message: t('check_invalid') }));
			}
			try {
				const probe = parseProbe(
					await apiFetch(event, `/v1/services/${serviceId}/probe`, {
						method: 'POST',
						body: JSON.stringify({ check_id: checkId })
					})
				);
				if (!probe) return fail(502, present(event, { scope: 'catalog', message: 'The API returned an unexpected response.' }));
				return present(event, { scope: 'catalog' as const, probe, probeServiceId: serviceId });
			} catch (err) {
				return actionFailure(event, err, 'catalog');
			}
		}
		if (formText(form, 'protocol') === '') {
			return fail(400, present(event, { scope: 'catalog', message: t('check_invalid') }));
		}
		const protocol = formText(form, 'protocol');
		const port = formText(form, 'port');
		const path = formText(form, 'path');
		const index = probeRowIndex(formText(form, 'probe_index'));
		// Path and port shape need no fetch. Membership uses the service read below, not this list.
		const shape = probeRequestBody({ protocol, port, path, ports: shapePorts(port) });
		if (!shape.ok) return editorProbeFailure(event, serviceId, 400, index, shape.message, shape.field);
		try {
			const detail = parseService(await apiFetch(event, `/v1/services/${serviceId}`));
			if (!detail) {
				return editorProbeFailure(event, serviceId, 502, index, 'The API returned an unexpected response.', null);
			}
			const built = probeRequestBody({ protocol, port, path, ports: detail.ports });
			if (!built.ok) return editorProbeFailure(event, serviceId, 400, index, built.message, built.field);
			const probe = parseProbe(
				await apiFetch(event, `/v1/services/${serviceId}/probe`, {
					method: 'POST',
					body: JSON.stringify(built.body)
				})
			);
			if (!probe) return editorProbeFailure(event, serviceId, 502, index, 'The API returned an unexpected response.', null);
			return present(event, {
				scope: 'catalog' as const,
				probe,
				probeServiceId: serviceId,
				editorProbe: true,
				probeIndex: index
			});
		} catch (err) {
			if (isRedirect(err) || isHttpError(err)) throw err;
			if (!(err instanceof ApiError)) console.error('bot api request failed');
			const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
			const message = err instanceof ApiError ? err.msg : 'The API is unavailable.';
			return editorProbeFailure(event, serviceId, status, index, message, null);
		}
	},

	saveHealthChecks: async (event: RequestEvent) => {
		requireUser(event);
		projectId(event.params);
		const form = await event.request.formData();
		return replaceHealthChecks(event, formText(form, 'service_id'), form);
	},

	deleteProject: async (event: RequestEvent) => {
		requireUser(event);
		const id = projectId(event.params);
		const typed = formText(await event.request.formData(), 'confirm');
		try {
			const current = parseProject(await apiFetch(event, `/v1/projects/${id}`));
			if (!current || typed !== current.name) {
				return invalid(event, 'settings', t('psettings_type_exactly'));
			}
			await apiFetch(event, `/v1/projects/${id}`, { method: 'DELETE' });
			redirect(303, '/projects');
		} catch (err) {
			return actionFailure(event, err, 'settings');
		}
	}
};
