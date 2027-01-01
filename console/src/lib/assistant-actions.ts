/**
 * The changes the assistant prepares in the chat (api-v1 v1.124, docs/spec-deploy-agent.md, steps 2 and 3): the API's stored
 * action as the kit's card shows it, and what Confirm and Cancel send. The level and what a change touches come from
 * the table below, never from the assistant. A bigger job is a request with a page of its own (v1.157): its card leads
 * there, and `$lib/assistant-requests` has its words.
 */
import { ChatActions, type ChatActionAnswer, type ChatActionRecord, type ChatActionState, type ChatSession } from '@more-than-code/product-kit-web/chat';
import type { ApprovalImpact, ApprovalSeverity } from '@more-than-code/product-kit-web/approval';
import { ApiError, apiCall } from './api';
import { isRequestKind, requestImpact, requestLabel, requestResult, requestTitle, requestValue, type RequestKind, type Row } from './assistant-requests';
import { readChat } from './assistant-chats';
import { t, type TextKey } from './i18n';
import { stepUp } from './passkey-gate';
import { displayText, isRecord } from './shape';

type Kind = 'deploy' | 'rollback' | 'restart' | 'stop' | 'run' | 'version' | 'create' | 'change' | 'copy' | 'delete' | 'env' | 'routes' | 'health_checks' | 'remove' | 'backup' | 'take_back';
type Level = 'ordinary' | 'interrupts' | 'highest';

/** `raised` is the reason when the API raised the level, where the usual one does not fit. */
const KINDS: Record<Kind, { title: TextKey; progress: TextKey; done: TextKey; why: TextKey; raised?: TextKey; severity: ApprovalSeverity; programs: boolean }> = {
	deploy: { title: 'assist_act_deploy', progress: 'assist_act_deploying', done: 'assist_act_deployed', why: 'assist_act_why_service', severity: 'medium', programs: true },
	rollback: { title: 'assist_act_rollback', progress: 'assist_act_rolling_back', done: 'assist_act_rolled_back', why: 'assist_act_why_service', severity: 'high', programs: true },
	restart: { title: 'assist_act_restart', progress: 'assist_act_restarting', done: 'assist_act_restarted', why: 'assist_act_why_service', severity: 'medium', programs: true },
	stop: { title: 'assist_act_stop', progress: 'assist_act_stopping', done: 'assist_act_stopped', why: 'assist_act_why_service', severity: 'high', programs: true },
	run: { title: 'assist_act_run', progress: 'assist_act_starting', done: 'assist_act_started', why: 'assist_act_why_run', severity: 'medium', programs: true },
	version: { title: 'assist_act_version', progress: 'assist_act_saving', done: 'assist_act_saved', why: 'assist_act_why_version', severity: 'low', programs: false },
	create: { title: 'assist_act_create', progress: 'assist_act_saving', done: 'assist_act_created', why: 'assist_act_why_new', severity: 'low', programs: false },
	change: { title: 'assist_act_edit', progress: 'assist_act_saving', done: 'assist_act_edited', why: 'assist_act_why_settings', raised: 'assist_act_why_settings_much', severity: 'low', programs: false },
	copy: { title: 'assist_act_copy', progress: 'assist_act_saving', done: 'assist_act_created', why: 'assist_act_why_new', severity: 'low', programs: false },
	delete: { title: 'assist_act_delete', progress: 'assist_act_deleting', done: 'assist_act_deleted', why: 'assist_act_why_delete', raised: 'assist_act_why_delete', severity: 'high', programs: false },
	env: { title: 'assist_act_env', progress: 'assist_act_saving', done: 'assist_act_edited', why: 'assist_act_why_settings', severity: 'low', programs: false },
	routes: { title: 'assist_act_routes', progress: 'assist_act_saving', done: 'assist_act_routes_saved', why: 'assist_act_why_routes', raised: 'assist_act_why_routes', severity: 'high', programs: true },
	health_checks: { title: 'assist_act_checks', progress: 'assist_act_saving', done: 'assist_act_checks_saved', why: 'assist_act_why_checks', severity: 'low', programs: false },
	remove: { title: 'assist_act_remove', progress: 'assist_act_removing', done: 'assist_act_removed', why: 'assist_act_why_remove', raised: 'assist_act_why_remove', severity: 'high', programs: true },
	backup: { title: 'assist_act_backup', progress: 'assist_act_backup_start', done: 'assist_act_queued', why: 'assist_act_why_backup', severity: 'low', programs: false },
	take_back: { title: 'assist_act_take_back', progress: 'assist_act_taking_back', done: 'assist_act_taken_back', why: 'assist_act_why_take_back', severity: 'low', programs: false }
};

