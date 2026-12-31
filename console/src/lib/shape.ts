import type {
	AgentUpgrade,
	AgentUpgradeState,
	CatalogAction,
	CatalogEntry,
	CatalogGrant,
	CatalogGrantAction,
	CatalogPreview,
	Changer,
	CreatedInvite,
	DeviceView,
	EnrollRequestView,
	EnvSet,
	EnvSetKey,
	Grant,
	EdgeStatus,
	HostEdgePolicy,
	HostPrivatePorts,
	Health,
	HealthCheck,
	HealthHistoryPoint,
	BuiltInSwitch,
	BuiltInSwitches,
	Host,
	HostSpecs,
	HostPrograms,
	HostStatus,
	ImageDeploy,
	ImageFileMount,
	ImageHealthPolicy,
	ImageHealthcheck,
	ImageLogging,
	ImageLogs,
	ImageOutcome,
	ImagePort,
	ImageRestart,
	ImageSpec,
	ImageState,
	ImageStatus,
	ImageVolume,
	ImageWorkload,
	AccessLevel,
	HostAccess,
	HostAccessSummary,
	Org,
	OrgMember,
	OrgRole,
	Role,
	Invite,
	InviteLookup,
	Member,
	PendingConfirmation,
	ProbeView,
	ProcessItem,
	ProcessSample,
	ProgramLogs,
	ProgramSpec,
	ProgramStatus,
	Project,
	ProjectFile,
	ProjectFileContent,
	ProjectService,
	Registry,
	ServiceSummary,
	SharedNetwork,
	OauthRequest,
	SnapshotView,
	User
} from './api-types';
import type { ListedUser } from '@more-than-code/product-kit-web/users';
import { CATALOG_NAME, ENV_KEY, GRANT_ACTIONS, RUN_AS, SPEC_HASH } from './catalog';
import {
	cleanFileTarget,
	cleanImageUser,
	cleanVolumeTarget,
	fileTargetNests,
	isConfirmationId,
	isDeployFailureAction,
	isFileName,
	isRegistryHost,
	isSetName,
	isSharedNetworkName,
	isUnhealthyAction,
	redactAssignments,
	SHARED_NETWORKS_MAX
} from './image-spec';
import { DIGEST_PATTERN, TAG_PATTERN } from './image-tags';
import { stripAnsi } from './ansi';
import { isOrgRole, isRole } from './roles';
import { knownCode, knownKind, knownOutcome, STEPS, type ActivityDay, type OwnActivityDay, type Step, type UserProgress } from './user-activity';
import { acceptedInviteUrl, acceptedMcpUrl, acceptedServerUrl, consentRedirect, isOauthRequestId, isUuid } from './validate';

const CONTROL = /[\u0000-\u001F\u007F]/;
const CONTROL_ALL = new RegExp(CONTROL.source, 'g');
/** Catalog command, dir, args, and env values forbid NUL and newline. A tab is kept. */
const LINE_BREAK = /[\u0000\n\r]/;
const PATH_MAX_BYTES = 512;
const utf8 = new TextEncoder();

export function isRecord(value: unknown): value is Record<string, unknown> {
	return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function text(value: unknown, max: number): string | null {
	if (typeof value !== 'string' || value.length > max || CONTROL.test(value)) return null;
	return value;
}

export function optionalText(value: unknown, max: number): string | null | undefined {
	if (value == null) return null;
	const parsed = text(value, max);
	return parsed === null ? undefined : parsed;
}

/** Absent is null. A non-integer is malformed. An out-of-range integer is kept so the editor can show it. */
function optionalInt(value: unknown): number | null | undefined {
	if (value == null) return null;
	if (typeof value !== 'number' || !Number.isInteger(value)) return undefined;
	return value;
}

/** Health-check and probe paths are capped at 512 bytes (api-v1 v1.0.1 §7). */
function optionalPath(value: unknown): string | null | undefined {
	if (value == null) return null;
	if (typeof value !== 'string' || CONTROL.test(value) || utf8.encode(value).byteLength > PATH_MAX_BYTES) return undefined;
	return value;
}

/** Keep the text. A tab becomes a space and every other control character U+FFFD. Over the cap, end with an ellipsis inside the cap. */
export function displayText(value: string, max: number): string {
	const cleaned = value.replaceAll('\t', ' ').replace(CONTROL_ALL, '\uFFFD');
	if (cleaned.length <= max) return cleaned;
	if (max <= 1) return '\u2026'.slice(0, max);
	return `${cleaned.slice(0, max - 1)}\u2026`;
}

/** A log line without terminal escape sequences, then shown like any other agent text. */
function logLine(value: string): string {
	return displayText(stripAnsi(value), LOG_LINE_MAX);
}

function optionalNumber(value: unknown): number | null | undefined {
	if (value == null) return null;
	if (typeof value !== 'number' || !Number.isFinite(value)) return undefined;
	return value;
}

export function timestamp(value: unknown): string | null {
	return text(value, 64);
}

export function parseUser(value: unknown): User | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 200);
	if (!id || !isUuid(id) || name === null) return null;
	const email = text(value.email, 254) ?? '';
	const avatar = optionalText(value.avatar_url, 2000);
	if (avatar === undefined) return null;
	return { id, email, name, avatar_url: avatar };
}

/** The open unlock of a protected project (api-v1 v1.103). Its name is the app's own word: shown, never trusted. */
function parseUnlock(value: unknown): Project['unlock'] {
	const until = isRecord(value) ? timestamp(value.until) : null;
	if (!isRecord(value) || !until) return null;
	return { until, client_name: typeof value.client_name === 'string' ? displayText(value.client_name, 200) : '' };
}

function parseSwitch(value: unknown): BuiltInSwitch | null {
	if (!isRecord(value) || typeof value.on !== 'boolean') return null;
	return { on: value.on, off_at: value.on ? null : (timestamp(value.off_at) ?? null), off_by: typeof value.off_by === 'string' ? displayText(value.off_by, 200) : '' };
}

/** All three or none: a page then offers no switch. */
function parseBuiltIn(value: unknown): BuiltInSwitches | null {
	if (!isRecord(value)) return null;
	const [database_jobs, file_copy, web] = [value.database_jobs, value.file_copy, value.web].map(parseSwitch);
	return database_jobs && file_copy && web ? { database_jobs, file_copy, web } : null;
}

export function parseProject(value: unknown): Project | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 80);
	const slug = text(value.slug, 120);
	const created_at = timestamp(value.created_at);
	if (!id || !isUuid(id) || !name || !slug || !created_at || !isRole(value.role)) return null;
	if (!/^[a-z0-9-]+$/.test(slug)) return null;
	// api-v1 v1.24: an older API sends neither key. A present bad value drops the project.
	const org_id = value.org_id == null ? null : text(value.org_id, 36);
	if (org_id === null && value.org_id != null) return null;
	if (org_id !== null && !isUuid(org_id)) return null;
	if (value.via != null && value.via !== 'member' && value.via !== 'org' && value.via !== 'visibility') return null;
	const via = value.via ?? 'member';
	// Private unless the API says otherwise.
	const visibility = value.visibility === 'org_view' ? 'org_view' : 'private';
	// api-v1 v1.37 item 4: header text only, so a missing or odd name is no name, not a lost project.
	const org_name = text(value.org_name, 80) || null;
	return { id, name, slug, role: value.role, created_at, org_id, via, visibility, org_name, protected: value.protected === true, unlock: parseUnlock(value.unlock), built_in: parseBuiltIn(value.built_in) };
}

/** The agent slug grammar (api-v1 v1.24 item 1). */
const ORG_SLUG = /^[a-z0-9][a-z0-9-]{0,63}$/;
/** The unique name's form (api-v1 v1.85, the kit's `server/handle`). */
const ORG_HANDLE = /^[a-z0-9]+(-[a-z0-9]+)*$/;

export function parseOrg(value: unknown): Org | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 80);
	const slug = text(value.slug, 64);
	const created_at = timestamp(value.created_at);
	if (!id || !isUuid(id) || !name || !slug || !ORG_SLUG.test(slug) || !created_at || !isOrgRole(value.role)) return null;
	// Missing (an older API) or odd is no unique name, not a lost organization.
	const handle = text(value.handle, 39);
	return { id, name, slug, handle: handle && ORG_HANDLE.test(handle) ? handle : null, role: value.role, personal: value.personal === true, created_at };
}

/** What the person's own account is called (api-v1 v1.131). Null from an older API, for the demo's visitor and when odd. */
function parseAccount(value: unknown): Org['account'] {
	const name = isRecord(value) ? text(value.name, 254) : null;
	return isRecord(value) && name ? { name, github: value.github === true } : null;
}

/** An email the API may leave out (api-v1 v1.126): null when it did, undefined when it is odd. */
function memberEmail(value: unknown): string | null | undefined {
	return value == null ? null : text(value, 254) || undefined;
}

export function parseOrgMember(value: unknown): OrgMember | null {
	if (!isRecord(value)) return null;
	const user_id = text(value.user_id, 36);
	const email = memberEmail(value.email);
	const name = text(value.name, 200);
	const added_at = timestamp(value.added_at);
	if (!user_id || !isUuid(user_id) || email === undefined || name === null || !added_at || !isOrgRole(value.role)) return null;
	return { user_id, email, name, avatar_url: memberPicture(value.avatar_url), role: value.role, added_at };
}

/** The switch for emails about host problems (api-v1 v1.95); `available` is whether this server sends them. */
export type ProblemEmails = { available: boolean; on: boolean };

export function parseProblemEmails(value: unknown): ProblemEmails | null {
	if (!isRecord(value) || typeof value.available !== 'boolean' || typeof value.on !== 'boolean') return null;
	return { available: value.available, on: value.on };
}

/**
 * The session. A project or org that does not parse (an unknown role, a bad id) is left out: one bad
 * item must not sign the user out of everything. A missing `orgs` (an API before v1.24) is no orgs.
 */
export function parseMe(payload: unknown): { user: User; projects: Project[]; orgs: Org[]; agentServerUrl: string | null; mcpUrl: string | null; problemEmails: ProblemEmails | null; language: string | null; owner: boolean; reports: boolean; reportPictures: boolean; assistant: boolean; assistantActions: boolean } | null {
	if (!isRecord(payload)) return null;
	const user = parseUser(payload.user);
	if (!user || !Array.isArray(payload.projects)) return null;
	const projects = payload.projects.map(parseProject).filter((project): project is Project => project != null);
	// A missing or malformed `orgs` (an API before v1.24) is no orgs, not a lost session.
	const rawOrgs: unknown[] = Array.isArray(payload.orgs) ? payload.orgs : [];
	const account = parseAccount(payload.account);
	const orgs = rawOrgs.map(parseOrg).filter((org): org is Org => org != null).map((org) => (org.personal ? { ...org, account } : org));
	// api-v1 v1.71: the enrol server URL. Missing (an older API) or not safe in a shell command is null.
	const agentServerUrl = typeof payload.agent_server_url === 'string' ? acceptedServerUrl(payload.agent_server_url) : null;
	// api-v1 v1.108: the MCP address. Missing, empty or not safe in a shell command is null.
	const mcpUrl = typeof payload.mcp_url === 'string' ? acceptedMcpUrl(payload.mcp_url) : null;
	return { user, projects, orgs, agentServerUrl, mcpUrl, problemEmails: parseProblemEmails(payload.problem_emails), language: text(payload.language, 10) || null, owner: payload.owner === true, reports: isRecord(payload.reports) && payload.reports.available === true, reportPictures: isRecord(payload.reports) && payload.reports.available === true && payload.reports.pictures === true, assistant: isRecord(payload.assistant) && payload.assistant.available === true, assistantActions: isRecord(payload.assistant) && payload.assistant.available === true && payload.assistant.actions === true };
}

const count = (value: unknown): number => (typeof value === 'number' && Number.isInteger(value) && value > 0 ? value : 0);
const records = (value: unknown): Record<string, unknown>[] => (Array.isArray(value) ? value.filter(isRecord) : []);

