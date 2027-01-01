/**
 * The setup page (api-v1 v1.76, docs/spec-setup-requests.md). An agent proposed the steps that put a project on a
 * host; the person who asked reviews every step here, can untick any, and approves them with one tap. Every sentence
 * on the page is written here from the stored values, never by the agent; the agent's note is plain text. The title, the
 * rows and the button come from the same ticked steps, so they cannot say different things. Names pass `visibleName`. Anything
 * unexpected in the page data fails closed (null). Since api-v1 v1.100 one request can cover up to 16 projects: the
 * page then groups the steps by kind, and each step has an `id` and the key of its project. Since v1.105 it can cover up
 * to 16 hosts (docs/spec-setup-several-hosts.md): each host step then names its host (`$lib/setup-hosts` has their facts).
 * Since v1.111 the last step of a host can turn its edge on (docs/spec-setup-edge-on.md, `$lib/setup-edge`).
 */
import { byAssistant, type Asked } from '$lib/asked-by';
import { t, type TextKey } from '$lib/i18n';
import { isDomainName, isPathPrefix } from '$lib/edge-routes';
import { boundedText, isRequestId, UUID, visibleName } from '$lib/request-shape';

export const SETUP_STEPS = ['create_project', 'host_access', 'domain', 'host_policy', 'host_edge'] as const;
export type SetupStepName = (typeof SETUP_STEPS)[number];

export const STEP_STATES = ['proposed', 'already', 'done', 'skipped', 'failed', 'needs_root'] as const;
export type SetupStepState = (typeof STEP_STATES)[number];

const STATES = ['pending', 'approved', 'declined', 'withdrawn', 'expired'] as const;
export type SetupState = (typeof STATES)[number];

export type SetupPolicy = { edge: boolean; images: string[]; projects: string[] };

const EDGE_STATUSES = ['off', 'pending', 'applied', 'error'] as const;

/** The state of a host's edge when the page was read; `detail` is the API's own sentence. */
export type EdgeState = { enabled: boolean; status: (typeof EDGE_STATUSES)[number]; detail: string };

/** One address of a host's edge, of any project. */
export type EdgeRoute = { hostname: string; path_prefix: string; project_id: string; project: string; entry: string };

/** The most projects in one request (api-v1 v1.100). */
export const SETUP_MAX_PROJECTS = 16;

/** The most hosts in one request (api-v1 v1.105). */
export const SETUP_MAX_HOSTS = 16;

export type SetupStep = {
	/** Names the step in Approve: `host_access`; `host_access:demo-s01` with several projects, and `…@<host id>` with several hosts. */
	id: string;
	step: SetupStepName;
	/** The key of the project the step is for; null for the one policy step of several projects. */
	project: string | null;
	/** The id of the step's host, in a request for several hosts only. */
	host: string | null;
	state: SetupStepState;
	error_code: string | null;
	message: string | null;
	/** What the step asks for. */
	level: string | null;
	pattern: string | null;
	images: string[];
	/** The slugs a policy step adds. */
	projects: string[];
	edge: boolean;
	/** The runner.toml lines of a step the host's root must add. */
	snippet: string | null;
	/** The state right now. */
	can_run: boolean;
	reason: string | null;
	current_level: string | null;
	domain: string | null;
	name: string | null;
	rows: Array<{ project_name: string; pattern: string }>;
	managed: boolean;
	adds: SetupPolicy | null;
	wide: string[];
	/** Of a `host_edge` step. Null: could not be read. */
	edge_state: EdgeState | null;
	/** Whether the host's policy allows the edge now. */
	available: boolean;
	/** Whether something else uses port 80 or 443 there; `reason` says what. */
	occupied: boolean;
	/** On a policy step: the host's switch is on already, so the edge line this step adds starts the edge. */
	edge_starts: boolean;
	/** The addresses that go live when the edge starts, for every project on the host. Null: could not be read. */
	routes: EdgeRoute[] | null;
};

export type SetupHost = { id: string; name: string; status: string; agent_version: string };

/** One host of a request for several. */
export type SeveralHost = SetupHost & {
	/** Its name when the agent asked; `name` is the one it has now. */
	asked_name: string;
	/** The projects that can use it already. */
	projects: Array<{ project_id: string; name: string; level: string; protected: boolean }>;
	/** The protected project that makes a change to this host ask for the passkey. */
	guarded: string | null;
};

/**
 * `project_id` is null until the project exists. `key` is the slug that was proposed and names the project in the step
 * ids; `slug` can become another one when the project is created, even the one a project still to be created would get.
 */
