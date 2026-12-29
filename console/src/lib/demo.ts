import { t, type TextKey } from './i18n.ts';
import { isRecord } from './shape.ts';
import { isUuid } from './validate.ts';

/**
 * The public demo's view of the console (docs/spec-public-demo.md, Parts B and C): a visitor's own project, view only
 * but for the five actions on the demo's app, until their visit ends. The demo app serves this same build; it marks the page with a `meta` tag and adds `demo` to
 * `/v1/me`. Without the tag, as on console.deploybot.dev, everything here is off and `demo` is ignored.
 */
const MARK = 'meta[name="deploybot-demo"]';

/** How often the page reads the visit and the project again, so it follows the buttons on the demo page. */
export const DEMO_REFRESH_MS = 10_000;
/** How often the page looks at the seat while an action runs, as the demo page does. */
export const DEMO_WATCH_MS = 3_000;
/** The demo app's write check asks for it (demo/server.go). */
export const DEMO_CSRF_HEADER = 'X-Deploybot-Demo';
/** The page's load depends on it (`invalidate`). */
export const DEMO_DATA = 'demo:project';
const LAST_SECONDS = 120;
/** A visit that ends this close to its time ended by time, though this browser's clock may be behind. */
const CLOCK_SLACK_SECONDS = 5;

export type Demo = {
	/** When the visit ends, on this browser's `performance.now()` clock. */
	endsAt: number;
	/** The demo page on this origin. */
	backUrl: string;
	/** The visit comes with the assistant. */
	chat: boolean;
	/** The server the demo runs on, which has a page here. */
	hostId: string | null;
};

/** The page came from the demo app. */
export function isDemoPage(doc: Pick<Document, 'querySelector'> | null = typeof document === 'undefined' ? null : document): boolean {
	return doc?.querySelector(MARK) != null;
}

/** A path on this origin, starting with exactly one `/`; anything else is null. */
function ownPath(value: unknown): string | null {
	return typeof value === 'string' && /^\/(?![/\\])[\w\-./?=&]*$/.test(value) ? value : null;
}

/** `demo` of `/v1/me`. Null when it is missing or odd, or when the demo app did not serve this page. */
export function parseDemo(me: unknown, onDemoPage: boolean, now: number): Demo | null {
	const demo = onDemoPage && isRecord(me) ? me.demo : null;
	if (!isRecord(demo)) return null;
	const { ends_in_seconds: seconds } = demo;
	const backUrl = ownPath(demo.back_url);
	if (!backUrl || typeof seconds !== 'number' || !Number.isFinite(seconds)) return null;
	return { endsAt: now + Math.max(seconds, 0) * 1000, backUrl, chat: demo.chat === true, hostId: typeof demo.host_id === 'string' && isUuid(demo.host_id) ? demo.host_id : null };
}

export function secondsLeft(demo: Demo, now: number): number {
	return Math.max(0, Math.ceil((demo.endsAt - now) / 1000));
}

/** The demo page, told how the visit ended: this tab knows, that page may not have seen the visit. While a visit runs it ignores this. */
export function endUrl(demo: Demo, now: number): string {
	const ended = secondsLeft(demo, now) <= CLOCK_SLACK_SECONDS ? 'time' : 'early';
	return `${demo.backUrl}${demo.backUrl.includes('?') ? '&' : '?'}ended=${ended}`;
}

/** The strip turns from calm to a warning. */
export function lastMinutes(seconds: number): boolean {
	return seconds <= LAST_SECONDS;
}

/** "7:32" */
export function countdown(seconds: number): string {
	return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}

export type DemoMove = 'stay' | 'cancel' | 'leave';

/**
 * What to do with a navigation inside the demo's console: only the visitor's own project and the demo's server have a
 * page there.
 * Sign-in means that the visit has ended, and `/` is the demo page here, not the console's home: both load the demo
 * page. `/` is known by its address, because a link that reloads the page (`data-sveltekit-reload`) comes without a
 * route. `to` is null for another site.
 */
export function demoMove(to: { url: Pick<URL, 'pathname'>; route: { id: string | null }; params: Record<string, string> | null } | null, projectIds: readonly string[], hostId: string | null): DemoMove {
	if (to == null) return 'stay';
	if (to.route.id === '/signin' || to.url.pathname === '/') return 'leave';
	const id = to.params?.id;
	const served = id != null && ((to.route.id === '/projects/[id]' && projectIds.includes(id)) || (to.route.id === '/hosts/[id]' && id === hostId));
	return served ? 'stay' : 'cancel';
}

const VERSIONS = ['v1', 'v2', 'broken'] as const;
export type DemoVersion = (typeof VERSIONS)[number];
const ACTIONS = ['deploy', 'restart', 'rollback', 'stop', 'remove'] as const;
export type DemoAction = (typeof ACTIONS)[number];
const ACTION_STATES = ['waiting', 'running', 'done', 'rolled_back', 'failed'] as const;

