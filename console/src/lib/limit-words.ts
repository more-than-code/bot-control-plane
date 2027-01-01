/**
 * The words of Server settings (api-v1 v1.142, docs/spec-settings-sections.md): each limit's name and hint for the kit's
 * page, and what a section's row on the main page says of it now.
 */
import { settingText, type ServerSettingGroup, type ServerSettingWords } from '@more-than-code/product-kit-web/server-settings';
import { t } from './i18n';
import { dollars, type Limit, type SectionId, type ServerSettings } from './owner-settings';

const DAY = 'visitor_chats_day_usd';
/** Lengths of time that are a limit and not a wait: more of them is marked as a raise. */
const LIMIT_TIMES = ['bot_api_database_manual_keep_days', 'bot_api_deploy_lines_keep_days', 'bot_api_volume_copy_minutes'];
/** More of it lets less through, so it is not marked as a raise. */
const RESERVE = 'bot_api_volume_copy_reserve_percent';
/** Every limit, by section, in the page's order. The title is of the group of limits it stands in. */
const LIMITS = {
	[DAY]: ['srvlimit_visitor_day', 'usd', 'srvlimits_caps'],
	bot_assistant_day_budget_usd: ['srvlimit_assistant_day', 'usd', 'srvlimits_caps'],
	bot_assistant_person_day_usd: ['srvlimit_assistant_person_day', 'usd', 'srvlimits_caps'],
	bot_assistant_person_30_days_usd: ['srvlimit_assistant_person_30_days', 'usd', 'srvlimits_caps'],
	bot_assistant_person_day_messages: ['srvlimit_assistant_messages', 'count', 'srvlimits_counts'],
	bot_assistant_person_day_changes: ['srvlimit_assistant_changes', 'count', 'srvlimits_counts'],
	bot_assistant_running: ['srvlimit_assistant_running', 'count', 'srvlimits_counts'],
	bot_api_mail_hourly_cap: ['srvlimit_mail_hour', 'count', 'srvlimits_counts'],
	bot_api_mail_daily_cap: ['srvlimit_mail_day', 'count', 'srvlimits_counts'],
	bot_api_mail_notices_hour: ['srvlimit_mail_notices_hour', 'count', 'srvlimits_counts'],
	bot_api_mail_notices_person_day: ['srvlimit_mail_notices_person_day', 'count', 'srvlimits_counts'],
	bot_api_mail_problem_gap_minutes: ['srvlimit_mail_gap', 'duration', 'srvlimits_times'],
	bot_api_mail_problem_quiet_hours: ['srvlimit_mail_quiet', 'duration', 'srvlimits_times'],
	bot_feedback_day_reports: ['srvlimit_reports_day', 'count', 'srvlimits_counts'],
	bot_feedback_person_day_reports: ['srvlimit_reports_person_day', 'count', 'srvlimits_counts'],
	bot_feedback_person_day_additions: ['srvlimit_reports_person_additions', 'count', 'srvlimits_counts'],
	bot_feedback_report_additions: ['srvlimit_reports_additions', 'count', 'srvlimits_counts'],
	bot_api_database_manual_runs_hour: ['srvlimit_backups_hour', 'count', 'srvlimits_counts'],
	bot_api_database_manual_keep_days: ['srvlimit_backups_keep', 'duration', 'srvlimits_keep'],
	bot_api_deploy_lines_keep_days: ['srvlimit_deploy_lines', 'duration', 'srvlimits_keep'],
	bot_api_sql_runs_hour: ['srvlimit_sql_runs', 'count', 'srvlimits_counts'],
	bot_api_sql_requests_hour: ['srvlimit_sql_requests', 'count', 'srvlimits_counts'],
	bot_api_volume_copy_minutes: ['srvlimit_copy_minutes', 'duration', 'srvlimits_copies'],
	bot_api_volume_copy_items: ['srvlimit_copy_items', 'count', 'srvlimits_copies'],
	bot_api_volume_copy_reserve_percent: ['srvlimit_copy_reserve', 'count', 'srvlimits_copies'],
	bot_api_volume_copy_heartbeat_seconds: ['srvlimit_copy_heartbeat', 'duration', 'srvlimits_copies'],
	bot_api_volume_copy_request_hours: ['srvlimit_copy_request', 'duration', 'srvlimits_copies'],
	bot_api_agent_orgs_day: ['srvlimit_agent_orgs', 'count', 'srvlimits_counts'],
	bot_api_agent_projects_hour: ['srvlimit_agent_projects', 'count', 'srvlimits_counts'],
	bot_relay_owners: ['srvlimit_relays', 'choice', 'srvlimits_relays']
} as const satisfies Record<string, readonly [string, Limit['kind'], string]>;
type LimitKey = keyof typeof LIMITS;
const KEYS = Object.keys(LIMITS) as LimitKey[];
const TITLES = ['srvlimits_caps', 'srvlimits_counts', 'srvlimits_times', 'srvlimits_keep', 'srvlimits_copies', 'srvlimits_relays'] as const;
/** Who may have an SSH relay (api-v1 v1.156), from the fewest to the most people. */
const RELAY_OWNERS = ['nobody', 'server_owner', 'org_owners'] as const;
/** The words of a limit that is picked from a list. */
const choicesOf = (key: LimitKey) => (key === 'bot_relay_owners' ? Object.fromEntries(RELAY_OWNERS.map((who) => [who, t(`srvlimit_relays_${who}`)])) : undefined);

