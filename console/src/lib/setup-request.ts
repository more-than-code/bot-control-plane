/**
 * The setup page (api-v1 v1.76, docs/spec-setup-requests.md). An agent proposed the steps that put a project on a
 * host; the person who asked reviews every step here, can untick any, and approves them with one tap. Every sentence
 * on the page is written here from the stored values, never by the agent; the agent's note is plain text. Anything
 * unexpected in the page data fails closed (null).
 */
import { t, type TextKey } from '$lib/i18n';
import { boundedText, isRequestId, UUID } from '$lib/request-shape';

export const SETUP_STEPS = ['create_project', 'host_access', 'domain', 'host_policy'] as const;
export type SetupStepName = (typeof SETUP_STEPS)[number];

export const STEP_STATES = ['proposed', 'already', 'done', 'skipped', 'failed', 'needs_root'] as const;
export type SetupStepState = (typeof STEP_STATES)[number];

const STATES = ['pending', 'approved', 'declined', 'expired'] as const;
export type SetupState = (typeof STATES)[number];

export type SetupPolicy = { edge: boolean; images: string[]; projects: string[] };

export type SetupStep = {
	step: SetupStepName;
	state: SetupStepState;
	error_code: string | null;
	message: string | null;
	/** What the step asks for. */
	level: string | null;
	pattern: string | null;
	images: string[];
	project: string | null;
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
};

export type SetupHost = { id: string; name: string; status: string; agent_version: string };

export type SetupRequest = {
	state: SetupState;
	org_id: string;
	org_name: string;
	project_id: string | null;
	project_name: string;
	project_slug: string;
	host: SetupHost | null;
	/** The agent's note. Plain text only: render it as text, never as HTML or a link. */
	reason: string;
	expires_at: string;
	steps: SetupStep[];
};

/** What the page shows: the steps with Approve, the outcome, or one problem. */
export type SetupView = 'form' | 'approved' | 'declined' | 'expired' | 'missing' | 'invalid' | 'error';

/** The page's own sentences, as text keys: the page and the actions say them with `t()`, a load never does. */
export const SETUP_TEXT = {
	approved: 'setup_approved',
	declined: 'req_was_declined',
	declinedNow: 'setup_declined_now',
	expired: 'setup_expired',
	missing: 'setup_missing',
	invalid: 'req_invalid',
	safety: 'setup_safety',
	retry: 'setup_retry',
	noProject: 'setup_no_project',
	rootNote: 'setup_root_note'
} as const satisfies Record<string, TextKey>;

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

