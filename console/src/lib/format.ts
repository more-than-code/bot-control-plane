import { i18n, t } from './i18n';

const TWO = '2-digit';
const FORMATS = {
	when: { day: TWO, month: 'short', year: 'numeric', hour: TWO, minute: TWO, second: TWO, timeZoneName: 'short' },
	clock: { hour: TWO, minute: TWO },
	zoned: { hour: TWO, minute: TWO, timeZoneName: 'short' },
	time: { hour: TWO, minute: TWO, second: TWO },
	day: { day: 'numeric', month: 'short', hour: TWO, minute: TWO },
	date: { day: 'numeric', month: 'short' },
	fullDate: { day: 'numeric', month: 'short', year: 'numeric' }
} satisfies Record<string, Intl.DateTimeFormatOptions>;

/** The person's language, a 24-hour clock and `timeZone`. The kit keeps one formatter for each. */
function formatDate(kind: keyof typeof FORMATS, date: Date, timeZone: string | undefined): string {
	const options: Intl.DateTimeFormatOptions = { hourCycle: 'h23', ...FORMATS[kind] };
	try {
		return i18n.formatDate(date, timeZone ? { ...options, timeZone } : options);
	} catch {
		// A bad zone name throws. Fall back to the runtime zone instead of blanking the page.
		return i18n.formatDate(date, options);
	}
}

/** The word for a value that is missing: "n/a". Compare the value, never this text. */
export function notAvailable(): string {
	return t('common_na');
}

/** `timeZone` is an IANA name. Omit it to use the runtime zone. */
export function formatWhen(iso: string | null, timeZone?: string): string {
	if (!iso) return notAvailable();
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return notAvailable();
	return formatDate('when', date, timeZone || undefined);
}

/**
 * How long ago `iso` was, from `now` (ms): "just now" under a minute (or in the future),
 * then "5 min ago", "3 h ago", "2 d ago". A missing or unparsable time is `n/a`.
 */
export function formatAgo(iso: string | null, now: number = Date.now()): string {
	if (!iso) return notAvailable();
	const time = Date.parse(iso);
	if (!Number.isFinite(time) || !Number.isFinite(now)) return notAvailable();
	const minutes = Math.floor((now - time) / 60_000);
	if (minutes < 1) return t('time_just_now');
	if (minutes < 60) return t('time_minutes_ago', { count: minutes });
	const hours = Math.floor(minutes / 60);
	if (hours < 24) return t('time_hours_ago', { count: hours });
	return t('time_days_ago', { count: Math.floor(hours / 24) });
}

/** `hh:mm:ss`. `timeZone` is an IANA name. Omit it to use the runtime zone. */
export function formatTime(date: Date, timeZone?: string): string {
	if (Number.isNaN(date.getTime())) return '';
	return formatDate('time', date, timeZone || undefined);
}

/** `hh:mm`, with the zone abbreviation when `withZone`. A missing or unparsable time is ''. */
export function formatClock(iso: string | null | undefined, timeZone?: string, withZone = false): string {
	if (!iso) return '';
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return '';
	return formatDate(withZone ? 'zoned' : 'clock', date, timeZone || undefined);
}

/** `timeZone` is an IANA name. Omit it to use the runtime zone. */
export function formatTick(iso: string, spanMs: number, timeZone?: string): string {
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return '';
	const kind = spanMs > 36 * 60 * 60 * 1000 ? 'day' : 'clock';
	return formatDate(kind, date, timeZone || undefined);
}

/** The day, month and year of a moment. A missing or unparsable time is ''. */
export function formatDay(iso: string, timeZone?: string): string {
	const date = new Date(iso);
	return Number.isNaN(date.getTime()) ? '' : formatDate('fullDate', date, timeZone || undefined);
}

/** The day and month of a UTC day, `YYYY-MM-DD`. A missing or unparsable day is ''. */
export function formatUtcDay(day: string | null): string {
	const date = new Date(day ?? '');
	return Number.isNaN(date.getTime()) ? '' : formatDate('date', date, 'UTC');
}

export function formatPercent(value: number | null | undefined): string {
	if (value == null || !Number.isFinite(value)) return notAvailable();
	return `${value.toFixed(1)}%`;
}

// 1024-based so memory and disk match the kernel totals. Labels stay GB/TB, the same words formatRate uses, not GiB/TiB.
const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'] as const;

function byteUnit(bytes: number): { scale: number; label: (typeof BYTE_UNITS)[number] } {
	let scale = 1;
	let index = 0;
	while (bytes >= scale * 1024 && index < BYTE_UNITS.length - 1) {
		scale *= 1024;
		index += 1;
	}
	return { scale, label: BYTE_UNITS[index] };
}

