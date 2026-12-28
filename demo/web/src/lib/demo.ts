// The demo's own routes (demo/README.md) and what the page says about their answers.
import { csrfFetch } from '@more-than-code/product-kit-web';

export type Version = 'v1' | 'v2' | 'broken';
export type ActionName = 'deploy' | 'restart' | 'rollback' | 'stop' | 'remove';

export type Action = {
	action: ActionName;
	version?: Version;
	state: 'waiting' | 'running' | 'done' | 'rolled_back' | 'failed';
	/** The deploy runs longer than usual. */
	slow?: boolean;
};

export type Seat = {
	address: string;
	ends_at: string;
	/** Seconds left by the server's clock; the visitor's may be wrong. */
	seconds_left: number;
	container: string;
	version?: Version;
	previous?: Version;
	health?: 'up' | 'down' | 'checking';
	action: Action | null;
	lines: string[];
	checked_at: string | null;
	/** The visitor's project in the real console, view only; missing when that is off. */
	console?: string;
};

/** The visitor's place in line. `offer_seconds` is null until it is their turn. */
export type Line = { place: number; about_seconds: number; offer_seconds: number | null };

export type DemoState = { open: boolean; free: boolean; site_key: string; seat: Seat | null; line: Line | null; chat: boolean; ask: boolean };

/** Why a visit is over: the time ran out, or the visitor (or a restart) ended it earlier. */
export type Ended = 'time' | 'early';

/** A refusal: `code` is the server's word, or `offline` when it did not answer. */
export class Refused extends Error {
	readonly code: string;
	constructor(code: string) {
		super(code);
		this.code = code;
	}
}

export const CSRF_HEADER = 'X-Deploybot-Demo';

async function answer<T>(request: Promise<Response>): Promise<T> {
	let res: Response;
	try {
		res = await request;
	} catch {
		throw new Refused('offline');
	}
	const body = await res.json().catch(() => null);
	if (!res.ok || !body) throw new Refused(typeof body?.error === 'string' ? body.error : 'offline');
	return body as T;
}

function post<T>(path: string, body: unknown): Promise<T> {
	const send = csrfFetch(CSRF_HEADER);
	return answer<T>(send(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }));
}

export const readState = () => answer<DemoState>(fetch('/demo/state'));
/** Takes a seat or a place in line; with an empty token, the seat held for the place. The state then says which. */
export const takeSeat = (turnstile: string) => post<unknown>('/demo/session', { turnstile });
export const act = (action: ActionName, version?: Version) => post<Seat>('/demo/action', version ? { action, version } : { action });
export const endDemo = () => post<unknown>('/demo/end', {});

const REFUSALS: Record<string, string> = {
	line_full: 'The waiting room is full too. Watch the film, and try again in a while.',
	no_place: 'Your turn has passed, so the room went to the next guest. Join the line again.',
	has_seat: 'Someone on your network is already in the demo or in line. Finish there, or wait until that ends.',
	rate_limited: 'That is as often as the demo allows for now. Wait a little and try again.',
	closed: 'The demo is closed for now.',
	check_failed: 'The check that you are a person did not pass. Try it again.',
	unavailable: 'The check that you are a person could not be made. Try again in a minute.',
	busy: 'Deploybot is still working on your last action.',
	nothing_deployed: 'Nothing is deployed yet. Deploy a version first.',
	nothing_to_roll_back: 'There is no earlier version to go back to yet.',
	no_session: 'Your demo has ended.',
	offline: 'The demo did not answer. Check your connection and try again.'
};

export function refusalText(error: unknown): string {
	const code = error instanceof Refused ? error.code : '';
	return REFUSALS[code] ?? 'That did not work. Try again in a moment.';
}

export const VERSION_NAMES: Record<Version, string> = { v1: 'Version 1', v2: 'Version 2', broken: 'The broken version' };

