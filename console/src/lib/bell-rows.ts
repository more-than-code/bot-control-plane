/**
 * The bell's rows for the kit's `NotificationsBell` view (product-kit `web/notifications-bell`):
 * Deploybot builds each row from its own notification, in the API's order (open problems first, then the rest
 * newest first). The kit draws the row; what a row says, its time and its icon stay here.
 */
import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
import Cpu from '@lucide/svelte/icons/cpu';
import DatabaseBackup from '@lucide/svelte/icons/database-backup';
import DatabaseZap from '@lucide/svelte/icons/database-zap';
import ImageOff from '@lucide/svelte/icons/image-off';
import FileClock from '@lucide/svelte/icons/file-clock';
import FileWarning from '@lucide/svelte/icons/file-warning';
import KeyRound from '@lucide/svelte/icons/key-round';
import LogIn from '@lucide/svelte/icons/log-in';
import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
import ShieldCheck from '@lucide/svelte/icons/shield-check';
import UserCog from '@lucide/svelte/icons/user-cog';
import ServerCog from '@lucide/svelte/icons/server-cog';
import ServerOff from '@lucide/svelte/icons/server-off';
import Sparkles from '@lucide/svelte/icons/sparkles';
import SquareTerminal from '@lucide/svelte/icons/square-terminal';
import type { BellRow } from '@more-than-code/product-kit-web/notifications-bell';
import { EMAIL_METHOD } from './account';
import type { Notification } from './api-types';
import { formatWhen } from './format';
import { t } from './i18n';
import { keyGroupOf, keyText, sectionName, sectionOf } from './owner-settings';
import { changeText } from './limit-words';
import { needsAction, problemKindOf, rowTime, rowTitle } from './notifications';

const PROBLEM_ICONS = {
	host_offline: ServerOff,
	registry_login: KeyRound,
	deploy: RotateCcw,
	host_file: FileWarning,
	agent_upgrade: CircleArrowUp,
	host_resource: Cpu,
	metrics_retention: DatabaseZap,
	log_limit: FileClock,
	backup_stale: DatabaseBackup,
	backup_failed: DatabaseBackup,
	backup_storage: DatabaseBackup
};

/** A row's icon: a problem by what broke, a passkey, password or sign-in method notice, a host update, else a release. */
export function bellIcon(item: Notification) {
	const problem = problemKindOf(item);
	if (problem) return PROBLEM_ICONS[problem];
	if (item.kind.startsWith('passkey_') || item.kind.startsWith('member_passkey_') || item.kind === 'password_reset') return KeyRound;
	if (item.kind === 'project_received' || item.kind === 'project_passed') return UserCog;
	if (item.kind.startsWith('project_')) return ShieldCheck;
	if (item.kind === 'relay_left') return SquareTerminal;
	if (item.kind.startsWith('sign_in_method_')) return LogIn;
	if (item.kind.startsWith('report_pictures_')) return ImageOff;
	return item.kind === 'host_update' || item.kind.startsWith('server_') ? ServerCog : Sparkles;
}

const PROVIDER_NAMES: Record<string, string> = { github: 'GitHub', google: 'Google' };

/** A notice about a protected project (api-v1 v1.103), or null when it lacks a part and the API's English shows. */
function protectionText(item: Notification, timeZone?: string): Pick<BellRow, 'title' | 'detail'> | null {
	const { project, person } = item;
	const time = item.until ? formatWhen(item.until, timeZone) : null;
	if (!project) return null;
	if (item.kind === 'project_unprotected_host') return { title: t('bell_unprotected', { project }), detail: t('bell_unprotected_host_help') };
	if (!person) return null;
	if (item.kind === 'project_protected') return { title: t('bell_protected', { project }), detail: t('bell_protected_help', { person }) };
	if (item.kind === 'project_unprotected') return { title: t('bell_unprotected', { project }), detail: t('bell_unprotected_help', { person }) };
	if (item.kind === 'member_passkey_added') return { title: t('bell_member_added', { person }), detail: t('bell_member_added_help', { project }) };
	if (!time) return null;
	if (item.kind === 'project_unlocked') return { title: t('bell_unlocked', { project, time }), detail: t('bell_unlocked_help', { person }) };
	if (item.kind === 'member_passkey_removal') return { title: t('bell_member_removal', { person }), detail: t('bell_member_removal_help', { project, time }) };
	return null;
}