/** How far an account got (api-v1 v1.113). Null from an API without it. */
function parseProgress(value: unknown): UserProgress | null {
	if (!isRecord(value) || !Array.isArray(value.reached)) return null;
	const { reached, problem } = value;
	const lastAt = isRecord(problem) ? timestamp(problem.last_at) : null;
	const parsed = !isRecord(problem) || !lastAt ? null : { count: Math.max(count(problem.count), 1), lastAt };
	return {
		reached: STEPS.filter((step) => reached.includes(step)),
		hosts: count(value.hosts),
		deploysOk: count(value.deploys_ok),
		lastActiveAt: timestamp(value.last_active_at),
		problem:
			!parsed || !isRecord(problem)
				? null
				: problem.kind === 'refused'
					? { kind: 'refused', ...parsed, action: knownKind(problem.action), code: knownCode(problem.error_code) }
					: { kind: 'deploy_failed', ...parsed, outcome: knownOutcome(problem.outcome) }
	};
}

/** An account on the owner's pages, with how far it got. */
export type ServerUser = ListedUser & { id: string; progress: UserProgress | null };

/** One account on the Users page (api-v1 v1.98). */
function parseListedUser(value: unknown): ServerUser | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const joinedAt = timestamp(value.joined_at);
	if (!id || !isUuid(id) || !joinedAt) return null;
	const shown = (field: unknown, max: number) => (typeof field === 'string' ? displayText(field, max) : '');
	return {
		id,
		name: shown(value.name, 200),
		email: shown(value.email, 254),
		joinedAt,
		lastUsedAt: timestamp(value.last_used_at),
		owner: value.owner === true,
		you: value.you === true,
		verified: value.verified !== false,
		blocked: value.blocked === true,
		progress: parseProgress(value.progress)
	};
}

export type UserListing = { users: ServerUser[]; total: number };

/** `GET /v1/users`: the newest accounts, and how many there are in all. */
export function parseUserListing(payload: unknown): UserListing | null {
	if (!isRecord(payload) || !Array.isArray(payload.users) || typeof payload.total !== 'number') return null;
	return { users: payload.users.map(parseListedUser).filter((user): user is ServerUser => user != null), total: payload.total };
}

const ACTIVITY_COUNTS = ['orgs', 'projects', 'hosts', 'hosts_online', 'services', 'deploys_ok', 'deploys_failed', 'agents'] as const;
export type ActivityProject = { name: string; org: string; role: Role | null; hosts: number; services: number; madeAt: string; deleted: boolean };
export type UserActivity = {
	user: ServerUser & { progress: UserProgress };
	stepDates: Partial<Record<Step, string>>;
	agents: string[];
	counts: Record<(typeof ACTIVITY_COUNTS)[number], number>;
	projects: ActivityProject[];
	days: ActivityDay[];
};

/** `GET /v1/users/{id}/activity` (api-v1 v1.113). */
export function parseUserActivity(payload: unknown): UserActivity | null {
	if (!isRecord(payload) || !isRecord(payload.counts) || !isRecord(payload.step_dates)) return null;
	const { counts, step_dates: dates } = payload;
	const user = parseListedUser(payload.user);
	if (!user?.progress) return null;
	const shown = (field: unknown, max: number) => (typeof field === 'string' ? displayText(field, max) : '');
	return {
		user: { ...user, progress: user.progress },
		stepDates: Object.fromEntries(STEPS.flatMap((step) => timestamp(dates[step]) ? [[step, timestamp(dates[step])]] : [])),
		agents: Array.isArray(payload.agents) ? payload.agents.map((name) => shown(name, 60)).filter(Boolean) : [],
		counts: Object.fromEntries(ACTIVITY_COUNTS.map((key) => [key, count(counts[key])])) as UserActivity['counts'],
		projects: records(payload.projects).map((row) => ({
			name: shown(row.name, 200),
			org: shown(row.org, 200),
			role: isRole(row.role) ? row.role : null,
			hosts: count(row.hosts),
			services: count(row.services),
			madeAt: timestamp(row.made_at) ?? '',
			deleted: row.deleted === true
		})),
		days: records(payload.days).map((row) => ({
			day: text(row.day, 10) ?? '',
			events: records(row.events).map((event) => ({
				kind: knownKind(event.kind),
				count: count(event.count),
				failed: count(event.failed),
				via: Array.isArray(event.via) ? event.via.filter((via): via is string => typeof via === 'string') : []
			}))
		}))
	};
}

/** `GET /v1/me/activity` (api-v1 v1.123): what the person did, by day. A project without a usable id or name is left out. */
export function parseOwnActivity(payload: unknown): OwnActivityDay[] | null {
	if (!isRecord(payload) || !Array.isArray(payload.days)) return null;
	return records(payload.days).map((row) => ({
		day: text(row.day, 10) ?? '',
		events: records(row.events).map((event) => {
			const project = isRecord(event.project) ? event.project : {};
			const id = text(project.id, 36);
			const name = typeof project.name === 'string' ? displayText(project.name, 200) : '';
			return {
				kind: knownKind(event.kind),
				count: count(event.count),
				via: Array.isArray(event.via) ? event.via.filter((via): via is string => typeof via === 'string') : [],
				project: id && isUuid(id) && name ? { id, name } : null
			};
		})
	}));
}

/** A member's picture (api-v1 v1.123). A missing or odd one is no picture, not a lost member; the kit's `Avatar` checks the address. */
const memberPicture = (value: unknown) => optionalText(value, 2000) || null;

export function parseMember(value: unknown): Member | null {
	if (!isRecord(value)) return null;
	const user_id = text(value.user_id, 36);
	const email = memberEmail(value.email);
	const name = text(value.name, 200);
	const created_at = timestamp(value.created_at);
	if (!user_id || !isUuid(user_id) || email === undefined || name === null || !created_at || !isRole(value.role)) return null;
	const seen = typeof value.has_passkey === 'boolean' ? { has_passkey: value.has_passkey, can_change: value.can_change === true } : {};
	return { user_id, email, name, avatar_url: memberPicture(value.avatar_url), role: value.role, created_at, outside: value.outside === true, ...seen };
}

/**
 * Who can change a project, from the first page of `GET /v1/projects/{id}/members` for its owners (api-v1 v1.103): the
 * members who can, then the organization's owners and admins who are not members. Null when the API sent no such list.
 */
export function parseChangers(payload: unknown): Changer[] | null {
	const list = parseListPayload(payload);
	if (!list || !isRecord(payload) || !Array.isArray(payload.org_admins)) return null;
	const out: Changer[] = [];
	for (const raw of list.raw) {
		const member = parseMember(raw);
		if (member?.can_change && member.email) out.push({ user_id: member.user_id, email: member.email, name: member.name, role: member.role, org: false, has_passkey: member.has_passkey === true });
	}
	for (const raw of payload.org_admins) {
		if (!isRecord(raw) || !isOrgRole(raw.org_role)) continue;
		const user_id = text(raw.user_id, 36);
		const email = text(raw.email, 254);
		const name = text(raw.name, 200);
		if (!user_id || !isUuid(user_id) || !email || name === null) continue;
		const known = out.find((row) => row.user_id === user_id);
		// A viewer member who runs the organization can change the project through it.
		if (!known) out.push({ user_id, email, name, role: raw.org_role, org: true, has_passkey: raw.has_passkey === true });
	}
	return out;
}

const HOST_STATUS = new Set<HostStatus>(['online', 'offline', 'asleep', 'revoked']);
export const isHostStatus = (value: unknown): value is HostStatus => typeof value === 'string' && HOST_STATUS.has(value as HostStatus);

/** api-v1 v1.110. An odd field is null and never fails the host. */
const HOST_PROVIDERS = ['aws', 'gcp', 'azure', 'alibaba', 'other'] as const;
const HOST_REGION = /^[a-z0-9-]{1,64}$/;

function parseHostSpecs(value: unknown): HostSpecs | null {
	if (!isRecord(value)) return null;
	const line = (field: unknown) => text(field, 256) || null;
	const count = (field: unknown) => (typeof field === 'number' && Number.isSafeInteger(field) && field > 0 ? field : null);
	return {
		machine: line(value.machine),
		cpu_model: line(value.cpu_model),
		cpus: count(value.cpus),
		cpu_mhz: count(value.cpu_mhz),
		memory_bytes: count(value.memory_bytes),
		os_name: line(value.os_name),
		kernel: line(value.kernel),
		provider: HOST_PROVIDERS.find((known) => known === value.provider) ?? null,
		region: typeof value.region === 'string' && HOST_REGION.test(value.region) ? value.region : null,
		place: parseHostPlace(value.place)
	};
}

function parseHostPlace(value: unknown): HostSpecs['place'] {
	if (!isRecord(value)) return null;
	const city = text(value.city, 80);
	const country = text(value.country, 2);
	return city && country && /^[A-Z]{2}$/.test(country) ? { city, country } : null;
}

export function parseHost(value: unknown): Host | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 80);
	const node_type = text(value.node_type, 80);
	const os = text(value.os, 80);
	const arch = text(value.arch, 80);
	const enrolled_at = timestamp(value.enrolled_at);
	const agent_version = optionalText(value.agent_version, 80);
	const last_seen_at = optionalText(value.last_seen_at, 64);
	const revoked_at = optionalText(value.revoked_at, 64);
	// api-v1 v1.40. Absent (an older API) is null.
	const archived_at = optionalText(value.archived_at, 64);
	const org_id = optionalUuid(value.org_id);
	if (!id || !isUuid(id) || !name || !enrolled_at || org_id === undefined) return null;
	if (node_type === null || os === null || arch === null) return null;
	if (typeof value.always_on !== 'boolean') return null;
	if (typeof value.status !== 'string' || !HOST_STATUS.has(value.status as HostStatus)) return null;
	if (agent_version === undefined || last_seen_at === undefined || revoked_at === undefined || archived_at === undefined) return null;
	const access_level = hostAccessLevel(value);
	if (access_level === undefined) return null;
	const access = hostAccessList(value.access);
	if (access === undefined) return null;
	// `programs.projects` names other projects: the API sends it to org owners and admins only and null to
	// everyone else (api-v1 v1.24 item 1, amended), so the console shows it whenever it is present.
	const programs = parseProgramsField(value);
	const { latest_agent_version, update_available } = agentUpdateHint(value);
	// api-v1 v1.48. A hint like the update hint: a missing or odd value never fails the host.
	const agent_upgrade_allowed = value.agent_upgrade_allowed === true;
	const agent_upgrade = parseAgentUpgrade(value.agent_upgrade);
	return {
		id,
		org_id,
		name,
		node_type,
		os,
		arch,
		always_on: value.always_on,
		agent_version,
		status: value.status as HostStatus,
		last_seen_at,
		enrolled_at,
		revoked_at,
		archived_at,
		access_level,
		access,
		programs,
		latest_agent_version,
		update_available,
		agent_upgrade_allowed,
		agent_upgrade,
		edge: parseEdgeSummary(value.edge),
		specs: parseHostSpecs(value.specs),
		ssh_session: typeof value.ssh_session === 'string' && isUuid(value.ssh_session) ? value.ssh_session : null
	};
}

const UPGRADE_STATES = new Set<AgentUpgradeState>(['started', 'running', 'succeeded', 'rolled_back', 'failed', 'unknown']);
const UPGRADE_REASON = /^[a-z0-9_]{1,64}$/;

/**
 * One agent upgrade row (api-v1 v1.48 item 3), or null when it is missing or not that shape. A reason that is
 * not a plain token is dropped, never shown.
 */
export function parseAgentUpgrade(value: unknown): AgentUpgrade | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const from = optionalText(value.from, 80);
	const to = text(value.to, 20);
	const started_at = timestamp(value.started_at);
	const finished_at = value.finished_at == null ? null : timestamp(value.finished_at);
	const by = isRecord(value.started_by) ? value.started_by : null;
	const byId = by ? text(by.id, 36) : null;
	const byName = by ? optionalText(by.name, 200) : null;
	if (!id || !isUuid(id) || from === undefined || !to || !AGENT_VERSION.test(to) || !started_at) return null;
	if (typeof value.state !== 'string' || !UPGRADE_STATES.has(value.state as AgentUpgradeState)) return null;
	const reason = typeof value.reason === 'string' && UPGRADE_REASON.test(value.reason) ? value.reason : null;
	return {
		id,
		from: from ?? '',
		to,
		state: value.state as AgentUpgradeState,
		reason,
		started_by: { id: byId && isUuid(byId) ? byId : '', name: byName ?? '' },
		started_at,
		finished_at
	};
}

