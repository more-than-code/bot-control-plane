import { formatAgo, formatClock, formatDay, formatUtcDay } from './format';
import { t } from './i18n';

/**
 * How far each user got (api-v1 v1.113, docs/spec-user-activity.md), in words. The API names steps, kinds of action
 * and reasons by a word of a closed set; a word this console does not know is never shown as it came.
 */
export const STEPS = ['email_confirmed', 'agent_connected', 'project_made', 'host_connected', 'service_added', 'deploy_worked'] as const;
export type Step = (typeof STEPS)[number];

/** The kinds in `api/internal/api/user_activity_kinds.go`. A kind that is not here counts as `other`. */
export const KINDS = [
	'deploy',
	'rollback',
	'service_added',
	'service_changed',
	'service_removed',
	'service_run',
	'project_made',
	'project_changed',
	'project_deleted',
	'org_made',
	'org_changed',
	'people_changed',
	'host_approved',
	'host_token_made',
	'host_changed',
	'host_removed',
	'secret_saved',
	'file_saved',
	'domain_changed',
	'registry_changed',
	'database_changed',
	'request_made',
	'request_answered',
	'request_withdrawn',
	'agent_connected',
	'agent_refused',
	'signed_in',
	'account_changed',
	'report_sent',
	'other'
] as const;
export type Kind = (typeof KINDS)[number];

const OUTCOMES = ['failed', 'timeout', 'image_unavailable', 'rolled_back', 'refused'] as const;
const CODES = ['forbidden', 'not_found', 'conflict', 'bad_request', 'host_offline', 'unsupported_agent', 'unavailable', 'timeout', 'rate_limited', 'error'] as const;

export type Problem =
	| { kind: 'deploy_failed'; count: number; lastAt: string; outcome: (typeof OUTCOMES)[number] }
	| { kind: 'refused'; count: number; lastAt: string; action: Kind; code: (typeof CODES)[number] };

export type UserProgress = { reached: Step[]; hosts: number; deploysOk: number; lastActiveAt: string | null; problem: Problem | null };

export type ActivityEvent = { kind: Kind; count: number; failed: number; via: string[] };
export type ActivityDay = { day: string; events: ActivityEvent[] };

/** One line of a person's own activity (api-v1 v1.123). `project` is there while the person can open it. */
export type OwnActivityEvent = { kind: Kind; count: number; via: string[]; project: { id: string; name: string } | null };
export type OwnActivityDay = { day: string; events: OwnActivityEvent[] };

const known = <T extends string>(set: readonly T[], value: unknown, other: T): T => set.find((item) => item === value) ?? other;
export const knownKind = (value: unknown): Kind => known(KINDS, value, 'other');
export const knownOutcome = (value: unknown) => known(OUTCOMES, value, 'failed');
export const knownCode = (value: unknown) => known(CODES, value, 'error');

const DAY_MS = 86_400_000;

/** The first step not reached; null when all are. */
export function nextStep(progress: UserProgress): Step | null {
	return STEPS.find((step) => !progress.reached.includes(step)) ?? null;
}

/** The furthest step reached; a skipped step before it leaves a gap. */
export function gotTo(progress: UserProgress): Step | null {
	return STEPS.findLast((step) => progress.reached.includes(step)) ?? null;
}

/** Whole days since the account last did anything, or since it was made. */
export function quietDays(progress: UserProgress, joinedAt: string, now: number): number {
	const days = Math.floor((now - Date.parse(progress.lastActiveAt ?? joinedAt)) / DAY_MS);
	return days > 0 ? days : 0;
}

/** "Service added · 5 of 6". */
export function gotToText(progress: UserProgress): string {
	const step = gotTo(progress);
	return t('uact_of', { step: step ? t(`uact_step_${step}`) : t('uact_signed_up'), count: progress.reached.length, total: STEPS.length });
}

/** The one line under it: the problem, else the next step and how long it has been quiet, else that all are done. */
export function gotToNote(progress: UserProgress, joinedAt: string, now: number): string {
	const { problem } = progress;
	if (problem) return t(problem.kind === 'refused' ? 'uact_refused' : 'uact_failed', { count: problem.count, ago: formatAgo(problem.lastAt, now) });
	const next = nextStep(progress);
	if (!next) return t('uact_all', { count: STEPS.length });
	const step = t(`uact_do_${next}`);
	const count = quietDays(progress, joinedAt, now);
	return count ? t('uact_next_quiet', { step, count }) : t('uact_next', { step });
}

/** Where the person seems stuck, for the page about them: a problem, or a next step after at least a quiet day. */
export function stuck(progress: UserProgress, joinedAt: string, now: number, zone?: string): { title: string; text: string } | null {
	const { problem } = progress;
	if (!problem) {
		const next = nextStep(progress);
		const count = quietDays(progress, joinedAt, now);
		return next && count ? { title: t('uact_stuck', { step: t(`uact_do_${next}`) }), text: t('uact_quiet', { count }) } : null;
	}
	const when = `${formatDay(problem.lastAt, zone)}, ${formatClock(problem.lastAt, zone)}`;
	if (problem.kind === 'deploy_failed') {
		return {
			title: t('uact_stuck', { step: t('uact_do_deploy_worked') }),
			text: sentences([t('uact_deploy_failed', { count: problem.count, when }), t('uact_reason', { reason: t(`uact_why_${problem.outcome}`) })])
		};
	}
	return {
		title: t('uact_stuck_refused'),
		text: sentences([t(`uact_tried_${problem.action}`, { count: problem.count }), t('uact_last', { when }), t('uact_reason', { reason: t(`uact_code_${problem.code}`) })])
	};
}

/** What was done on one day, what failed after what worked, and how. */
export function dayEntry({ day, events }: ActivityDay): { text: string; outcome?: string; time: string } {
	const text = events.flatMap(({ kind, count, failed }) => [
		...(count > failed ? [didText({ kind, count: count - failed })] : []),
		...(failed > 0 ? [t(`uact_tried_${kind}`, { count: failed })] : [])
	]);
	const outcome = viaText(events.flatMap((event) => event.via)) || undefined;
	return { text: sentences(text), outcome, time: formatUtcDay(day) };
}

/** How it was done: in the console, through an agent, or both, and with the console's assistant. `own` speaks to the person who did it. */
export function viaText(via: string[], own = false): string {
	const agent = via.includes('mcp');
	const byHand = via.includes('console');
	const ways = [
		...(agent && byHand ? [t(own ? 'ownact_via_both' : 'uact_via_both')] : agent ? [t(own ? 'ownact_via_agent' : 'uact_via_agent')] : byHand ? [t('uact_via_console')] : []),
		...(via.includes('assistant') ? [t('uact_via_assistant')] : [])
	];
	return ways.join(t('common_list_separator'));
}

/** What was done, as a sentence. */
function didText({ kind, count }: { kind: Kind; count: number }): string {
	return t(`uact_did_${kind}`, { count });
}

/** The same said to the person who did it, without the full stop: the project and the way follow on the line. */
export function ownDidText({ kind, count }: { kind: Kind; count: number }): string {
	const said = kind === 'account_changed' ? t('ownact_did_account', { count }) : didText({ kind, count });
	return said.replace(/[.。]$/, '');
}

/** Whole sentences after each other; Chinese ends in a full-width stop and takes no space. */
function sentences(parts: string[]): string {
	return parts.join(' ').replaceAll('。 ', '。');
}
