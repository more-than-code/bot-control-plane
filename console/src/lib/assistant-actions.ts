/**
 * The changes the assistant prepares in the chat (api-v1 v1.124, docs/spec-deploy-agent.md, step 2): the API's stored
 * action as the kit's card shows it, and what Confirm and Cancel send. The level and what a change touches come from
 * the table below, never from the assistant.
 */
import { ChatActions, type ChatActionAnswer, type ChatActionRecord, type ChatActionState, type ChatSession } from '@more-than-code/product-kit-web/chat';
import type { ApprovalImpact, ApprovalSeverity } from '@more-than-code/product-kit-web/approval';
import { ApiError, apiCall } from './api';
import { readChat } from './assistant-chats';
import { t, type TextKey } from './i18n';
import { stepUp } from './passkey-gate';
import { displayText, isRecord } from './shape';

type Kind = 'deploy' | 'rollback' | 'restart' | 'stop' | 'run' | 'version';
type Level = 'ordinary' | 'interrupts' | 'highest';

const KINDS: Record<Kind, { title: TextKey; progress: TextKey; done: TextKey; why: TextKey; severity: ApprovalSeverity; programs: boolean }> = {
	deploy: { title: 'assist_act_deploy', progress: 'assist_act_deploying', done: 'assist_act_deployed', why: 'assist_act_why_service', severity: 'medium', programs: true },
	rollback: { title: 'assist_act_rollback', progress: 'assist_act_rolling_back', done: 'assist_act_rolled_back', why: 'assist_act_why_service', severity: 'high', programs: true },
	restart: { title: 'assist_act_restart', progress: 'assist_act_restarting', done: 'assist_act_restarted', why: 'assist_act_why_service', severity: 'medium', programs: true },
	stop: { title: 'assist_act_stop', progress: 'assist_act_stopping', done: 'assist_act_stopped', why: 'assist_act_why_service', severity: 'high', programs: true },
	run: { title: 'assist_act_run', progress: 'assist_act_starting', done: 'assist_act_started', why: 'assist_act_why_run', severity: 'medium', programs: true },
	version: { title: 'assist_act_version', progress: 'assist_act_saving', done: 'assist_act_saved', why: 'assist_act_why_version', severity: 'low', programs: false }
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

const FIELDS: Record<string, TextKey> = { image: 'assist_act_image', version: 'assist_act_field_version' };

const OUTCOMES: Record<string, TextKey> = {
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

/** The tools that prepare a change; each one's card is the same. */
export const PREPARE_TOOLS = ['prepare_deploy', 'prepare_rollback', 'prepare_restart', 'prepare_stop', 'prepare_run', 'prepare_image_version'] as const;

function impact(kind: Kind, level: Level): ApprovalImpact {
	const { severity, why, programs } = KINDS[kind];
	return {
		severity: level === 'ordinary' ? severity : 'high',
		kind: t('assist_act_change'),
		reason: t(level === 'ordinary' ? why : level === 'interrupts' ? 'assist_act_why_interrupts' : 'assist_act_why_highest'),
		touches: { access: false, host_files: false, programs, secrets: false, data: false }
	};
}

/** How it ended, in the console's own words. An outcome this console does not know is only "failed". */
function result(kind: Kind, state: ChatActionState, outcome: unknown): string | undefined {
	if (state !== 'done' && state !== 'failed') return undefined;
	const known = typeof outcome === 'string' && Object.hasOwn(OUTCOMES, outcome) ? OUTCOMES[outcome] : undefined;
	return t(known ?? (state === 'done' ? KINDS[kind].done : 'assist_act_failed'));
}

const text = (value: unknown, max: number) => (typeof value === 'string' && value !== '' ? displayText(value, max) : undefined);

/** Every changed field in a row of its own; null when one cannot be read, because a card must not leave a change out. */
function changesOf(value: unknown): ChatActionRecord['changes'] | null {
	if (value == null) return [];
	if (!Array.isArray(value)) return null;
	const rows = value.map((row) => {
		const field = isRecord(row) ? text(row.field, 100) : undefined;
		const after = isRecord(row) ? text(row.to, 1000) : undefined;
		if (!isRecord(row) || !field || !after) return null;
		const before = text(row.from, 1000);
		return { label: Object.hasOwn(FIELDS, field) ? t(FIELDS[field]) : field, ...(before ? { before } : {}), after };
	});
	return rows.every((row) => row !== null) ? rows : null;
}

/** An action as the API sends it, for the kit's card. Undefined when it is not one, or not one this console can show whole. */
export function actionRecord(output: unknown): ChatActionRecord | undefined {
	if (!isRecord(output) || typeof output.id !== 'string' || typeof output.kind !== 'string' || !Object.hasOwn(KINDS, output.kind)) return undefined;
	const state = typeof output.state === 'string' && Object.hasOwn(STATES, output.state) ? STATES[output.state] : undefined;
	const level = output.level;
	const entry = text(output.entry, 200);
	const changes = changesOf(output.changes);
	if (!state || !entry || !changes || typeof output.expires_at !== 'string' || (level !== 'ordinary' && level !== 'interrupts' && level !== 'highest')) return undefined;
	const kind = output.kind as Kind;
	const host = text(output.host, 200);
	return {
		id: output.id,
		state,
		title: t(KINDS[kind].title, { entry }),
		impact: impact(kind, level),
		where: [
			{ label: t('assist_act_project'), value: text(output.project, 200) ?? '' },
			{ label: t('assist_act_service'), value: entry },
			...(host ? [{ label: t('assist_act_host'), value: host }] : [])
		],
		changes,
		detail: text(output.plan, 2000),
		expiresAt: output.expires_at,
		passkey: output.passkey === true,
		progress: t(KINDS[kind].progress),
		...(typeof output.started_at === 'string' ? { startedAt: output.started_at } : {}),
		result: result(kind, state, output.outcome),
		resultText: text(output.detail, 1000)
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
	async function follow(id: string) {
		if (following.has(id)) return;
		following.add(id);
		const until = Date.now() + FOLLOW_FOR_MS;
		while (Date.now() < until) {
			await new Promise((next) => setTimeout(next, FOLLOW_EVERY_MS));
			if (!open()) break;
			let now: ChatActionRecord | undefined;
			try {
				now = recordsIn(await readChat(chatId)).find((record) => record.id === id);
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
		passkey: stepUp,
		again: ({ title }) => t('assist_act_again', { title })
	});
	for (const record of recordsIn(session.messages)) if (record.state === 'running') void follow(record.id);
	return actions;
}

function recordsIn(messages: ChatSession['messages']): ChatActionRecord[] {
	return messages.flatMap((message) =>
		message.parts.flatMap((part) => {
			if (!part.type.startsWith('tool-prepare_') || !('output' in part)) return [];
			const record = actionRecord(part.output);
			return record ? [record] : [];
		})
	);
}