const AGENT_VERSION = /^\d{1,9}\.\d{1,9}\.\d{1,9}$/;

/**
 * api-v1 v1.34 item 2. A hint, so a missing or odd value never fails the host: `latest_agent_version` is an X.Y.Z
 * string or null, and `update_available` is true only when the API says true and names that version.
 */
function agentUpdateHint(value: Record<string, unknown>): { latest_agent_version: string | null; update_available: boolean } {
	const latest = typeof value.latest_agent_version === 'string' && AGENT_VERSION.test(value.latest_agent_version) ? value.latest_agent_version : null;
	return { latest_agent_version: latest, update_available: latest !== null && value.update_available === true };
}

function isAccessLevel(value: unknown): value is AccessLevel {
	return value === 'metrics' || value === 'deploy';
}

/**
 * `access_level` (api-v1 v1.24), or null in an org-scoped view or when the key is missing. The v1.24
 * mirrors `relation` and `share_level` were removed in v1.26 and are not read. A bad value fails the host.
 */
function hostAccessLevel(value: Record<string, unknown>): AccessLevel | null | undefined {
	if (value.access_level == null) return null;
	return isAccessLevel(value.access_level) ? value.access_level : undefined;
}

/** At most this many access rows per host are kept; more is not a list the console can show. */
const ACCESS_CAP = 500;

function parseAccessSummary(value: unknown): HostAccessSummary | null {
	if (!isRecord(value)) return null;
	const project_id = text(value.project_id, 36);
	const project_name = text(value.project_name, 80);
	if (!project_id || !isUuid(project_id) || !project_name || !isAccessLevel(value.level)) return null;
	return { project_id, project_name, level: value.level };
}

/** Missing or null: not an org admin's view (null). A present list that is not one fails the host. A bad row is left out. */
function hostAccessList(value: unknown): HostAccessSummary[] | null | undefined {
	if (value == null) return null;
	if (!Array.isArray(value) || value.length > ACCESS_CAP) return undefined;
	return value.map(parseAccessSummary).filter((row): row is HostAccessSummary => row != null);
}

/** `GET /v1/hosts/{id}/access` row. */
export function parseHostAccess(value: unknown): HostAccess | null {
	const summary = parseAccessSummary(value);
	if (!summary || !isRecord(value)) return null;
	const granted_by = optionalUuid(value.granted_by);
	const granted_at = optionalText(value.granted_at, 64);
	if (granted_by === undefined || granted_at === undefined) return null;
	return { ...summary, granted_by, granted_at };
}

/**
 * A missing key or null is "no policy". A present object that does not parse is also
 * "no policy": the host stays on the page, and the catalog treats programs as absent.
 */
function parseProgramsField(value: Record<string, unknown>): HostPrograms | null {
	if (!Object.hasOwn(value, 'programs') || value.programs == null) return null;
	return parseHostPrograms(value.programs);
}

/** Above this, the list is not a policy the console can offer. The host is kept with programs null. */
const RUN_AS_LIST_CAP = 256;
const POLICY_HASH_MAX = 4096;

export function parseHostPrograms(value: unknown): HostPrograms | null {
	if (!isRecord(value) || typeof value.enabled !== 'boolean' || typeof value.allow_shell !== 'boolean') return null;
	if (!Array.isArray(value.run_as) || value.run_as.length > RUN_AS_LIST_CAP) return null;
	const run_as: string[] = [];
	for (const item of value.run_as) {
		if (typeof item !== 'string' || item === 'root' || !RUN_AS.test(item)) return null;
		run_as.push(item);
	}
	if (typeof value.policy_hash !== 'string' || value.policy_hash.length === 0 || value.policy_hash.length > POLICY_HASH_MAX) return null;
	if (LINE_BREAK.test(value.policy_hash)) return null;
	const images = reportedBool(value, 'images');
	const docker = reportedBool(value, 'docker');
	const files = reportedBool(value, 'files');
	const logging = reportedBool(value, 'logging');
	const health_policy = reportedBool(value, 'health_policy');
	const secrets = reportedBool(value, 'secrets');
	const env_hash = reportedBool(value, 'env_hash');
	if (images === null || docker === null || files === null || logging === null || health_policy === null || secrets === null || env_hash === null) return null;
	const projects = parseAllowlist(value);
	if (projects === undefined) return null;
	const shared_networks = parseSharedNetworks(value);
	if (shared_networks === undefined) return null;
	const listed = Object.hasOwn(value, 'project_listed') ? value.project_listed : null;
	if (listed !== null && typeof listed !== 'boolean') return null;
	const edge = parseEdgePolicy(value.edge);
	if (edge === undefined) return null;
	const private_ports = parsePrivatePorts(value.private_ports);
	if (private_ports === undefined) return null;
	return {
		enabled: value.enabled,
		run_as,
		allow_shell: value.allow_shell,
		policy_hash: value.policy_hash,
		images,
		docker,
		files,
		logging,
		health_policy,
		secrets,
		projects,
		project_listed: listed,
		shared_networks,
		env_hash,
		edge,
		private_ports
	};
}

/** `programs.private_ports` (api-v1 v1.83). Missing or null: an agent before agent-protocol v1.34 (null). */
function parsePrivatePorts(value: unknown): HostPrivatePorts | null | undefined {
	if (value == null) return null;
	if (!isRecord(value) || typeof value.interface !== 'string' || typeof value.address !== 'string') return undefined;
	if (!/^([A-Za-z0-9][A-Za-z0-9_.-]{0,14})?$/.test(value.interface)) return undefined;
	if (value.address !== '' && !isIpv4Cidr(`${value.address}/32`)) return undefined;
	return { interface: value.interface, address: value.address };
}

/**
 * `programs.edge` (api-v1 v1.35, agent-protocol v1.15). Missing or null: an agent before 0.2.11 (null). A present
 * value that does not parse is not a policy (undefined), like the other `programs` keys.
 */
function parseEdgePolicy(value: unknown): HostEdgePolicy | null | undefined {
	if (value == null) return null;
	if (!isRecord(value) || typeof value.enabled !== 'boolean') return undefined;
	if (value.image == null || value.image === '') return { enabled: value.enabled, image: null };
	const image = text(value.image, 300);
	return image === null ? undefined : { enabled: value.enabled, image };
}

export const EDGE_STATUS: ReadonlySet<EdgeStatus> = new Set(['off', 'pending', 'applied', 'error']);

/** `edge` on a host read (api-v1 v1.35). A missing or odd value never fails the host. */
function parseEdgeSummary(value: unknown): Host['edge'] {
	if (!isRecord(value) || typeof value.enabled !== 'boolean' || !EDGE_STATUS.has(value.status as EdgeStatus)) return null;
	return { enabled: value.enabled, status: value.status as EdgeStatus, logs: value.logs === true };
}

/** api-v1 v1.25 item 2: at most 8 shared networks per host (an entry joins at most SHARED_NETWORKS_MAX). */
const HOST_SHARED_NETWORKS_CAP = 8;
const IPV4_CIDR = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/;

/**
 * Shape check only: the subnet is display text here. It is looser than the API's own check (host bits, private
 * ranges and prefix length are the API's and agent's business), so a value the API sent is never refused for those.
 */
function isIpv4Cidr(value: string): boolean {
	const match = IPV4_CIDR.exec(value);
	if (!match) return false;
	const octets = match.slice(1, 5).map(Number);
	return octets.every((octet) => octet <= 255) && Number(match[5]) <= 32;
}

/**
 * `programs.shared_networks` (api-v1 v1.25). Missing or null: the agent did not send it (null).
 * A present value that is not a valid list is not a policy (undefined), like the other `programs` keys.
 * `projects` is kept only when present (org owners and admins); a repeated slug is dropped, as in the allowlist.
 */
function parseSharedNetworks(value: Record<string, unknown>): SharedNetwork[] | null | undefined {
	if (!Object.hasOwn(value, 'shared_networks') || value.shared_networks == null) return null;
	const raw = value.shared_networks;
	if (!Array.isArray(raw) || raw.length > HOST_SHARED_NETWORKS_CAP) return undefined;
	const networks: SharedNetwork[] = [];
	for (const item of raw) {
		if (!isRecord(item) || typeof item.name !== 'string' || !isSharedNetworkName(item.name)) return undefined;
		if (typeof item.subnet !== 'string' || !isIpv4Cidr(item.subnet)) return undefined;
		if (networks.some((network) => network.name === item.name)) return undefined;
		const network: SharedNetwork = { name: item.name, subnet: item.subnet };
		if (Object.hasOwn(item, 'projects') && item.projects != null) {
			const members = parseAllowlist({ projects: item.projects });
			if (members == null) return undefined;
			network.projects = members;
		}
		networks.push(network);
	}
	return networks;
}

/** The agent sends at most 32 slugs (agent-protocol v1.12). */
const ALLOWLIST_CAP = 32;
const SLUG = /^[a-z0-9-]{1,80}$/;

/** Missing or null is unknown (null). A present list that is not slugs is not a policy (undefined). */
function parseAllowlist(value: Record<string, unknown>): string[] | null | undefined {
	if (!Object.hasOwn(value, 'projects') || value.projects == null) return null;
	if (!Array.isArray(value.projects) || value.projects.length > ALLOWLIST_CAP) return undefined;
	const slugs: string[] = [];
	for (const item of value.projects) {
		if (typeof item !== 'string' || !SLUG.test(item)) return undefined;
		// A repeated slug is dropped, not refused: refusing would null `programs` and read as "no programs".
		if (!slugs.includes(item)) slugs.push(item);
	}
	return slugs;
}

/** Missing or null is false. A present non-boolean is not a policy. */
function reportedBool(value: Record<string, unknown>, key: string): boolean | null {
	if (!Object.hasOwn(value, key) || value[key] == null) return false;
	return typeof value[key] === 'boolean' ? value[key] : null;
}

function inviteRole(value: unknown): Invite['role'] | null {
	if (value === 'admin' || value === 'viewer') return value;
	return null;
}

function boundedInt(value: unknown, min: number, max: number): number | null {
	if (typeof value !== 'number' || !Number.isInteger(value) || value < min || value > max) return null;
	return value;
}

/** List row. Extra fields, including token and url, are dropped. A bad field fails the row. */
export function parseInvite(value: unknown): Invite | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const created_by = text(value.created_by, 36);
	const created_at = timestamp(value.created_at);
	const expires_at = timestamp(value.expires_at);
	const role = inviteRole(value.role);
	const max_uses = boundedInt(value.max_uses, 1, 50);
	const uses = boundedInt(value.uses, 0, 50);
	const revoked_at = optionalText(value.revoked_at, 64);
	if (!id || !isUuid(id) || !created_by || !isUuid(created_by) || !created_at || !expires_at || !role) return null;
	if (max_uses == null || uses == null || uses > max_uses || revoked_at === undefined) return null;
	return { id, role, created_by, created_at, expires_at, max_uses, uses, revoked_at };
}

/** Create body. The plaintext token is checked, then only the url and role are kept. */
export function parseCreatedInvite(value: unknown, origin: string): CreatedInvite | null {
	const invite = parseInvite(value);
	if (!invite || !isRecord(value)) return null;
	const token = text(value.token, 43);
	if (!token) return null;
	const url = acceptedInviteUrl(token, value.url, origin);
	if (!url) return null;
	return { url, role: invite.role };
}

export function parseInviteLookup(value: unknown): InviteLookup | null {
	if (!isRecord(value)) return null;
	const project_id = text(value.project_id, 36);
	const project_name = text(value.project_name, 80);
	const role = inviteRole(value.role);
	if (!project_id || !isUuid(project_id) || !project_name || !role) return null;
	if (typeof value.already_member !== 'boolean') return null;
	return { project_id, project_name, role, already_member: value.already_member, org_name: text(value.org_name, 80) || null, joins_org: value.joins_org === true };
}