function stepOf(value: unknown): SetupStep | null {
	const rec = record(value);
	if (!rec) return null;
	const step = rec.step;
	const state = rec.state;
	if (typeof step !== 'string' || !(SETUP_STEPS as readonly string[]).includes(step)) return null;
	if (typeof state !== 'string' || !(STEP_STATES as readonly string[]).includes(state)) return null;
	const detail = record(rec.detail) ?? {};
	const now = record(rec.now) ?? {};
	const error_code = optionalText(rec, 'error_code', 64);
	const message = optionalText(rec, 'message', 1000);
	const level = optionalText(detail, 'level', 16);
	const pattern = optionalText(detail, 'pattern', 253);
	const project = optionalText(detail, 'project', 80);
	const snippet = optionalText(detail, 'snippet', 4000) ?? optionalText(now, 'snippet', 4000);
	const images = stringList(detail.images, 8);
	const reason = optionalText(now, 'reason', 500);
	const current_level = optionalText(now, 'current_level', 16);
	const domain = optionalText(now, 'domain', 253);
	const name = optionalText(now, 'name', 253);
	const wide = stringList(now.wide, 8);
	const adds = policyOf(now.adds);
	const rowsRaw = now.rows == null ? [] : now.rows;
	if (!Array.isArray(rowsRaw) || rowsRaw.length > 64) return null;
	const rows: SetupStep['rows'] = [];
	for (const row of rowsRaw) {
		const r = record(row);
		const project_name = r ? boundedText(r, 'project_name', 200) : null;
		const rowPattern = r ? boundedText(r, 'pattern', 253) : null;
		if (project_name == null || rowPattern == null) return null;
		rows.push({ project_name, pattern: rowPattern });
	}
	for (const v of [error_code, message, level, pattern, project, snippet, reason, current_level, domain, name]) {
		if (v === undefined) return null;
	}
	if (!images || !wide || adds === undefined) return null;
	return {
		step: step as SetupStepName,
		state: state as SetupStepState,
		error_code: error_code ?? null,
		message: message ?? null,
		level: level ?? null,
		pattern: pattern ?? null,
		images,
		project: project ?? null,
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
		wide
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
	return { id, name, status, agent_version };
}

/** `GET /v1/setup-requests/{id}/page`. Anything unexpected is null (fail closed). */
export function parseSetupRequest(payload: unknown): SetupRequest | null {
	const rec = record(payload);
	if (!rec) return null;
	const state = boundedText(rec, 'state', 16);
	const org_id = boundedText(rec, 'org_id', 36);
	const org_name = boundedText(rec, 'org_name', 200);
	const project_id = optionalText(rec, 'project_id', 36);
	const project_name = boundedText(rec, 'project_name', 200);
	const project_slug = boundedText(rec, 'project_slug', 80);
	const reason = boundedText(rec, 'reason', 1000);
	const expires_at = boundedText(rec, 'expires_at', 64);
	const host = hostOf(rec.host);
	if (!state || !(STATES as readonly string[]).includes(state)) return null;
	if (!org_id || !UUID.test(org_id) || org_name == null || project_name == null || project_slug == null) return null;
	if (project_id === undefined || (project_id !== null && !UUID.test(project_id))) return null;
	if (reason == null || !expires_at || host === undefined || !Array.isArray(rec.steps) || rec.steps.length > SETUP_STEPS.length) return null;
	const steps: SetupStep[] = [];
	for (const raw of rec.steps) {
		const step = stepOf(raw);
		if (!step) return null;
		steps.push(step);
	}
	return { state: state as SetupState, org_id, org_name, project_id, project_name, project_slug, host, reason, expires_at, steps };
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

/** A whole sentence for each access level, so each language can word it its own way. */
function byLevel<K extends TextKey>(level: string | null, keys: { deploy: K; metrics: K; none: K }): K {
	return level === 'deploy' ? keys.deploy : level === 'metrics' ? keys.metrics : keys.none;
}

/** The page heading: "Set up Tutored Ops on bot-ops-vm". */
export function setupTitle(request: Pick<SetupRequest, 'project_name' | 'host'>): string {
	return request.host
		? t('setup_title_host', { project: request.project_name, host: request.host.name })
		: t('setup_title_project', { project: request.project_name });
}

/** One plain sentence per step, written from the stored values. */
export function stepSentence(step: SetupStep, request: Pick<SetupRequest, 'project_name' | 'org_name' | 'host'>): string {
	const host = request.host?.name ?? t('net_the_host');
	switch (step.step) {
		case 'create_project':
			return t('setup_create', { project: request.project_name, org: request.org_name });
		case 'host_access':
			return t(byLevel(step.level, { deploy: 'setup_give_deploy', metrics: 'setup_give_metrics', none: 'setup_give_none' }), { host });
		case 'domain':
			return t('setup_assign', { name: step.name ?? step.pattern ?? '' });
		case 'host_policy':
			return t('setup_allow', { host });
	}
}

/** The facts under a step's sentence: what it changes and what is there now. */
export function stepFacts(step: SetupStep, request: Pick<SetupRequest, 'project_slug'>): string[] {
	switch (step.step) {
		case 'create_project':
			return [t('setup_slug', { slug: request.project_slug })];
		case 'host_access':
			return [t(byLevel(step.current_level, { deploy: 'setup_now_deploy', metrics: 'setup_now_metrics', none: 'setup_now_none' }))];
		case 'domain': {
			const others = step.rows.length;
			return others === 0 ? [t('setup_domain_empty')] : [t('setup_domain_others', { n: others })];
		}
		case 'host_policy': {
			const facts: string[] = [];
			if (step.project) facts.push(t('setup_policy_project', { project: step.project }));
			if (step.edge) facts.push('edge = true');
			return facts;
		}
	}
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
