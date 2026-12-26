import type { RequestEvent } from '@sveltejs/kit';
import { isHttpError, isRedirect } from '@sveltejs/kit';
import type { CatalogEntry } from './api-types';
import { policyAdds } from './approval-effects';
import { formatAgo } from './format';
import { parseHostPolicy } from './host-policy';
import { t } from './i18n';
import { apiFetch, apiList } from './request-api';
import { visibleName } from './request-shape';
import { actingSteps, ROWS_SHOWN, stepProject, type SetupProject, type SetupRequest, type SetupStep } from './setup-request';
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
export type SetupAfter = {
	/** What the host allows. `images` is null when only the host's root knows them. */
	policy: { managed: boolean; images: string[] | null; projects: string[] } | null;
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

export async function loadSetupAfter(event: RequestEvent, request: SetupRequest): Promise<SetupAfter> {
	const host = request.host;
	const policy = host
		? read(async () => {
				const found = parseHostPolicy(await apiFetch(event, `/v1/orgs/${request.org_id}/hosts/${host.id}/policy`));
				return found && { managed: found.managed, images: found.managed ? found.images : null, projects: found.projects };
			})
		: Promise.resolve(null);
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
	const [allowed, facts] = await Promise.all([policy, projects]);
	return { policy: allowed, projects: Object.fromEntries(facts) };
}

/** One line: a bold label, a sentence, and names in code style (images) with what follows them. */
export type AfterRow = { key: string; label: string; text?: string; code?: string[]; then?: string };

type Ticked = Record<string, boolean>;

/** The access a project has on the host after Approve: what the ticked step gives, or what it has now. */
function levelAfter(project: SetupProject, request: SetupRequest, acting: SetupStep[]): string | null {
	const step = request.steps.find((item) => item.step === 'host_access' && stepProject(item, request) === project);
	if (!step) return null;
	return acting.includes(step) || step.state === 'already' || step.state === 'done' ? step.level : step.current_level;
}

/** The projects that have this access on the host once the steps have run. */
export function projectsWith(level: 'deploy' | 'metrics', acting: SetupStep[], request: SetupRequest): SetupProject[] {
	const touched = request.projects.filter((project) => acting.some((step) => step.step !== 'create_project' && (stepProject(step, request) ?? project) === project));
	return touched.filter((project) => levelAfter(project, request, acting) === level);
}

/** The ones among them the host's policy still refuses: neither in it now, nor added by a step. */
export function hostRefuses(deploying: SetupProject[], acting: SetupStep[], after: SetupAfter): SetupProject[] {
	const allowed = after.policy?.projects;
	const added = acting.find((step) => step.step === 'host_policy');
	const adds = [...(added?.projects ?? []), ...(added?.adds?.projects ?? [])];
	return allowed ? deploying.filter((project) => !allowed.includes(project.slug) && !adds.includes(project.slug)) : [];
}

/** The most catalog entries a page spells out. */
const ENTRIES_SHOWN = 5;

function catalogText(entries: Entry[] | null): Pick<AfterRow, 'text' | 'code' | 'then'> {
	if (!entries) return { text: t('appr_after_unread') };
	if (entries.length === 0) return { text: t('appr_after_catalog_none') };
	const shown = entries.slice(0, ENTRIES_SHOWN).map((entry) =>
		entry.image ? t('appr_after_entry', { name: entry.name, image: entry.image }) : t('appr_after_entry_program', { name: entry.name })
	);
	const more = entries.length - shown.length;
	return { text: t('appr_after_catalog_some', { count: entries.length }), code: shown, then: more > 0 ? t('appr_after_more', { n: more }) : undefined };
}

function imagesRow(after: SetupAfter, added: string[]): AfterRow {
	const row = { key: 'images', label: t('appr_after_images') };
	if (!after.policy) return { ...row, text: t('appr_after_unread') };
	if (!after.policy.images) return { ...row, text: t('appr_after_images_root') };
	const now = after.policy.images;
	const fresh = added.filter((pattern) => !now.includes(pattern));
	if (now.length + fresh.length === 0) return { ...row, text: t('appr_after_images_none') };
	return { ...row, code: [...fresh.map((pattern) => t('appr_after_new', { pattern })), ...now], then: t('appr_after_images_text') };
}

const DAY_MS = 86_400_000;

/** Facts about one project of the request: who acts in it and what its catalog holds. */
function projectRows(project: SetupProject, after: SetupAfter, deploys: boolean, createdAt: string | null, now: number): AfterRow[] {
	const facts = project.project_id ? after.projects[project.project_id] : undefined;
	const members = facts?.members ?? null;
	const who = !project.project_id ? t('appr_after_who_new') : members == null ? t('appr_after_unread') : t('appr_after_who_members', { count: members });
	const rows: AfterRow[] = [{ key: 'who', label: t('appr_after_who'), text: who }];
	if (deploys) {
		const catalog = project.project_id ? catalogText(facts?.entries ?? null) : { text: t('appr_after_catalog_new') };
		rows.push({ key: 'catalog', label: t('appr_after_catalog'), ...catalog });
	}
	if (createdAt && now - Date.parse(createdAt) < DAY_MS) {
		rows.push({ key: 'created', label: t('appr_after_project'), text: t('appr_after_created', { ago: formatAgo(createdAt, now) }) });
	}
	return rows;
}

/** One line for each project of a request for several. */
function eachRow(project: SetupProject, after: SetupAfter): AfterRow {
	const row = { key: `project:${project.key}`, label: t('appr_after_each', { project: project.name }) };
	if (!project.project_id) return { ...row, text: t('appr_after_each_new') };
	const facts = after.projects[project.project_id];
	if (!facts || facts.members == null || !facts.entries) return { ...row, text: t('appr_after_unread') };
	return {
		...row,
		text: t('appr_after_each_now', { members: t('appr_after_members', { count: facts.members }), entries: t('appr_after_entries', { count: facts.entries.length }) })
	};
}

/** The section's title and lines for the ticked steps, with `each` the lines per project when there are many; null when Approve makes nothing possible on a host or a domain. */
export function setupAfter(
	request: SetupRequest,
	ticked: Ticked,
	after: SetupAfter,
	known: ReadonlyArray<{ id: string; created_at?: string }>,
	now: number = Date.now()
): { title: string; rows: AfterRow[]; each: AfterRow[] } | null {
	const acting = actingSteps(request, ticked);
	const policy = acting.find((step) => step.step === 'host_policy');
	const projects = request.projects.filter((project) => acting.some((step) => step.step !== 'create_project' && (stepProject(step, request) ?? project) === project));
	if (projects.length === 0) return null;
	const adds = policy ? policyAdds(policy, request, ticked) : { edge: false, images: [], projects: [] };
	const deploying = projectsWith('deploy', acting, request);
	const deploys = deploying.length > 0;
	const domains = acting.filter((step) => step.step === 'domain');

	const rows: AfterRow[] = [];
	const many = projects.length > 1;
	if (deploys) rows.push({ key: 'run', label: t(many ? 'appr_after_run_many' : 'appr_after_run'), text: t(many ? 'appr_after_run_text_many' : 'appr_after_run_text') });
	else if (projectsWith('metrics', acting, request).length > 0) rows.push({ key: 'see', label: t('appr_after_see'), text: t(many ? 'appr_after_see_text_many' : 'appr_after_see_text') });
	const blocked = hostRefuses(deploying, acting, after);
	if (blocked.length > 0) {
		// All of many: the title counts them. Some of them: which ones matters, so they are named.
		const all = blocked.length > ROWS_SHOWN && blocked.length === projects.length;
		const names = blocked.map((project) => t('appr_quoted', { name: project.name })).join(t('common_list_separator'));
		const text = all
			? t(after.policy?.managed ? 'appr_after_blocked_all_managed' : 'appr_after_blocked_all_root')
			: t(after.policy?.managed ? 'appr_after_blocked_managed' : 'appr_after_blocked_root', { count: blocked.length, projects: names });
		rows.push({ key: 'blocked', label: t('appr_after_blocked'), text });
	}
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
	if (deploys || policy) rows.push(imagesRow(after, adds.images));
	const title = projects.length === 1 ? t('appr_after', { project: projects[0].name }) : t('appr_after_several', { n: projects.length });
	return { title, rows, each: projects.length > ROWS_SHOWN ? each : [] };
}