/** Accept can return the caller's current role, including owner. The redirect uses only the id. */
export function parseInviteAccept(value: unknown): { project_id: string } | null {
	if (!isRecord(value)) return null;
	const project_id = text(value.project_id, 36);
	if (!project_id || !isUuid(project_id) || !isRole(value.role)) return null;
	return { project_id };
}

/** Missing or null is no source. Any other string fails the health object. */
function parseHealthSource(record: Record<string, unknown>): Health['source'] | undefined {
	if (!Object.hasOwn(record, 'source') || record.source == null) return null;
	if (record.source === 'docker' || record.source === 'check') return record.source;
	return undefined;
}

function parseHealth(value: unknown): Health | null | undefined {
	if (value == null) return null;
	if (!isRecord(value)) return undefined;
	if (value.status !== 'up' && value.status !== 'down' && value.status !== 'unknown') return undefined;
	const last_checked_at = optionalText(value.last_checked_at, 64);
	const latency_ms = optionalNumber(value.latency_ms);
	const source = parseHealthSource(value);
	if (last_checked_at === undefined || latency_ms === undefined || source === undefined) return undefined;
	return { status: value.status, last_checked_at, latency_ms, source };
}

function parsePorts(value: unknown): number[] | null {
	if (!Array.isArray(value) || value.length > 50) return null;
	const ports: number[] = [];
	for (const item of value) {
		if (typeof item !== 'number' || !Number.isInteger(item) || item < 0 || item > 65535) return null;
		ports.push(item);
	}
	return ports;
}

/** Keep a person-set or agent string. Control characters become U+FFFD. Blank becomes null. */
function flexibleName(value: unknown, max: number): string | null | undefined {
	if (value == null) return null;
	if (typeof value !== 'string') return undefined;
	const cleaned = displayText(value, max).trim();
	return cleaned === '' ? null : cleaned;
}

function optionalUuid(value: unknown): string | null | undefined {
	if (value == null) return null;
	const id = text(value, 36);
	if (id === null || !isUuid(id)) return undefined;
	return id;
}

export function parseService(value: unknown): ServiceSummary | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const name = text(value.name, 200);
	const health = parseHealth(value.health);
	const ports = parsePorts(value.ports);
	if (!id || !isUuid(id) || !name || health === undefined || !ports) return null;
	if (value.source !== 'discovered' && value.source !== 'declared' && value.source !== 'owned') return null;
	if (value.kind !== 'container' && value.kind !== 'systemd' && value.kind !== 'process') return null;
	const last_seen_at = optionalText(value.last_seen_at, 64);
	const gone_at = optionalText(value.gone_at, 64);
	const display_name = flexibleName(value.display_name, 64);
	const owner_user = flexibleName(value.owner_user, 80);
	const project_id = optionalUuid(value.project_id);
	const host_id = optionalUuid(value.host_id);
	if (last_seen_at === undefined || gone_at === undefined || display_name === undefined || owner_user === undefined) return null;
	if (project_id === undefined || host_id === undefined) return null;
	const catalog_entry = parseCatalogEntryName(value);
	if (catalog_entry === undefined) return null;
	const container_name = containerNameOf(value.container_name);
	const image_digest = imageDigestOf(value.image_digest);
	if (container_name === undefined || image_digest === undefined) return null;
	return {
		id,
		name,
		source: value.source,
		kind: value.kind,
		ports,
		health,
		last_seen_at,
		gone_at,
		display_name,
		owner_user,
		project_id,
		host_id,
		catalog_entry,
		container_name,
		image_digest
	};
}

/** Missing or null is no container name. A bad string drops the row. */
function containerNameOf(value: unknown): string | null | undefined {
	if (value == null) return null;
	const parsed = text(value, 200);
	if (parsed === null) return undefined;
	const trimmed = parsed.trim();
	return trimmed === '' ? null : trimmed;
}

/** Missing or null is no digest. Anything that is not `sha256:` plus 64 hex digits drops the row. */
export function imageDigestOf(value: unknown): string | null | undefined {
	if (value == null) return null;
	if (typeof value !== 'string' || !/^sha256:[0-9a-f]{64}$/.test(value)) return undefined;
	return value;
}

/** Missing or null is not a catalog service. A present value must be an entry name. */
function parseCatalogEntryName(value: Record<string, unknown>): string | null | undefined {
	if (!Object.hasOwn(value, 'catalog_entry') || value.catalog_entry == null) return null;
	const name = text(value.catalog_entry, 48);
	if (!name || !CATALOG_NAME.test(name)) return undefined;
	return name;
}

const PAGE_CURSOR_MAX = 512;

/** Opaque cursor. Empty is null. Too long or containing a control character is malformed. */
function pageCursor(value: unknown): string | null | undefined {
	if (value == null || value === '') return null;
	if (typeof value !== 'string' || value.length > PAGE_CURSOR_MAX || CONTROL.test(value)) return undefined;
	return value;
}

export type ServicePage = {
	raw: unknown[];
	total: number;
	nextCursor: string | null;
	prevCursor: string | null;
};

/** Project services envelope. A missing total, a bad cursor, or a non-array `items` fails closed. */
export function parseServicePage(payload: unknown): ServicePage | null {
	if (!isRecord(payload) || !Array.isArray(payload.items) || payload.items.length > 200) return null;
	if (!Object.hasOwn(payload, 'total') || !Object.hasOwn(payload, 'next_cursor') || !Object.hasOwn(payload, 'prev_cursor')) {
		return null;
	}
	const total = payload.total;
	if (typeof total !== 'number' || !Number.isSafeInteger(total) || total < 0) return null;
	const nextCursor = pageCursor(payload.next_cursor);
	const prevCursor = pageCursor(payload.prev_cursor);
	if (nextCursor === undefined || prevCursor === undefined) return null;
	return { raw: payload.items, total, nextCursor, prevCursor };
}

export function parseProjectService(value: unknown): ProjectService | null {
	const service = parseService(value);
	if (!service?.host_id || !isRecord(value)) return null;
	const host_name = text(value.host_name, 80);
	const project_name = text(value.project_name, 80);
	if (!host_name || !project_name) return null;
	if (typeof value.host_status !== 'string' || !HOST_STATUS.has(value.host_status as HostStatus)) return null;
	return {
		...service,
		host_id: service.host_id,
		host_name,
		host_status: value.host_status as HostStatus,
		project_name
	};
}

export function parseHealthChecks(value: unknown): HealthCheck[] | null {
	if (!Array.isArray(value) || value.length > 10) return null;
	const checks: HealthCheck[] = [];
	for (const item of value) {
		if (!isRecord(item)) return null;
		const id = text(item.id, 36);
		if (!id || !isUuid(id)) return null;
		if (item.protocol !== 'http' && item.protocol !== 'tcp') return null;
		if (typeof item.port !== 'number' || !Number.isInteger(item.port) || item.port < 1 || item.port > 65535) return null;
		if (typeof item.enabled !== 'boolean') return null;
		const path = optionalPath(item.path);
		if (path === undefined) return null;
		if (item.protocol === 'http' && (!path || !path.startsWith('/'))) return null;
		if (item.protocol === 'tcp' && path !== null) return null;
		const interval_sec = optionalInt(item.interval_sec);
		const expect_status_min = optionalInt(item.expect_status_min);
		const expect_status_max = optionalInt(item.expect_status_max);
		if (interval_sec === undefined || expect_status_min === undefined || expect_status_max === undefined) return null;
		checks.push({
			id,
			protocol: item.protocol,
			port: item.port,
			path,
			enabled: item.enabled,
			interval_sec: interval_sec ?? 60,
			expect_status_min: expect_status_min ?? 200,
			expect_status_max: expect_status_max ?? 399
		});
	}
	return checks;
}

const CLIENT_NAME_MAX = 64;
const REDIRECT_HOST_MAX = 300;
const RESOURCE_MAX = 2048;
const GRANT_CAP = 500;

export function parseOauthRequest(value: unknown): OauthRequest | null {
	if (!isRecord(value) || !isRecord(value.client)) return null;
	const id = text(value.id, 256);
	const clientId = text(value.client.id, 128);
	const name = text(value.client.name, CLIENT_NAME_MAX);
	const redirect_host = text(value.redirect_host, REDIRECT_HOST_MAX);
	const resource = text(value.resource, RESOURCE_MAX);
	const expires_at = timestamp(value.expires_at);
	if (!id || !isOauthRequestId(id) || !clientId || !name || !redirect_host || !resource || !expires_at) return null;
	if (redirect_host.trim() === '' || resource.trim() === '') return null;
	const projects_count = value.projects_count;
	if (typeof value.client.verified !== 'boolean' || typeof value.remembered !== 'boolean') return null;
	if (typeof projects_count !== 'number' || !Number.isInteger(projects_count) || projects_count < 0 || projects_count > 1_000_000) {
		return null;
	}
	return {
		id,
		client: { id: clientId, name, verified: value.client.verified },
		redirect_host,
		resource,
		remembered: value.remembered,
		projects_count,
		expires_at
	};
}

/** Approve and deny. A string `redirect_to` that fails the scheme check is `refused`. */
export function parseOauthRedirect(payload: unknown): { ok: true; redirect_to: string } | { ok: false; reason: 'malformed' | 'refused' } {
	if (!isRecord(payload) || typeof payload.redirect_to !== 'string') return { ok: false, reason: 'malformed' };
	const redirect_to = consentRedirect(payload.redirect_to);
	if (!redirect_to) return { ok: false, reason: 'refused' };
	return { ok: true, redirect_to };
}

function parseGrant(value: unknown): Grant | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const client_name = text(value.client_name, CLIENT_NAME_MAX);
	const redirect_host = text(value.redirect_host, REDIRECT_HOST_MAX);
	const created_at = timestamp(value.created_at);
	if (!id || !isUuid(id) || !client_name || !redirect_host || redirect_host.trim() === '' || !created_at) return null;
	if (!Object.hasOwn(value, 'last_used_at')) return null;
	let last_used_at: string | null = null;
	if (value.last_used_at != null) {
		const parsed = timestamp(value.last_used_at);
		if (!parsed) return null;
		last_used_at = parsed;
	}
	if (value.kind !== 'oauth' && value.kind !== 'device') return null;
	return { id, client_name, redirect_host, created_at, last_used_at, kind: value.kind };
}

/** The whole list fails closed. One bad row is not dropped. */
export function parseGrants(payload: unknown): Grant[] | null {
	if (!isRecord(payload) || !Array.isArray(payload.items) || payload.items.length > GRANT_CAP) return null;
	const items: Grant[] = [];
	const seen = new Set<string>();
	for (const item of payload.items) {
		const grant = parseGrant(item);
		if (!grant || seen.has(grant.id)) return null;
		seen.add(grant.id);
		items.push(grant);
	}
	return items;
}

export function parseDevice(value: unknown): DeviceView | null {
	if (!isRecord(value)) return null;
	const user_code = text(value.user_code, 9);
	const client_name = text(value.client_name, 100);
	const expires_at = timestamp(value.expires_at);
	if (!user_code || client_name === null || !expires_at) return null;
	if (value.status !== 'pending' && value.status !== 'approved' && value.status !== 'denied' && value.status !== 'expired') {
		return null;
	}
	return { user_code, client_name, expires_at, status: value.status };
}

const ENROLL_STATUSES = ['pending', 'approved', 'denied', 'expired', 'consumed'] as const;

/** An enrol request (api-v1 v1.70). A pending one must carry its host facts; a decided one may carry none. */
export function parseEnrollRequest(value: unknown): EnrollRequestView | null {
	if (!isRecord(value)) return null;
	const user_code = text(value.user_code, 9);
	const expires_at = timestamp(value.expires_at);
	const status = ENROLL_STATUSES.find((s) => s === value.status);
	if (!user_code || !expires_at || !status) return null;
	const hostname = optionalText(value.hostname, 63);
	const os = optionalText(value.os, 32);
	const arch = optionalText(value.arch, 32);
	const agent_version = optionalText(value.agent_version, 64);
	const remote_addr = optionalText(value.remote_addr, 64);
	const created_at = optionalText(value.created_at, 64);
	const org_id = optionalText(value.org_id, 36);
	const host_id = optionalText(value.host_id, 36);
	if ([hostname, os, arch, agent_version, remote_addr, created_at, org_id, host_id].includes(undefined)) return null;
	if ((org_id && !isUuid(org_id)) || (host_id && !isUuid(host_id))) return null;
	if (status === 'pending' && (!hostname || !os || !arch || !remote_addr || !created_at)) return null;
	return {
		user_code,
		status,
		expires_at,
		hostname: hostname ?? null,
		os: os ?? null,
		arch: arch ?? null,
		agent_version: agent_version ?? null,
		remote_addr: remote_addr ?? null,
		created_at: created_at ?? null,
		org_id: org_id ?? null,
		host_id: host_id ?? null
	};
}

