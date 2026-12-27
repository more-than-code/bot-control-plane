/**
 * Host policy from the console (api-v1 v1.51): the part of a host's runner.toml that org owners and admins may
 * change once the host's root set `console_policy = true`: the edge, the image patterns and the projects. This
 * module is the page's pure side: the shapes, the rules copied from the API (which stays the authority), the
 * staged change a deep link carries (`policy.edge=on`, `policy.add_image=<pattern>`, `policy.add_project=<slug>`),
 * the diff and the apply state words.
 */

import { t } from './i18n';

export const POLICY_MAX_IMAGES = 64;
export const POLICY_MAX_PROJECTS = 32;
/** The tab re-reads the policy this often while an apply runs. */
export const POLICY_POLL_MS = 5_000;

/** The runner.toml line a host's root adds once. */
export const CONSOLE_POLICY_LINE = 'console_policy = true';

export type PolicyValues = { edge: boolean; images: string[]; projects: string[] };

export type PolicyChange = {
	edge_from: boolean;
	edge_to: boolean;
	images_added: string[];
	images_removed: string[];
	projects_added: string[];
	projects_removed: string[];
};

export type PolicyApplyState = 'running' | 'applied' | 'rolled_back' | 'unknown';

export type PolicyApply = {
	state: PolicyApplyState;
	started_at: string;
	ends_by: string;
	started_by: { id: string; name: string };
	change: PolicyChange;
	finished_at: string | null;
};

export type HostPolicy = PolicyValues & {
	managed: boolean;
	policy_hash: string | null;
	apply: PolicyApply | null;
};

/** The Policy tab's data: the policy, or the read's message. */
export type HostPolicyTab = { policy: HostPolicy | null; message: string | null };

/**
 * The apply the Policy tab shows: the server's own run, else the form's result. When the server was read and has no
 * run while the form's result still says running, an API restart lost the run, so its result is unknown: shown as
 * running it would poll and say "applying" until a reload (DD v81z).
 */
export function shownApply(policy: HostPolicy | null, formApply: PolicyApply | null): PolicyApply | null {
	if (!policy) return formApply;
	if (policy.apply) return policy.apply;
	return formApply?.state === 'running' ? { ...formApply, state: 'unknown' } : formApply;
}

const PROJECT_RE = /^[a-z0-9][a-z0-9-]{0,63}$/;
// `-+`, not the reference grammar's `[-]*`: same names, but that one takes exponential time on a name that does not match.
const NAME_COMP_RE = /^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$/;
const DOMAIN_COMP_RE = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/;
const HASH_RE = /^[0-9a-f]{64}$/;

export function isPolicyHash(value: unknown): value is string {
	return typeof value === 'string' && HASH_RE.test(value);
}

export function isPolicyProject(value: string): boolean {
	return PROJECT_RE.test(value);
}

function validRegistryHost(host: string): boolean {
	let name = host;
	const colon = host.indexOf(':');
	if (colon >= 0) {
		const port = host.slice(colon + 1);
		const n = Number(port);
		if (!/^[1-9][0-9]{0,4}$/.test(port) || n > 65535) return false;
		name = host.slice(0, colon);
	}
	return name !== '' && name.split('.').every((c) => DOMAIN_COMP_RE.test(c));
}

