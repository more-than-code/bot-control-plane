import type { ApprovalEffect, ApprovalSeverity, Story } from '@more-than-code/product-kit-web/approval';
import { askedText, claimBy, type Asked } from './asked-by';
import type { ConnectRequest } from './connect-request';
import type { CopyRequest } from './copy-request';
import type { AccessLevel } from './api-types';
import { scheduleText } from './database-shape';
import type { DatabaseRequest } from './database-request';
import { sentences, type Impact, type Touch } from './approval-effects';
import { joinNames } from './env-precedence';
import { t, type TextKey } from './i18n';
import { quotedNames, type NamedGrant } from './project-grants';
import { visibleName } from './request-shape';
import type { SetupStatus } from './setup-story';
import type { SqlRequest } from './sql-request';
import type { CommandPage } from './own-command';
import type { SessionPage } from './ssh-access';
import type { UnlockRequest } from './unlock-request';

/**
 * What an approval changes, writes and starts (docs/spec-approval-effects.md) on every approve page but the setup page,
 * which has steps of its own ($lib/approval-effects). The level and what it touches come from the fixed table below,
 * never from whoever asked.
 */

export type Act = 'value' | 'plain' | 'file' | 'github' | 'copy' | 'database' | 'restore' | 'rehearsal' | 'move' | 'removal' | 'host' | 'app' | 'unlock' | 'sql' | 'sqlchange' | 'ssh' | 'command' | 'volume' | 'volumetry' | 'storage' | 'logs' | 'logsoff' | 'alerts' | 'alertsoff';

const ACTS: Record<Act, { severity: ApprovalSeverity; touches: Touch[]; kind: TextKey; why: TextKey }> = {
	value: { severity: 'medium', touches: ['secrets'], kind: 'appr_value_kind', why: 'appr_value_why' },
	plain: { severity: 'medium', touches: [], kind: 'appr_plain_kind', why: 'appr_plain_why' },
	file: { severity: 'medium', touches: ['secrets'], kind: 'req_type_file', why: 'appr_file_why' },
	github: { severity: 'medium', touches: ['secrets'], kind: 'appr_github_kind', why: 'appr_github_why' },
	copy: { severity: 'medium', touches: ['secrets'], kind: 'appr_copy_kind', why: 'appr_copy_why' },
	database: { severity: 'medium', touches: ['programs', 'data'], kind: 'dbreq_title', why: 'appr_db_why' },
	restore: { severity: 'high', touches: ['programs', 'data'], kind: 'appr_restore_kind', why: 'appr_restore_why' },
	rehearsal: { severity: 'medium', touches: ['programs', 'data'], kind: 'appr_rehearsal_kind', why: 'appr_rehearsal_why' },
	move: { severity: 'high', touches: ['programs', 'data'], kind: 'appr_move_kind', why: 'appr_move_why' },
	removal: { severity: 'high', touches: ['access'], kind: 'appr_removal_kind', why: 'appr_removal_why' },
	host: { severity: 'medium', touches: ['access'], kind: 'appr_host_kind', why: 'appr_host_why' },
	app: { severity: 'medium', touches: ['access'], kind: 'appr_app_kind', why: 'appr_app_why' },
	unlock: { severity: 'medium', touches: ['access'], kind: 'appr_unlock_kind', why: 'appr_unlock_why' },
	sql: { severity: 'medium', touches: ['data'], kind: 'appr_sql_kind', why: 'appr_sql_why' },
	sqlchange: { severity: 'high', touches: ['data'], kind: 'appr_sqlchg_kind', why: 'appr_sqlchg_why' },
	ssh: { severity: 'high', touches: ['access', 'host_files', 'programs', 'secrets', 'data'], kind: 'appr_ssh_kind', why: 'appr_ssh_why' },
	command: { severity: 'high', touches: ['access', 'host_files', 'programs', 'secrets', 'data'], kind: 'appr_cmd_kind', why: 'appr_cmd_why' },
	volume: { severity: 'high', touches: ['programs', 'data'], kind: 'appr_vcopy_kind', why: 'appr_vcopy_why' },
	volumetry: { severity: 'medium', touches: ['data'], kind: 'appr_vtry_kind', why: 'appr_vtry_why' },
	storage: { severity: 'medium', touches: ['secrets', 'data'], kind: 'bstore_title', why: 'appr_storage_why' },
	logs: { severity: 'high', touches: ['programs', 'data'], kind: 'appr_log_kind', why: 'appr_log_why' },
	logsoff: { severity: 'low', touches: [], kind: 'appr_logoff_kind', why: 'appr_logoff_why' },
	alerts: { severity: 'low', touches: [], kind: 'appr_alerts_kind', why: 'appr_alerts_why' },
	alertsoff: { severity: 'medium', touches: [], kind: 'appr_alertsoff_kind', why: 'appr_alertsoff_why' }
};

