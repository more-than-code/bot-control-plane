import { isConnectRequestId } from './connect-request';
import { isUuid } from './validate';

/**
 * Where Connect GitHub returns after github.com (spec-console-embedded §12 A2): the project, and the connect request
 * when it started from `/connect/<id>`. The page that starts it keeps them in `sessionStorage` (this tab, this origin)
 * for 10 minutes, like the `bot_github_return` and `bot_github_connect` cookies before; the callback page takes them
 * once. Nothing in it is secret, and the API binds the state to the user, so a stale or edited value only changes
 * which console page the browser lands on.
 */
export const GITHUB_RETURN_KEY = 'deploybot.github_return';
const MAX_AGE_MS = 10 * 60 * 1000;

export type GitHubReturn = { project: string; connect: string };

function storage(): Storage | null {
	try {
		return typeof sessionStorage === 'undefined' ? null : sessionStorage;
	} catch {
		return null;
	}
}

/** Keeps the return target; a start from Settings passes no connect request, which drops one left by an earlier start. */
export function rememberGitHubReturn(project: string, connect = '', now = Date.now()): void {
	try {
		storage()?.setItem(GITHUB_RETURN_KEY, JSON.stringify({ project, connect, at: now }));
	} catch {
		// Storage full or blocked: the callback falls back to the API's answer.
	}
}

/** A same-origin tab this page opened, whose storage can take the kept target. */
export type ReturnTab = { sessionStorage: Pick<Storage, 'setItem'> };

/** Copies the kept target into a new tab's storage (Connect GitHub in a new tab, DD 6he4); best effort. */
export function copyGitHubReturn(tab: ReturnTab): void {
	try {
		const kept = storage()?.getItem(GITHUB_RETURN_KEY);
		if (kept != null) tab.sessionStorage.setItem(GITHUB_RETURN_KEY, kept);
	} catch {
		// Storage blocked: the callback page falls back to the API's project.
	}
}

/** The kept target, removed as it is read. A missing, expired or malformed value is empty strings. */
export function takeGitHubReturn(now = Date.now()): GitHubReturn {
	const store = storage();
	let raw: string | null = null;
	try {
		raw = store?.getItem(GITHUB_RETURN_KEY) ?? null;
		store?.removeItem(GITHUB_RETURN_KEY);
	} catch {
		raw = null;
	}
	let value: unknown;
	try {
		value = raw ? JSON.parse(raw) : null;
	} catch {
		value = null;
	}
	if (!value || typeof value !== 'object') return { project: '', connect: '' };
	const record = value as Record<string, unknown>;
	if (typeof record.at !== 'number' || now - record.at > MAX_AGE_MS || now < record.at) return { project: '', connect: '' };
	return {
		project: typeof record.project === 'string' && isUuid(record.project) ? record.project : '',
		connect: isConnectRequestId(record.connect) ? record.connect : ''
	};
}
