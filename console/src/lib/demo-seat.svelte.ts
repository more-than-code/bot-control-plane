import { csrfFetch } from '@more-than-code/product-kit-web';
import { demoBusy, demoMoved, demoRefusal, parseDemoSeat, type DemoAction, type DemoSeatView, type DemoVersion } from './demo';
import type { TextKey } from './i18n';
import { isRecord } from './shape';

/** The demo app's write check asks for it (demo/server.go). */
const CSRF_HEADER = 'X-Deploybot-Demo';

/**
 * The visitor's app in the public demo and the five actions on it (docs/spec-public-demo.md, Part C). They are the demo
 * page's own routes: `/v1` takes no write there. One for the page, since the strip and the entry's row both show it.
 */
class DemoSeat {
	view = $state.raw<DemoSeatView | null>(null);
	/** A press is on its way. */
	sending = $state(false);
	/** Why the last press was refused, until the next press or until the app's action moves on, here or on the demo page. */
	refused = $state.raw<TextKey | null>(null);
	readonly busy = $derived(this.sending || demoBusy(this.view));

	/** Reads the seat. False when the visit is over. A failed read keeps what is shown. */
	async read(): Promise<boolean> {
		try {
			const res = await fetch('/demo/state');
			const body: unknown = res.ok ? await res.json() : null;
			if (!isRecord(body)) return true;
			if (body.seat === null) return false;
			const next = parseDemoSeat(body.seat) ?? this.view;
			if (demoMoved(this.view, next)) this.refused = null;
			this.view = next;
		} catch {
			// The next read may work.
		}
		return true;
	}

	/** True when the demo app took it; the work goes on there and `read` follows it. */
	async act(action: DemoAction, version?: DemoVersion): Promise<boolean> {
		if (this.busy) return false;
		return this.#post('/demo/action', version ? { action, version } : { action }, (seat) => (this.view = parseDemoSeat(seat) ?? this.view));
	}

	/** Ends the visit, on the demo page too. */
	end(): Promise<boolean> {
		return this.#post('/demo/end', {});
	}

	async #post(path: string, body: object, done?: (answer: unknown) => void): Promise<boolean> {
		this.sending = true;
		this.refused = null;
		try {
			const res = await csrfFetch(CSRF_HEADER)(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
			const answer: unknown = await res.json().catch(() => null);
			if (res.ok) done?.(answer);
			else this.refused = demoRefusal(isRecord(answer) ? answer.error : null);
		} catch {
			this.refused = demoRefusal('offline');
		} finally {
			this.sending = false;
		}
		return this.refused === null;
	}
}

export const demoSeat = new DemoSeat();