/** What a row says. Password reset, sign-in method and protected project notices are worded here, in the reader's language; the rest is the API's text. */
function rowText(item: Notification, timeZone?: string): Pick<BellRow, 'title' | 'detail'> {
	const own = protectionText(item, timeZone);
	if (own) return own;
	if (item.kind === 'project_received' && item.project) return { title: t('bell_received', { project: item.project }), detail: t('bell_received_help') };
	if (item.kind === 'project_passed' && item.project) return { title: t('bell_passed', { project: item.project }), detail: t('bell_passed_help') };
	if (item.kind === 'password_reset') return { title: t('bell_password_reset'), detail: t('bell_password_reset_help') };
	if (item.kind === 'report_pictures_failing') return { title: t('bell_pictures_failing'), detail: t('bell_pictures_failing_help') };
	if (item.kind === 'report_pictures_full') return { title: t('bell_pictures_full'), detail: t('bell_pictures_full_help') };
	if (item.kind === 'relay_left' && item.label) return { title: item.person ? t('bell_relay_left', { person: item.person, org: item.label }) : t('bell_relay_left_gone', { org: item.label }), detail: t('bell_relay_left_help') };
	const section = item.kind === 'server_limits_saved' ? sectionOf(item.label) : null;
	if (section && item.changes?.length) return { title: t('bell_limits_saved', { section: t(sectionName(section)) }), detail: t('bell_limits_help', { changes: item.changes.map(changeText).join(' · ') }) };
	const keys = item.kind === 'server_setting_saved' || item.kind === 'server_setting_cleared' ? keyGroupOf(item.label ?? null) : null;
	if (keys) return { title: t(item.kind === 'server_setting_saved' ? 'bell_key_saved' : 'bell_key_cleared', { name: t(keyText('name', keys)) }), detail: t(keys === 'support-agent' && item.kind === 'server_setting_saved' ? 'bell_key_claude_help' : 'bell_key_help') };
	// A second address with a password (api-v1 v1.112). Removing it leaves the password.
	if (item.provider === EMAIL_METHOD && item.label) {
		return item.kind === 'sign_in_method_added'
			? { title: t('bell_email_added', { email: item.label }), detail: t('bell_email_added_help') }
			: { title: t('bell_email_removed', { email: item.label }), detail: t('bell_email_removed_help') };
	}
	if ((item.kind === 'sign_in_method_added' || item.kind === 'sign_in_method_removed') && item.provider && item.label) {
		const values = { method: PROVIDER_NAMES[item.provider] ?? item.provider, name: item.label };
		return item.kind === 'sign_in_method_added'
			? { title: t('bell_method_added', values), detail: t('bell_method_added_help') }
			: { title: t('bell_method_removed', values), detail: t('bell_method_removed_help') };
	}
	return { title: item.title, detail: item.detail || undefined };
}

/**
 * One kit row per notification. A resolved problem is read, so it is muted like a read row; a needs-action row
 * (unread, open, `needs_action`) is urgent: red dot and icon, and an sr-only "Needs action:".
 */
export function bellRows(items: Notification[], timeZone?: string, now: number = Date.now()): BellRow[] {
	return items.map((item) => ({
		key: item.key,
		...rowText(item, timeZone),
		href: item.href,
		unread: !item.read,
		urgent: needsAction(item),
		time: rowTime(item, now),
		timeTitle: rowTitle(item, timeZone),
		at: item.at
	}));
}
