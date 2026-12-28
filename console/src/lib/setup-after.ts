import type { RequestEvent } from '@sveltejs/kit';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import type { CatalogEntry } from './api-types';
import { policyAdds } from './approval-effects';
import { formatAgo } from './format';
import { parseHostPolicy } from './host-policy';
import { t } from './i18n';
import { apiFetch, apiList } from './request-api';
import { visibleName } from './request-shape';
import { actingSteps, hostsOfSteps, ROWS_SHOWN, stepHost, stepProject, waitsForHost, type SetupHost, type SetupProject, type SetupRequest, type SetupStep } from './setup-request';
import { parseCatalogEntry, parseMember } from './shape';

/**
 * "After that, project “X” can" on the setup page (docs/spec-approval-effects.md): what the approval makes possible,
 * from Deploybot's records at this moment, read with the person's own session. The agent writes none of it. A fact that
 * could not be read is null here and says so on the page; it never stops Approve.
 */

type Entry = { name: string; image: string | null };
type ProjectFacts = {
	/** Null: could not be read. */
	members: number | null;
	entries: Entry[] | null;
};
/** What a host allows. `images` is null when only the host's root knows them. */
type PolicyFacts = { managed: boolean; images: string[] | null; projects: string[] };
export type SetupAfter = {
	/** The one host's; null when it could not be read. */
	policy: PolicyFacts | null;
	/** By host id, in a request for several hosts. */
	hosts?: Record<string, PolicyFacts | null>;
	/** By project id; a project that does not exist yet has none. */
	projects: Record<string, ProjectFacts>;
};

/** A slow read must not hold the page back. */
const READ_WAIT_MS = 6_000;

/** The answer, or null when it failed or took too long. A redirect to sign-in still goes through. */
async function read<T>(call: () => Promise<T | null>): Promise<T | null> {
	let timer: ReturnType<typeof setTimeout> | undefined;
	const late = new Promise<null>((resolve) => {
		timer = setTimeout(() => resolve(null), READ_WAIT_MS);
	});
	try {
		return await Promise.race([call(), late]);
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return null;
	} finally {
		clearTimeout(timer);
	}
}

/** A list read in full, or null: a part of a list must not pass for all of it. */
async function wholeList<T>(event: RequestEvent, path: string, parse: (value: unknown) => T | null): Promise<T[] | null> {
	const list = await apiList(event, path, parse);
	return list.omitted > 0 || list.truncated ? null : list.items;
}

function entryOf(entry: CatalogEntry): Entry {
	return { name: visibleName(entry.name), image: entry.kind === 'image' ? entry.spec.image : null };
}

function readPolicy(event: RequestEvent, request: SetupRequest, hostId: string): Promise<PolicyFacts | null> {
	return read(async () => {
		const found = parseHostPolicy(await apiFetch(event, `/v1/orgs/${request.org_id}/hosts/${hostId}/policy`));
		return found && { managed: found.managed, images: found.managed ? found.images : null, projects: found.projects };
	});
}

export async function loadSetupAfter(event: RequestEvent, request: SetupRequest): Promise<SetupAfter> {
	const policy = request.host ? readPolicy(event, request, request.host.id) : Promise.resolve(null);
	const hosts = Promise.all(
		request.hosts.filter((host) => host.status !== 'removed').map(async (host): Promise<[string, PolicyFacts | null]> => [host.id, await readPolicy(event, request, host.id)])
	);
	const ids = request.projects.flatMap((project) => (project.project_id ? [project.project_id] : []));
	const projects = Promise.all(
		ids.map(async (id): Promise<[string, ProjectFacts]> => {
			const [members, entries] = await Promise.all([
				read(() => wholeList(event, `/v1/projects/${id}/members`, parseMember)),
				read(() => wholeList(event, `/v1/projects/${id}/catalog`, parseCatalogEntry))
			]);
			return [id, { members: members?.length ?? null, entries: entries?.map(entryOf) ?? null }];
		})
	);
	const [allowed, each, facts] = await Promise.all([policy, hosts, projects]);
	return { policy: allowed, ...(each.length > 0 ? { hosts: Object.fromEntries(each) } : {}), projects: Object.fromEntries(facts) };
}