export type SetupProject = { key: string; project_id: string | null; name: string; slug: string };

export type SetupRequest = Asked & {
	state: SetupState;
	org_id: string;
	org_name: string;
	/** At least one. */
	projects: SetupProject[];
	/** The one host; null with none or several. */
	host: SetupHost | null;
	/** Every host of a request for several; empty for one with a single host. */
	hosts: SeveralHost[];
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	/** Null: the answer did not say, or it is not a time. */
	created_at: string | null;
	expires_at: string;
	steps: SetupStep[];
};

/** What the page shows: the steps with Approve, the outcome, or one problem. */
export type SetupView = 'form' | 'approved' | 'declined' | 'withdrawn' | 'expired' | 'missing' | 'invalid' | 'error';

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const SETUP_TEXT = {
	approved: 'setup_approved',
	declined: 'req_was_declined',
	declinedNow: 'setup_declined_now',
	withdrawn: 'req_withdrawn',
	withdrawnPartly: 'setup_withdrawn_partly',
	expired: 'setup_expired',
	missing: 'setup_missing',
	invalid: 'req_invalid',
	retry: 'setup_retry',
	retryHosts: 'setup_retry_hosts',
	noProject: 'setup_no_project',
	noProjectSeveral: 'setup_no_project_several',
	rootNote: 'setup_root_note'
} as const satisfies Record<string, TextKey>;

const STEP_ID = new RegExp(`^(?:${SETUP_STEPS.join('|')})(?::[a-z0-9-]{1,80})?(?:@[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})?$`);

/** A step id this page can post. */
export function isStepId(value: string): boolean {
	return STEP_ID.test(value);
}

/** The kind of step an id is for. */
export function stepKind(id: string): string {
	return id.split(/[:@]/)[0];
}

/** Setup requests use the shared request id rule (an id, or a handle from the Requests page). */
export const isSetupRequestId = isRequestId;

