// The chat of the page /ask: its limits, its links and the human check before the first question.
import { SIGNUP_URL, SITE_URL, SUPPORT_EMAIL } from '../site.ts';
import type en from './en.ts';

export const ASK_PATH = '/demo/ask';
export const START_PATH = `${ASK_PATH}/start`;
const CONVERSATION_PATH = `${ASK_PATH}/conversation`;
export const askStopPath = (turn: string) => `${ASK_PATH}/${turn}/stop`;
/** The server's name for this page's human check. */
export const ASK_ACTION = 'ask';

/**
 * What an answer may link to, always in a new tab: the site, the console, the demo's start page and our address. Not
 * the kit's `links`, which opens a page of the same origin in place, and in place is inside the site's frame.
 */
export function askLink(address: string, here: string): 'external' | 'text' {
	let url: URL;
	try {
		url = new URL(address, here);
	} catch {
		return 'text';
	}
	const known =
		url.origin === SITE_URL ||
		url.origin === new URL(SIGNUP_URL).origin ||
		(url.origin === new URL(here).origin && url.pathname === '/') ||
		url.href === `mailto:${SUPPORT_EMAIL}`;
	return known ? 'external' : 'text';
}

type Words = typeof en;
type Problem = { [Key in keyof Words]: Key extends `problem_${infer Code}` ? Code : never }[keyof Words];
const PROBLEMS: readonly string[] = [
	'check_failed', 'check_missing', 'unavailable', 'rate_limited', 'chat_resting', 'chat_full', 'chat_off', 'no_session'
] satisfies Problem[];
/** The key of the page's own sentence for a refusal; undefined leaves the kit's. */
export const problemKey = (code: string | undefined): `problem_${Problem}` | undefined =>
	code !== undefined && PROBLEMS.includes(code) ? `problem_${code as Problem}` : undefined;

const refusal = (code: string) => Response.json({ error: code }, { status: 403 });

/**
 * The chat's `fetch`: before the first question it asks for the human check and opens a conversation. A conversation
 * that the server no longer has starts with a new check, and one that a reloaded page reads back goes on without one.
 * `pass` rejects when the check cannot be shown. `keepFields` is the session's: what the page says about keeping.
 */
export function askFetch(
	send: typeof fetch,
	pass: (signal?: AbortSignal | null) => Promise<string>,
	keepFields: () => object
): typeof fetch {
	let open = false;
	return async (input, init) => {
		if (input === CONVERSATION_PATH) {
			const answer = await send(input, init);
			const read = answer.ok ? await answer.clone().json().catch(() => null) : null;
			// `running` alone: the first answer is still being written while the site's page changed.
			if (read?.messages?.length > 0 || read?.running) open = true;
			return answer;
		}
		if (input !== ASK_PATH) return send(input, init);
		if (!open) {
			let turnstile: string;
			try {
				turnstile = await pass(init?.signal);
			} catch (error) {
				if (init?.signal?.aborted) throw error;
				return refusal('check_missing');
			}
			const started = await send(START_PATH, {
				method: 'POST',
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify({ turnstile, ...keepFields() }),
				signal: init?.signal
			});
			if (!started.ok) return started;
			open = true;
		}
		const answer = await send(input, init);
		if (answer.status === 401) open = false;
		return answer;
	};
}