const STATES: Record<string, ChatActionState> = {
	waiting: 'waiting',
	running: 'running',
	done: 'done',
	failed: 'failed',
	cancelled: 'cancelled',
	withdrawn: 'replaced',
	expired: 'expired'
};

/** A request ends by the person's answer on its page. */
const REQUEST_STATES: Record<string, ChatActionState> = {
	open: 'waiting',
	waiting: 'waiting',
	done: 'approved',
	cancelled: 'declined',
	withdrawn: 'withdrawn',
	expired: 'expired'
};

const FIELDS: Record<string, TextKey> = {
	image: 'assist_act_image',
	version: 'assist_act_field_version',
	copied_from: 'assist_act_copied_from',
	private_keys: 'assist_act_private_keys',
	kind: 'catalog_kind',
	ports: 'editor_ports',
	env_sets: 'env_sets',
	volumes: 'editor_volumes',
	command: 'editor_command',
	entrypoint: 'editor_entrypoint',
	healthcheck: 'editor_docker_check',
	logging: 'editor_logs',
	health_policy: 'editor_when_fails',
	restart: 'editor_restart',
	user: 'editor_user',
	healthy_after_sec: 'editor_healthy_after',
	timeout_sec: 'editor_timeout',
	memory: 'chart_memory',
	networks: 'editor_networks',
	network: 'net_network'
};

/** Fields that carry a name: `env:LOG_LEVEL`, `route:app.example.com`, `check:http 8080`. */
const NAMED_FIELDS: [prefix: string, label: TextKey][] = [
	['env:', 'assist_act_field_env'],
	['route:', 'assist_act_field_route'],
	['check:', 'assist_act_field_check']
];

/** What the API lets a row hold (`cardFieldChars` and `cardValueChars` there). */
const FIELD_MAX = 400;
const VALUE_MAX = 1000;

const OUTCOMES: Record<string, TextKey> = {
	queued: 'assist_act_queued',
	unchanged: 'assist_act_unchanged',
	failed: 'assist_act_failed',
	rolled_back: 'assist_act_went_back',
	rollback_failed: 'assist_act_no_way_back',
	image_unavailable: 'assist_act_no_image',
	refused: 'assist_act_refused',
	not_allowed: 'assist_act_not_allowed',
	changed: 'assist_act_changed',
	busy: 'assist_act_busy',
	unavailable: 'assist_act_unavailable',
	unknown: 'assist_act_unknown'
};

/** The tools whose card the person decides on, here or on the request's page. */
export const CARD_TOOLS = ['prepare_deploy', 'prepare_rollback', 'prepare_restart', 'prepare_stop', 'prepare_run', 'prepare_image_version', 'prepare_entry', 'prepare_env_settings', 'prepare_routes', 'prepare_health_checks', 'prepare_remove', 'prepare_backup', 'prepare_take_back',
	'request_setup', 'request_database_setup', 'request_database_restore', 'request_database_move', 'request_volume_copy', 'request_host_approval', 'request_host_removal'] as const;

const CARD_PARTS = new Set<string>(CARD_TOOLS.map((tool) => `tool-${tool}`));

function impact(kind: Kind, level: Level, secrets: boolean): ApprovalImpact {
	const { severity, why, raised, programs } = KINDS[kind];
	return {
		severity: level === 'ordinary' ? severity : 'high',
		kind: t('assist_act_change'),
		reason: t(level === 'ordinary' ? why : raised ? raised : level === 'interrupts' ? 'assist_act_why_interrupts' : 'assist_act_why_highest'),
		touches: { access: false, host_files: false, programs, secrets, data: false }
	};
}

