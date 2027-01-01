import { apiCall } from './api';
import { record } from './database-shape';
import { hostSessionPath } from './host-session-page';
import { approvalLink, parseSessionPage } from './ssh-access';

/**
 * The key of a terminal (api-v1 v1.155): only the browser tab that asked for it can open and use it. `sessionStorage`
 * keeps it on the way to the approval page and back, for this tab alone. The API holds only its hash; it is worth
 * nothing once that terminal has ended.
 */
const KEY = 'deploybot.terminal';
/** Asking for another terminal must not lose the key of the one that is open. Older ones have ended or never opened. */
const KEPT = 5;

function storage(): Storage | null {
	try {
		return typeof sessionStorage === 'undefined' ? null : sessionStorage;
	} catch {
		return null;
	}
}

type Kept = { session: string; key: string };

/** The newest first. */
function keptKeys(): Kept[] {
	try {
		const kept: unknown = JSON.parse(storage()?.getItem(KEY) ?? '[]');
		return Array.isArray(kept) ? kept.filter((one): one is Kept => typeof record(one)?.session === 'string' && typeof one.key === 'string' && one.key !== '') : [];
	} catch {
		return [];
	}
}

/** False when the browser keeps nothing: then no terminal can open. */
export function rememberTerminal(session: string, key: string): boolean {
	try {
		const store = storage();
		store?.setItem(KEY, JSON.stringify([{ session, key }, ...keptKeys().filter((one) => one.session !== session)].slice(0, KEPT)));
		return store != null;
	} catch {
		return false;
	}
}

/** This tab's key of that session, or null. */
export function terminalKey(session: string): string | null {
	return keptKeys().find((one) => one.session === session)?.key ?? null;
}

/** Forgets the key of one session, or at a sign-out all of them. */
export function forgetTerminal(session?: string): void {
	try {
		const left = session === undefined ? [] : keptKeys().filter((one) => one.session !== session);
		if (left.length > 0) storage()?.setItem(KEY, JSON.stringify(left));
		else storage()?.removeItem(KEY);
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