export function actImpact(act: Act): Impact {
	const { severity, touches, kind, why } = ACTS[act];
	const on = (touch: Touch) => touches.includes(touch);
	return {
		severity,
		kind: t(kind),
		reason: t(why),
		touches: { access: on('access'), host_files: on('host_files'), programs: on('programs'), secrets: on('secrets'), data: on('data') }
	};
}

/** One row: what happens, or null for "Nothing", and a sentence more. */
type Row = [headline: string | null, detail: string, mark?: ApprovalEffect['mark']];

/** The same four rows on every page, in one order. */
function rows(changes: Row, writes: Row, starts: Row, lasts: Row): ApprovalEffect[] {
	const row = (key: string, label: TextKey, [headline, detail, mark]: Row): ApprovalEffect => ({ key, label: t(label), headline, detail, mark });
	return [
		row('changes', 'appr_row_changes', changes),
		row('writes', 'appr_row_writes', writes),
		row('starts', 'appr_row_starts', starts),
		row('lasts', 'appr_row_lasts', [lasts[0], lasts[1], 'time'])
	];
}

const deploysNothing = (): Row => [null, t('appr_deploys_nothing')];

/** A plain value of one entry (`set` is '') is changed in that entry's form, every other value in Settings. */
export function valueEffects(request: { key: string; replace: boolean; plain: boolean; set: string }): ApprovalEffect[] {
	const { key, plain, replace } = request;
	const change: Row = plain
		? [t(replace ? 'appr_plain_replaced' : 'appr_plain_new'), t(replace ? 'appr_plain_replaced_detail' : 'appr_plain_new_detail', { key }), 1]
		: [t(replace ? 'appr_value_replaced' : 'appr_value_new'), t(replace ? 'appr_value_replaced_detail' : 'appr_value_new_detail', { key }), 1];
	return rows(
		change,
		[null, t('appr_next_deploy')],
		deploysNothing(),
		[t('appr_until_replaced'), t(plain && request.set === '' ? 'appr_entry_admin' : 'appr_project_admin')]
	);
}

type AskedValue = { key: string; replace: boolean; plain: boolean };

/** Several values behind one approval (api-v1 v1.147): the level of one, and how many of each kind. */
export function valuesImpact(values: readonly AskedValue[]): Impact {
	const plain = values.filter((value) => value.plain).length;
	const secret = values.length - plain;
	const secrets = t('appr_values_secret', { count: secret });
	const readable = t('appr_values_plain', { count: plain });
	return {
		...actImpact(secret > 0 ? 'value' : 'plain'),
		kind: secret === 0 ? readable : plain === 0 ? secrets : t('appr_values_both', { secrets, readable }),
		reason: t('appr_values_why')
	};
}

