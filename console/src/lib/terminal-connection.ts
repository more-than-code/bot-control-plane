/**
 * The page's end of a terminal that the person types in (api-v1 v1.155, docs/spec-ssh-terminal.md; the messages are in
 * api/README.md, "SSH relay"). It moves bytes between the API's websocket and the component that draws them, and keeps
 * nothing. Both directions are counted in bytes from the start of the terminal, so nothing is typed twice and what got
 * lost is known. It is kept out of the page so that it is tested with a stub socket and timer.
 */

/** The longest message (wire.MaxPiece) and the most input that waits (wire.MaxWaiting): fixed by the protocol. */
export const MAX_PIECE = 32 * 1024;
export const MAX_WAITING = 256 * 1024;
/** The relay sets at most two sizes a second; the second one of a redraw has to come later than that. */
const REDRAW_MS = 600;
/** So much is drawn in one go, and then the page gets its turn, so that End now works also under heavy output. */
export const DRAW_PIECE = 4 * 1024;
const RETRY_FIRST_MS = 500;
const RETRY_MOST_MS = 8_000;

export type TerminalSize = { columns: number; rows: number };

/** What draws the terminal. */
export type TerminalScreen = {
	/** Empties it. */
	reset(): void;
	/** Draws bytes and calls `drawn` when it has. */
	write(bytes: Uint8Array, drawn: () => void): void;
	/** Old output is drawn again: the terminal sends none of its own answers. */
	replaying(on: boolean): void;
};

/**
 * `connecting`: also after a cut, it goes on by itself. The others are final: `elsewhere`, the same terminal goes on in
 * another tab; `no_key`, this tab may not use it; `ended`.
 */
export type TerminalLink = 'connecting' | 'connected' | 'elsewhere' | 'no_key' | 'ended';

const FINAL: Record<number, TerminalLink> = { 4001: 'no_key', 4002: 'elsewhere', 4003: 'ended' };

export type TerminalSocket = Pick<WebSocket, 'send' | 'close' | 'binaryType' | 'onopen' | 'onmessage' | 'onclose'>;

type Options = {
	key: string;
	open: () => TerminalSocket;
	screen: TerminalScreen;
	size: TerminalSize;
	onlink: (link: TerminalLink) => void;
	/**
	 * Something typed never reached the host's side, and it is not typed again. What stood on the line before it is still
	 * there, so nothing more is sent until `goOn`: the person looks at the line first.
	 */
	onlost: () => void;
	/** Calls back once after `ms`; the answer stops it. */
	after?: (ms: number, run: () => void) => () => void;
};

type State = { screen?: number; replay?: number; input?: number; reached?: number; typed: number };

const place = (n: unknown): n is number => Number.isSafeInteger(n) && (n as number) >= 0;

/** A `state` message, or null for anything else. The first one of a connection has every place. */
function parseState(text: string, first: boolean): State | null {
	let m: Record<string, unknown> | null;
	try {
		m = JSON.parse(text);
	} catch {
		return null;
	}
	if (m === null || typeof m !== 'object' || m.type !== 'state' || !place(m.typed)) return null;
	if (!first) return { typed: m.typed };
	const { screen, replay, input, reached } = m;
	return place(screen) && place(replay) && place(input) && place(reached) ? { screen, replay, input, reached, typed: m.typed } : null;
}

function browserAfter(ms: number, run: () => void): () => void {
	const timer = setTimeout(run, ms);
	return () => clearTimeout(timer);
}

export class TerminalConnection {
	#options: Options;
	#after: NonNullable<Options['after']>;
	#socket: TerminalSocket | null = null;
	#link: TerminalLink = 'connecting';
	#size: TerminalSize;
	#stopped = false;
	/** Something typed was lost, and the person has not gone on yet. */
	#held = false;
	/** The first state of this connection has come. */
	#ready = false;
	/** The place after the last byte that this tab typed, in any connection; null before the first one. */
	#sent: number | null = null;
	/** Up to here no input waits any more. */
	#typed = 0;
	/** The place after the last byte that came for the screen. */
	#shown = 0;
	#replayTo: number | null = null;
	#retryMs = RETRY_FIRST_MS;
	#timers = new Set<() => void>();
	#stopRetry: (() => void) | null = null;

	constructor(options: Options) {
		this.#options = options;
		this.#after = options.after ?? browserAfter;
		this.#size = options.size;
		this.#connect();
	}

