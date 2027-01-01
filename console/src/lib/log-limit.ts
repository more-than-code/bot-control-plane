import { t } from './i18n';
import { isRecord } from './shape';
import { isUuid } from './validate';

/**
 * How long a project keeps its logs (api-v1 v1.153, bot-agent docs/spec-log-age-limit.md): the API's answer, what an MCP
 * link fills in, and what each host's row says. Null days is no limit.
 */
export const LOG_DAYS = { min: 7, max: 365, start: 30 } as const;
/** The hour of a limit nobody chose one for. */
export const HOUR_START = 3;
/** An hour in a link: 0 to 23, with no leading zero. */
export const HOUR_TEXT = /^(\d|1\d|2[0-3])$/;

export type LogLimit = { days: number; hour: number; tz: string };
const STATES = ['upgrade', 'waiting', 'holds', 'failed', 'stale'] as const;
const REASONS = ['unhealthy', 'down', 'busy', 'refused', 'failed'] as const;
export type LogLimitState = {
	state: (typeof STATES)[number];
	since: string | null;
	checked_at: string | null;
	entry: string;
	reason: (typeof REASONS)[number];
};
export type LogLimitHost = LogLimitState & { host_id: string; name: string; web: LogLimitState | null };
export type LogLimitView = { log_limit: LogLimit | null; deploy_days: number; next_check: string | null; hosts: LogLimitHost[] };

const whole = (value: unknown, min: number, max: number): value is number => typeof value === 'number' && Number.isInteger(value) && value >= min && value <= max;
const time = (value: unknown) => (typeof value === 'string' && !Number.isNaN(Date.parse(value)) ? value : null);

function parseState(raw: unknown): LogLimitState | null {
	if (!isRecord(raw)) return null;
	const state = STATES.find((one) => one === raw.state);
	if (!state) return null;
	return {
		state,
		since: time(raw.since),
		checked_at: time(raw.checked_at),
		entry: typeof raw.entry === 'string' ? raw.entry : '',
		reason: REASONS.find((one) => one === raw.reason) ?? 'failed'
	};
}

export function parseLogLimit(raw: unknown): LogLimitView | null {
	if (!isRecord(raw) || !whole(raw.deploy_days, 1, 3650) || !Array.isArray(raw.hosts)) return null;
	let log_limit: LogLimit | null = null;
	if (raw.log_limit !== null) {
		const limit = raw.log_limit;
		if (!isRecord(limit) || !whole(limit.days, LOG_DAYS.min, LOG_DAYS.max) || !whole(limit.hour, 0, 23) || typeof limit.tz !== 'string') return null;
		log_limit = { days: limit.days, hour: limit.hour, tz: limit.tz };
	}
	const hosts = raw.hosts.flatMap((host): LogLimitHost[] => {
		const state = parseState(host);
		if (!state || !isRecord(host) || typeof host.host_id !== 'string' || !isUuid(host.host_id) || typeof host.name !== 'string') return [];
		return [{ ...state, host_id: host.host_id, name: host.name, web: parseState(host.web) }];
	});
	return { log_limit, deploy_days: raw.deploy_days, next_check: time(raw.next_check), hosts };
}

export const LOG_LINK_KEYS: readonly string[] = ['log.days', 'log.hour'];

/** What the card's fields hold. Empty days never save. */
export type LogLimitDraft = { on: boolean; days: string; hour: string };

export function logLimitDraft(limit: LogLimit | null): LogLimitDraft {
	return { on: limit != null, days: String(limit?.days ?? LOG_DAYS.start), hour: String(limit?.hour ?? HOUR_START) };
}

/** The days of a field: a whole number in the range, or null. */
export function logDays(text: string): number | null {
	const value = /^\d{1,3}$/.test(text.trim()) ? Number(text) : NaN;
	return whole(value, LOG_DAYS.min, LOG_DAYS.max) ? value : null;
}

/**
 * The change an MCP link fills in: `log.days` as a number or `off`, and `log.hour`. Null without a link or when a value
 * is not usable (`bad`); the link never saves anything.
 */
export function logLimitFromUrl(params: URLSearchParams, limit: LogLimit | null): { draft: LogLimitDraft | null; bad: boolean } {
	const days = params.getAll('log.days');
	const hour = params.getAll('log.hour');
	if (days.length === 0 && hour.length === 0) return { draft: null, bad: false };
	const base = logLimitDraft(limit);
	if (days.length === 1 && days[0] === 'off' && hour.length === 0) return { draft: { ...base, on: false }, bad: false };
	if (days.length !== 1 || logDays(days[0]) == null || hour.length > 1 || (hour.length === 1 && !HOUR_TEXT.test(hour[0]))) return { draft: null, bad: true };
	return { draft: { on: true, days: days[0], hour: hour[0] ?? base.hour }, bad: false };
}

export const hourText = (hour: number | string) => `${String(hour).padStart(2, '0')}:00`;

/** "Deleted after 30 days, pause at 03:00", or "No limit". */
export function logLimitText(limit: { days: number; hour: number } | null): string {
	return limit ? t('loglimit_said', { count: limit.days, hour: hourText(limit.hour) }) : t('loglimit_none');
}

/** What a failed check says. */
export function logFailure(state: LogLimitState, webServer: boolean): string {
	const what = webServer ? t('loglimit_web') : state.entry || t('loglimit_an_app');
	return t(`loglimit_failed_${state.reason}`, { what });
}