export function valuesEffects(request: { set: string; values: readonly AskedValue[] }): ApprovalEffect[] {
	const { values } = request;
	const names = (some: readonly AskedValue[]) => joinNames(some.map((value) => value.key));
	const plain = values.filter((value) => value.plain);
	const secret = values.filter((value) => !value.plain);
	const replaced = values.filter((value) => value.replace);
	const count = values.length;
	return rows(
		[
			replaced.length === 0 ? t('appr_values_new', { count }) : t('appr_values_saved', { count }),
			sentences([
				...(secret.length > 0 ? [t('appr_value_new_detail', { key: names(secret) })] : []),
				...(plain.length > 0 ? [t('appr_plain_new_detail', { key: names(plain) })] : []),
				...(replaced.length > 0 ? [t('appr_values_replaced', { keys: names(replaced) })] : [])
			]),
			count
		],
		[null, t('appr_next_deploy')],
		deploysNothing(),
		[t('appr_until_replaced'), t(request.set === '' ? 'appr_entry_admin' : 'appr_project_admin')]
	);
}

export function fileEffects(name: string, secret: boolean): ApprovalEffect[] {
	return rows(
		[t('appr_file_new'), t(secret ? 'appr_file_secret_detail' : 'appr_file_plain_detail', { name }), 1],
		[null, t('appr_file_deploy')],
		deploysNothing(),
		[t('appr_until_replaced'), t('appr_project_admin')]
	);
}

export function githubEffects(request: ConnectRequest): ApprovalEffect[] {
	return rows(
		[t(request.current_login ? 'appr_github_replaced' : 'appr_github_new'), t('appr_github_detail', { project: request.project_name }), 1],
		[null, t('appr_github_deploy')],
		deploysNothing(),
		[t('appr_github_until'), t('appr_github_undo')]
	);
}

/** `count` is the ticked keys. */
export function copyEffects(request: CopyRequest, count: number): ApprovalEffect[] {
	const { from, to } = request;
	return rows(
		count > 0
			? [t('appr_copy_new', { count }), t('appr_copy_detail', { set: to.set, project: to.project_name, from: from.set, source: from.project_name }), count]
			: [null, t('appr_none_ticked')],
		[null, t('appr_next_deploy')],
		deploysNothing(),
		[t('appr_until_replaced'), t('appr_copy_lasts')]
	);
}

export function databaseEffects(request: DatabaseRequest): ApprovalEffect[] {
	const { settings, name, host_name } = request;
	const host = host_name || t('net_the_host');
	const scheduled = settings.schedule.every !== 'off';
	return rows(
		[t(request.current ? 'appr_db_changed' : 'appr_db_new'), sentences([t('appr_db_detail', { name }), t('appr_db_copies'), ...(request.needs_passkey ? [t('appr_db_shorter')] : []), ...(scheduled ? [] : [t('appr_db_off')])]), 1],
		[null, t('appr_db_writes')],
		scheduled
			? [t('appr_db_runs', { schedule: scheduleText(settings.schedule) }), t(settings.test === 'weekly' ? 'appr_db_runs_test' : 'appr_db_runs_detail', { host })]
			: [null, t('appr_db_by_hand')],
		[t('appr_db_until'), t('appr_db_undo')]
	);
}

/** The bucket a link names (docs/spec-backup-storage-link.md); `replaces` when the organization has one. */
export function storageEffects(replaces: boolean): ApprovalEffect[] {
	return rows(
		[t(replaces ? 'appr_storage_replaced' : 'appr_storage_new'), t('appr_storage_detail'), 1],
		[null, t('appr_storage_writes')],
		replaces ? [null, t('appr_storage_starts_none')] : [t('appr_storage_starts'), t('appr_storage_starts_detail')],
		[t('appr_storage_until'), t(replaces ? 'appr_storage_undo_replaced' : 'appr_storage_undo')]
	);
}

/** A limit by age for the logs of `count` projects (docs/spec-save-pages.md); `days` null takes it away. */
export function logLimitEffects(days: number | null, count: number): ApprovalEffect[] {
	if (days === null) {
		return rows(
			[t('appr_logoff_new', { count }), t('appr_logoff_detail'), count],
			[null, t('appr_logoff_writes')],
			[null, t('appr_logoff_starts')],
			[t('appr_logoff_lasts'), t('appr_logoff_undo')]
		);
	}
	return rows(
		[t('appr_log_new', { count }), t('loglimit_not_covered'), count],
		[t('appr_log_writes', { count: days }), t('appr_log_writes_detail', { count: days })],
		[t('appr_log_starts'), t('appr_log_starts_detail')],
		[t('appr_log_lasts'), t('appr_log_undo')]
	);
}

