// Counts visits in the GoatCounter of deploybot.dev: this page, and how far a visitor gets (demo/README.md, "Counting
// visits"). It sends fixed words only: never an address, a project, or anything a visitor typed or an app logged.
import { SIGNUP_URL } from './site.ts';
import type { DemoState } from './demo.ts';

export const COUNT_ORIGIN = 'https://deploybot.goatcounter.com';
/** Only the hosted demo counts, not a copy somewhere else or a local run. */
const COUNTED_HOST = 'demo.deploybot.dev';

// The dashboard is shared with the site's pages, whose names are paths such as /docs.
const TITLES = {
	'/demo.deploybot.dev': 'Demo: page',
	'demo-start': 'Demo: started a visit',
	'demo-deploy': 'Demo: deployed a version',
	'demo-console': 'Demo: opened the console',
	'demo-chat': 'Demo: wrote to the assistant',
	'demo-signup': 'Demo: went to create an account',
	'site-chat': 'Site: opened the support chat'
};
export type Counted = keyof typeof TITLES;

/** The site a visitor came from, or '' for this one and for anything that is not a web page. */
function siteOf(from: string): string {
	try {
		const { origin, protocol, hostname } = new URL(from);
		return /^https?:$/.test(protocol) && hostname !== COUNTED_HOST ? origin : '';
	} catch {
		return '';
	}
}

/** The request for one count. Of the page a visitor came from it names the site only, and never this one. */
export function countUrl(what: Counted, from: string, screenWidth: number): string {
	const query = new URLSearchParams({ p: what, t: TITLES[what], s: String(screenWidth) });
	const site = siteOf(from);
	if (!what.startsWith('/')) query.set('e', 'true');
	else if (site) query.set('r', site);
	return `${COUNT_ORIGIN}/count?${query}`;
}

const sent = new Set<Counted>();

/** Counts a page or a step, once while the page is open. It never throws: a count that fails is lost, and the demo goes on. */
export function count(what: Counted): void {
	try {
		if (location.hostname !== COUNTED_HOST || navigator.webdriver || sent.has(what)) return;
		sent.add(what);
		const url = countUrl(what, document.referrer, screen.width);
		// keepalive: a link that leaves the page does not stop it.
		fetch(url, { mode: 'no-cors', credentials: 'omit', referrerPolicy: 'no-referrer', cache: 'no-store', keepalive: true }).catch(() => {});
	} catch {
		// Nobody needs to know.
	}
}

/** The steps a visitor has taken, from the server's state: a deploy counts from a button and from the assistant. */
export function stepsTaken({ seat }: Pick<DemoState, 'seat'>): Counted[] {
	if (!seat) return [];
	return seat.action?.action === 'deploy' ? ['demo-start', 'demo-deploy'] : ['demo-start'];
}

/** The step that following a link is, if it is one. */
export function stepOfLink(href: string, origin: string): Counted | null {
	if (href.startsWith(SIGNUP_URL)) return 'demo-signup';
	return href.startsWith(`${origin}/projects/`) ? 'demo-console' : null;
}