/** One line: a bold label, a sentence, and names in code style (images) with what follows them. */
export type AfterRow = {
	key: string;
	label: string;
	text?: string;
	code?: string[];
	then?: string;
	/** Also in the compact view: a limit, a fact that could not be read, or how new the project is. */
	keep?: boolean;
};

/** A fact Deploybot could not read never waits behind "Show everything". */
const unread = () => ({ text: t('appr_after_unread'), keep: true });

type Ticked = Record<string, boolean>;

/** A host as the steps name it: its id, or null for the only host of a request. */
type Place = string | null;

/** The hosts the steps change. A request for one host always has that one, or none, as its only place. */
export function placesOf(acting: SetupStep[], request: SetupRequest): Place[] {
	return request.hosts.length === 0 ? [null] : hostsOfSteps(acting, request).map((host) => host.id);
}

/** What a place allows, or null when it could not be read. */
export function policyAt(place: Place, after: SetupAfter): PolicyFacts | null {
	return place === null ? after.policy : (after.hosts?.[place] ?? null);
}

/** What Approve adds to a place's policy now: not on a host that is offline. */
function policyStepAt(place: Place, acting: SetupStep[], request: SetupRequest): SetupStep | undefined {
	return acting.find((step) => step.step === 'host_policy' && step.host === place && !waitsForHost(step, request));
}

/** The access a project has on a host after Approve: what the ticked step gives, or what it has now. */
function levelAfter(project: SetupProject, place: Place, request: SetupRequest, acting: SetupStep[]): string | null {
	const step = request.steps.find((item) => item.step === 'host_access' && item.host === place && stepProject(item, request) === project);
	if (!step) return null;
	return acting.includes(step) || step.state === 'already' || step.state === 'done' ? step.level : step.current_level;
}

/** The projects some steps are about, besides creating them. */
function projectsTouched(acting: SetupStep[], request: SetupRequest): SetupProject[] {
	return request.projects.filter((project) => acting.some((step) => step.step !== 'create_project' && (stepProject(step, request) ?? project) === project));
}

/** The projects that have this access on a host the steps change, once they have run. */
export function projectsWith(level: 'deploy' | 'metrics', acting: SetupStep[], request: SetupRequest): SetupProject[] {
	const places = placesOf(acting, request);
	return projectsTouched(acting, request).filter((project) => places.some((place) => levelAfter(project, place, request, acting) === level));
}

/** One host with the projects its policy still refuses. */
export type Refusal = { host: SetupHost | null; projects: SetupProject[] };

/** The projects a host's policy still refuses once the steps have run: neither in it now, nor added by a step. A host whose policy is unknown is left out. */
export function hostRefuses(deploying: SetupProject[], acting: SetupStep[], after: SetupAfter, request: SetupRequest): Refusal[] {
	return placesOf(acting, request).flatMap((place) => {
		const allowed = policyAt(place, after)?.projects;
		if (!allowed) return [];
		const added = policyStepAt(place, acting, request);
		const adds = [...(added?.projects ?? []), ...(added?.adds?.projects ?? [])];
		const projects = deploying.filter(
			(project) => levelAfter(project, place, request, acting) === 'deploy' && !allowed.includes(project.slug) && !adds.includes(project.slug)
		);
		return projects.length > 0 ? [{ host: stepHost({ host: place }, request), projects }] : [];
	});
}

/** The most catalog entries a page spells out. */
const ENTRIES_SHOWN = 5;

function catalogText(entries: Entry[] | null): Pick<AfterRow, 'text' | 'code' | 'then' | 'keep'> {
	if (!entries) return unread();
	if (entries.length === 0) return { text: t('appr_after_catalog_none') };
	const shown = entries.slice(0, ENTRIES_SHOWN).map((entry) =>
		entry.image ? t('appr_after_entry', { name: entry.name, image: entry.image }) : t('appr_after_entry_program', { name: entry.name })
	);
	const more = entries.length - shown.length;
	return { text: t('appr_after_catalog_some', { count: entries.length }), code: shown, then: more > 0 ? t('appr_after_more', { n: more }) : undefined };
}

