import { apiCall } from './api';
import { parseSqlOutcome, type SqlOutcome, type SqlRun } from './sql-shape';

/**
 * Looks at a SQL run each second until it ends, and returns it with its rows. The API gives those once. Null when
 * `gone` says that the page was left first; the run goes on without it.
 */
export async function followSqlRun(id: unknown, look: (state: SqlRun['state']) => void, gone: () => boolean): Promise<SqlOutcome | null> {
	while (!gone()) {
		const run = parseSqlOutcome(await apiCall(fetch, `/v1/sql-runs/${id}`));
		if (!run) throw new Error('unexpected');
		if (run.state !== 'queued' && run.state !== 'running') return run;
		look(run.state);
		await new Promise((next) => setTimeout(next, 1000));
	}
	return null;
}

/** The run that an answer of the API started. */
export function startedRun(answer: unknown): unknown {
	return (answer as { run_id?: unknown } | null)?.run_id;
}
