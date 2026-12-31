import { record, notedOf, oneOf, parseItems, time, type Noted } from './database-shape';
import { formatDecimalBytes } from './format';
import { t, type TextKey } from './i18n';
import { boundedText } from './request-shape';
import { isUuid } from './validate';

/** Deploybot's own jobs, read only (api-v1 v1.151, docs/spec-builtin-jobs.md): the newest run of each. */
export const JOB_KINDS = ['backup', 'test', 'restore', 'move', 'copy'] as const;
export type JobKind = (typeof JOB_KINDS)[number];

const JOB_STATES = ['failed', 'running', 'queued', 'succeeded', 'never'] as const;
export type JobState = (typeof JOB_STATES)[number];

/** How often a page re-reads its jobs while one runs or waits. */
export const JOBS_REFRESH_MS = 10_000;

export type JobHost = { id: string; name: string };

export type Job = {
	kind: JobKind;
	project_id: string;
	/** The database, of a move the one that is loaded, of a copy the volume. */
	name: string;
	/** The database a move reads, or '' when it is of another project. */
	from: string;
	mode: 'rehearsal' | 'final' | null;
	/** Where it runs, of a copy the host it reads. Null: the project may not see that host. */
	host: JobHost | null;
	to_host: JobHost | null;
	state: JobState;
	wait: Noted | null;
	reason: Noted | null;
	created_at: string | null;
	started_at: string | null;
	finished_at: string | null;
	bytes: number;
	next_run_at: string | null;
	/** Its project turned database jobs off (api-v1 v1.152). */
	off: boolean;
};

const JOB_STATE = {
	failed: { tone: 'down', text: 'job_failed', count: 'job_count_failed' },
	running: { tone: 'asleep', text: 'job_running', count: 'job_count_running' },
	queued: { tone: 'asleep', text: 'job_queued', count: 'job_count_queued' },
	succeeded: { tone: 'up', text: 'job_done', count: 'job_count_done' },
	never: { tone: 'stopped', text: 'job_never', count: null }
} as const satisfies Record<JobState, { tone: string; text: TextKey; count: string | null }>;

const JOB_NAME = { backup: 'db_kind_backup', test: 'db_kind_test', restore: 'db_kind_restore', move: 'job_move', copy: 'builtin_copy' } as const satisfies Record<JobKind, TextKey>;

/** Undefined: not a host of the contract. */
function hostOf(value: unknown): JobHost | null | undefined {
	if (value === null) return null;
	const rec = record(value);
	const id = rec && boundedText(rec, 'id', 36);
	const name = rec && boundedText(rec, 'name', 200);
	return id && isUuid(id) && name ? { id, name } : undefined;
}

export function parseJob(value: unknown): Job | null {
	const rec = record(value);
	if (!rec) return null;
	const kind = oneOf(JOB_KINDS, rec.kind);
	const state = oneOf(JOB_STATES, rec.state);
	const project_id = boundedText(rec, 'project_id', 36);
	const name = boundedText(rec, 'name', 200);
	const from = boundedText(rec, 'from', 200);
	const [host, to_host] = [hostOf(rec.host), hostOf(rec.to_host)];
	const [created_at, started_at, finished_at, next_run_at] = [rec.created_at, rec.started_at, rec.finished_at, rec.next_run_at].map(time);
	if (!kind || !state || !project_id || !isUuid(project_id) || !name || from == null || host === undefined || to_host === undefined) return null;
	if (created_at === undefined || started_at === undefined || finished_at === undefined || next_run_at === undefined) return null;
	if (typeof rec.bytes !== 'number' || rec.bytes < 0) return null;
	return {
		kind, project_id, name, from, mode: oneOf(['rehearsal', 'final'] as const, rec.mode), host, to_host, state, wait: notedOf(rec.wait), reason: notedOf(rec.reason),
		created_at, started_at, finished_at, bytes: rec.bytes, next_run_at, off: rec.off === true
	};
}

/** The list of a `/jobs` answer, or null when it is not one. */
export function parseJobs(payload: unknown): Job[] | null {
	return parseItems(payload, parseJob)?.items ?? null;
}

export function jobGoing(job: Job): boolean {
	return job.state === 'running' || job.state === 'queued';
}

export function jobStateBadge(state: JobState): { tone: string; text: string } {
	return { tone: JOB_STATE[state].tone, text: t(JOB_STATE[state].text) };
}

/** What ran: "Backup", "Restore test". */
export function jobKindText(kind: JobKind): string {
	return t(JOB_NAME[kind]);
}

/** What it is about: the database, "main to main-us1" for a move, the volume for a copy. */
export function jobSubject(job: Job): string {
	return job.kind === 'move' && job.from ? t('job_from_to', { from: job.from, to: job.name }) : job.name;
}

/** Why it failed, or why it waits. */
export function jobWhy(job: Job): string {
	return (job.state === 'failed' ? job.reason?.msg : job.state === 'queued' ? job.wait?.msg : null) ?? '';
}

/** The size of a good backup, or ''. */
export function jobSize(job: Job): string {
	return job.kind === 'backup' && job.state === 'succeeded' && job.bytes > 0 ? formatDecimalBytes(job.bytes) : '';
}

/** When it ended, or since when it runs or waits. */
export function jobTime(job: Job): string | null {
	return job.finished_at ?? job.started_at ?? job.created_at;
}

/** Runs only when somebody asks: every restore, move and copy, and a backup or test without a schedule. */
export function jobOnRequest(job: Job): boolean {
	return !job.off && job.next_run_at == null && !(jobGoing(job) && (job.kind === 'backup' || job.kind === 'test'));
}

/** The one to show for all: a running or waiting one, else a failed one, else the one that ended last. */
export function mainJob(jobs: readonly Job[]): Job | null {
	const rank = (job: Job) => (jobGoing(job) ? 0 : job.state === 'failed' ? 1 : job.state === 'succeeded' ? 2 : 3);
	const at = (job: Job) => Date.parse(jobTime(job) ?? '') || 0;
	return [...jobs].sort((a, b) => rank(a) - rank(b) || at(b) - at(a))[0] ?? null;
}

/** The state counts, worst first: "1 failed", "3 done". Jobs that never ran count only when none did. */
export function jobCounts(jobs: readonly Job[]): { tone: string; text: string }[] {
	const counts = JOB_STATES.flatMap((state) => {
		const { tone, count: key } = JOB_STATE[state];
		const count = jobs.filter((job) => job.state === state).length;
		return key && count > 0 ? [{ tone, text: t(key, { count }) }] : [];
	});
	return counts.length > 0 ? counts : [jobStateBadge('never')];
}