export type ListPage = { raw: unknown[]; next: string | null };

export function parseListPayload(payload: unknown): ListPage | null {
	if (Array.isArray(payload)) return { raw: payload, next: null };
	if (!isRecord(payload) || !Array.isArray(payload.items)) return null;
	const next = payload.next_cursor;
	if (next == null || next === '') return { raw: payload.items, next: null };
	if (typeof next !== 'string' || next.length > 2000 || CONTROL.test(next)) return null;
	return { raw: payload.items, next };
}

function nullableNumber(value: unknown): number | null {
	const parsed = optionalNumber(value);
	return parsed == null ? null : parsed;
}

export function parseSnapshot(value: unknown): SnapshotView | null {
	if (!isRecord(value)) return null;
	const mem = isRecord(value.mem)
		? {
				total: nullableNumber(value.mem.total),
				used: nullableNumber(value.mem.used),
				available: nullableNumber(value.mem.available),
				used_percent: nullableNumber(value.mem.used_percent)
			}
		: null;
	const disks: SnapshotView['disks'] = [];
	if (Array.isArray(value.disks)) {
		for (const disk of value.disks.slice(0, 32)) {
			if (!isRecord(disk)) continue;
			const path = text(disk.path, 200);
			if (!path) continue;
			disks.push({
				path,
				total: nullableNumber(disk.total),
				used: nullableNumber(disk.used),
				used_percent: nullableNumber(disk.used_percent)
			});
		}
	}
	let load: SnapshotView['load'] = null;
	if (Array.isArray(value.load) && value.load.length >= 3) {
		load = [nullableNumber(value.load[0]), nullableNumber(value.load[1]), nullableNumber(value.load[2])];
	}
	const top: SnapshotView['top'] = [];
	if (Array.isArray(value.top)) {
		for (const row of value.top.slice(0, 20)) {
			if (!isRecord(row) || typeof row.pid !== 'number' || !Number.isInteger(row.pid)) continue;
			top.push({
				pid: row.pid,
				process_name: text(row.process_name, 200) ?? '',
				user: text(row.user, 80) ?? '',
				cpu_usage: nullableNumber(row.cpu_usage),
				memory_rss: nullableNumber(row.memory_rss),
				cmdline: text(row.cmdline, 1024)
			});
		}
	}
	return {
		sampled_at: optionalText(value.sampled_at, 64) ?? null,
		cpu_percent: nullableNumber(value.cpu_percent),
		mem,
		disks,
		load,
		temp_celsius: nullableNumber(value.temp_celsius),
		uptime_sec: nullableNumber(value.uptime_sec),
		top
	};
}

function parseProcessItem(value: unknown): ProcessItem | null {
	if (!isRecord(value)) return null;
	const pid = value.pid;
	if (typeof pid !== 'number' || !Number.isInteger(pid) || pid < 0 || pid > 2_147_483_647) return null;
	if (typeof value.process_name !== 'string' || typeof value.user !== 'string') return null;
	if (value.cmdline != null && typeof value.cmdline !== 'string') return null;
	const process_name = displayText(value.process_name, 200);
	const user = displayText(value.user, 80);
	const cmdline = value.cmdline == null ? null : displayText(value.cmdline, 8192);
	const started_at = optionalText(value.started_at, 64);
	const serviceRaw = optionalText(value.service_id, 36);
	if (started_at === undefined || serviceRaw === undefined) return null;
	if (serviceRaw !== null && !isUuid(serviceRaw)) return null;
	const cpu_usage = optionalNumber(value.cpu_usage);
	const memory_rss = optionalNumber(value.memory_rss);
	const memory_usage = optionalNumber(value.memory_usage);
	const threads = optionalNumber(value.num_threads);
	if (cpu_usage === undefined || memory_rss === undefined || memory_usage === undefined || threads === undefined) return null;
	if (threads != null && (!Number.isInteger(threads) || threads < 0)) return null;
	return {
		pid,
		process_name,
		user,
		cmdline,
		service_id: serviceRaw,
		cpu_usage,
		memory_rss,
		memory_usage,
		num_threads: threads,
		started_at
	};
}

/** `sampled_at` may be null. A row with a missing pid or a wrong field type is counted in `skipped`. */
export function parseProcessSample(value: unknown): ProcessSample | null {
	if (!isRecord(value) || !Array.isArray(value.items) || value.items.length > 200) return null;
	const sampled_at = optionalText(value.sampled_at, 64);
	if (sampled_at === undefined) return null;
	const items: ProcessItem[] = [];
	let skipped = 0;
	for (const raw of value.items) {
		const item = parseProcessItem(raw);
		if (!item) {
			skipped += 1;
			continue;
		}
		items.push(item);
	}
	return { sampled_at, items, skipped };
}

export function parseProbe(value: unknown): ProbeView | null {
	if (!isRecord(value)) return null;
	const protocol = text(value.protocol, 32);
	const result = text(value.result, 32);
	return {
		service: text(value.service, 200),
		protocol: protocol && /^[a-z0-9_-]+$/i.test(protocol) ? protocol : null,
		port: nullableNumber(value.port),
		path: optionalPath(value.path) ?? null,
		result: result && /^[a-z0-9_-]+$/i.test(result) ? result : null,
		http_status: nullableNumber(value.http_status),
		latency_ms: nullableNumber(value.latency_ms),
		checked_at: optionalText(value.checked_at, 64) ?? null
	};
}

const CATALOG_ACTIONS = new Set<CatalogAction>(['run', 'stop', 'restart', 'logs', 'status', 'deploy']);
const GRANT_ACTION_SET = new Set<CatalogGrantAction>([...GRANT_ACTIONS, 'deploy']);
const ENTRY_CAP = 200;
const GRANT_LIST_CAP = 100;
/** The largest `lines` the API allows (images 2000; programs are capped at 1000 by the API). */
const LOG_LINE_CAP = 2000;
const LOG_LINE_MAX = 8192;

/** command_display is kept whole. Only an empty value, or one with NUL or a newline, is dropped. */
function commandDisplay(value: unknown): string | null {
	if (typeof value !== 'string' || value.length === 0 || LINE_BREAK.test(value)) return null;
	if (value.trim() === '') return null;
	return value;
}

function requireKey(value: Record<string, unknown>, key: string): boolean {
	return Object.hasOwn(value, key);
}

function parseDir(value: unknown): string | null {
	if (typeof value !== 'string' || LINE_BREAK.test(value) || utf8.encode(value).byteLength > 255) return null;
	if (!value.startsWith('/') || value.split('/').includes('..')) return null;
	return value;
}

function parseArgs(value: unknown): string[] | null {
	if (!Array.isArray(value) || value.length > 32) return null;
	const args: string[] = [];
	for (const item of value) {
		if (typeof item !== 'string' || utf8.encode(item).byteLength > 4096 || LINE_BREAK.test(item)) return null;
		args.push(item);
	}
	return args;
}

/** Stored env is kept as the API sent it, including keys the write path will later refuse. */
function parseEnv(value: unknown): Record<string, string> | null {
	if (!isRecord(value)) return null;
	const keys = Object.keys(value);
	if (keys.length > 64) return null;
	const env: Record<string, string> = {};
	for (const key of keys) {
		if (!ENV_KEY.test(key)) return null;
		const raw = value[key];
		if (typeof raw !== 'string' || utf8.encode(raw).byteLength > 4096 || LINE_BREAK.test(raw)) return null;
		env[key] = raw;
	}
	return env;
}

function parseProgramPort(value: unknown): number | null | undefined {
	if (value === null) return null;
	if (typeof value !== 'number' || !Number.isInteger(value) || value < 1 || value > 65535) return undefined;
	return value;
}

export function parseProgramSpec(value: unknown): ProgramSpec | null {
	if (!isRecord(value) || typeof value.shell !== 'boolean') return null;
	if (!requireKey(value, 'port') || !requireKey(value, 'env') || !requireKey(value, 'args')) return null;
	const dir = parseDir(value.dir);
	const exec = text(value.exec, 256);
	const args = parseArgs(value.args);
	const run_as = text(value.run_as, 32);
	const env = parseEnv(value.env);
	const port = parseProgramPort(value.port);
	if (!dir || !exec || !args || !run_as || run_as === 'root' || !RUN_AS.test(run_as) || !env || port === undefined) return null;
	if (value.restart !== 'on-failure' && value.restart !== 'no') return null;
	const sources = parseEnvSources(value);
	if (!sources) return null;
	return { dir, exec, args, shell: value.shell, run_as, env, ...sources, port, restart: value.restart };
}

/**
 * Program `env_sets` and `secret_env` (api-v1 v1.22). Missing or null is none, as from an API before
 * v1.22. A present value that does not parse rejects the row, as for images.
 */
function parseEnvSources(value: Record<string, unknown>): { env_sets: string[]; secret_env: Record<string, string> } | null {
	const env_sets = value.env_sets == null ? [] : parseNameList(value.env_sets);
	const secret_env = value.secret_env == null ? {} : parseSecretEnv(value.secret_env);
	if (!env_sets || !secret_env) return null;
	return { env_sets, secret_env };
}

function parseMyActions(value: unknown): CatalogAction[] | null {
	if (!Array.isArray(value) || value.length > CATALOG_ACTIONS.size) return null;
	const actions: CatalogAction[] = [];
	for (const item of value) {
		if (typeof item !== 'string' || !CATALOG_ACTIONS.has(item as CatalogAction) || actions.includes(item as CatalogAction)) {
			return null;
		}
		actions.push(item as CatalogAction);
	}
	return actions;
}

function parseEntryBase(value: Record<string, unknown>): Omit<CatalogEntry, 'kind' | 'spec'> | null {
	const id = text(value.id, 36);
	const project_id = text(value.project_id, 36);
	const name = text(value.name, 48);
	const spec_hash = text(value.spec_hash, 64);
	const command_display = commandDisplay(value.command_display);
	const created_by = text(value.created_by, 36);
	const created_at = timestamp(value.created_at);
	const updated_at = timestamp(value.updated_at);
	const my_actions = parseMyActions(value.my_actions);
	if (!id || !isUuid(id) || !project_id || !isUuid(project_id) || !name || !CATALOG_NAME.test(name)) return null;
	if (!spec_hash || !SPEC_HASH.test(spec_hash) || !command_display) return null;
	if (!created_by || !isUuid(created_by) || !created_at || !updated_at || !my_actions) return null;
	const base = { id, project_id, name, spec_hash, command_display, created_by, created_at, updated_at, my_actions };
	const last_deployed_at = lastDeployedAt(value);
	return last_deployed_at === undefined ? base : { ...base, last_deployed_at };
}

const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/;

/**
 * api-v1 v1.21. Null is never deployed. A missing key (older API) or a malformed value is
 * unknown (undefined); the entry itself is still kept.
 */
function lastDeployedAt(value: Record<string, unknown>): string | null | undefined {
	if (!Object.hasOwn(value, 'last_deployed_at')) return undefined;
	const raw = value.last_deployed_at;
	if (raw === null) return null;
	if (typeof raw !== 'string' || !RFC3339.test(raw) || !Number.isFinite(Date.parse(raw))) return undefined;
	return raw;
}

export function parseCatalogEntry(value: unknown): CatalogEntry | null {
	if (!isRecord(value)) return null;
	const base = parseEntryBase(value);
	if (!base) return null;
	if (value.kind === 'program') {
		const spec = parseProgramSpec(value.spec);
		if (!spec) return null;
		return { ...base, kind: 'program', spec };
	}
	if (value.kind === 'image') {
		const spec = parseImageSpec(value.spec);
		if (!spec) return null;
		return { ...base, kind: 'image', spec };
	}
	return null;
}