/** What stands under a limit's name, for those whose name does not say it all. */
const HINTS: Partial<Record<LimitKey, (value: string) => string>> = {
	[DAY]: (value) => (value === '0' ? t('srvlimit_visitor_day_zero') : t('srvlimit_visitor_day_month', { amount: dollars(Number(value) * 30_000_000) })),
	bot_assistant_day_budget_usd: () => t('srvlimit_assistant_day_hint'),
	bot_assistant_person_day_messages: (value) => t(value === '0' ? 'srvlimit_assistant_messages_zero' : 'srvlimit_assistant_messages_hint'),
	bot_api_mail_hourly_cap: () => t('srvlimit_mail_hour_hint'),
	bot_api_mail_daily_cap: () => t('srvlimit_mail_day_hint'),
	bot_api_mail_notices_hour: () => t('srvlimit_mail_notices_hour_hint'),
	bot_api_mail_problem_quiet_hours: () => t('srvlimit_mail_quiet_hint'),
	bot_api_database_manual_runs_hour: () => t('srvlimit_backups_hour_hint'),
	bot_api_database_manual_keep_days: () => t('srvlimit_backups_keep_hint'),
	bot_api_deploy_lines_keep_days: () => t('srvlimit_deploy_lines_hint'),
	bot_api_sql_runs_hour: () => t('srvlimit_sql_runs_hint'),
	bot_api_sql_requests_hour: () => t('srvlimit_sql_requests_hint'),
	bot_api_volume_copy_minutes: () => t('srvlimit_copy_minutes_hint'),
	bot_api_volume_copy_reserve_percent: () => t('srvlimit_copy_reserve_hint'),
	bot_api_volume_copy_heartbeat_seconds: () => t('srvlimit_copy_heartbeat_hint'),
	bot_relay_owners: (value) => {
		const who = RELAY_OWNERS.find((one) => one === value);
		return who ? t(`srvlimit_relays_${who}_hint`) : '';
	}
};

export function limitWords(): Record<string, ServerSettingWords> {
	return Object.fromEntries(KEYS.map((key) => [key, { label: t(LIMITS[key][0]), hint: HINTS[key], choices: choicesOf(key), limit: LIMIT_TIMES.includes(key) ? true : key === RESERVE ? false : undefined, ...(key === DAY ? { effect: t('srvlimit_visitor_effect') } : {}) }]));
}

/** The section's limits under their titles; a title without one of its limits is not drawn. */
export function limitGroups(): ServerSettingGroup[] {
	return TITLES.map((title) => ({ title: t(title), keys: KEYS.filter((key) => LIMITS[key][2] === title) }));
}

/** A change of a limit in one line, for the bell; a limit this console does not know shows its name. */
export function changeText({ name, from, to }: { name: string; from: string; to: string }): string {
	const known = KEYS.find((key) => key === name);
	if (!known) return t('srvsec_pair', { name, state: `${from} → ${to}` });
	const limit: Limit = { key: known, section: '', kind: LIMITS[known][1], editable: false, value: from, default: from };
	const words = { choices: choicesOf(known) };
	return t('srvsec_pair', { name: t(LIMITS[known][0]), state: `${settingText(limit, words)} → ${settingText(limit, words, to)}` });
}

/** What the row of a section's limits says on the main page: the limits that matter most, and what was spent. */
export function limitState(list: ServerSettings, id: SectionId): string {
	const section = list.sections.find((one) => one.id === id);
	const value = (key: LimitKey) => {
		const limit = section?.limits.find((one) => one.key === key);
		return limit ? settingText(limit) : '';
	};
	const isSet = (name: string) => list.settings.some((row) => row.name === name && row.set);
	const day = (amount: string, spent: number | null | undefined) => [t('srvsec_a_day', { amount }), ...(spent != null ? [t('srvsec_spent', { spent: dollars(spent) })] : [])];
	const said = {
		'visitor-chats': () => (list.visitorChats?.key ? day(value(DAY), list.visitorChats.now?.spent) : [t('srvsec_not_connected')]),
		assistant: () => (isSet('BOT_ASSISTANT_API_KEY') ? day(value('bot_assistant_day_budget_usd'), section?.spent) : [t('common_off')]),
		email: () => [t('srvsec_emails_a_day', { count: value('bot_api_mail_daily_cap') })],
		reports: () => (isSet('BOT_FEEDBACK_URL') ? [t('srvsec_reports_a_day', { count: value('bot_feedback_day_reports') })] : [t('common_off')]),
		server: () => [t('srvsec_backups_an_hour', { count: value('bot_api_database_manual_runs_hour') }), t('srvsec_sql_an_hour', { count: value('bot_api_sql_runs_hour') })]
	} satisfies Record<SectionId, () => string[]>;
	return said[id]().join(' · ');
}