	/**
	 * Types bytes: everything that goes to the host passes here. False when they can't go, and then none of them went: a
	 * piece missing in the middle of a pasted script is worse than no script. Nor does anything after them, until `goOn`.
	 */
	type(bytes: Uint8Array): boolean {
		if (this.#held) return false;
		if (!this.#ready || this.#sent === null || !this.#socket || this.#sent + bytes.length > this.#typed + MAX_WAITING) {
			if (this.#link !== 'ended' && this.#link !== 'no_key') this.#hold();
			return false;
		}
		for (let i = 0; i < bytes.length; i += MAX_PIECE) this.#socket.send(bytes.slice(i, i + MAX_PIECE));
		this.#sent += bytes.length;
		return true;
	}

	/** The person has seen that something was lost. */
	goOn() {
		this.#held = false;
	}

	#hold() {
		if (this.#held) return;
		this.#held = true;
		this.#options.onlost();
	}

	resize(size: TerminalSize) {
		this.#size = size;
		// While old output is drawn again the redraw at its end sends it.
		if (this.#ready && this.#replayTo === null) this.#sendSize(size);
	}

	/** The person takes the terminal back from another tab. */
	useHere() {
		if (this.#link !== 'elsewhere' || this.#stopped) return;
		this.#tell('connecting');
		this.#connect();
	}

	/** Tries again at once, such as when the person comes back to the tab. */
	retry() {
		if (!this.#stopRetry) return;
		this.#stopRetry();
		this.#stopRetry = null;
		this.#connect();
	}

	/** The page goes away. The terminal goes on at the host for a while. */
	stop() {
		this.#stopped = true;
		this.#stopRetry?.();
		this.#stopRetry = null;
		const socket = this.#socket;
		this.#drop();
		socket?.close();
	}

	#connect() {
		const socket = this.#options.open();
		this.#socket = socket;
		socket.binaryType = 'arraybuffer';
		const mine = (run: () => void) => () => {
			if (this.#socket === socket) run();
		};
		socket.onopen = mine(() => socket.send(JSON.stringify({ type: 'key', key: this.#options.key })));
		socket.onmessage = (event) => mine(() => this.#message(event.data))();
		socket.onclose = (event) => mine(() => this.#closed(event.code))();
	}

	#message(data: unknown) {
		if (data instanceof ArrayBuffer && this.#ready) return this.#output(new Uint8Array(data));
		const state = typeof data === 'string' ? parseState(data, !this.#ready) : null;
		// Nothing else is ever sent. A place that is not known would type over a hole.
		if (!state) return this.#socket?.close();
		if (this.#ready) {
			this.#typed = Math.max(this.#typed, state.typed);
			return;
		}
		this.#begin(state as Required<State>);
	}

	#begin(state: Required<State>) {
		const { screen } = this.#options;
		const lost = this.#sent !== null && this.#sent > state.reached;
		this.#sent = state.input;
		this.#typed = state.typed;
		this.#shown = state.screen;
		this.#replayTo = state.replay > state.screen ? state.replay : null;
		this.#ready = true;
		this.#retryMs = RETRY_FIRST_MS;
		screen.reset();
		screen.replaying(this.#replayTo !== null);
		if (this.#replayTo === null) this.#sendSize(this.#size);
		this.#tell('connected');
		if (lost) this.#hold();
	}

	#output(bytes: Uint8Array) {
		const socket = this.#socket;
		const from = this.#shown;
		this.#shown += bytes.length;
		const { screen } = this.#options;
		// The old output ends inside this piece: only what follows it may get an answer.
		const old = this.#replayTo === null ? 0 : Math.min(bytes.length, this.#replayTo - from);
		const seen = (at: number, last: boolean) => () => {
			if (this.#socket !== socket) return;
			socket?.send(JSON.stringify({ type: 'seen', at }));
			if (last) this.#replayed();
		};
		if (old > 0) screen.write(bytes.subarray(0, old), seen(from + old, from + old === this.#replayTo));
		if (old < bytes.length) screen.write(bytes.subarray(old), seen(from + bytes.length, false));
	}

	/** The old output is drawn. A changed size makes an editor or `top` draw its whole screen again. */
	#replayed() {
		this.#replayTo = null;
		this.#options.screen.replaying(false);
		const { columns, rows } = this.#size;
		this.#sendSize({ columns, rows: rows > 2 ? rows - 1 : rows + 1 });
		this.#later(REDRAW_MS, () => this.#sendSize(this.#size));
	}

	#sendSize({ columns, rows }: TerminalSize) {
		this.#socket?.send(JSON.stringify({ type: 'size', columns, rows }));
	}

	#closed(code: number) {
		this.#drop();
		const final = FINAL[code];
		if (final) return this.#tell(final);
		this.#tell('connecting');
		const wait = this.#retryMs;
		this.#retryMs = Math.min(2 * wait, RETRY_MOST_MS);
		this.#stopRetry = this.#after(wait, () => {
			this.#stopRetry = null;
			this.#connect();
		});
	}

	#drop() {
		this.#socket = null;
		this.#ready = false;
		for (const stop of this.#timers) stop();
		this.#timers.clear();
	}

	#later(ms: number, run: () => void) {
		const stop = this.#after(ms, () => {
			this.#timers.delete(stop);
			run();
		});
		this.#timers.add(stop);
	}

	#tell(link: TerminalLink) {
		if (this.#stopped || this.#link === link) return;
		this.#link = link;
		this.#options.onlink(link);
	}
}

/** The kit's `Terminal`, as far as the connection needs it. */
export type TerminalDrawing = { reset(): void; write(bytes: Uint8Array, options: { old: boolean }): void };

/** Makes the kit's component the connection's screen; its `onDrawn` calls `drawn`. It draws in the order it was given. */
export function drawOn(terminal: TerminalDrawing): { screen: TerminalScreen; drawn: () => void } {
	const waiting: Array<() => void> = [];
	let old = false;
	return {
		screen: {
			reset: () => terminal.reset(),
			write: (bytes, drawn) => {
				for (let at = 0; at < bytes.length; at += DRAW_PIECE) {
					waiting.push(at + DRAW_PIECE < bytes.length ? () => {} : drawn);
					terminal.write(bytes.subarray(at, at + DRAW_PIECE), { old });
				}
			},
			replaying: (on) => void (old = on)
		},
		drawn: () => waiting.shift()?.()
	};
}
