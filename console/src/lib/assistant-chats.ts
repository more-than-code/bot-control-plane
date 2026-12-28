/**
 * The support agent's chats (api-v1 v1.116, docs/spec-support-agent.md, step 2): what the console reads and deletes,
 * and what it accepts of the agent's cards. Sending a message is `$lib/assistant-session`.
 */
import type { ChatEnd, ChatMessage } from '@more-than-code/product-kit-web/chat';
import type { ReportDraft } from '@more-than-code/product-kit-web/report-card';
import { ApiError, apiCall } from './api';
import { displayText, isRecord } from './shape';

export const CHATS_PATH = '/v1/assistant/chats';

export type PastChat = { id: string; title: string; updatedAt: string };

const unexpected = () => new ApiError(502, 'error', 'The API returned an unexpected response.');

function parseChat(value: unknown): PastChat | null {
	if (!isRecord(value) || typeof value.id !== 'string' || typeof value.title !== 'string') return null;
	if (typeof value.updated_at !== 'string' || Number.isNaN(Date.parse(value.updated_at))) return null;
	return { id: value.id, title: displayText(value.title, 200), updatedAt: value.updated_at };
}

/** The person's own chats, newest first. */
export async function listChats(): Promise<PastChat[]> {
	const payload = await apiCall(fetch, CHATS_PATH);
	if (!isRecord(payload) || !Array.isArray(payload.items)) throw unexpected();
	return payload.items.map(parseChat).filter((chat): chat is PastChat => chat != null);
}

const ENDS: readonly string[] = ['refused', 'stopped', 'deadline', 'length', 'error'] satisfies ChatEnd[];

function parseMessage(value: unknown): ChatMessage | null {
	if (!isRecord(value) || typeof value.id !== 'string' || (value.role !== 'user' && value.role !== 'assistant') || !Array.isArray(value.parts)) return null;
	const parts = value.parts.filter((part) => isRecord(part) && typeof part.type === 'string' && (part.type !== 'text' || typeof part.text === 'string'));
	const end = typeof value.ended === 'string' && ENDS.includes(value.ended) ? (value.ended as ChatEnd) : undefined;
	// A note of the program's, not the person's words: the chat shows nothing for it.
	const followUp = value.role === 'user' && typeof value.follow_up === 'string' ? value.follow_up : undefined;
	return { id: value.id, role: value.role, parts: parts as ChatMessage['parts'], ...(end || followUp ? { metadata: { ...(end && { end }), ...(followUp && { followUp }) } } : {}) };
}

/** One chat's messages, to go on with it. */
export async function readChat(id: string): Promise<ChatMessage[]> {
	const payload = await apiCall(fetch, `${CHATS_PATH}/${encodeURIComponent(id)}`);
	if (!isRecord(payload) || !Array.isArray(payload.messages)) throw unexpected();
	return payload.messages.map(parseMessage).filter((message): message is ChatMessage => message != null);
}

/** Deletes a chat. False when it did not work; one that is gone already is done. */
export async function deleteChat(id: string): Promise<boolean> {
	try {
		await apiCall(fetch, `${CHATS_PATH}/${encodeURIComponent(id)}`, { method: 'DELETE' });
		return true;
	} catch (err) {
		return err instanceof ApiError && err.status === 404;
	}
}

/** The turn a message belongs to: its id is the turn's, with the role behind it once it is stored. */
export function turnOf(message: Pick<ChatMessage, 'id'>): string {
	return message.id.slice(0, 36);
}

/** The draft in a `propose_report` card. */
export function proposedReport(output: unknown): ReportDraft | null {
	const report = isRecord(output) ? output.report : null;
	if (!isRecord(report) || typeof report.title !== 'string' || typeof report.details !== 'string') return null;
	return { kind: report.kind === 'requirement' ? 'requirement' : 'defect', title: report.title, details: report.details };
}

export type PageLink = { page: string; name: string; href: string };

/** The page in a `link_page` card. Only a path of this console: the API builds it, and nothing else becomes a button. */
export function pageLink(output: unknown): PageLink | null {
	if (!isRecord(output) || typeof output.page !== 'string' || typeof output.href !== 'string') return null;
	if (!/^\/[a-z][a-z0-9/-]*(\?tab=[a-z]+)?$/.test(output.href) || output.href.includes('//')) return null;
	return { page: output.page, name: typeof output.name === 'string' ? displayText(output.name, 80) : '', href: output.href };
}