function imagesRow(policy: PolicyFacts | null, added: string[], row: Pick<AfterRow, 'key' | 'label'> = { key: 'images', label: t('appr_after_images') }): AfterRow {
	if (!policy) return { ...row, ...unread() };
	if (!policy.images) return { ...row, text: t('appr_after_images_root'), keep: true };
	const now = policy.images;
	const fresh = added.filter((pattern) => !now.includes(pattern));
	if (now.length + fresh.length === 0) return { ...row, text: t('appr_after_images_none') };
	return { ...row, code: [...fresh.map((pattern) => t('appr_after_new', { pattern })), ...now], then: t('appr_after_images_text') };
}

/** The images of several hosts: one line when they are all alike, else one for each. */
function imageRows(places: Place[], acting: SetupStep[], request: SetupRequest, ticked: Ticked, after: SetupAfter): AfterRow[] {
	const added = (place: Place) => {
		const step = policyStepAt(place, acting, request);
		return step ? policyAdds(step, request, ticked).images : [];
	};
	if (places.length === 1) return [imagesRow(policyAt(places[0], after), added(places[0]))];
	const rows = places.map((place) =>
		imagesRow(policyAt(place, after), added(place), { key: `images:${place}`, label: t('appr_after_images_host', { host: stepHost({ host: place }, request)?.name ?? '' }) })
	);
	const said = ({ text, code, then }: AfterRow) => JSON.stringify([text, code, then]);
	return rows.every((row) => said(row) === said(rows[0])) ? [{ ...rows[0], key: 'images', label: t('appr_after_images_hosts') }] : rows;
}

/** The hosts that will not run a project yet, although it has the access. */
function blockedRow(refused: Refusal[], projects: SetupProject[], managed: boolean, several: boolean): AfterRow {
	const row = { key: 'blocked', label: t('appr_after_blocked'), keep: true };
	const quoted = (names: string[]) => names.map((name) => t('appr_quoted', { name })).join(t('common_list_separator'));
	if (several) return { ...row, text: t('appr_after_blocked_hosts', { count: refused.length, hosts: quoted(refused.map(({ host }) => host?.name ?? '')) }) };
	const blocked = refused[0].projects;
	// All of many: the title counts them. Some of them: which ones matters, so they are named.
	const all = blocked.length > ROWS_SHOWN && blocked.length === projects.length;
	const text = all
		? t(managed ? 'appr_after_blocked_all_managed' : 'appr_after_blocked_all_root')
		: t(managed ? 'appr_after_blocked_managed' : 'appr_after_blocked_root', { count: blocked.length, projects: quoted(blocked.map((project) => project.name)) });
	return { ...row, text };
}

const DAY_MS = 86_400_000;

/** Facts about one project of the request: who acts in it and what its catalog holds. */
function projectRows(project: SetupProject, after: SetupAfter, deploys: boolean, createdAt: string | null, now: number): AfterRow[] {
	const facts = project.project_id ? after.projects[project.project_id] : undefined;
	const members = facts?.members ?? null;
	const who = !project.project_id ? { text: t('appr_after_who_new') } : members == null ? unread() : { text: t('appr_after_who_members', { count: members }) };
	const rows: AfterRow[] = [{ key: 'who', label: t('appr_after_who'), ...who }];
	if (deploys) {
		const catalog = project.project_id ? catalogText(facts?.entries ?? null) : { text: t('appr_after_catalog_new') };
		rows.push({ key: 'catalog', label: t('appr_after_catalog'), ...catalog });
	}
	if (createdAt && now - Date.parse(createdAt) < DAY_MS) {
		rows.push({ key: 'created', label: t('appr_after_project'), text: t('appr_after_created', { ago: formatAgo(createdAt, now) }), keep: true });
	}
	return rows;
}