function formatScaled(amount: number): string {
	const digits = Math.abs(amount) >= 100 ? 0 : 1;
	const text = amount.toFixed(digits);
	return text.endsWith('.0') ? text.slice(0, -2) : text;
}

/**
 * Decimal bytes, as `docker system df` and `df -H` print them: "12.4 GB" is 12.4 x 1000^3 (Joe 2026-11-24, disk usage).
 * Missing or negative is `n/a`.
 */
export function formatDecimalBytes(value: number | null | undefined): string {
	if (value == null || !Number.isFinite(value) || value < 0) return notAvailable();
	return scaledBytes(value, 1000, ['B', 'kB', 'MB', 'GB', 'TB', 'PB']);
}

/** A CPU speed: 2200 MHz is "2.2 GHz". */
export function formatGigahertz(mhz: number): string {
	return `${formatScaled(mhz / 1000)} GHz`;
}

/** The largest unit not above value, moved up one when rounding reaches base (999,999 B is "1 MB", not "1000 kB"). */
function scaledBytes(value: number, base: number, units: readonly string[]): string {
	let scale = 1;
	let index = 0;
	while (value >= scale * base && index < units.length - 1) {
		scale *= base;
		index += 1;
	}
	if (Number(formatScaled(value / scale)) >= base && index < units.length - 1) {
		scale *= base;
		index += 1;
	}
	return `${formatScaled(value / scale)} ${units[index]}`;
}

export function formatBytes(value: number | null | undefined): string {
	if (value == null || !Number.isFinite(value) || value < 0) return notAvailable();
	return scaledBytes(value, 1024, BYTE_UNITS);
}

/**
 * Used and total share the unit of total. No total falls back to the percent
 * alone. Nothing usable is `n/a`.
 */
export function formatCapacity(
	used: number | null | undefined,
	total: number | null | undefined,
	percent: number | null | undefined
): string {
	const totalOk = total != null && Number.isFinite(total) && total >= 0;
	if (!totalOk) return formatPercent(percent);
	const usedOk = used != null && Number.isFinite(used) && used >= 0;
	const { scale, label } = byteUnit(total);
	const usedText = usedOk ? formatScaled(used / scale) : notAvailable();
	const totalText = formatScaled(total / scale);
	const body = `${usedText} / ${totalText} ${label}`;
	if (percent == null || !Number.isFinite(percent)) return body;
	return `${body} (${formatPercent(percent)})`;
}

export function formatTemp(value: number | null): string {
	if (value == null || !Number.isFinite(value)) return notAvailable();
	return `${value.toFixed(1)}°C`;
}

export function formatLoad(value: number | null): string {
	if (value == null || !Number.isFinite(value)) return notAvailable();
	return value.toFixed(2);
}

export function formatUptime(seconds: number | null): string {
	if (seconds == null || !Number.isFinite(seconds) || seconds < 0) return notAvailable();
	const total = Math.floor(seconds);
	const days = Math.floor(total / 86_400);
	const hours = Math.floor((total % 86_400) / 3_600);
	const minutes = Math.floor((total % 3_600) / 60);
	if (days > 0) return t('time_up_days', { days, hours });
	if (hours > 0) return t('time_up_hours', { hours, minutes });
	return t('time_up_minutes', { minutes });
}

const RATE_UNITS = ['B/s', 'KB/s', 'MB/s', 'GB/s'] as const;

export function formatLatency(ms: number | null | undefined): string {
	if (ms == null || !Number.isFinite(ms) || ms < 0) return notAvailable();
	if (ms < 10) return `${ms.toFixed(1)} ms`;
	return `${Math.round(ms)} ms`;
}

/** RSS and, when present, that process's share of host RAM. */
export function formatProcessMemory(
	bytes: number | null | undefined,
	percent: number | null | undefined
): string {
	const size = formatBytes(bytes);
	const share = formatPercent(percent);
	const none = notAvailable();
	if (size === none) return share;
	if (share === none) return size;
	return `${size} (${share})`;
}

export function formatRate(value: number | null): string {
	if (value == null || !Number.isFinite(value) || value < 0) return notAvailable();
	let amount = value;
	let unit = 0;
	while (amount >= 1000 && unit < RATE_UNITS.length - 1) {
		amount /= 1000;
		unit += 1;
	}
	if (unit === 0) return `${Math.round(amount)} B/s`;
	const digits = amount >= 100 ? 0 : amount >= 10 ? 1 : 2;
	return `${amount.toFixed(digits)} ${RATE_UNITS[unit]}`;
}