function parseGrantActions(value: unknown): CatalogGrantAction[] | null {
	if (!Array.isArray(value) || value.length === 0 || value.length > GRANT_ACTION_SET.size) return null;
	const actions: CatalogGrantAction[] = [];
	for (const item of value) {
		if (typeof item !== 'string' || !GRANT_ACTION_SET.has(item as CatalogGrantAction) || actions.includes(item as CatalogGrantAction)) {
			return null;
		}
		actions.push(item as CatalogGrantAction);
	}
	return actions;
}

function parseGrantSubject(value: unknown): string | null {
	const subject = text(value, 48);
	if (!subject) return null;
	if (subject === 'role:viewer' || subject === 'role:admin') return subject;
	if (!subject.startsWith('user:')) return null;
	const id = subject.slice('user:'.length);
	if (!isUuid(id)) return null;
	return subject;
}

export function parseCatalogGrant(value: unknown): CatalogGrant | null {
	if (!isRecord(value)) return null;
	const subject = parseGrantSubject(value.subject);
	const actions = parseGrantActions(value.actions);
	if (!subject || !actions) return null;
	return { subject, actions };
}

/** Duplicate subjects, an empty action list, or more than 100 grants fail the whole payload. */
export function parseCatalogGrants(payload: unknown): CatalogGrant[] | null {
	if (!isRecord(payload) || !Array.isArray(payload.grants) || payload.grants.length > GRANT_LIST_CAP) return null;
	const grants: CatalogGrant[] = [];
	const seen = new Set<string>();
	for (const item of payload.grants) {
		const grant = parseCatalogGrant(item);
		if (!grant || seen.has(grant.subject)) return null;
		seen.add(grant.subject);
		grants.push(grant);
	}
	return grants;
}

export function parseCatalogPreview(value: unknown): CatalogPreview | null {
	if (!isRecord(value) || !requireKey(value, 'env') || !requireKey(value, 'args')) return null;
	const exec = text(value.exec, 256);
	const args = parseArgs(value.args);
	const env = parseEnv(value.env);
	const command_display = commandDisplay(value.command_display);
	if (!exec || !args || !env || !command_display) return null;
	return { exec, args, env, command_display };
}

export function parseProgramStatus(value: unknown): ProgramStatus | null {
	if (!isRecord(value)) return null;
	if (!requireKey(value, 'main_pid') || !requireKey(value, 'started_at') || !requireKey(value, 'ports')) return null;
	const unit = text(value.unit, 200);
	const active_state = text(value.active_state, 64);
	const sub_state = text(value.sub_state, 64);
	const started_at = optionalText(value.started_at, 64);
	const ports = parsePorts(value.ports);
	if (!unit || !active_state || !sub_state || started_at === undefined || !ports) return null;
	let main_pid: number | null;
	if (value.main_pid == null) main_pid = null;
	else if (typeof value.main_pid !== 'number' || !Number.isSafeInteger(value.main_pid) || value.main_pid < 0) return null;
	else main_pid = value.main_pid;
	return { unit, active_state, sub_state, main_pid, started_at, ports };
}

export function parseProgramLogs(value: unknown): ProgramLogs | null {
	if (!isRecord(value) || typeof value.truncated !== 'boolean' || !Array.isArray(value.lines)) return null;
	const unit = text(value.unit, 200);
	if (!unit) return null;
	const capped = value.lines.slice(-LOG_LINE_CAP);
	const lines: string[] = [];
	for (const item of capped) {
		if (typeof item !== 'string') return null;
		lines.push(logLine(item));
	}
	return { unit, lines, truncated: value.truncated || value.lines.length > LOG_LINE_CAP };
}

const IMAGE_OUTCOMES = new Set<ImageOutcome>([
	'in_flight',
	'succeeded',
	'unchanged',
	'failed',
	'timeout',
	'rolled_back',
	'rollback_failed',
	'image_unavailable',
	'forbidden_spec',
	'conflict',
	'auto_restarted',
	'auto_rolled_back',
	'auto_gave_up',
	'auto_failed',
	'auto_log_limit',
	'auto_log_limit_failed',
	'refused'
]);
export const isImageOutcome = (value: unknown): value is ImageOutcome => typeof value === 'string' && IMAGE_OUTCOMES.has(value as ImageOutcome);

const IMAGE_STATES = new Set<ImageState>(['running', 'exited', 'created', 'paused', 'restarting', 'dead', 'missing', 'unknown']);

/** Missing or null uses the fallback. An out-of-range value drops the spec. */
function optionalBounded(record: Record<string, unknown>, key: string, min: number, max: number, fallback: number): number | null {
	if (!Object.hasOwn(record, key) || record[key] == null) return fallback;
	return boundedInt(record[key], min, max);
}

/** The timer the kind does not use. The API stores 0. Omit and null are 0. A negative or non-integer drops the spec. */
function unusedTimer(record: Record<string, unknown>, key: string): number | null {
	if (!Object.hasOwn(record, key) || record[key] == null) return 0;
	const value = record[key];
	if (typeof value !== 'number' || !Number.isInteger(value) || value < 0) return null;
	return value;
}

function parseImageRef(value: unknown): string | null {
	if (typeof value !== 'string' || value.length === 0 || utf8.encode(value).byteLength > 255) return null;
	if (LINE_BREAK.test(value) || /\s/.test(value)) return null;
	return value;
}

function parseArgvField(value: unknown): string[] | null | undefined {
	if (value === null) return null;
	const args = parseArgs(value);
	return args === null ? undefined : args;
}

function parseImagePorts(value: unknown): ImagePort[] | null {
	if (!Array.isArray(value) || value.length > 16) return null;
	const ports: ImagePort[] = [];
	const hosts = new Set<number>();
	for (const item of value) {
		if (!isRecord(item) || typeof item.public !== 'boolean') return null;
		const isPrivate = item.private ?? false;
		if (typeof isPrivate !== 'boolean' || (isPrivate && item.public)) return null;
		const host = boundedInt(item.host, 1, 65535);
		const container = boundedInt(item.container, 1, 65535);
		if (host == null || container == null || hosts.has(host)) return null;
		hosts.add(host);
		ports.push({ host, container, public: item.public, ...(isPrivate ? { private: true } : {}) });
	}
	return ports;
}

function parseNameList(value: unknown): string[] | null {
	if (!Array.isArray(value) || value.length > 8) return null;
	const names: string[] = [];
	for (const item of value) {
		if (typeof item !== 'string' || !isSetName(item) || names.includes(item)) return null;
		names.push(item);
	}
	return names;
}

function parseSecretEnv(value: unknown): Record<string, string> | null {
	if (!isRecord(value)) return null;
	const keys = Object.keys(value);
	if (keys.length > 64) return null;
	const secret: Record<string, string> = {};
	for (const key of keys) {
		if (!ENV_KEY.test(key)) return null;
		const raw = value[key];
		if (typeof raw !== 'string') return null;
		const dot = raw.indexOf('.');
		if (dot <= 0) return null;
		const set = raw.slice(0, dot);
		const name = raw.slice(dot + 1);
		// A private set `@<entry>` (api-v1 v1.33 item 6) is the entry's own; the forms check it is this entry.
		const privateSet = set.startsWith('@') && CATALOG_NAME.test(set.slice(1));
		if ((!privateSet && !isSetName(set)) || !ENV_KEY.test(name)) return null;
		secret[key] = raw;
	}
	return secret;
}

/** Absent `files` is `[]`. A present value that is not a rule-13 list fails the spec. */
function parseImageFiles(value: unknown, volumeTargets: readonly string[]): ImageFileMount[] | null {
	if (!Array.isArray(value) || value.length > 16) return null;
	const files: ImageFileMount[] = [];
	const names = new Set<string>();
	const targets = new Set<string>(volumeTargets);
	for (const item of value) {
		if (!isRecord(item) || typeof item.file !== 'string' || !isFileName(item.file) || names.has(item.file)) return null;
		const target = cleanFileTarget(typeof item.target === 'string' ? item.target : '');
		if (!target || targets.has(target)) return null;
		if (volumeTargets.some((other) => fileTargetNests(target, other))) return null;
		names.add(item.file);
		targets.add(target);
		files.push({ file: item.file, target });
	}
	return files;
}

function parseImageVolumes(value: unknown): ImageVolume[] | null {
	if (!Array.isArray(value) || value.length > 8) return null;
	const volumes: ImageVolume[] = [];
	const targets = new Set<string>();
	for (const item of value) {
		if (!isRecord(item) || typeof item.read_only !== 'boolean' || typeof item.name !== 'string' || !isSetName(item.name)) return null;
		const target = cleanVolumeTarget(typeof item.target === 'string' ? item.target : '');
		if (!target || targets.has(target)) return null;
		targets.add(target);
		volumes.push({ name: item.name, target, read_only: item.read_only });
	}
	return volumes;
}

const HEALTHCHECK_KEYS = new Set(['test', 'interval_sec', 'timeout_sec', 'retries', 'start_period_sec']);
const LOGGING_KEYS = new Set(['max_size_mb', 'max_files']);
const HEALTH_POLICY_KEYS = new Set(['on_deploy_failure', 'on_unhealthy', 'unhealthy_after_sec', 'max_actions_per_hour']);

/** Absent or null is all defaults. Keys stay as stored. A job, an unknown key, a bad enum, or a bad bound drops the spec. */
function parseHealthPolicy(value: unknown, kind: ImageWorkload): ImageHealthPolicy | null | undefined {
	if (value == null) return null;
	if (kind === 'job' || !isRecord(value)) return undefined;
	const policy: ImageHealthPolicy = {};
	for (const key of Object.keys(value)) {
		if (!HEALTH_POLICY_KEYS.has(key)) return undefined;
	}
	if (value.on_deploy_failure != null) {
		if (!isDeployFailureAction(value.on_deploy_failure)) return undefined;
		policy.on_deploy_failure = value.on_deploy_failure;
	}
	if (value.on_unhealthy != null) {
		if (!isUnhealthyAction(value.on_unhealthy)) return undefined;
		policy.on_unhealthy = value.on_unhealthy;
	}
	if (value.unhealthy_after_sec != null) {
		const after = boundedInt(value.unhealthy_after_sec, 15, 600);
		if (after == null) return undefined;
		policy.unhealthy_after_sec = after;
	}
	if (value.max_actions_per_hour != null) {
		const max = boundedInt(value.max_actions_per_hour, 1, 10);
		if (max == null) return undefined;
		policy.max_actions_per_hour = max;
	}
	return policy;
}

/** Absent or null is the agent default. An unknown key, a missing key, or a bad bound drops the spec. */
function parseLogging(value: unknown): ImageLogging | null | undefined {
	if (value == null) return null;
	if (!isRecord(value)) return undefined;
	for (const key of Object.keys(value)) {
		if (!LOGGING_KEYS.has(key)) return undefined;
	}
	if (!Object.hasOwn(value, 'max_size_mb') || !Object.hasOwn(value, 'max_files')) return undefined;
	const max_size_mb = boundedInt(value.max_size_mb, 1, 100);
	const max_files = boundedInt(value.max_files, 1, 10);
	if (max_size_mb == null || max_files == null) return undefined;
	return { max_size_mb, max_files };
}

/** Absent or null is no healthcheck. A job, an unknown key, or a bad bound drops the spec. */
function parseHealthcheck(value: unknown, kind: ImageWorkload): ImageHealthcheck | null | undefined {
	if (value == null) return null;
	if (kind === 'job' || !isRecord(value)) return undefined;
	for (const key of Object.keys(value)) {
		if (!HEALTHCHECK_KEYS.has(key)) return undefined;
	}
	if (!Array.isArray(value.test) || value.test.length < 1 || value.test.length > 32) return undefined;
	const test: string[] = [];
	for (const item of value.test) {
		if (typeof item !== 'string' || item.length < 1 || utf8.encode(item).byteLength > 1024 || LINE_BREAK.test(item)) return undefined;
		test.push(item);
	}
	const interval_sec = optionalBounded(value, 'interval_sec', 5, 300, 30);
	const timeout_sec = optionalBounded(value, 'timeout_sec', 1, 60, 5);
	const retries = optionalBounded(value, 'retries', 1, 10, 3);
	const start_period_sec = optionalBounded(value, 'start_period_sec', 0, 600, 0);
	if (interval_sec == null || timeout_sec == null || retries == null || start_period_sec == null) return undefined;
	if (timeout_sec >= interval_sec) return undefined;
	return { test, interval_sec, timeout_sec, retries, start_period_sec };
}