/** The runner.toml image pattern rule: a registry host, then path components where `*` is one whole component. */
export function isImagePattern(value: string): boolean {
	if (value === '' || value.length > 255 || /[\s\0?#\\%@]/.test(value)) return false;
	const slash = value.indexOf('/');
	if (slash <= 0) return false;
	const host = value.slice(0, slash);
	const rest = value.slice(slash + 1);
	if (rest === '' || host.includes('*') || !validRegistryHost(host)) return false;
	return rest.split('/').every((c) => c === '*' || (!c.includes('*') && NAME_COMP_RE.test(c)));
}

/** Why a typed image pattern cannot be added, or null. */
export function imagePatternProblem(value: string, current: readonly string[]): string | null {
	if (!isImagePattern(value)) return t('policy_bad_image');
	if (current.includes(value)) return t('policy_image_listed');
	if (current.length >= POLICY_MAX_IMAGES) return t('policy_images_max', { max: POLICY_MAX_IMAGES });
	return null;
}

/** Why a typed project slug cannot be added, or null. */
export function projectProblem(value: string, current: readonly string[]): string | null {
	if (!isPolicyProject(value)) return t('policy_bad_project');
	if (current.includes(value)) return t('policy_project_listed');
	if (current.length >= POLICY_MAX_PROJECTS) return t('policy_projects_max', { max: POLICY_MAX_PROJECTS });
	return null;
}

/** The deep link's params, all starting `policy.`. */
const LINK_PREFIX = 'policy.';
/** A link value shown back to the person is cut to this many characters. */
const LINK_VALUE_SHOWN = 100;

/** The link's `policy.*` params as a query string, '' when it has none: a change of it is a new link. */
export function policyLinkQuery(params: URLSearchParams): string {
	const out = new URLSearchParams();
	for (const [key, value] of params) if (key.startsWith(LINK_PREFIX)) out.append(key, value);
	return out.toString();
}

/** The URL without the link's `policy.*` params, so a reload or a later policy read does not stage it again. */
export function withoutPolicyLink(url: URL): URL {
	const next = new URL(url);
	for (const key of [...next.searchParams.keys()]) if (key.startsWith(LINK_PREFIX)) next.searchParams.delete(key);
	return next;
}

function shown(value: string): string {
	return value.length > LINK_VALUE_SHOWN ? `${value.slice(0, LINK_VALUE_SHOWN)}…` : value;
}

/**
 * The change a deep link stages on top of the host's values: `policy.edge=on|off`, then each valid
 * `policy.add_image` and `policy.add_project` not already present. `dropped` names the values that are not valid
 * (cut to 100 characters) and `already` what the host already has, so the tab can say why nothing was staged.
 * The link never applies anything.
 */
export function stagedFromUrl(params: URLSearchParams, base: PolicyValues): { values: PolicyValues; dropped: string[]; already: string[] } {
	const values: PolicyValues = { edge: base.edge, images: [...base.images], projects: [...base.projects] };
	const dropped: string[] = [];
	const already: string[] = [];
	const edge = params.get('policy.edge');
	if (edge === 'on' || edge === 'off') {
		values.edge = edge === 'on';
		if (values.edge === base.edge) already.push(t(values.edge ? 'policy_edge_is_on' : 'policy_edge_is_off'));
	} else if (edge != null) dropped.push(`policy.edge=${shown(edge)}`);
	for (const raw of params.getAll('policy.add_image').slice(0, POLICY_MAX_IMAGES)) {
		const value = raw.trim();
		if (base.images.includes(value)) {
			const line = t('policy_images_allowed', { pattern: value });
			if (!already.includes(line)) already.push(line);
			continue;
		}
		if (imagePatternProblem(value, values.images)) {
			if (!values.images.includes(value)) dropped.push(shown(value));
			continue;
		}
		values.images.push(value);
	}
	for (const raw of params.getAll('policy.add_project').slice(0, POLICY_MAX_PROJECTS)) {
		const value = raw.trim();
		if (base.projects.includes(value)) {
			const line = t('policy_project_is_listed', { project: value });
			if (!already.includes(line)) already.push(line);
			continue;
		}
		if (projectProblem(value, values.projects)) {
			if (!values.projects.includes(value)) dropped.push(shown(value));
			continue;
		}
		values.projects.push(value);
	}
	return { values, dropped, already };
}

/** The change from `a` to `b`, in the API's shape. */
export function policyDiff(a: PolicyValues, b: PolicyValues): PolicyChange {
	return {
		edge_from: a.edge,
		edge_to: b.edge,
		images_added: b.images.filter((x) => !a.images.includes(x)),
		images_removed: a.images.filter((x) => !b.images.includes(x)),
		projects_added: b.projects.filter((x) => !a.projects.includes(x)),
		projects_removed: a.projects.filter((x) => !b.projects.includes(x))
	};
}

export function changeIsEmpty(c: PolicyChange): boolean {
	return c.edge_from === c.edge_to && c.images_added.length + c.images_removed.length + c.projects_added.length + c.projects_removed.length === 0;
}

/**
 * One line per change, for the diff and the confirm. An empty project list lets every project with deploy access
 * deploy, so with `projectsBefore` (the list before the change) the first project added and the last one removed
 * say what they really do.
 */
export function changeLines(c: PolicyChange, projectsBefore?: readonly string[]): string[] {
	const lines: string[] = [];
	if (c.edge_from !== c.edge_to) lines.push(t(c.edge_to ? 'policy_line_edge_on' : 'policy_line_edge_off'));
	for (const x of c.images_added) lines.push(t('policy_line_image_add', { pattern: x }));
	for (const x of c.images_removed) lines.push(t('policy_line_image_remove', { pattern: x }));
	const after = projectsBefore?.filter((x) => !c.projects_removed.includes(x)).concat(c.projects_added);
	if (projectsBefore && projectsBefore.length === 0 && c.projects_added.length > 0) {
		const projects = c.projects_added.join(t('common_list_separator'));
		lines.push(t('policy_line_only', { count: c.projects_added.length, projects }));
	} else if (projectsBefore && after && projectsBefore.length > 0 && after.length === 0) {
		lines.push(t('policy_line_list_removed', { projects: c.projects_removed.join(t('common_list_separator')) }));
	} else {
		for (const x of c.projects_added) lines.push(t('policy_line_project_add', { project: x }));
		for (const x of c.projects_removed) lines.push(t('policy_line_project_remove', { project: x }));
	}
	return lines;
}

/** The change's lines as sentences in a row, for the confirm: `Turn on the edge. Allow project web`. */
export function joinLines(lines: readonly string[]): string {
	return lines.length === 0 ? '' : lines.reduce((a, b) => t('policy_line_separator', { a, b }));
}

/**
 * The host's project list before a past apply, when the host's current list tells it: after an apply the list is
 * the new one, after a rollback the old one. Null while it runs or when the result is unknown.
 */
export function projectsBeforeApply(apply: PolicyApply, current: readonly string[]): string[] | null {
	if (apply.state === 'rolled_back') return [...current];
	if (apply.state !== 'applied') return null;
	return current.filter((x) => !apply.change.projects_added.includes(x)).concat(apply.change.projects_removed);
}

export function applyStateText(state: PolicyApplyState): string {
	switch (state) {
		case 'running':
			return t('policy_state_running');
		case 'applied':
			return t('policy_state_applied');
		case 'rolled_back':
			return t('policy_state_rolled_back');
		default:
			return t('policy_state_unknown');
	}
}

/** The StatusBadge label for an apply state. */
export function applyBadge(state: PolicyApplyState): { status: string; text: string } {
	switch (state) {
		case 'running':
			return { status: 'in_flight', text: t('policy_badge_running') };
		case 'applied':
			return { status: 'succeeded', text: t('policy_badge_applied') };
		case 'rolled_back':
			return { status: 'rolled_back', text: t('policy_badge_rolled_back') };
		default:
			return { status: 'unknown', text: t('status_unknown') };
	}
}

// ---- parsing (shared by the server load and tests) --------------------------------------------------------

function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function stringList(value: unknown, max: number): string[] | null {
	if (!Array.isArray(value) || value.length > max) return null;
	if (!value.every((x) => typeof x === 'string' && x.length <= 255)) return null;
	return value as string[];
}

function parseChange(value: unknown): PolicyChange | null {
	if (!isRecord(value) || typeof value.edge_from !== 'boolean' || typeof value.edge_to !== 'boolean') return null;
	const ia = stringList(value.images_added, 256);
	const ir = stringList(value.images_removed, 256);
	const pa = stringList(value.projects_added, 256);
	const pr = stringList(value.projects_removed, 256);
	if (!ia || !ir || !pa || !pr) return null;
	return { edge_from: value.edge_from, edge_to: value.edge_to, images_added: ia, images_removed: ir, projects_added: pa, projects_removed: pr };
}

const STATES: readonly PolicyApplyState[] = ['running', 'applied', 'rolled_back', 'unknown'];

export function parsePolicyApply(value: unknown): PolicyApply | null | undefined {
	if (value == null) return null;
	if (!isRecord(value)) return undefined;
	const by = value.started_by;
	const change = parseChange(value.change);
	if (typeof value.started_at !== 'string' || typeof value.ends_by !== 'string' || !isRecord(by) || !change) return undefined;
	if (typeof by.id !== 'string' || typeof by.name !== 'string') return undefined;
	if (value.finished_at != null && typeof value.finished_at !== 'string') return undefined;
	const state = STATES.includes(value.state as PolicyApplyState) ? (value.state as PolicyApplyState) : 'unknown';
	return {
		state,
		started_at: value.started_at,
		ends_by: value.ends_by,
		started_by: { id: by.id, name: by.name.slice(0, 200) },
		change,
		finished_at: (value.finished_at as string | null | undefined) ?? null
	};
}

export function parseHostPolicy(value: unknown): HostPolicy | null {
	if (!isRecord(value) || typeof value.managed !== 'boolean' || typeof value.edge !== 'boolean') return null;
	const images = stringList(value.images, POLICY_MAX_IMAGES * 4);
	const projects = stringList(value.projects, POLICY_MAX_PROJECTS * 4);
	const apply = parsePolicyApply(value.apply);
	if (!images || !projects || apply === undefined) return null;
	const hash = value.policy_hash == null ? null : isPolicyHash(value.policy_hash) ? value.policy_hash : undefined;
	if (hash === undefined) return null;
	return { managed: value.managed, policy_hash: hash, edge: value.edge, images, projects, apply };
}