/** One line for each project of a request for several. */
function eachRow(project: SetupProject, after: SetupAfter): AfterRow {
	const row = { key: `project:${project.key}`, label: t('appr_after_each', { project: project.name }) };
	if (!project.project_id) return { ...row, text: t('appr_after_each_new') };
	const facts = after.projects[project.project_id];
	if (!facts || facts.members == null || !facts.entries) return { ...row, ...unread() };
	return {
		...row,
		text: t('appr_after_each_now', { members: t('appr_after_members', { count: facts.members }), entries: t('appr_after_entries', { count: facts.entries.length }) })
	};
}

/** The first line: what the access lets the projects do, on one host or on several. */
function accessRow(acting: SetupStep[], request: SetupRequest, deploys: boolean, many: boolean, hosts: number): AfterRow[] {
	const n = hosts;
	if (deploys) {
		const label = hosts > 1 ? t(many ? 'appr_after_run_many_hosts' : 'appr_after_run_hosts', { n }) : t(many ? 'appr_after_run_many' : 'appr_after_run');
		return [{ key: 'run', label, text: t(many ? 'appr_after_run_text_many' : 'appr_after_run_text') }];
	}
	if (projectsWith('metrics', acting, request).length === 0) return [];
	const label = hosts > 1 ? t('appr_after_see_hosts', { n }) : t('appr_after_see');
	return [{ key: 'see', label, text: t(many ? 'appr_after_see_text_many' : 'appr_after_see_text') }];
}

/**
 * The section's title and lines for the ticked steps, with `each` the lines per project and `images` the lines per host when
 * there are many; null when Approve makes nothing possible on a host or a domain.
 */
export function setupAfter(
	request: SetupRequest,
	ticked: Ticked,
	after: SetupAfter,
	known: ReadonlyArray<{ id: string; created_at?: string }>,
	now: number = Date.now()
): { title: string; rows: AfterRow[]; each: AfterRow[]; images: AfterRow[] } | null {
	// The edge has its own list of addresses (`$lib/setup-edge`): it gives no project an access or an image.
	const acting = actingSteps(request, ticked).filter((step) => step.step !== 'host_edge');
	const projects = projectsTouched(acting, request);
	if (projects.length === 0) return null;
	const deploying = projectsWith('deploy', acting, request);
	const deploys = deploying.length > 0;
	const domains = acting.filter((step) => step.step === 'domain');
	const places = placesOf(acting, request);
	const many = projects.length > 1;
	const access = (place: Place) => projects.some((project) => ['deploy', 'metrics'].includes(levelAfter(project, place, request, acting) ?? ''));

	const rows = accessRow(acting, request, deploys, many, places.filter(access).length);
	const refused = hostRefuses(deploying, acting, after, request);
	if (refused.length > 0) rows.push(blockedRow(refused, projects, policyAt(places[0], after)?.managed === true, places.length > 1));
	if (domains.length > 0) {
		const text = domains.length === 1 ? t('appr_after_serve_text', { name: domains[0].name ?? domains[0].pattern ?? '' }) : t('appr_after_serve_several');
		rows.push({ key: 'serve', label: t('appr_after_serve'), text });
	}
	const each = many ? projects.map((project) => eachRow(project, after)) : [];
	if (projects.length === 1) {
		rows.push(...projectRows(projects[0], after, deploys, known.find((item) => item.id === projects[0].project_id)?.created_at ?? null, now));
	} else if (projects.length <= ROWS_SHOWN) {
		rows.push(...each);
	}
	const images = (deploys || acting.some((step) => step.step === 'host_policy')) && places.length > 0 ? imageRows(places, acting, request, ticked, after) : [];
	if (images.length <= ROWS_SHOWN) rows.push(...images);
	const title = projects.length === 1 ? t('appr_after', { project: projects[0].name }) : t('appr_after_several', { n: projects.length });
	return { title, rows, each: projects.length > ROWS_SHOWN ? each : [], images: images.length > ROWS_SHOWN ? images : [] };
}