/** How it ended, in the console's own words. An outcome this console does not know is only "failed". */
function result(kind: Kind, state: ChatActionState, outcome: unknown): string | undefined {
	if (state !== 'done' && state !== 'failed') return undefined;
	const known = typeof outcome === 'string' && Object.hasOwn(OUTCOMES, outcome) ? OUTCOMES[outcome] : undefined;
	return t(known ?? (state === 'done' ? KINDS[kind].done : 'assist_act_failed'));
}

const text = (value: unknown, max: number) => (typeof value === 'string' && value !== '' ? displayText(value, max) : undefined);

function labelOf(kind: Kind | RequestKind, field: string): string {
	if (kind === 'take_back' || isRequestKind(kind)) return requestLabel(field);
	if (Object.hasOwn(FIELDS, field)) return t(FIELDS[field]);
	const named = NAMED_FIELDS.find(([prefix]) => field.startsWith(prefix));
	return named ? t(named[1], { name: field.slice(named[0].length) }) : field;
}

/** Every changed field in a row of its own; null when one cannot be shown whole, because a card must not leave a change out. */
function changesOf(kind: Kind | RequestKind, value: unknown): ChatActionRecord['changes'] | null {
	if (!Array.isArray(value)) return null;
	const whole = (part: unknown, max: number): part is string => typeof part === 'string' && part.length <= max;
	const rows = value.map((row) => {
		if (!isRecord(row) || !whole(row.field, FIELD_MAX) || !row.field || !whole(row.to, VALUE_MAX) || !whole(row.from ?? '', VALUE_MAX)) return null;
		const { field } = row;
		const shown = (value: string) => (kind === 'take_back' || isRequestKind(kind) ? requestValue(kind, field, value) : value);
		const from = text(row.from, VALUE_MAX);
		if (!from && !row.to) return null;
		const before = from && shown(from);
		// An empty value after it is "none" on the card: the setting is taken away.
		return { label: labelOf(kind, displayText(field, FIELD_MAX)), ...(before ? { before } : {}), after: shown(displayText(row.to, VALUE_MAX)) };
	});
	return rows.every((row) => row !== null) ? rows : null;
}

/** The project, or the organization where there is none, then what it is about. */
function whereOf(kind: Kind | RequestKind, output: Record<string, unknown>, entry: string): ChatActionRecord['where'] {
	const project = text(output.project, 200);
	const organization = text(output.org, 200);
	const host = text(output.host, 200);
	const about: Partial<Record<Kind | RequestKind, TextKey | null>> = {
		env: 'assist_act_env_set', backup: 'assist_act_database', database_setup: 'assist_act_database', database_restore: 'assist_act_database', database_move: 'assist_act_database',
		// Their rows name everything.
		setup: null, host_approval: null, host_removal: null, take_back: null
	};
	const label = about[kind] === undefined ? 'assist_act_service' : about[kind];
	return [
		...(!project && organization ? [{ label: t('common_organization'), value: organization }] : [{ label: t('assist_act_project'), value: project ?? '' }]),
		...(label ? [{ label: t(label), value: entry }] : []),
		...(host ? [{ label: t('assist_act_host'), value: host }] : [])
	];
}

/** An action as the API sends it, for the kit's card. Undefined when it is not one, or not one this console can show whole. */
export function actionRecord(output: unknown): ChatActionRecord | undefined {
	if (!isRecord(output) || typeof output.id !== 'string' || typeof output.kind !== 'string') return undefined;
	const request = isRequestKind(output.kind) ? output.kind : undefined;
	if (!request && !Object.hasOwn(KINDS, output.kind)) return undefined;
	const kind = output.kind as Kind | RequestKind;
	const states = request ? REQUEST_STATES : STATES;
	const state = typeof output.state === 'string' && Object.hasOwn(states, output.state) ? states[output.state] : undefined;
	const level = output.level;
	const entry = text(output.entry, 200);
	const changes = changesOf(kind, output.changes);
	if (!state || !entry || !changes || typeof output.expires_at !== 'string' || (level !== 'ordinary' && level !== 'interrupts' && level !== 'highest')) return undefined;
	const shared = {
		id: output.id,
		state,
		where: whereOf(kind, output, entry),
		changes,
		expiresAt: output.expires_at,
		resultText: text(output.detail, 1000)
	};
	if (request) {
		// `changesOf` has checked the rows, and a request always has one.
		const rows = output.changes as Row[];
		if (rows.length === 0) return undefined;
		return {
			...shared,
			title: requestTitle(request, entry, rows),
			impact: requestImpact(request, level, rows),
			// Never left out: without an address the card would offer Confirm, and say of an ended request that nothing changed.
			review: typeof output.review === 'string' ? output.review : '',
			result: requestResult(state, output.outcome)
		};
	}
	const own = kind as Kind;
	return {
		...shared,
		title: t(KINDS[own].title, { entry, host: text(output.host, 200) ?? '' }),
		impact: impact(own, level, Array.isArray(output.changes) && output.changes.some((row) => isRecord(row) && row.field === 'private_keys')),
		detail: text(output.plan, 2000),
		passkey: output.passkey === true,
		progress: t(KINDS[own].progress),
		...(typeof output.started_at === 'string' ? { startedAt: output.started_at } : {}),
		result: result(own, state, output.outcome)
	};
}