/** `off`: the host sends no alert at all any more. */
export function alertEffects(off: boolean): ApprovalEffect[] {
	return rows(
		[t(off ? 'appr_alertsoff_new' : 'appr_alerts_new'), t(off ? 'appr_alertsoff_new_detail' : 'appr_alerts_new_detail'), 1],
		[null, t('appr_alerts_writes')],
		[null, t('appr_alerts_starts')],
		[t('appr_alerts_lasts'), t('appr_alerts_undo')]
	);
}

export function restoreEffects(name: string): ApprovalEffect[] {
	return rows(
		[t('appr_restore_run'), t('appr_restore_run_detail'), 1],
		[t('appr_restore_writes', { name }), t('restore_safety')],
		[t('appr_restore_starts'), t('appr_restore_starts_detail')],
		[t('appr_for_good'), t('appr_restore_undo')]
	);
}

export function moveEffects(final: boolean, names: { from: string; name: string }): ApprovalEffect[] {
	return rows(
		[t(final ? 'appr_move_run' : 'appr_rehearsal_run'), t('appr_restore_run_detail'), 1],
		[t('appr_move_writes', names), t('appr_move_source', names)],
		final ? [t('appr_move_starts'), t('appr_move_starts_detail', names)] : [t('appr_rehearsal_starts'), t('appr_rehearsal_starts_detail')],
		final ? [t('appr_move_lasts'), t('appr_move_undo', names)] : [t('appr_rehearsal_lasts'), t('appr_rehearsal_undo', names)]
	);
}

/** The files of an app go to another host (api-v1 v1.141); `apps` is what a final copy stops, '' for none. */
export function volumeCopyEffects(final: boolean, names: { from: string; to: string; volume: string; target: string }, apps: string): ApprovalEffect[] {
	return rows(
		[t(final ? 'appr_vcopy_run' : 'appr_rehearsal_run'), t('appr_vcopy_run_detail'), 1],
		[t('appr_vcopy_writes', names), t(final ? 'appr_vcopy_source' : 'appr_vtry_source', names)],
		final && apps ? [t('appr_vcopy_starts', { apps, from: names.from }), t('appr_vcopy_starts_detail')] : [null, t(final ? 'appr_vcopy_starts_none' : 'appr_vtry_starts')],
		final ? [t('appr_vcopy_lasts', names), t('appr_vcopy_undo', names)] : [t('appr_vtry_lasts'), t('appr_vtry_undo', names)]
	);
}

/** `count` is the ticked hosts. */
export function removalEffects(count: number): ApprovalEffect[] {
	return rows(
		count > 0 ? [t('appr_removal_new', { count }), t('appr_removal_detail'), count] : [null, t('appr_none_ticked')],
		[null, t('appr_removal_writes')],
		[null, t('appr_removal_starts')],
		[t('appr_for_good'), t('appr_removal_undo')]
	);
}

/** `count` is the ticked machines; `grants` are the projects picked on the page, every one named, `organization` null until one is picked. */
export function hostEffects(count: number, organization: string | null, grants: NamedGrant[]): ApprovalEffect[] {
	const gets = (level: AccessLevel) => {
		const names = grants.filter((grant) => grant.level === level).map(({ name }) => name);
		return names.length > 0 ? [t(level === 'deploy' ? 'appr_host_deploy' : 'appr_host_metrics', { count: names.length, projects: quotedNames(names) })] : [];
	};
	const access = grants.length > 0 ? sentences([...gets('deploy'), ...gets('metrics')]) : t('appr_host_no_project');
	return rows(
		count > 0 ? [organization ? t('appr_host_new', { count, organization: visibleName(organization) }) : t('appr_host_new_unpicked', { count }), access, count] : [null, t('appr_none_ticked')],
		[t('appr_host_writes'), t('appr_host_writes_detail')],
		[null, t('appr_host_starts')],
		[t('appr_host_until'), t('appr_host_undo')]
	);
}

