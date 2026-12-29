// The demo's own routes (demo/README.md) and what the page says about their answers.
import { csrfFetch } from '@more-than-code/product-kit-web';
import type { TextKey, Translate } from './i18n.ts';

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

/** The server the demo runs on. A null field is one it did not tell; the three percentages are null outside a visit. */
export type Host = {
	/** `aws`, `gcp`, `azure`, `alibaba`, or `other` for none of these. */
	provider: string | null;
	region: string | null;
	/** `country` is a two-letter code. */
	place: { city: string; country: string } | null;
	cpus: number | null;
	cpu_model: string | null;
	cpu_mhz: number | null;
	memory_bytes: number | null;
	disk_bytes: number | null;
	os_name: string | null;
	online: boolean;
	cpu_percent: number | null;
	memory_percent: number | null;
	disk_percent: number | null;
};

export type DemoState = { open: boolean; free: boolean; site_key: string; seat: Seat | null; line: Line | null; chat: boolean; ask: boolean; host: Host | null };

/** Why a visit is over: the time ran out, or the visitor (or a restart) ended it earlier. */
export type Ended = 'time' | 'early';

/** How the visit ended, from the address the visitor's console leaves to (`endUrl` in console/src/lib/demo.ts). */
export function endedOf(params: URLSearchParams): Ended | null {
	const ended = params.get('ended');
	return ended === 'time' || ended === 'early' ? ended : null;
}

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

const REFUSALS = [
	'line_full', 'no_place', 'has_seat', 'rate_limited', 'closed', 'check_failed', 'unavailable', 'busy', 'nothing_deployed',
	'nothing_to_roll_back', 'no_session', 'offline'
] as const;

/** The key of the page's sentence for a refusal. */
export function refusalKey(error: unknown): TextKey {
	const code = REFUSALS.find((known) => error instanceof Refused && known === error.code);
	return code ? `refused_${code}` : 'refused_other';
}

export const isBusy = (seat: Seat) => seat.action?.state === 'waiting' || seat.action?.state === 'running';
export const isDeployed = (seat: Seat) => seat.container !== '' && seat.container !== 'missing';
export const isUp = (seat: Seat) => seat.container === 'running' && !!seat.version && seat.version !== 'broken';

export type Tone = 'neutral' | 'info' | 'success' | 'warning' | 'error';

/** What the app is doing, in one or two words. */
export function appStatus(seat: Seat): { key: TextKey; tone: Tone } {
	switch (seat.container) {
		case '':
			return { key: 'status_checking', tone: 'neutral' };
		case 'missing':
			return { key: 'status_not_deployed', tone: 'neutral' };
		case 'running':
			if (seat.health === 'down') return { key: 'status_unhealthy', tone: 'error' };
			return seat.health === 'up' ? { key: 'status_healthy', tone: 'success' } : { key: 'status_running', tone: 'info' };
		case 'exited':
		case 'created':
			return { key: 'status_stopped', tone: 'warning' };
		default:
			return { key: 'status_changing', tone: 'info' };
	}
}

/** What the last action did, or is doing. */
export function actionText(seat: Seat, t: Translate): { text: string; tone: 'info' | 'success' | 'warning' | 'error' } | null {
	const a = seat.action;
	if (!a) return null;
	const version = a.version ?? 'v1'; // a deploy always names its version
	if (a.state === 'waiting') return { text: t('act_waiting'), tone: 'info' };
	if (a.state === 'running') {
		const doing: Record<ActionName, string> = {
			deploy: t('act_deploying', { version: t(`inline_${version}`) }),
			restart: t('act_restarting'),
			rollback: t('act_rolling_back'),
			stop: t('act_stopping'),
			remove: t('act_removing')
		};
		return { text: a.slow ? t('act_slow', { text: doing[a.action] }) : doing[a.action], tone: 'info' };
	}
	if (a.state === 'rolled_back') {
		const now = t(seat.version ? `inline_${seat.version}` : 'inline_last_good');
		return { text: t('act_put_back', { failed: t(`version_${version}`), version: now }), tone: 'success' };
	}
	if (a.state === 'failed') {
		if (a.version === 'broken') return { text: t('act_failed_broken'), tone: 'warning' };
		return { text: t('act_failed'), tone: 'error' };
	}
	const did: Record<ActionName, string> = {
		deploy: t('act_deployed', { version: t(`version_${version}`) }),
		restart: t('act_restarted'),
		rollback: t('act_rolled_back', { version: t(seat.version ? `version_${seat.version}` : 'version_before') }),
		stop: t('act_stopped'),
		remove: t('act_removed')
	};
	return { text: did[a.action], tone: 'success' };
}

export type Step = { key: TextKey; suggest: { action: ActionName; version?: Version } | null };

/** The next thing to try, from what the seat shows and whether the broken version was seen to fail. */
export function nextStep(seat: Seat, sawRecovery: boolean): Step {
	if (!isDeployed(seat) || seat.version === 'broken') return { key: 'step_first', suggest: { action: 'deploy', version: 'v1' } };
	if (seat.container !== 'running') return { key: 'step_restart', suggest: { action: 'restart' } };
	if (sawRecovery) return { key: 'step_recovered', suggest: null };
	if (seat.version === 'v1') return { key: 'step_second', suggest: { action: 'deploy', version: 'v2' } };
	return { key: 'step_broken', suggest: { action: 'deploy', version: 'broken' } };
}

/** "19:05" from seconds; never below 0. */
export function clock(seconds: number): string {
	const s = Math.max(0, Math.ceil(seconds));
	return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}