export function parseImageSpec(value: unknown): ImageSpec | null {
	if (!isRecord(value)) return null;
	if (value.kind !== 'service' && value.kind !== 'job') return null;
	const workload: ImageWorkload = value.kind;
	const image = parseImageRef(value.image);
	const command = parseArgvField(value.command);
	const entrypoint = parseArgvField(value.entrypoint);
	const ports = parseImagePorts(value.ports);
	const env = parseEnv(value.env);
	const env_sets = parseNameList(value.env_sets);
	const secret_env = parseSecretEnv(value.secret_env);
	const volumes = parseImageVolumes(value.volumes);
	if (!image || command === undefined || entrypoint === undefined || !ports || !env || !env_sets || !secret_env || !volumes) return null;
	let files: ImageFileMount[];
	if (!Object.hasOwn(value, 'files')) files = [];
	else {
		const parsed = parseImageFiles(value.files, volumes.map((volume) => volume.target));
		if (!parsed) return null;
		files = parsed;
	}
	if (value.restart !== 'no' && value.restart !== 'on-failure' && value.restart !== 'unless-stopped') return null;
	const restart: ImageRestart = value.restart;
	if (workload === 'job' && restart !== 'no') return null;
	if (typeof value.user !== 'string' || cleanImageUser(value.user) === null) return null;
	let memory_mb: number | null;
	if (!Object.hasOwn(value, 'memory_mb') || value.memory_mb == null) memory_mb = null;
	else {
		const memory = boundedInt(value.memory_mb, 16, 65536);
		if (memory == null) return null;
		memory_mb = memory;
	}
	const healthy = workload === 'service' ? optionalBounded(value, 'healthy_after_sec', 5, 600, 30) : unusedTimer(value, 'healthy_after_sec');
	const timeout = workload === 'job' ? optionalBounded(value, 'timeout_sec', 10, 3600, 600) : unusedTimer(value, 'timeout_sec');
	if (healthy === null || timeout === null) return null;
	const healthcheck = parseHealthcheck(Object.hasOwn(value, 'healthcheck') ? value.healthcheck : null, workload);
	if (healthcheck === undefined) return null;
	const logging = parseLogging(Object.hasOwn(value, 'logging') ? value.logging : null);
	if (logging === undefined) return null;
	const health_policy = parseHealthPolicy(Object.hasOwn(value, 'health_policy') ? value.health_policy : null, workload);
	if (health_policy === undefined) return null;
	const networks = parseNetworks(Object.hasOwn(value, 'networks') ? value.networks : null);
	if (networks === undefined) return null;
	// api-v1 v1.50 item 1: absent, null or "host", and "host" never with shared networks.
	const network = Object.hasOwn(value, 'network') ? value.network : null;
	if (network != null && (network !== 'host' || networks.length > 0)) return null;
	const spec: ImageSpec = {
		kind: workload,
		image,
		command,
		entrypoint,
		ports,
		env,
		env_sets,
		secret_env,
		volumes,
		files,
		restart,
		user: value.user,
		healthy_after_sec: healthy,
		memory_mb,
		timeout_sec: timeout,
		healthcheck,
		logging,
		health_policy
	};
	if (networks.length > 0) spec.networks = networks;
	if (network === 'host') spec.network = 'host';
	return spec;
}

/** ImageSpec `networks` (api-v1 v1.25 item 1). Null or empty is none; anything not 1–4 unique valid names fails the spec. */
function parseNetworks(value: unknown): string[] | undefined {
	if (value == null) return [];
	if (!Array.isArray(value) || value.length > SHARED_NETWORKS_MAX) return undefined;
	const names: string[] = [];
	for (const item of value) {
		if (typeof item !== 'string' || !isSharedNetworkName(item) || names.includes(item)) return undefined;
		names.push(item);
	}
	return names;
}

function parseLogLines(value: unknown): { lines: string[]; truncated: boolean } | null {
	if (!Array.isArray(value)) return null;
	const capped = value.slice(-LOG_LINE_CAP);
	const lines: string[] = [];
	for (const item of capped) {
		if (typeof item !== 'string') return null;
		lines.push(logLine(item));
	}
	return { lines, truncated: value.length > LOG_LINE_CAP };
}

export function parseImageStatus(value: unknown): ImageStatus | null {
	if (!isRecord(value) || typeof value.restart_count !== 'number' || !Number.isSafeInteger(value.restart_count) || value.restart_count < 0) {
		return null;
	}
	if (typeof value.state !== 'string' || !IMAGE_STATES.has(value.state as ImageState)) return null;
	const container = value.container == null ? null : text(value.container, 200);
	if (value.container != null && !container) return null;
	const digest = imageDigestOf(value.digest);
	if (digest === undefined) return null;
	const started_at = optionalText(value.started_at, 64);
	const finished_at = optionalText(value.finished_at, 64);
	const ports = parsePorts(value.ports);
	if (started_at === undefined || finished_at === undefined || !ports) return null;
	let exit_code: number | null;
	if (value.exit_code == null) exit_code = null;
	else if (typeof value.exit_code !== 'number' || !Number.isInteger(value.exit_code) || value.exit_code < 0 || value.exit_code > 255) return null;
	else exit_code = value.exit_code;
	return {
		container,
		state: value.state as ImageState,
		exit_code,
		restart_count: value.restart_count,
		started_at,
		finished_at,
		digest,
		ports
	};
}

export function parseImageLogs(value: unknown): ImageLogs | null {
	if (!isRecord(value) || typeof value.truncated !== 'boolean') return null;
	const container = value.container == null ? null : text(value.container, 200);
	if (value.container != null && !container) return null;
	const lines = parseLogLines(value.lines);
	if (!lines) return null;
	return { container, lines: lines.lines, truncated: value.truncated || lines.truncated };
}

function parseExitCode(value: unknown): number | null | undefined {
	if (value == null) return null;
	if (typeof value !== 'number' || !Number.isInteger(value) || value < 0 || value > 255) return undefined;
	return value;
}

export function parseImageDeploy(value: unknown): ImageDeploy | null {
	if (!isRecord(value)) return null;
	const id = text(value.id, 36);
	const entry_id = text(value.entry_id, 36);
	const host_id = text(value.host_id, 36);
	const spec_hash = text(value.spec_hash, 64);
	const started_at = timestamp(value.started_at);
	const finished_at = optionalText(value.finished_at, 64);
	const digest = imageDigestOf(value.digest);
	const exit_code = parseExitCode(value.exit_code);
	// api-v1 v1.47: one line of at most 1024 bytes; anything else is dropped, not the row.
	const reason = text(value.reason, 1024);
	if (!id || !isUuid(id) || !entry_id || !isUuid(entry_id) || !host_id || !isUuid(host_id)) return null;
	if (!spec_hash || !SPEC_HASH.test(spec_hash) || !started_at || finished_at === undefined) return null;
	if (digest === undefined || exit_code === undefined) return null;
	if (typeof value.outcome !== 'string' || !IMAGE_OUTCOMES.has(value.outcome as ImageOutcome)) return null;
	if (value.via !== 'console' && value.via !== 'mcp' && value.via !== 'agent' && value.via !== 'assistant') return null;
	// api-v1 v1.42: only a running row has ends_by, and it has no finish time.
	const ends_by = value.ends_by == null ? null : timestamp(value.ends_by);
	if (value.ends_by != null && !ends_by) return null;
	if (value.outcome === 'in_flight') {
		if (finished_at != null || !ends_by || !Number.isFinite(Date.parse(ends_by))) return null;
	} else if (ends_by != null) {
		return null;
	}
	// Only an automatic action (via agent) may have no user. A named user must be a uuid.
	let by: string | null = null;
	if (value.by != null || value.via !== 'agent') {
		const user = text(value.by, 36);
		if (!user || !isUuid(user)) return null;
		by = user;
	}
	return {
		id,
		entry_id,
		host_id,
		digest,
		spec_hash,
		outcome: value.outcome as ImageOutcome,
		exit_code,
		started_at,
		finished_at,
		by,
		via: value.via,
		ends_by,
		reason
	};
}

export function parseConfirmation(value: unknown): PendingConfirmation | null {
	if (!isRecord(value)) return null;
	const confirmation_id = text(value.confirmation_id, 43);
	if (!confirmation_id || !isConfirmationId(confirmation_id)) return null;
	if (typeof value.plan !== 'string' || value.plan.length === 0 || value.plan.length > 2000) return null;
	const expires_at = timestamp(value.expires_at);
	if (!expires_at) return null;
	return { confirmation_id, plan: redactAssignments(displayText(value.plan, 2000)), expires_at };
}

export type DeployPayload =
	| { kind: 'confirmation'; confirmation: PendingConfirmation }
	| { kind: 'deploy'; deploy: ImageDeploy; status: ImageStatus; lines: string[] };

export function parseDeployPayload(value: unknown): DeployPayload | null {
	if (!isRecord(value)) return null;
	if (Object.hasOwn(value, 'confirmation_id') && !Object.hasOwn(value, 'deploy')) {
		const confirmation = parseConfirmation(value);
		return confirmation ? { kind: 'confirmation', confirmation } : null;
	}
	const deploy = parseImageDeploy(value.deploy);
	const status = parseImageStatus(value.status);
	const lines = parseLogLines(value.lines);
	// A running row is History only (api-v1 v1.42); a deploy result is finished.
	if (!deploy || deploy.outcome === 'in_flight' || !status || !lines) return null;
	return { kind: 'deploy', deploy, status, lines: lines.lines };
}

export type RemovePayload = { kind: 'confirmation'; confirmation: PendingConfirmation } | { kind: 'status'; status: ImageStatus };

export function parseRemovePayload(value: unknown): RemovePayload | null {
	if (!isRecord(value)) return null;
	if (Object.hasOwn(value, 'confirmation_id') && !Object.hasOwn(value, 'status')) {
		const confirmation = parseConfirmation(value);
		return confirmation ? { kind: 'confirmation', confirmation } : null;
	}
	const status = parseImageStatus(value.status);
	return status ? { kind: 'status', status } : null;
}

/**
 * One stored deploy and its log tail (api-v1 v1.47 item 5): `lines` is null when the caller holds neither the
 * logs nor the deploy action, `[]` when nothing was stored.
 */
export function parseImageDeployDetail(payload: unknown): { deploy: ImageDeploy; lines: string[] | null } | null {
	if (!isRecord(payload)) return null;
	const deploy = parseImageDeploy(payload.deploy);
	if (!deploy) return null;
	if (payload.lines == null) return { deploy, lines: null };
	const lines = parseLogLines(payload.lines);
	return lines ? { deploy, lines: lines.lines } : null;
}

export function parseImageDeployList(payload: unknown): { items: ImageDeploy[]; omitted: number } | null {
	const page = parseListPayload(payload);
	if (!page) return null;
	const capped = page.raw.slice(0, 50);
	let omitted = page.raw.length - capped.length;
	const items: ImageDeploy[] = [];
	for (const item of capped) {
		const row = parseImageDeploy(item);
		if (row) items.push(row);
		else omitted += 1;
	}
	return { items, omitted };
}

/**
 * Keep only the shapes the API stores: four bullets, or one to four runes plus U+2026.
 * Anything else becomes null so a leaked value cannot ride in as `preview`. A non-string fails the key.
 */
function secretPreview(value: unknown): string | null | undefined {
	if (value == null || value === '') return null;
	if (typeof value !== 'string') return undefined;
	if (value === '\u2022\u2022\u2022\u2022') return value;
	const runes = Array.from(value);
	if (runes.length >= 2 && runes.length <= 5 && runes[runes.length - 1] === '\u2026') {
		const head = runes.slice(0, -1).join('');
		if (head !== '' && !CONTROL.test(head) && !LINE_BREAK.test(head)) return value;
	}
	return null;
}