/** `about` is the consent page's sentence, which counts the projects. */
export function appEffects(app: string, about = t('appr_app_detail')): ApprovalEffect[] {
	return rows([t('appr_app_new', { app: visibleName(app) }), about, 1], [null, t('appr_app_writes')], [null, t('appr_app_starts')], [t('appr_app_until'), t('appr_app_undo')]);
}

export function unlockEffects(request: Pick<UnlockRequest, 'project_name' | 'minutes' | 'client'>): ApprovalEffect[] {
	const { project_name: project, minutes, client } = request;
	return rows(
		[t('appr_unlock_new', { app: client.name, project }), t('appr_unlock_detail'), 1],
		[null, t('appr_unlock_writes')],
		[null, t('appr_unlock_starts')],
		[t('appr_unlock_lasts', { minutes }), t('appr_unlock_undo')]
	);
}

/** An AI agent reads one database for a while (api-v1 v1.129). */
export function sqlEffects(request: Pick<SqlRequest, 'database' | 'minutes' | 'client'>): ApprovalEffect[] {
	const { database, minutes, client } = request;
	return rows(
		[t('appr_sql_new', { app: client.name, database }), t('appr_sql_detail'), 1],
		[null, t('appr_sql_writes')],
		[null, t('appr_sql_starts')],
		[t('appr_unlock_lasts', { minutes }), t('appr_sql_undo')]
	);
}

/** The statements that an AI agent proposed run once and are kept (api-v1 v1.130). */
export function sqlChangeEffects(request: Pick<SqlRequest, 'database'>): ApprovalEffect[] {
	const { database } = request;
	return rows(
		[t('appr_sqlchg_run'), t('appr_sqlchg_run_detail'), 1],
		[t('appr_sqlchg_writes', { database }), t('appr_sqlchg_writes_detail')],
		[t('appr_sqlchg_starts'), t('appr_sqlchg_starts_detail')],
		[t('appr_for_good'), t('appr_sqlchg_undo')]
	);
}

/** An AI agent runs commands as root on a host for a while (api-v1 v1.135). */
export function sshEffects(session: Pick<SessionPage, 'host_name' | 'minutes'>): ApprovalEffect[] {
	const { host_name: host, minutes } = session;
	return rows(
		[t('appr_ssh_changes', { host }), t('appr_ssh_changes_detail')],
		[t('appr_ssh_writes'), t('appr_ssh_writes_detail')],
		[t('appr_ssh_starts'), t('appr_ssh_starts_detail')],
		[t('appr_ssh_lasts', { minutes }), t('appr_ssh_undo')]
	);
}

/** An AI agent has one command run as root on the server that runs Deploybot itself (api-v1 v1.145). */
export function commandEffects(command: Pick<CommandPage, 'host_name' | 'timeout_seconds' | 'network'>): ApprovalEffect[] {
	return rows(
		[t('appr_ssh_changes', { host: command.host_name }), t('appr_cmd_changes_detail')],
		[t('appr_ssh_writes'), t('appr_cmd_writes_detail')],
		[t('appr_cmd_runs'), t(command.network ? 'appr_cmd_online' : 'appr_cmd_offline'), 1],
		[t('appr_cmd_lasts', { seconds: command.timeout_seconds }), t('appr_cmd_undo')]
	);
}

/**
 * "The whole story" (A2) of a page whose approval makes something possible later: who asked, the approval, what follows
 * and the agent's note. `act` is the approval in two or three words, `next` what it makes possible.
 */
export function requestStory(status: SetupStatus, act: string, next: string | null, reason: string, request?: Asked): Story {
	return {
		asked: askedText(request, 'appr_story_asked_ever'),
		act: status === 'pending' ? act : status === 'approved' ? t('appr_story_approved', { act }) : t('appr_story_unchanged'),
		next,
		by: claimBy(request),
		claim: reason.trim() || null,
		claimHint: t('appr_story_claim_hint')
	};
}
