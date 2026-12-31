import type { RowMenuItem } from '@more-than-code/product-kit-web/row-menu';
import { demoBlocked, type DemoAction, type DemoSeatView } from './demo';
import { t } from './i18n';

/**
 * The "⋯" row menus of the Catalog & services tab (spec §10). From `sm` up an entry shows [Deploy] [Edit]
 * [ ] [⋯] and a copy [Start/Stop] [Restart] [Logs] [⋯]; below `sm` only the ⋯ menu shows, so it then also
 * holds the icon actions (`phoneOnly`). Menu items are in a fixed order, destructive last.
 */
export type MenuKey = 'history' | 'deploy' | 'edit' | 'permissions' | 'versions' | 'clone' | 'delete' | 'state' | 'restart' | 'logs' | 'digest' | 'health' | 'rename' | 'rollback' | 'stop' | 'remove' | 'switch';

export type MenuItem = {
	key: MenuKey;
	label: string;
	/** Shown only below `sm`, where the row's icons are hidden. */
	phoneOnly: boolean;
	destructive?: boolean;
	/** Why it cannot run now (the item is disabled and says so). */
	disabledReason?: string | null;
};

/** The entry row's menu, by what the caller may do. */
export function entryMenuItems(input: { name: string; deploy: boolean; edit: boolean; owner: boolean; versions?: boolean }): MenuItem[] {
	const items: MenuItem[] = [];
	if (input.deploy) items.push({ key: 'deploy', label: t('menu_deploy', { name: input.name }), phoneOnly: true });
	if (input.edit) items.push({ key: 'edit', label: t('menu_edit', { name: input.name }), phoneOnly: true });
	// api-v1 v1.45: a ghcr.io image's package versions, for owners and admins.
	if (input.versions) items.push({ key: 'versions', label: t('menu_versions', { name: input.name }), phoneOnly: false });
	if (input.owner) {
		// api-v1 v1.66: Clone copies the definition into a new entry, like a create (owners).
		items.push({ key: 'clone', label: t('menu_clone', { name: input.name }), phoneOnly: false });
		items.push({ key: 'permissions', label: t('menu_permissions', { name: input.name }), phoneOnly: false });
		items.push({ key: 'delete', label: t('menu_delete', { name: input.name }), phoneOnly: false, destructive: true });
	}
	return items;
}

/** The entry row's menu in the public demo's console: the five actions on the demo's app, and its history. */
export function demoMenuItems(name: string, seat: DemoSeatView | null): MenuItem[] {
	const item = (key: DemoAction, label: string): MenuItem => {
		const blocked = demoBlocked(key, seat);
		return { key, label, phoneOnly: key === 'deploy', destructive: key === 'remove', disabledReason: blocked && t(blocked) };
	};
	return [
		{ key: 'history', label: t('demo_history'), phoneOnly: true },
		item('deploy', t('menu_deploy', { name })),
		item('restart', t('run_name_restart', { name })),
		item('rollback', t('demo_rollback_of', { name })),
		item('stop', t('run_name_stop', { name })),
		item('remove', t('demo_remove_of', { name }))
	];
}

/** A copy row's menu. `state` is Start or Stop (or a blocked Start with its reason). */
export function copyMenuItems(input: {
	entry: string;
	host: string;
	state: { action: 'run' | 'stop'; disabledReason: string | null } | null;
	restart: boolean;
	logs: boolean;
	health: { disabledReason: string | null } | null;
	rename: boolean;
	label: string;
	/** The copy has an image digest: below `sm` (where the Digest column hides) the menu can copy it. */
	digest?: boolean;
}): MenuItem[] {
	const name = t('copy_on_host', { name: input.entry, host: input.host });
	const items: MenuItem[] = [];
	if (input.state) items.push({ key: 'state', label: t(`run_name_${input.state.action}`, { name }), phoneOnly: true, disabledReason: input.state.disabledReason });
	if (input.restart) items.push({ key: 'restart', label: t('run_name_restart', { name }), phoneOnly: true });
	if (input.logs) items.push({ key: 'logs', label: t('run_name_logs', { name }), phoneOnly: true });
	if (input.digest) items.push({ key: 'digest', label: t('menu_digest'), phoneOnly: true });
	if (input.health) items.push({ key: 'health', label: t('menu_health', { name: input.label }), phoneOnly: false, disabledReason: input.health.disabledReason });
	if (input.rename) items.push({ key: 'rename', label: t('menu_rename', { name: input.label }), phoneOnly: false });
	return items;
}

/** The entry row's ⋯ button id: dialogs opened from its menu, and the Permissions drawer, return focus here. */
export function catalogEntryMenuId(entryId: string): string {
	return `catalog-menu-${entryId}`;
}

/** The kit `RowMenu`'s items: each runs `onSelect` with its key once the menu or phone sheet has closed. */
export function rowMenuItems(items: readonly MenuItem[], onSelect: (key: MenuKey) => void): RowMenuItem[] {
	return items.map((item) => ({ ...item, onselect: () => onSelect(item.key) }));
}
