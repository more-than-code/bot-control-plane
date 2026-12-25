/**
 * The bell's rows for the kit's `NotificationsBell` view (product-kit `web/notifications-bell`):
 * Deploybot builds each row from its own notification, in the API's order (open problems first, then the rest
 * newest first). The kit draws the row; what a row says, its time and its icon stay here.
 */
import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
import Cpu from '@lucide/svelte/icons/cpu';
import DatabaseBackup from '@lucide/svelte/icons/database-backup';
import DatabaseZap from '@lucide/svelte/icons/database-zap';
import FileWarning from '@lucide/svelte/icons/file-warning';
import KeyRound from '@lucide/svelte/icons/key-round';
import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
import ServerCog from '@lucide/svelte/icons/server-cog';
import ServerOff from '@lucide/svelte/icons/server-off';
import Sparkles from '@lucide/svelte/icons/sparkles';
import type { BellRow } from '@more-than-code/product-kit-web/notifications-bell';
import type { Notification } from './api-types';
import { needsAction, problemKindOf, rowTime, rowTitle } from './notifications';

const PROBLEM_ICONS = {
	host_offline: ServerOff,
	registry_login: KeyRound,
	deploy: RotateCcw,
	host_file: FileWarning,
	agent_upgrade: CircleArrowUp,
	host_resource: Cpu,
	metrics_retention: DatabaseZap,
	backup_stale: DatabaseBackup,
	backup_failed: DatabaseBackup,
	backup_storage: DatabaseBackup
};

/** A row's icon: a problem by what broke, a passkey notice, a host update, else a release. */
export function bellIcon(item: Notification) {
	const problem = problemKindOf(item);
	if (problem) return PROBLEM_ICONS[problem];
	if (item.kind.startsWith('passkey_')) return KeyRound;
	return item.kind === 'host_update' ? ServerCog : Sparkles;
}

/**
 * One kit row per notification. A resolved problem is read, so it is muted like a read row; a needs-action row
 * (unread, open, `needs_action`) is urgent: red dot and icon, and an sr-only "Needs action:".
 */
export function bellRows(items: Notification[], timeZone?: string, now: number = Date.now()): BellRow[] {
	return items.map((item) => ({
		key: item.key,
		title: item.title,
		detail: item.detail || undefined,
		href: item.href,
		unread: !item.read,
		urgent: needsAction(item),
		time: rowTime(item, now),
		timeTitle: rowTitle(item, timeZone),
		at: item.at
	}));
}
