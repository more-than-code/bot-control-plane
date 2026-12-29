import { isRecord } from './shape.ts';

/**
 * The public demo's view of the console (docs/spec-public-demo.md, Part B): a visitor's own project, view only, until
 * their visit ends. The demo app serves this same build; it marks the page with a `meta` tag and adds `demo` to
 * `/v1/me`. Without the tag, as on console.deploybot.dev, everything here is off and `demo` is ignored.
 */
const MARK = 'meta[name="deploybot-demo"]';

/** How often the page reads the visit and the project again, so it follows the buttons on the demo page. */
export const DEMO_REFRESH_MS = 10_000;
/** The page's load depends on it (`invalidate`). */
export const DEMO_DATA = 'demo:project';
const LAST_SECONDS = 120;

export type Demo = {
	/** When the visit ends, on this browser's `performance.now()` clock. */
	endsAt: number;
	/** The demo page on this origin. */
	backUrl: string;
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
	return { endsAt: now + Math.max(seconds, 0) * 1000, backUrl };
}

export function secondsLeft(demo: Demo, now: number): number {
	return Math.max(0, Math.ceil((demo.endsAt - now) / 1000));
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
 * What to do with a navigation inside the demo's console: only the visitor's own project page is served there.
 * Sign-in means that the visit has ended, and `/` is the demo page here, not the console's home: both load the demo
 * page. `/` is known by its address, because a link that reloads the page (`data-sveltekit-reload`) comes without a
 * route. `to` is null for another site.
 */
export function demoMove(to: { url: Pick<URL, 'pathname'>; route: { id: string | null }; params: Record<string, string> | null } | null, projectIds: readonly string[]): DemoMove {
	if (to == null) return 'stay';
	if (to.route.id === '/signin' || to.url.pathname === '/') return 'leave';
	return to.route.id === '/projects/[id]' && projectIds.includes(to.params?.id ?? '') ? 'stay' : 'cancel';
}