function parseEnvSetKey(value: unknown): EnvSetKey | null {
	if (!isRecord(value) || typeof value.is_secret !== 'boolean') return null;
	const key = text(value.key, 64);
	if (!key || !ENV_KEY.test(key)) return null;
	const flags = envKeyFlags(value);
	if (!flags) return null;
	if (value.is_secret) {
		const preview = secretPreview(value.preview);
		if (preview === undefined) return null;
		return { key, is_secret: true, value: null, preview, ...flags, ...(value.can_reveal === true ? { can_reveal: true } : {}) };
	}
	if (value.value != null && (typeof value.value !== 'string' || utf8.encode(value.value).byteLength > 4096 || LINE_BREAK.test(value.value))) {
		return null;
	}
	// reveal_pending implies secret (migration 0015 CHECK); a plain key never offers Reveal once.
	return { key, is_secret: false, value: value.value == null ? null : value.value, preview: null, ...flags, reveal_pending: false, generated: false };
}

/**
 * api-v1 v1.27 key flags, and v1.56 generated (only a generated value offers Regenerate). Missing or null (an older
 * API) is false; a present non-boolean drops the key.
 */
function envKeyFlags(value: Record<string, unknown>): { reveal_pending: boolean; needs_value: boolean; generated: boolean } | null {
	const reveal_pending = reportedBool(value, 'reveal_pending');
	const needs_value = reportedBool(value, 'needs_value');
	const generated = reportedBool(value, 'generated');
	if (reveal_pending === null || needs_value === null || generated === null) return null;
	return { reveal_pending, needs_value, generated };
}

export function parseEnvSet(value: unknown): EnvSet | null {
	if (!isRecord(value) || !Array.isArray(value.keys) || value.keys.length > 256) return null;
	const name = text(value.name, 48);
	const updated_at = timestamp(value.updated_at);
	const updated_by = text(value.updated_by, 36);
	if (!name || !isSetName(name) || !updated_at || !updated_by || !isUuid(updated_by)) return null;
	const keys: EnvSetKey[] = [];
	const seen = new Set<string>();
	for (const item of value.keys) {
		const parsed = parseEnvSetKey(item);
		if (!parsed || seen.has(parsed.key)) return null;
		seen.add(parsed.key);
		keys.push(parsed);
	}
	const set: EnvSet = { name, keys, updated_at, updated_by };
	const usedBy = parseUsedBy(value.used_by);
	if (usedBy) set.used_by = usedBy;
	return set;
}

/** `used_by` (api-v1 v1.33 item 4): entry names. Missing, or anything but a list of entry names, is null (unknown). */
function parseUsedBy(value: unknown): string[] | null {
	if (!Array.isArray(value) || value.length > 500) return null;
	if (!value.every((item) => typeof item === 'string' && CATALOG_NAME.test(item))) return null;
	return [...new Set(value as string[])].sort();
}

/** An entry-private set (`@<entry>`, api-v1 v1.33 item 6). Lists hide them; the console never shows one as a shared set. */
export function isPrivateSetName(value: unknown): boolean {
	return typeof value === 'string' && value.startsWith('@');
}

export function parseEnvSetList(payload: unknown): { items: EnvSet[]; omitted: number } | null {
	const page = parseListPayload(payload);
	if (!page) return null;
	const capped = page.raw.slice(0, 200);
	let omitted = page.raw.length - capped.length;
	const items: EnvSet[] = [];
	const seen = new Set<string>();
	for (const item of capped) {
		// The API hides private sets unless asked (`?include=private`); skip one anyway, without counting it as omitted.
		if (isRecord(item) && isPrivateSetName(item.name)) continue;
		const row = parseEnvSet(item);
		if (!row || seen.has(row.name)) omitted += 1;
		else {
			seen.add(row.name);
			items.push(row);
		}
	}
	return { items, omitted };
}

function nullField(record: Record<string, unknown>, key: string): boolean {
	return Object.hasOwn(record, key) && record[key] == null;
}

/** One health-history row. A docker row with a latency, or a check row missing one, is rejected. */
export function parseHealthPoint(value: unknown): HealthHistoryPoint | null {
	if (!isRecord(value)) return null;
	const t = timestamp(value.t);
	if (!t || !Object.hasOwn(value, 'check_id') || !Object.hasOwn(value, 'port') || !Object.hasOwn(value, 'http_status') || !Object.hasOwn(value, 'latency_ms')) {
		return null;
	}
	if (value.protocol === 'docker') {
		if (!nullField(value, 'check_id') || !nullField(value, 'port') || !nullField(value, 'http_status') || !nullField(value, 'latency_ms')) return null;
		if (value.result !== 'success' && value.result !== 'unhealthy') return null;
		return { t, check_id: null, protocol: 'docker', port: null, result: value.result, http_status: null, latency_ms: null };
	}
	if (value.protocol !== 'http' && value.protocol !== 'tcp') return null;
	const result = value.result;
	if (result !== 'success' && result !== 'status_mismatch' && result !== 'timeout' && result !== 'connection_refused' && result !== 'error') return null;
	const check_id = text(value.check_id, 36);
	const port = boundedInt(value.port, 1, 65535);
	const latency_ms = optionalNumber(value.latency_ms);
	if (!check_id || !isUuid(check_id) || port == null || latency_ms == null) return null;
	let http_status: number | null = null;
	if (value.protocol === 'tcp') {
		if (value.http_status != null) return null;
	} else if (value.http_status != null) {
		const status = boundedInt(value.http_status, 100, 599);
		if (status == null) return null;
		http_status = status;
	}
	return { t, check_id, protocol: value.protocol, port, result, http_status, latency_ms };
}

/** `GET /v1/services/{id}/health`. The API returns at most 1000 points. A bad point is omitted. */
export function parseHealthHistory(payload: unknown): { items: HealthHistoryPoint[]; omitted: number } | null {
	const page = parseListPayload(payload);
	if (!page) return null;
	const capped = page.raw.slice(0, 1000);
	let omitted = page.raw.length - capped.length;
	const items: HealthHistoryPoint[] = [];
	for (const item of capped) {
		const row = parseHealthPoint(item);
		if (row) items.push(row);
		else omitted += 1;
	}
	return { items, omitted };
}

/** A project file row. Secret `sha256` is null. A plain file's digest is 64 hex digits. Content is dropped. */
export function parseProjectFile(value: unknown): ProjectFile | null {
	if (!isRecord(value) || typeof value.is_secret !== 'boolean' || !Object.hasOwn(value, 'sha256')) return null;
	const name = text(value.name, 64);
	const updated_at = timestamp(value.updated_at);
	const updated_by = text(value.updated_by, 36);
	const size = boundedInt(value.size, 1, 65536);
	if (!name || !isFileName(name) || !updated_at || !updated_by || !isUuid(updated_by) || size == null) return null;
	let sha256: string | null;
	if (value.is_secret) {
		if (value.sha256 !== null) return null;
		sha256 = null;
	} else if (typeof value.sha256 !== 'string' || !SPEC_HASH.test(value.sha256)) return null;
	else sha256 = value.sha256;
	return { name, is_secret: value.is_secret, size, sha256, updated_at, updated_by };
}

/** A plain file with content. The byte length must match `size`. A NUL or a secret digest fails. */
export function parseProjectFileContent(value: unknown): ProjectFileContent | null {
	if (!isRecord(value) || typeof value.content !== 'string') return null;
	if (value.content.length === 0 || value.content.includes('\0')) return null;
	const sizeBytes = utf8.encode(value.content).byteLength;
	const size = boundedInt(value.size, 1, 65536);
	if (size == null || size !== sizeBytes || sizeBytes > 65536) return null;
	if (typeof value.sha256 !== 'string' || !SPEC_HASH.test(value.sha256)) return null;
	const name = text(value.name, 64);
	const updated_at = timestamp(value.updated_at);
	const updated_by = text(value.updated_by, 36);
	if (!name || !isFileName(name) || !updated_at || !updated_by || !isUuid(updated_by)) return null;
	return { name, content: value.content, size, sha256: value.sha256, updated_at, updated_by };
}

/** The whole list fails closed. A bad row is not dropped. */
export function parseProjectFileList(payload: unknown): { items: ProjectFile[] } | null {
	const page = parseListPayload(payload);
	if (!page || page.raw.length > 64) return null;
	const items: ProjectFile[] = [];
	const seen = new Set<string>();
	for (const item of page.raw) {
		const row = parseProjectFile(item);
		if (!row || seen.has(row.name)) return null;
		seen.add(row.name);
		items.push(row);
	}
	return { items };
}

export function parseRegistry(value: unknown): Registry | null {
	if (!isRecord(value)) return null;
	const host = text(value.host, 255);
	const username = text(value.username, 255);
	const updated_at = timestamp(value.updated_at);
	const updated_by = text(value.updated_by, 36);
	if (!host || !isRegistryHost(host) || username === null || !updated_at || !updated_by || !isUuid(updated_by)) return null;
	const source = value.source === 'github' ? 'github' : 'manual';
	let connected_by: Registry['connected_by'] = null;
	if (source === 'github' && isRecord(value.connected_by)) {
		const byId = text(value.connected_by.id, 36);
		const byName = text(value.connected_by.name, 200);
		if (byId && isUuid(byId)) connected_by = { id: byId, name: byName ?? '' };
	}
	const delete_packages = source === 'github' && value.delete_packages === true;
	return { host, username, updated_at, updated_by, source, connected_by, delete_packages };
}

export function parseRegistryList(payload: unknown): { items: Registry[]; omitted: number } | null {
	const page = parseListPayload(payload);
	if (!page) return null;
	const capped = page.raw.slice(0, 100);
	let omitted = page.raw.length - capped.length;
	const items: Registry[] = [];
	const seen = new Set<string>();
	for (const item of capped) {
		const row = parseRegistry(item);
		if (!row || seen.has(row.host)) omitted += 1;
		else {
			seen.add(row.host);
			items.push(row);
		}
	}
	return { items, omitted };
}

const IMAGE_TAG_CAP = 200;

/** Registry tags (api-v1 v1.16). A row that is not `{tag}` with a valid tag is dropped; more than 200 rows marks the list truncated. */
export function parseImageTags(payload: unknown): { tags: string[]; truncated: boolean } | null {
	if (!isRecord(payload) || !Array.isArray(payload.items) || typeof payload.truncated !== 'boolean') return null;
	const tags: string[] = [];
	const seen = new Set<string>();
	for (const item of payload.items.slice(0, IMAGE_TAG_CAP)) {
		if (!isRecord(item) || typeof item.tag !== 'string' || !TAG_PATTERN.test(item.tag) || seen.has(item.tag)) continue;
		seen.add(item.tag);
		tags.push(item.tag);
	}
	return { tags, truncated: payload.truncated || payload.items.length > IMAGE_TAG_CAP };
}

/** A tag digest (api-v1 v1.16): `sha256:` and 64 lowercase hex, or null. */
export function parseImageDigest(payload: unknown): string | null {
	if (!isRecord(payload) || typeof payload.digest !== 'string' || !DIGEST_PATTERN.test(payload.digest)) return null;
	return payload.digest;
}

export type CatalogList = { items: CatalogEntry[]; omitted: number; truncated: boolean };

/** One catalog page. A bad row is left out. A `next_cursor` marks the list truncated. */
export function parseCatalogList(payload: unknown): CatalogList | null {
	const page = parseListPayload(payload);
	if (!page) return null;
	return collectRows(page.raw, page.next != null, parseCatalogEntry);
}

function collectRows<T>(raw: unknown[], truncated: boolean, parse: (value: unknown) => T | null): { items: T[]; omitted: number; truncated: boolean } {
	const capped = raw.slice(0, ENTRY_CAP);
	let omitted = raw.length - capped.length;
	const items: T[] = [];
	for (const item of capped) {
		const parsed = parse(item);
		if (parsed) items.push(parsed);
		else omitted += 1;
	}
	return { items, omitted, truncated: truncated || raw.length > ENTRY_CAP };
}