function record(value: unknown): Record<string, unknown> | null {
	return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

function stringList(value: unknown, max: number): string[] | null {
	if (value == null) return [];
	if (!Array.isArray(value) || value.length > max) return null;
	const out: string[] = [];
	for (const item of value) {
		if (typeof item !== 'string' || item.length > 255) return null;
		out.push(item);
	}
	return out;
}

function optionalText(rec: Record<string, unknown>, key: string, max: number): string | null | undefined {
	const value = rec[key];
	if (value == null) return null;
	return typeof value === 'string' && value.length <= max ? value : undefined;
}

function policyOf(value: unknown): SetupPolicy | null | undefined {
	if (value == null) return null;
	const rec = record(value);
	if (!rec) return undefined;
	const images = stringList(rec.images, 64);
	const projects = stringList(rec.projects, 64);
	if (!images || !projects) return undefined;
	return { edge: rec.edge === true, images, projects };
}

function edgeStateOf(value: unknown): EdgeState | null | undefined {
	if (value == null) return null;
	const rec = record(value);
	const status = EDGE_STATUSES.find((item) => item === rec?.status);
	const detail = rec ? optionalText(rec, 'detail', 1000) : undefined;
	if (!rec || !status || typeof rec.enabled !== 'boolean' || detail === undefined) return undefined;
	return { enabled: rec.enabled, status, detail: detail ?? '' };
}

/** An address is shown whole, so it has to be one. A longer list is not read: the page then says so, and never shows a part of it as all of it. */
const MAX_ROUTES = 1000;

function routesOf(value: unknown): EdgeRoute[] | null | undefined {
	if (value == null) return null;
	if (!Array.isArray(value)) return undefined;
	if (value.length > MAX_ROUTES) return null;
	const out: EdgeRoute[] = [];
	for (const item of value) {
		const rec = record(item);
		const hostname = rec && boundedText(rec, 'hostname', 253);
		const path_prefix = rec && boundedText(rec, 'path_prefix', 1024);
		const project_id = rec && boundedText(rec, 'project_id', 36);
		const project = rec && boundedText(rec, 'project', 200);
		const entry = rec && boundedText(rec, 'entry', 200);
		if (!hostname || !isDomainName(hostname) || !path_prefix || !isPathPrefix(path_prefix) || !project_id || !UUID.test(project_id) || !project || !entry) return undefined;
		out.push({ hostname, path_prefix, project_id, project: visibleName(project), entry: visibleName(entry) });
	}
	return out;
}

function stepOf(value: unknown): SetupStep | null {
	const rec = record(value);
	if (!rec) return null;
	const step = rec.step;
	const state = rec.state;
	if (typeof step !== 'string' || !(SETUP_STEPS as readonly string[]).includes(step)) return null;
	if (typeof state !== 'string' || !(STEP_STATES as readonly string[]).includes(state)) return null;
	const id = rec.id ?? step;
	if (typeof id !== 'string' || !isStepId(id) || stepKind(id) !== step) return null;
	const key = optionalText(rec, 'project', 80);
	const host = optionalText(rec, 'host', 36);
	if (host === undefined || (id.split('@')[1] ?? null) !== host) return null;
	const detail = record(rec.detail) ?? {};
	const now = record(rec.now) ?? {};
	const error_code = optionalText(rec, 'error_code', 64);
	const message = optionalText(rec, 'message', 1000);
	const level = optionalText(detail, 'level', 16);
	const pattern = optionalText(detail, 'pattern', 253);
	const project = optionalText(detail, 'project', 80);
	const several = stringList(detail.projects, SETUP_MAX_PROJECTS);
	const snippet = optionalText(detail, 'snippet', 4000) ?? optionalText(now, 'snippet', 4000);
	const images = stringList(detail.images, 8);
	const reason = optionalText(now, 'reason', 500);
	const current_level = optionalText(now, 'current_level', 16);
	const domain = optionalText(now, 'domain', 253);
	const name = optionalText(now, 'name', 253);
	const wide = stringList(now.wide, 8);
	const adds = policyOf(now.adds);
	const onEdge = step === 'host_edge';
	const edge_state = onEdge ? edgeStateOf(detail.edge) : null;
	const routes = routesOf(now.routes);
	if (edge_state === undefined || routes === undefined) return null;
	const rowsRaw = now.rows == null ? [] : now.rows;
	if (!Array.isArray(rowsRaw) || rowsRaw.length > 64) return null;
	const rows: SetupStep['rows'] = [];
	for (const row of rowsRaw) {
		const r = record(row);
		const project_name = r ? boundedText(r, 'project_name', 200) : null;
		const rowPattern = r ? boundedText(r, 'pattern', 253) : null;
		if (project_name == null || rowPattern == null) return null;
		rows.push({ project_name: visibleName(project_name), pattern: rowPattern });
	}
	for (const v of [error_code, message, key, level, pattern, project, snippet, reason, current_level, domain, name]) {
		if (v === undefined) return null;
	}
	if (!images || !several || !wide || adds === undefined) return null;
	// A level this page has no words for must not be approved here.
	if (step === 'host_access' && level !== 'deploy' && level !== 'metrics') return null;
	return {
		id,
		step: step as SetupStepName,
		project: key ?? null,
		host,
		state: state as SetupStepState,
		error_code: error_code ?? null,
		message: message ?? null,
		level: level ?? null,
		pattern: pattern ?? null,
		images,
		projects: project ? [project] : several,
		edge: detail.edge === true,
		snippet: snippet ?? null,
		can_run: now.can_run !== false,
		reason: reason ?? null,
		current_level: current_level ?? null,
		domain: domain ?? null,
		name: name ?? null,
		rows,
		managed: now.managed === true,
		adds,
		wide,
		edge_state,
		available: now.available === true,
		occupied: typeof now.occupant === 'string' && now.occupant !== '',
		edge_starts: now.edge_starts === true,
		routes
	};
}

function hostOf(value: unknown): SetupHost | null | undefined {
	if (value == null) return null;
	const rec = record(value);
	if (!rec) return undefined;
	const id = boundedText(rec, 'id', 36);
	const name = boundedText(rec, 'name', 200);
	const status = boundedText(rec, 'status', 32);
	const agent_version = boundedText(rec, 'agent_version', 64);
	if (!id || !UUID.test(id) || name == null || !status || agent_version == null) return undefined;
	return { id, name: visibleName(name), status, agent_version };
}

/** The hosts of a request for several: at least two, each once. Empty when there is one or none. */
function severalHostsOf(value: unknown): SeveralHost[] | null {
	if (value == null) return [];
	if (!Array.isArray(value) || value.length < 2 || value.length > SETUP_MAX_HOSTS) return null;
	const out: SeveralHost[] = [];
	for (const item of value) {
		const rec = record(item);
		const host = rec && hostOf({ ...rec, id: rec.host_id });
		const asked = rec && boundedText(rec, 'asked_name', 200);
		const guarded = rec ? optionalText(rec, 'guarded', 200) : undefined;
		if (!rec || !host || asked == null || guarded === undefined || !Array.isArray(rec.projects) || out.some((other) => other.id === host.id)) return null;
		const projects: SeveralHost['projects'] = [];
		for (const used of rec.projects) {
			const row = record(used);
			const project_id = row && boundedText(row, 'project_id', 36);
			const name = row && boundedText(row, 'name', 200);
			const level = row && boundedText(row, 'level', 16);
			if (!row || !project_id || !UUID.test(project_id) || !name || (level !== 'deploy' && level !== 'metrics')) return null;
			projects.push({ project_id, name: visibleName(name), level, protected: row.protected === true });
		}
		out.push({ ...host, asked_name: visibleName(asked), projects, guarded: guarded === null ? null : visibleName(guarded) });
	}
	return out;
}

/** The projects: the list, or the one project the request names itself. */
function projectsOf(rec: Record<string, unknown>): SetupProject[] | null {
	const list = Array.isArray(rec.projects) ? rec.projects : [{ project_id: rec.project_id, name: rec.project_name, slug: rec.project_slug }];
	if (list.length < 1 || list.length > SETUP_MAX_PROJECTS) return null;
	const out: SetupProject[] = [];
	for (const value of list) {
		const item = record(value);
		if (!item) return null;
		const project_id = optionalText(item, 'project_id', 36);
		const name = boundedText(item, 'name', 200);
		const slug = boundedText(item, 'slug', 80);
		const key = item.key == null ? slug : boundedText(item, 'key', 80);
		if (!key || out.some((other) => other.key === key)) return null;
		if (project_id === undefined || (project_id !== null && !UUID.test(project_id)) || !name || !slug) return null;
		out.push({ key, project_id, name: visibleName(name), slug });
	}
	return out;
}

/** `GET /v1/setup-requests/{id}/page`. Anything unexpected is null (fail closed). */
export function parseSetupRequest(payload: unknown): SetupRequest | null {
	const rec = record(payload);
	if (!rec) return null;
	const state = boundedText(rec, 'state', 16);
	const org_id = boundedText(rec, 'org_id', 36);
	const org_name = boundedText(rec, 'org_name', 200);
	const projects = projectsOf(rec);
	const reason = boundedText(rec, 'reason', 1000);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const asked = boundedText(rec, 'created_at', 64);
	const created_at = asked && !Number.isNaN(Date.parse(asked)) ? asked : null;
	const host = hostOf(rec.host);
	const hosts = severalHostsOf(rec.hosts);
	if (!state || !(STATES as readonly string[]).includes(state)) return null;
	if (!org_id || !UUID.test(org_id) || org_name == null || !projects) return null;
	if (reason == null || !expires_at || host === undefined || !hosts || (host && hosts.length > 0) || !Array.isArray(rec.steps)) return null;
	// Create and name each project, and per host an access step for each, one policy step and one edge step.
	const places = Math.max(1, hosts.length);
	if (rec.steps.length > 2 * projects.length + places * (projects.length + 2)) return null;
	const steps: SetupStep[] = [];
	for (const raw of rec.steps) {
		const step = stepOf(raw);
		// A second step with the same id, or a step of a project the request does not name, is not something the API sends.
		if (!step || steps.some((other) => other.id === step.id)) return null;
		if (step.project != null && !projects.some((project) => project.key === step.project)) return null;
		// With several hosts a host step names one of them. No other step names a host.
		const onHost = hosts.length > 0 && step.step !== 'create_project' && step.step !== 'domain';
		if (onHost ? !hosts.some((item) => item.id === step.host) : step.host != null) return null;
		steps.push(step);
	}
	return { assistant: byAssistant(rec), state: state as SetupState, org_id, org_name: visibleName(org_name), projects, host, hosts, reason, created_at, expires_at, steps };
}

/** The view for a loaded request. */
export function setupView(state: SetupState): SetupView {
	return state === 'pending' ? 'form' : state;
}

/** A step Approve can still run: proposed, or failed on an earlier try. */
export function isOpenStep(step: SetupStep): boolean {
	return step.state === 'proposed' || step.state === 'failed';
}

/** Ticked when the page loads: every open step that can run now. */
export function tickedAtLoad(step: SetupStep): boolean {
	return isOpenStep(step) && step.can_run;
}

/** A step whose host must be changed by its root: it is sent with Approve so the agent sees the snippet. */
export function needsRoot(step: SetupStep): boolean {
	return step.step === 'host_policy' && !step.managed && step.snippet != null && isOpenStep(step);
}

/** Whether an Approve has already run in a request for several hosts: what it left is for another try. */
export function isRetry(request: Pick<SetupRequest, 'hosts' | 'steps'>): boolean {
	return request.hosts.length > 0 && request.steps.some((step) => step.state !== 'proposed' && step.state !== 'already');
}

/**
 * A policy change on a host that is offline or asleep now, in a request for several hosts. Approve tries it and it stays on
 * the link for another try, so one link is enough: a step left out would be over.
 */
export function waitsForHost(step: SetupStep, request: Pick<SetupRequest, 'hosts'>): boolean {
	const status = request.hosts.find((host) => host.id === step.host)?.status;
	return step.step === 'host_policy' && isOpenStep(step) && !step.can_run && !needsRoot(step) && (status === 'offline' || status === 'asleep');
}

/** The policy step of the same host. */
function policyBeside(step: SetupStep, request: Pick<SetupRequest, 'steps'>): SetupStep | undefined {
	return request.steps.find((other) => other.step === 'host_policy' && other.host === step.host);
}

/**
 * An edge step on a host whose root still has to allow the edge. It is sent with the lines for the root and stays on the
 * link for another try, so one link is enough. Not with a taken port: that has to be solved first.
 */
export function edgeWaitsForRoot(step: SetupStep, request: Pick<SetupRequest, 'steps'>): boolean {
	if (step.step !== 'host_edge' || !isOpenStep(step) || step.available || step.occupied) return false;
	const policy = policyBeside(step, request);
	return policy != null && (needsRoot(policy) || policy.state === 'needs_root');
}

/**
 * What an edge step still waits for on a host that does not allow the edge yet: `policy`, the change beside it that is not
 * going to run; `root`, the lines only the host's root can add; `host`, a host that is offline. Null: nothing.
 */
export function edgeWaits(step: SetupStep, request: Pick<SetupRequest, 'projects' | 'hosts' | 'steps'>, ticked: Record<string, boolean>): 'policy' | 'root' | 'host' | null {
	if (step.step !== 'host_edge' || !isOpenStep(step) || step.available) return null;
	const policy = policyBeside(step, request);
	if (!policy) return null;
	if (policy.state === 'needs_root') return 'root';
	if (!isOpenStep(policy)) return null;
	if (needsRoot(policy)) return request.hosts.length === 0 || ticked[policy.id] === true ? 'root' : 'policy';
	if (!canTick(policy, request) || ticked[policy.id] !== true || waitsForProject(policy, request, ticked)) return 'policy';
	return waitsForHost(policy, request) ? 'host' : null;
}

/** The ticked edge steps that wait for the host's root: sent with Approve, which cannot run them yet. */
export function waitingEdges(request: Pick<SetupRequest, 'projects' | 'hosts' | 'steps'>, ticked: Record<string, boolean>): SetupStep[] {
	return request.steps.filter(
		(step) => edgeWaitsForRoot(step, request) && edgeWaits(step, request, ticked) === 'root' && ticked[step.id] === true && !waitsForProject(step, request, ticked)
	);
}

/**
 * Whether a step's box can be ticked. What an Approve for several hosts left can always be tried again, except on a host
 * that is gone: a step left out of the next Approve is over, so an offline host must not drop out by itself.
 */
export function canTick(step: SetupStep, request: Pick<SetupRequest, 'hosts' | 'steps'>): boolean {
	if (!isOpenStep(step)) return false;
	return step.can_run || waitsForHost(step, request) || edgeWaitsForRoot(step, request) || (isRetry(request) && request.hosts.find((host) => host.id === step.host)?.status !== 'removed');
}

/** The lines for a host's root that Approve lets the agent see: always for one host, by their box for several. */
export function rootSteps(request: Pick<SetupRequest, 'hosts' | 'steps'>, ticked: Record<string, boolean>): SetupStep[] {
	return request.steps.filter((step) => needsRoot(step) && (request.hosts.length === 0 || ticked[step.id] === true));
}

/** The host a step changes: the request's only one, or the one it names. */
export function stepHost(step: Pick<SetupStep, 'host'>, request: Pick<SetupRequest, 'host' | 'hosts'>): SetupHost | null {
	return request.hosts.find((host) => host.id === step.host) ?? request.host;
}

/** The hosts some steps change, each once. Empty in a request for one host. */
export function hostsOfSteps(steps: SetupStep[], request: Pick<SetupRequest, 'hosts'>): SeveralHost[] {
	return request.hosts.filter((host) => steps.some((step) => step.host === host.id));
}

/** The project a step is for: the request's only one, or the one its key names. */
export function stepProject(step: Pick<SetupStep, 'project'>, request: Pick<SetupRequest, 'projects'>): SetupProject | null {
	if (request.projects.length === 1) return request.projects[0];
	return request.projects.find((project) => project.key === step.project) ?? null;
}

/** The projects that will be there after Approve: they exist, or their Create step is ticked. */
export function projectsToBe(request: Pick<SetupRequest, 'projects' | 'steps'>, ticked: Record<string, boolean>): SetupProject[] {
	return request.projects.filter(
		(project) => project.project_id != null || request.steps.some((step) => step.step === 'create_project' && stepProject(step, request) === project && ticked[step.id] === true)
	);
}

/** Whether a step has to wait for a project that is not there and is not being created. */
export function waitsForProject(step: SetupStep, request: Pick<SetupRequest, 'projects' | 'steps'>, ticked: Record<string, boolean>): boolean {
	if (step.step === 'create_project') return false;
	const there = projectsToBe(request, ticked);
	const project = stepProject(step, request);
	return project ? !there.includes(project) : there.length === 0;
}

/** The steps of one kind, in a request for several projects. */
export type SetupGroup = { step: SetupStepName; steps: SetupStep[] };

/** The steps by kind, in the order they run. */
export function stepGroups(steps: SetupStep[]): SetupGroup[] {
	return SETUP_STEPS.map((name) => ({ step: name, steps: steps.filter((step) => step.step === name) })).filter((group) => group.steps.length > 0);
}

/** Whether a step's edge cannot start with this Approve, because the policy change it needs is not there. */
function heldEdge(step: SetupStep, request: Pick<SetupRequest, 'projects' | 'hosts' | 'steps'>, ticked: Record<string, boolean>): boolean {
	const waits = edgeWaits(step, request, ticked);
	return waits === 'policy' || waits === 'root';
}

/** The steps Approve runs: open, ticked, able to run, and not waiting for a project or for the host's policy. */
export function actingSteps(request: Pick<SetupRequest, 'projects' | 'hosts' | 'steps'>, ticked: Record<string, boolean>): SetupStep[] {
	return request.steps.filter(
		(step) => canTick(step, request) && ticked[step.id] === true && !needsRoot(step) && !waitsForProject(step, request, ticked) && !heldEdge(step, request, ticked)
	);
}

/** The steps a request that is over is titled by: the ones that ran, or all of them. */
export function settledSteps(request: Pick<SetupRequest, 'state' | 'steps'>): SetupStep[] {
	const ran = request.steps.filter((step) => step.state === 'done');
	return request.state === 'approved' && ran.length > 0 ? ran : request.steps;
}

type Named = Pick<SetupRequest, 'projects' | 'org_name' | 'host' | 'hosts'>;

/** The projects some steps are for, each once. A policy step for several projects stands for the ones it lists; the edge is every project's. */
export function projectsOfSteps(steps: SetupStep[], request: Named): SetupProject[] {
	return request.projects.filter((project) =>
		steps.some((step) => {
			if (step.step === 'host_edge') return false;
			const own = stepProject(step, request);
			return own ? own === project : step.projects.includes(project.slug);
		})
	);
}

/**
 * The sentence of steps of one kind on more than one host: "Let project “Lab” deploy to 4 hosts". Null for a mix, and for
 * several projects that do not all get every host: a sentence would then say more than the steps do.
 */
function hostsSentence(steps: SetupStep[], request: Named): string | null {
	const n = hostsOfSteps(steps, request).length;
	const [first] = steps;
	if (n < 2 || steps.some((step) => step.step !== first.step || step.level !== first.level)) return null;
	if (first.step === 'host_policy') return t('setup_hosts_policy', { n });
	if (first.step === 'host_edge') return t('setup_hosts_edge', { n });
	const projects = projectsOfSteps(steps, request);
	if (steps.length !== n * projects.length) return null;
	const metrics = first.level === 'metrics';
	if (projects.length === 1) return t(metrics ? 'setup_hosts_metrics' : 'setup_hosts_deploy', { project: projects[0].name, n });
	return t(metrics ? 'setup_hosts_metrics_many' : 'setup_hosts_deploy_many', { projects: projects.length, n });
}

/** The heading when Approve runs nothing: lines for a host's root, or nothing at all. */
function idleTitle(request: Named, root: SetupStep[]): string {
	if (root.length === 0) return t('setup_nothing');
	if (root.length > 1) return t('setup_hosts_root_only', { n: root.length });
	return t('setup_root_only', { host: stepHost(root[0], request)?.name ?? t('net_the_host') });
}

/**
 * The page heading: the one step's sentence, the sentence of one kind on several hosts, or a count: "4 changes for project
 * “Tutored Ops” on host “bot-ops-vm”". `root` is the lines Approve only shows the agent.
 */
export function setupTitle(steps: SetupStep[], request: Named & Pick<SetupRequest, 'steps'>, root: SetupStep[] = request.steps.filter(needsRoot)): string {
	if (steps.length === 1) return stepSentence(steps[0], request);
	if (steps.length === 0) return idleTitle(request, root);
	const sentence = hostsSentence(steps, request);
	if (sentence) return sentence;
	const n = steps.length;
	const projects = projectsOfSteps(steps, request);
	const hosts = hostsOfSteps(steps, request);
	const host = (request.host ?? hosts[0])?.name;
	if (projects.length === 1) {
		const project = projects[0].name;
		if (hosts.length > 1) return t('setup_changes_hosts', { n, project, hosts: hosts.length });
		return host ? t('setup_changes_host', { n, project, host }) : t('setup_changes', { n, project });
	}
	// Only the edge and its policy line: no project of the request is named by them.
	if (projects.length === 0) return hosts.length > 1 ? t('setup_changes_only_hosts', { n, hosts: hosts.length }) : t('setup_changes_only_host', { n, host: host ?? t('net_the_host') });
	if (hosts.length > 1) return t('setup_changes_several_hosts', { n, projects: projects.length, hosts: hosts.length });
	return host ? t('setup_changes_several_host', { n, projects: projects.length, host }) : t('setup_changes_several', { n, projects: projects.length });
}

/**
 * The Approve button, for the same steps as the title. With only lines for the host's root, it lets the agent see them.
 * `edgeOnly`: those lines were handed over before, and what is left is to try the edge again.
 */
export function approveLabel(steps: SetupStep[], request?: SetupRequest, edgeOnly = false): string {
	if (steps.length === 0) return t(edgeOnly ? 'setup_do_edge' : 'setup_do_root');
	if (request && isRetry(request)) return t('setup_do_retry', { n: steps.length });
	if (steps.length > 1) {
		if (!request || !hostsSentence(steps, request)) return t('setup_do_several', { n: steps.length });
		const n = hostsOfSteps(steps, request).length;
		if (steps[0].step === 'host_policy') return t('setup_do_policy_hosts', { n });
		if (steps[0].step === 'host_edge') return t('setup_do_edge_hosts', { n });
		return t(steps[0].level === 'metrics' ? 'setup_do_metrics_hosts' : 'setup_do_deploy_hosts', { n });
	}
	switch (steps[0].step) {
		case 'create_project':
			return t('setup_do_create');
		case 'host_access':
			return t(steps[0].level === 'metrics' ? 'setup_do_metrics' : 'setup_do_deploy');
		case 'domain':
			return t('setup_do_assign');
		case 'host_policy':
			return t('setup_do_policy');
		case 'host_edge':
			return t('setup_do_edge');
	}
}

/** One plain sentence per step, written from the stored values. A project or host name follows its kind word. */
export function stepSentence(step: SetupStep, request: Named): string {
	const host = stepHost(step, request)?.name ?? t('net_the_host');
	const project = stepProject(step, request)?.name ?? step.project ?? '';
	switch (step.step) {
		case 'create_project':
			return t('setup_create', { project, org: request.org_name });
		case 'host_access':
			return t(step.level === 'metrics' ? 'setup_let_metrics' : 'setup_let_deploy', { project, host });
		case 'domain':
			return t('setup_assign', { name: step.name ?? step.pattern ?? '', project });
		case 'host_policy':
			return t('setup_policy', { host });
		case 'host_edge':
			return t('setup_edge', { host });
	}
}

/** The heading of a group, with its count: "Let 12 projects deploy to host “demo-vm”". The policy is one step for all. */
export function groupSentence(group: SetupGroup, request: Named): string {
	const host = request.host?.name ?? t('net_the_host');
	const n = group.steps.length;
	const first = group.steps[0];
	if (n === 1) return stepSentence(first, request);
	const sentence = hostsSentence(group.steps, request);
	if (sentence) return sentence;
	switch (group.step) {
		case 'create_project':
			return t('setup_group_create', { org: request.org_name, n });
		case 'host_access':
			return t(first.level === 'metrics' ? 'setup_group_metrics' : 'setup_group_deploy', { host, n });
		case 'domain':
			return first.domain ? t('setup_group_domain', { domain: first.domain, n }) : t('setup_group_domain_unknown', { n });
		case 'host_policy':
			return t('setup_policy', { host });
		case 'host_edge':
			return t('setup_edge', { host });
	}
}

/** A row of a group: the project, and for a domain step the full name it gets. */
export function rowSentence(step: SetupStep, request: Pick<SetupRequest, 'projects'>): string {
	const found = stepProject(step, request);
	const project = found?.name ?? step.project ?? '';
	const slug = found?.slug ?? step.project ?? '';
	return step.step === 'domain' ? t('setup_row_domain', { name: step.name ?? step.pattern ?? '', project, slug }) : t('setup_row_project', { project, slug });
}

/** The facts under a step's sentence: what it changes and what is there now. */
export function stepFacts(step: SetupStep, request: Pick<SetupRequest, 'projects'>): string[] {
	switch (step.step) {
		case 'create_project':
			return [t('setup_slug', { slug: stepProject(step, request)?.slug ?? '' })];
		case 'host_access':
			return [nowLevel(step)];
		case 'domain':
			return domainFacts(step);
		case 'host_policy':
			return policyFacts(step, step.projects);
		case 'host_edge':
			return [];
	}
}

/** The most like rows a page shows open: more are one line with their count, which opens to the list. */
export const ROWS_SHOWN = 3;

/** Whether a group's rows fold: many, and all alike. One that differs, or cannot run, keeps the whole list open. */
export function foldsRows(steps: SetupStep[]): boolean {
	const [first] = steps;
	return (
		steps.length > ROWS_SHOWN &&
		steps.every(
			(step) =>
				step.level === first.level && step.domain === first.domain && step.can_run === first.can_run && step.reason === first.reason && stepResult(step) === stepResult(first) && rowFacts(step).length === 0
		)
	);
}

/** The facts of a row in a group: only what differs, since the group says the rest once. */
export function rowFacts(step: SetupStep): string[] {
	if (step.step === 'domain') return sharedName(step);
	return step.step === 'host_access' && step.current_level != null ? [nowLevel(step)] : [];
}

/** The access the project has on the host before Approve. */
export function nowLevel(step: SetupStep): string {
	return t(step.current_level === 'deploy' ? 'setup_now_deploy' : step.current_level === 'metrics' ? 'setup_now_metrics' : 'setup_now_none');
}

/** What happens to the names already on the domain: nothing. */
export function domainFact(step: SetupStep): string {
	const others = step.rows.length;
	return others === 0 ? t('setup_domain_empty') : t('setup_domain_others', { n: others });
}

/** Other projects that hold the same name: two projects can share one (docs/spec-approval-effects.md, "Notes for the build"). */
function sharedName(step: SetupStep): string[] {
	return step.rows.filter((row) => row.pattern === step.pattern).map((row) => t('appr_domain_shared', { project: row.project_name }));
}

export function domainFacts(step: SetupStep): string[] {
	return [...sharedName(step), domainFact(step)];
}

/** Every line a policy step adds besides the images. `projects` are the slugs to show. */
export function policyFacts(step: SetupStep, projects: string[]): string[] {
	const facts = projects.map((project) => t('setup_policy_project', { project }));
	if (step.edge) facts.push('edge = true');
	if (step.edge_starts && isOpenStep(step)) facts.push(t('setup_edge_starts'));
	return facts;
}

/** The wide-pattern warning, or null. */
export function wideWarning(pattern: string): string {
	return t(pattern.includes('*') ? 'setup_wide_wildcard' : 'setup_wide_owner', { pattern });
}

/** The result line of a step that has run, or null while it is open. */
export function stepResult(step: SetupStep): string | null {
	switch (step.state) {
		case 'done':
			return t('envset_done');
		case 'already':
			return t('setup_already');
		case 'skipped':
			return step.message ?? t('setup_skipped');
		case 'needs_root':
			return t('setup_needs_root');
		case 'failed':
			return step.message ? t('setup_failed_why', { message: step.message }) : t('setup_failed');
		default:
			return null;
	}
}
