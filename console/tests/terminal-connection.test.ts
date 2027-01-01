// The page's end of a terminal (api-v1 v1.155, docs/spec-ssh-terminal.md): what is typed goes once or not at all, old
// output gets no answers, and a cut connection goes on by itself.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { MAX_PIECE, MAX_WAITING, TerminalConnection, type TerminalLink, type TerminalSocket } from '../src/lib/terminal-connection.ts';

const text = (s: string) => new TextEncoder().encode(s);

class StubSocket {
	binaryType: BinaryType = 'blob';
	onopen: TerminalSocket['onopen'] = null;
	onmessage: TerminalSocket['onmessage'] = null;
	onclose: TerminalSocket['onclose'] = null;
	sent: unknown[] = [];
	closed = false;
	send(data: unknown) {
		this.sent.push(typeof data === 'string' ? JSON.parse(data) : new TextDecoder().decode(data as Uint8Array));
	}
	close() {
		this.closed = true;
	}
	open() {
		(this.onopen as () => void)();
	}
	say(data: unknown) {
		(this.onmessage as unknown as (e: { data: unknown }) => void)({ data: typeof data === 'object' && !(data instanceof ArrayBuffer) ? JSON.stringify(data) : data });
	}
	show(s: string) {
		this.say(text(s).slice().buffer);
	}
	cut(code = 1006) {
		(this.onclose as unknown as (e: { code: number }) => void)({ code });
	}
}

function world() {
	const sockets: StubSocket[] = [];
	const links: TerminalLink[] = [];
	const lost: true[] = [];
	const screen: string[] = [];
	const undrawn: Array<() => void> = [];
	const timers: Array<{ ms: number; run: () => void }> = [];
	const w = {
		sockets, links, lost, screen, undrawn, timers,
		last: () => sockets[sockets.length - 1],
		tick: () => {
			const next = timers.shift();
			assert.ok(next);
			next.run();
			return next.ms;
		},
		connection: new TerminalConnection({
			key: 'k',
			open: () => {
				const s = new StubSocket();
				sockets.push(s);
				return s as unknown as TerminalSocket;
			},
			screen: {
				reset: () => screen.push('<reset>'),
				write: (b, drawn) => {
					screen.push(new TextDecoder().decode(b));
					undrawn.push(drawn);
				},
				replaying: (on) => screen.push(`<old ${on}>`)
			},
			size: { columns: 80, rows: 24 },
			onlink: (l) => links.push(l),
			onlost: () => lost.push(true),
			after: (ms, run) => {
				const timer = { ms, run };
				timers.push(timer);
				return () => void (timers.includes(timer) && timers.splice(timers.indexOf(timer), 1));
			}
		})
	};
	return w;
}

const START = { type: 'state', screen: 0, replay: 0, input: 0, reached: 0, typed: 0 };

function connected() {
	const w = world();
	w.last().open();
	w.last().say(START);
	return w;
}