/** What the console uses of the visitor's seat (`GET /demo/state`, demo/README.md). */
export type DemoSeatView = {
	/** `running`, `exited`, `missing`, …; empty before the demo's first look. */
	container: string;
	/** Where the app is, which the assistant may link to. */
	address: string | null;
	version: DemoVersion | null;
	previous: DemoVersion | null;
	action: { action: DemoAction; version: DemoVersion | null; state: (typeof ACTION_STATES)[number]; slow: boolean } | null;
};

const oneOf = <T extends string>(list: readonly T[], value: unknown): T | null => list.find((item) => item === value) ?? null;

/** A seat as the demo app sends it, or null when it is missing or odd. */
export function parseDemoSeat(seat: unknown): DemoSeatView | null {
	if (!isRecord(seat) || typeof seat.container !== 'string') return null;
	const raw = isRecord(seat.action) ? seat.action : null;
	const action = oneOf(ACTIONS, raw?.action);
	const state = oneOf(ACTION_STATES, raw?.state);
	return {
		container: seat.container,
		address: typeof seat.address === 'string' && seat.address.startsWith('https://') ? seat.address : null,
		version: oneOf(VERSIONS, seat.version),
		previous: oneOf(VERSIONS, seat.previous),
		action: action && state ? { action, version: oneOf(VERSIONS, raw?.version), state, slow: raw?.slow === true } : null
	};
}

export function demoBusy(seat: DemoSeatView | null): boolean {
	return seat?.action?.state === 'waiting' || seat?.action?.state === 'running';
}

/** A read shows another action, or another state of it, than the one before. */
export function demoMoved(before: DemoSeatView | null, after: DemoSeatView | null): boolean {
	const [a, b] = [before?.action, after?.action];
	return a?.action !== b?.action || a?.version !== b?.version || a?.state !== b?.state;
}

/** Why an action can't run now, or null. The demo app decides; this only saves a press. */
export function demoBlocked(action: DemoAction, seat: DemoSeatView | null): TextKey | null {
	if (!seat) return 'demo_refused_offline';
	if (demoBusy(seat)) return 'demo_refused_busy';
	if (action === 'deploy') return null;
	if (seat.container === '' || seat.container === 'missing') return 'demo_refused_nothing_deployed';
	if (action === 'rollback' && !seat.previous) return 'demo_refused_nothing_to_roll_back';
	return action === 'stop' && seat.container !== 'running' ? 'demo_not_running' : null;
}

const VERSION: Record<DemoVersion, TextKey> = { v1: 'demo_v1', v2: 'demo_v2', broken: 'demo_version_broken' };
const INLINE: Record<DemoVersion, TextKey> = { v1: 'demo_inline_v1', v2: 'demo_inline_v2', broken: 'demo_inline_broken' };

/** A version's name inside a sentence. */
export function demoInline(version: DemoVersion | null): string {
	return t(version ? INLINE[version] : 'demo_inline_last_good');
}

/** What the last action did, or is doing, in the demo page's words (demo/web/src/lib/demo.ts, `actionText`). */
export function demoActionText(seat: DemoSeatView | null): { text: string; tone: 'info' | 'success' | 'warning' | 'error' } | null {
	const last = seat?.action;
	if (!last) return null;
	const version = last.version ?? 'v1'; // a deploy always names its version
	switch (last.state) {
		case 'waiting':
			return { text: t('demo_act_waiting'), tone: 'info' };
		case 'running': {
			const doing: Record<DemoAction, string> = {
				deploy: t('demo_act_deploying', { version: demoInline(version) }),
				restart: t('demo_act_restarting'),
				rollback: t('demo_act_rolling_back'),
				stop: t('demo_act_stopping'),
				remove: t('demo_act_removing')
			};
			return { text: last.slow ? t('demo_act_slow', { text: doing[last.action] }) : doing[last.action], tone: 'info' };
		}
		case 'rolled_back':
			return { text: t('demo_act_put_back', { failed: t(VERSION[version]), version: demoInline(seat.version) }), tone: 'success' };
		case 'failed':
			return last.version === 'broken' ? { text: t('demo_act_failed_broken'), tone: 'warning' } : { text: t('demo_act_failed'), tone: 'error' };
	}
	const did: Record<DemoAction, string> = {
		deploy: t('demo_act_deployed', { version: t(VERSION[version]) }),
		restart: t('demo_act_restarted'),
		rollback: t('demo_act_rolled_back', { version: t(seat.version ? VERSION[seat.version] : 'demo_version_before') }),
		stop: t('demo_act_stopped'),
		remove: t('demo_act_removed')
	};
	return { text: did[last.action], tone: 'success' };
}

const REFUSALS = ['rate_limited', 'busy', 'nothing_deployed', 'nothing_to_roll_back', 'no_session', 'offline'] as const;

/** The sentence for the demo app's refusal (`error` in its answer). */
export function demoRefusal(code: unknown): TextKey {
	const known = oneOf(REFUSALS, code);
	return known ? `demo_refused_${known}` : 'demo_refused_other';
}