export const isBusy = (seat: Seat) => seat.action?.state === 'waiting' || seat.action?.state === 'running';
export const isDeployed = (seat: Seat) => seat.container !== '' && seat.container !== 'missing';
export const isUp = (seat: Seat) => seat.container === 'running' && !!seat.version && seat.version !== 'broken';

export type Tone = 'neutral' | 'info' | 'success' | 'warning' | 'error';

/** What the app is doing, in one or two words. */
export function appStatus(seat: Seat): { text: string; tone: Tone } {
	switch (seat.container) {
		case '':
			return { text: 'Checking', tone: 'neutral' };
		case 'missing':
			return { text: 'Not deployed', tone: 'neutral' };
		case 'running':
			if (seat.health === 'down') return { text: 'Unhealthy', tone: 'error' };
			return seat.health === 'up' ? { text: 'Healthy', tone: 'success' } : { text: 'Running', tone: 'info' };
		case 'exited':
		case 'created':
			return { text: 'Stopped', tone: 'warning' };
		default:
			return { text: 'Changing', tone: 'info' };
	}
}

/** What the last action did, or is doing. */
export function actionText(seat: Seat): { text: string; tone: 'info' | 'success' | 'warning' | 'error' } | null {
	const a = seat.action;
	if (!a) return null;
	const what = a.version ? VERSION_NAMES[a.version] : 'The app';
	if (a.state === 'waiting') return { text: 'Waiting for a turn: other visitors are deploying right now.', tone: 'info' };
	if (a.state === 'running') {
		const doing: Record<ActionName, string> = {
			deploy: `Deploying ${what[0].toLowerCase()}${what.slice(1)} and checking its health.`,
			restart: 'Restarting the app.',
			rollback: 'Going back to the version before.',
			stop: 'Stopping the app.',
			remove: 'Removing the app.'
		};
		return { text: doing[a.action] + (a.slow ? ' This takes longer than usual.' : ''), tone: 'info' };
	}
	if (a.state === 'rolled_back') {
		const now = seat.version ? VERSION_NAMES[seat.version] : 'The last good version';
		return { text: `${what} failed its health check, so Deploybot put ${now[0].toLowerCase()}${now.slice(1)} back by itself.`, tone: 'success' };
	}
	if (a.state === 'failed') {
		if (a.version === 'broken') return { text: 'The broken version failed its health check. There was no earlier version to put back, so deploy version 1.', tone: 'warning' };
		return { text: 'That did not work this time. Try it again.', tone: 'error' };
	}
	const did: Record<ActionName, string> = {
		deploy: `${what} is live and passed its health check.`,
		restart: 'The app was restarted.',
		rollback: `${seat.version ? VERSION_NAMES[seat.version] : 'The version before'} is live again.`,
		stop: 'The app is stopped.',
		remove: 'The app was removed.'
	};
	return { text: did[a.action], tone: 'success' };
}

export type Step = { text: string; suggest: { action: ActionName; version?: Version } | null };

/** The next thing to try, from what the seat shows and whether the broken version was seen to fail. */
export function nextStep(seat: Seat, sawRecovery: boolean): Step {
	if (!isDeployed(seat) || seat.version === 'broken') return { text: 'Deploy version 1. It takes a few seconds.', suggest: { action: 'deploy', version: 'v1' } };
	if (seat.container !== 'running') return { text: 'The app is stopped, so its address does not answer. Restart it.', suggest: { action: 'restart' } };
	if (sawRecovery) return { text: 'Open the app: it kept working. Now try the other buttons, or read the log.', suggest: null };
	if (seat.version === 'v1') return { text: 'Open the app at its address. Then deploy version 2 and see the page change.', suggest: { action: 'deploy', version: 'v2' } };
	return { text: 'Now deploy the broken version. It fails its health check: watch what Deploybot does.', suggest: { action: 'deploy', version: 'broken' } };
}

/** "19:05" from seconds; never below 0. */
export function clock(seconds: number): string {
	const s = Math.max(0, Math.ceil(seconds));
	return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}
