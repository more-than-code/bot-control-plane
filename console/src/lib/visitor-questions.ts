/**
 * What visitors ask the assistants of deploybot.dev and the demo (api-v1 v1.133, docs/spec-visitor-questions.md), for
 * the server's owner. All of it comes from what strangers wrote, the summaries too: it is shown as plain text, without
 * links.
 */
import { ApiError, apiCall } from './api';
import type { CredentialJson } from './passkey';
import { displayLines } from './reports';
import { displayText, isRecord } from './shape';

const PATH = '/v1/visitor-chats';
const DAY = /^\d{4}-\d{2}-\d{2}$/;

export const VISITOR_CHATS = ['ask', 'demo'] as const;
export type VisitorChatName = (typeof VISITOR_CHATS)[number];
const ENDS = ['answered', 'refused', 'stopped', 'failed'] as const;
export type AnswerEnd = (typeof ENDS)[number];

export type VisitorKey = { madeAt: string | null; chats: number; lastDay: string | null };
export type AskedItem = { text: string; chats: number };
export type Suggestion = { chats: number } & ({ kind: 'fact'; text: string } | { kind: 'sentence'; old: string; new: string });
export type VisitorCount = { chat: VisitorChatName; chats: number; questions: number; chatsBefore: number };
export type SummaryResult = {
	counts: VisitorCount[];
	dropped: number;
	sampled: boolean;
	leftOut: number;
	top: AskedItem[];
	refused: AskedItem[];
	unanswered: AskedItem[];
	suggestions: Suggestion[];
};
/** `result` is null for a week whose summary could not be made. */
export type WeekSummary = { week: number; from: string; to: string; mailedAt: string | null; result: SummaryResult | null };
export type KeptChat = { id: string; chat: VisitorChatName; language: string | undefined; day: string; turns: { question: string; answer: string; end: AnswerEnd }[] };
export type ChatFilter = { chat: VisitorChatName | ''; day: string; words: string };

const unexpected = () => new ApiError(502, 'error', 'The API returned an unexpected response.');
const count = (value: unknown) => (typeof value === 'number' && Number.isInteger(value) && value > 0 ? value : 0);
const day = (value: unknown) => (typeof value === 'string' && DAY.test(value) ? value : null);
const moment = (value: unknown) => (typeof value === 'string' && !Number.isNaN(Date.parse(value)) ? value : null);
const line = (value: unknown, max = 1000) => (typeof value === 'string' ? displayText(value, max) : '');
const chatName = (value: unknown) => VISITOR_CHATS.find((name) => name === value);

function items(payload: unknown): unknown[] {
	if (!isRecord(payload) || !Array.isArray(payload.items)) throw unexpected();
	return payload.items;
}

function parseList<T>(value: unknown, parse: (row: Record<string, unknown>) => T | null): T[] {
	return Array.isArray(value) ? value.filter(isRecord).flatMap((row) => parse(row) ?? []) : [];
}

const asked = (value: unknown) => parseList<AskedItem>(value, (row) => (line(row.text) ? { text: line(row.text), chats: count(row.chats) } : null));

function parseSuggestion(row: Record<string, unknown>): Suggestion | null {
	const chats = count(row.chats);
	if (row.kind === 'fact' && line(row.text)) return { kind: 'fact', text: line(row.text), chats };
	if (row.kind === 'sentence' && line(row.old) && line(row.new)) return { kind: 'sentence', old: line(row.old), new: line(row.new), chats };
	return null;
}

function parseResult(value: unknown): SummaryResult | null {
	if (!isRecord(value)) return null;
	return {
		counts: parseList<VisitorCount>(value.counts, (row) => {
			const chat = chatName(row.chat);
			return chat ? { chat, chats: count(row.chats), questions: count(row.questions), chatsBefore: count(row.chats_before) } : null;
		}),
		dropped: count(value.dropped),
		sampled: value.sampled === true,
		leftOut: count(value.left_out),
		top: asked(value.top),
		refused: asked(value.refused),
		unanswered: asked(value.unanswered),
		suggestions: parseList(value.suggestions, parseSuggestion)
	};
}

function parseSummary(row: unknown): WeekSummary | null {
	if (!isRecord(row)) return null;
	const [from, to] = [day(row.from), day(row.to)];
	return from && to ? { week: count(row.week), from, to, mailedAt: moment(row.mailed_at), result: parseResult(row.result) } : null;
}

function parseChat(row: unknown): KeptChat | null {
	if (!isRecord(row) || typeof row.id !== 'string') return null;
	const [chat, on] = [chatName(row.chat), day(row.day)];
	if (!chat || !on) return null;
	return {
		id: row.id,
		chat,
		language: typeof row.language === 'string' && /^[a-zA-Z-]{2,10}$/.test(row.language) ? row.language : undefined,
		day: on,
		turns: parseList(row.turns, (turn) => ({
			question: displayLines(typeof turn.question === 'string' ? turn.question : '', 65_536),
			answer: displayLines(typeof turn.answer === 'string' ? turn.answer : '', 65_536),
			end: ENDS.find((end) => end === turn.end) ?? 'answered'
		}))
	};
}

export async function loadKey(fetchFn: typeof fetch): Promise<VisitorKey> {
	const payload = await apiCall(fetchFn, `${PATH}/key`);
	if (!isRecord(payload)) throw unexpected();
	return { madeAt: moment(payload.made_at), chats: count(payload.chats), lastDay: day(payload.last_day) };
}

export async function loadSummaries(fetchFn: typeof fetch): Promise<WeekSummary[]> {
	return items(await apiCall(fetchFn, `${PATH}/summaries`)).flatMap((row) => parseSummary(row) ?? []);
}

/** A page of kept chats. The words go in the body, so that they are in no address and no log. */
export async function searchChats(fetchFn: typeof fetch, filter: ChatFilter, cursor = ''): Promise<{ chats: KeptChat[]; next: string }> {
	const payload = await apiCall(fetchFn, `${PATH}/search`, { method: 'POST', body: { ...filter, words: filter.words.trim(), cursor } });
	const chats = items(payload).flatMap((row) => parseChat(row) ?? []);
	return { chats, next: isRecord(payload) && typeof payload.next_cursor === 'string' ? payload.next_cursor : '' };
}

/** Deletes one chat; one that is gone already is what Delete was for. */
export async function deleteChat(id: string): Promise<void> {
	try {
		await apiCall(fetch, `${PATH}/${encodeURIComponent(id)}`, { method: 'DELETE' });
	} catch (err) {
		if (!(err instanceof ApiError) || err.status !== 404) throw err;
	}
}

/** Deletes every kept chat and every summary. */
export async function deleteAll(credential: CredentialJson): Promise<void> {
	await apiCall(fetch, PATH, { method: 'DELETE', body: { credential } });
}

/** Makes the demo server's key; the answer is the only time it can be read. One made before stops working. */
export async function makeKey(credential: CredentialJson): Promise<string> {
	const payload = await apiCall(fetch, `${PATH}/key`, { method: 'POST', body: { credential } });
	if (!isRecord(payload) || typeof payload.key !== 'string' || !payload.key) throw unexpected();
	return payload.key;
}

export async function removeKey(credential: CredentialJson): Promise<void> {
	await apiCall(fetch, `${PATH}/key`, { method: 'DELETE', body: { credential } });
}
