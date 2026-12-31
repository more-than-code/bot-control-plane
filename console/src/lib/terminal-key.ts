import { apiCall } from './api';
import { record } from './database-shape';
import { hostSessionPath } from './host-session-page';
import { approvalLink, parseSessionPage } from './ssh-access';

/**
 * The key of a terminal (api-v1 v1.155): only the browser tab that asked for it can open and use it. `sessionStorage`
 * keeps it on the way to the approval page and back, for this tab alone. A tab has one, and the API holds only its hash;
 * it is worth nothing once that terminal has ended.
 */
const KEY = 'deploybot.terminal';

function storage(): Storage | null {
	try {
		return typeof sessionStorage === 'undefined' ? null : sessionStorage;
	} catch {
		return null;
	}
}

/** False when the browser keeps nothing: then no terminal can open. */
export function rememberTerminal(session: string, key: string): boolean {
	try {
		const store = storage();
		store?.setItem(KEY, JSON.stringify({ session, key }));
		return store != null;
	} catch {
		return false;
	}
}

/** This tab's key of that session, or null. */
export function terminalKey(session: string): string | null {
	try {
		const kept = record(JSON.parse(storage()?.getItem(KEY) ?? 'null'));
		return kept?.session === session && typeof kept.key === 'string' && kept.key !== '' ? kept.key : null;
	} catch {
		return null;
	}
}

export function forgetTerminal(): void {
	try {
		storage()?.removeItem(KEY);
	} catch {
		// Storage is blocked, so nothing is in it.
	}
}

/** Asks for a terminal and keeps its key in this tab. The answer is the link to the approval page, or null when something in the way there is not as expected. */
export async function requestTerminal(fetchFn: typeof fetch, hostId: string, minutes: number): Promise<string | null> {
	const made = record(await apiCall(fetchFn, `/v1/hosts/${encodeURIComponent(hostId)}/terminals`, { method: 'POST', body: { minutes } }));
	if (typeof made?.request_id !== 'string' || typeof made.session_key !== 'string') return null;
	const path = hostSessionPath(made.request_id);
	// The approval page comes back with the session's own id, so the key is kept under that one.
	const session = parseSessionPage(await apiCall(fetchFn, `${path}/page`));
	if (!session || !rememberTerminal(session.session_id, made.session_key)) return null;
	return approvalLink(await apiCall(fetchFn, `${path}/terms`, { method: 'POST', body: {}, sessionKey: made.session_key }), session.approve_at);
}

/** The lengths to choose from, with the server's own. The API checks the bounds. */
const LENGTHS = [15, 30, 60, 120];

export function terminalLengths(minutes: number): number[] {
	return [...new Set([...LENGTHS, minutes])].sort((a, b) => a - b);
}
