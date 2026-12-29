import { OutputGone, type OutputState, type OutputStep, type OutputText, type OutputUpdate } from '@more-than-code/product-kit-web/live-output';
import { ApiError, apiCall } from './api.ts';
import { record } from './database-shape.ts';
import { hostSessionPath } from './host-session-page.ts';
import { parseSessionPage, parseSshSession, sessionActive, type HostSession, type SessionPage, type SshSession } from './ssh-access.ts';

/** The API's word for how a command stands; its own time limit counts as stopped. */
const STATE: Record<string, OutputState> = { running: 'running', done: 'done', timeout: 'stopped', stopped: 'stopped' };

function outputOf(value: unknown): OutputText | null {
	const part = record(value);
	if (typeof part?.head !== 'string' || typeof part.tail !== 'string' || typeof part.cut !== 'number') throw new Error('unexpected output');
	return part.cut > 0 ? { head: part.head, tail: part.tail, leftOut: part.cut } : part.head + part.tail || null;
}

function stepOf(value: unknown): OutputStep {
	const row = record(value);
	if (!row || typeof row.number !== 'number' || typeof row.command !== 'string' || typeof row.started_at !== 'string') throw new Error('unexpected command');
	const exitCode = typeof row.exit_code === 'number' ? row.exit_code : null;
	const word = String(row.state);
	const state = Object.hasOwn(STATE, word) ? STATE[word] : 'unknown';
	return {
		n: row.number,
		command: row.command,
		state: state === 'done' && exitCode !== 0 ? 'failed' : state,
		exitCode,
		startedAt: row.started_at,
		endedAt: typeof row.finished_at === 'string' ? row.finished_at : null,
		output: outputOf(row.stdout),
		errorOutput: outputOf(row.stderr)
	};
}

/** The API's answer in the form that the kit's panel reads: commands that changed, each whole. */
export function sessionOutput<S extends HostSession>(payload: unknown, parse: (payload: unknown) => S | null): { update: OutputUpdate; session: S } {
	const session = parse(payload);
	const rec = record(payload);
	if (!session || !rec || !Array.isArray(rec.commands) || typeof rec.since !== 'string' || typeof rec.now !== 'string') throw new Error('unexpected answer');
	const more = rec.more === true;
	return { session, update: { next: rec.since, now: rec.now, more, ended: !more && !sessionActive(session), steps: rec.commands.map(stepOf) } };
}

async function read<S extends HostSession>(fetchFn: typeof fetch, path: string, parse: (payload: unknown) => S | null, signal: AbortSignal, seen: (session: S) => void): Promise<OutputUpdate> {
	try {
		const { update, session } = sessionOutput(await apiCall(fetchFn, path, { signal }), parse);
		seen(session);
		return update;
	} catch (err) {
		if (err instanceof ApiError && [401, 403, 404].includes(err.status)) throw new OutputGone();
		throw err;
	}
}

/** Reads what changed, for the person who asked; `seen` gets the session as it stood then. */
export function readSessionOutput(fetchFn: typeof fetch, id: string, since: string | null, signal: AbortSignal, seen: (session: SessionPage) => void): Promise<OutputUpdate> {
	const query = since == null ? '' : `?since=${encodeURIComponent(since)}`;
	return read(fetchFn, `${hostSessionPath(id)}/page${query}`, parseSessionPage, signal, seen);
}

/** The same from the host's side, for every owner and admin of its organization. */
export function readSessionLog(fetchFn: typeof fetch, of: Pick<HostSession, 'host_id' | 'session_id'>, since: string | null, signal: AbortSignal, seen: (session: SshSession) => void): Promise<OutputUpdate> {
	const query = since == null ? '' : `&since=${encodeURIComponent(since)}`;
	return read(fetchFn, `/v1/hosts/${of.host_id}/ssh-access?session=${of.session_id}${query}`, parseSshSession, signal, seen);
}