describe('the page of a terminal', () => {
	test('says its key first, then its size, and types nothing before it knows the place', () => {
		const w = world();
		assert.equal(w.connection.type(text('early')), false);
		w.last().open();
		assert.equal(w.connection.type(text('early')), false);
		assert.deepEqual(w.last().sent, [{ type: 'key', key: 'k' }]);
		assert.equal(w.lost.length, 1);
		w.connection.goOn();
		w.last().say(START);
		assert.equal(w.connection.type(text('ls\r')), true);
		w.connection.resize({ columns: 100, rows: 30 });
		assert.deepEqual(w.last().sent.slice(1), [{ type: 'size', columns: 80, rows: 24 }, 'ls\r', { type: 'size', columns: 100, rows: 30 }]);
		assert.deepEqual(w.links, ['connected']);
		assert.deepEqual(w.screen, ['<reset>', '<old false>']);
	});

	test('says what it has drawn, and only once it has', () => {
		const w = connected();
		w.last().show('root# ');
		assert.equal(w.last().sent.length, 2);
		w.undrawn.shift()?.();
		assert.deepEqual(w.last().sent.at(-1), { type: 'seen', at: 6 });
	});

	test('a long paste goes in pieces, and one over the bound does not go at all', () => {
		const w = connected();
		const n = w.last().sent.length;
		assert.equal(w.connection.type(new Uint8Array(MAX_WAITING).fill(97)), true);
		assert.deepEqual(w.last().sent.slice(n).map((s) => (s as string).length), Array(MAX_WAITING / MAX_PIECE).fill(MAX_PIECE));
		assert.equal(w.connection.type(text('x')), false);
		assert.equal(w.last().sent.length, n + MAX_WAITING / MAX_PIECE);
		w.last().say({ type: 'state', typed: 1 });
		// The Enter that follows does not run half of it.
		assert.equal(w.connection.type(text('\r')), false);
		w.connection.goOn();
		assert.equal(w.connection.type(text('xy')), false);
		w.connection.goOn();
		assert.equal(w.connection.type(text('x')), true);
		// An older number does not take room away.
		w.last().say({ type: 'state', typed: 10 });
		w.last().say({ type: 'state', typed: 5 });
		assert.equal(w.connection.type(text('123456789')), true);
	});

	test('after a cut it connects again, tells what was lost, and types it never again', () => {
		const w = connected();
		w.connection.type(text('reboot'));
		w.last().show('abc');
		const late = w.undrawn.shift();
		w.last().cut();
		assert.deepEqual(w.links, ['connected', 'connecting']);
		w.tick();
		assert.equal(w.sockets.length, 2);
		w.last().open();
		w.last().say({ type: 'state', screen: 0, replay: 3, input: 6, reached: 4, typed: 4 });
		assert.deepEqual(w.lost, [true]);
		late?.();
		assert.deepEqual(w.last().sent, [{ type: 'key', key: 'k' }]);
		assert.equal(w.connection.type(text('\r')), false);
		w.connection.goOn();
		w.connection.type(text('z'));
		assert.deepEqual(w.last().sent.slice(1), ['z']);
	});

	test('what is typed while it connects is lost too: nothing follows it until the person goes on', () => {
		for (const code of [4004, 1008, 1006]) {
			const w = connected();
			w.connection.type(text('rm -r /srv/old'));
			w.last().cut(code);
			assert.equal(w.connection.type(text('/cache')), false);
			w.tick();
			w.last().open();
			w.last().say({ ...START, input: 14, reached: 14, typed: 14 });
			assert.deepEqual(w.lost, [true]);
			const sent = w.last().sent.length;
			// A key, a paste, a program's answer: all of it passes `type`.
			for (const bytes of ['\r', '\x1b[200~ls\r\x1b[201~', '\x1b[2;1R']) assert.equal(w.connection.type(text(bytes)), false);
			assert.equal(w.last().sent.length, sent);
			w.connection.goOn();
			assert.equal(w.connection.type(text('\r')), true);
			assert.deepEqual(w.lost, [true]);
		}
	});

	test('the hold stays over another cut and another tab', () => {
		const w = connected();
		w.connection.type(text('abc'));
		w.last().cut(4004);
		w.tick();
		w.last().open();
		w.last().say({ ...START, input: 3, reached: 1, typed: 1 });
		w.last().cut(4002);
		assert.equal(w.links.at(-1), 'elsewhere');
		w.connection.useHere();
		w.connection.useHere();
		assert.equal(w.sockets.length, 3);
		w.last().open();
		w.last().say({ ...START, input: 9, reached: 9, typed: 9 });
		assert.equal(w.connection.type(text('\r')), false);
		w.connection.goOn();
		assert.equal(w.connection.type(text('\r')), true);
		assert.deepEqual(w.lost, [true]);
	});

	test('old output is marked up to its end, inside a piece too, and then the program draws again', () => {
		const w = connected();
		w.last().cut(4004);
		w.tick();
		w.last().open();
		w.screen.length = 0;
		w.last().say({ type: 'state', screen: 100, replay: 103, input: 0, reached: 0, typed: 0 });
		w.last().show('oldnew');
		assert.deepEqual(w.screen, ['<reset>', '<old true>', 'old', 'new']);
		// The window changes meanwhile: one size, at the end.
		w.connection.resize({ columns: 90, rows: 20 });
		w.undrawn.shift()?.();
		assert.equal(w.screen.at(-1), '<old false>');
		w.undrawn.shift()?.();
		assert.ok(w.tick() > 500);
		assert.deepEqual(w.last().sent.slice(1), [
			{ type: 'seen', at: 103 },
			{ type: 'size', columns: 90, rows: 19 },
			{ type: 'seen', at: 106 },
			{ type: 'size', columns: 90, rows: 20 }
		]);
	});

	test('it waits longer each time, starts over once connected, and comes back at once when asked', () => {
		const w = connected();
		const waits = [];
		for (let i = 0; i < 6; i++) {
			w.last().cut();
			waits.push(w.tick());
		}
		assert.deepEqual(waits, [500, 1000, 2000, 4000, 8000, 8000]);
		w.last().open();
		w.last().say(START);
		w.last().cut();
		assert.equal(w.timers[0].ms, 500);
		const n = w.sockets.length;
		w.connection.retry();
		w.connection.retry();
		assert.equal(w.sockets.length, n + 1);
		assert.equal(w.timers.length, 0);
	});

	test('a refused key, another tab and the end are final', () => {
		for (const [code, link] of [[4001, 'no_key'], [4002, 'elsewhere'], [4003, 'ended']] as const) {
			const w = connected();
			w.last().cut(code);
			assert.deepEqual(w.links, ['connected', link]);
			assert.equal(w.timers.length, 0);
			w.connection.retry();
			assert.equal(w.sockets.length, 1);
		}
	});

	test('anything unexpected closes the connection, and a stopped page says nothing more', () => {
		for (const bad of ['no json', 'null', '[]', { type: 'other', typed: 0 }, { type: 'state', typed: 0 }, { ...START, input: -1 }, { ...START, reached: 1.5 }, text('early').slice().buffer]) {
			const w = world();
			w.last().open();
			w.last().say(bad);
			assert.ok(w.last().closed, JSON.stringify(bad));
			assert.deepEqual(w.links, []);
		}
		const w = connected();
		const socket = w.last();
		w.connection.stop();
		assert.ok(socket.closed);
		socket.cut();
		socket.say({ type: 'state', typed: 9 });
		assert.deepEqual(w.links, ['connected']);
		assert.equal(w.timers.length, 0);
	});
});