/** The API answers after at most 50 seconds, then with `running`. */
const CONFIRM_TIMEOUT_MS = 65_000;
const FOLLOW_EVERY_MS = 3000;
/** A deploy that takes longer shows its end when the chat is opened again. */
const FOLLOW_FOR_MS = 20 * 60_000;

function answerOf(payload: unknown): ChatActionAnswer {
	const record = actionRecord(payload);
	if (!record) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return record;
}

async function decide(id: string, step: 'confirm' | 'cancel'): Promise<ChatActionAnswer | void> {
	try {
		const payload = await apiCall(fetch, `/v1/assistant/actions/${encodeURIComponent(id)}/${step}`, { method: 'POST', body: {}, timeoutMs: CONFIRM_TIMEOUT_MS });
		if (payload !== null) return answerOf(payload);
	} catch (err) {
		if (!(err instanceof ApiError)) throw err;
		if (err.code === 'step_up_required') return { passkey: true };
		// It was decided already, here or in another tab, or it has ended: the answer carries the action as it is.
		if (err.code === 'conflict') return answerOf(err.payload);
		// Refused before anything ran: the assistant may no longer change things for this person, or the chat is gone.
		if (err.code === 'forbidden' || err.code === 'not_found') return { state: 'expired' };
		throw err;
	}
}

/** The chat's changes. `open` says whether the chat is still the one on the screen; a change that runs is asked after until then. */
export function startActions(session: ChatSession, chatId: string, open: () => boolean): ChatActions {
	const following = new Set<string>();
	const stored = async (id: string) => recordsIn(await readChat(chatId)).find((record) => record.id === id);
	async function follow(id: string) {
		if (following.has(id)) return;
		following.add(id);
		const until = Date.now() + FOLLOW_FOR_MS;
		while (Date.now() < until) {
			await new Promise((next) => setTimeout(next, FOLLOW_EVERY_MS));
			if (!open()) break;
			let now: ChatActionRecord | undefined;
			try {
				now = await stored(id);
			} catch (err) {
				// Signed out or deleted: nothing more to learn. Anything else may pass.
				if (err instanceof ApiError && (err.status === 401 || err.status === 404)) break;
				continue;
			}
			if (!open() || !now) break;
			if (now.state === 'running') continue;
			actions.set(now);
			break;
		}
		following.delete(id);
	}
	const actions = new ChatActions({
		session,
		record: actionRecord,
		confirm: async ({ id }) => {
			const answer = (await decide(id, 'confirm')) ?? {};
			if (answer.state === 'running') void follow(id);
			return answer;
		},
		cancel: ({ id }) => decide(id, 'cancel'),
		// The answer to a request is given on its page, so the chat is read again, which also brings its state up to date.
		read: async ({ id }) => (open() ? stored(id) : undefined),
		passkey: stepUp,
		again: ({ title }) => t('assist_act_again', { title })
	});
	for (const record of recordsIn(session.messages)) if (record.state === 'running') void follow(record.id);
	return actions;
}

function recordsIn(messages: ChatSession['messages']): ChatActionRecord[] {
	return messages.flatMap((message) =>
		message.parts.flatMap((part) => {
			if (!CARD_PARTS.has(part.type) || !('output' in part)) return [];
			const record = actionRecord(part.output);
			return record ? [record] : [];
		})
	);
}
