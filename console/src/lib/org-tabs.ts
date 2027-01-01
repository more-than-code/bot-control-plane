import type { Org } from './api-types';
import { t } from './i18n';
import type { OrgScope } from './org-view';
import { roleName } from './roles';

/** The heading's second line and the tabs, the same on `/orgs/[id]` and on `/orgs/[id]/relay`, its tab SSH. */
export function orgSubtitle(org: Pick<Org, 'role' | 'personal'> & { handle?: string | null }): string {
	if (org.personal) return t('org_subtitle_account');
	const role = roleName(org.role);
	return org.handle ? t('org_subtitle_handle', { handle: org.handle, role }) : t('org_subtitle', { role });
}

/** `ssh`: the organization's owner, who has a relay or may set one up (`loadMaySsh`). */
export function orgTabs(org: Pick<Org, 'id' | 'personal'>, may: { admin: boolean; ssh: boolean }): Array<{ key: OrgScope | 'ssh'; label: string; href: string }> {
	return [
		{ key: 'projects', label: t('shell_projects'), href: `/orgs/${org.id}?tab=projects` },
		...(may.admin ? [{ key: 'hosts' as const, label: t('host_list'), href: `/orgs/${org.id}?tab=hosts` }] : []),
		...(may.ssh ? [{ key: 'ssh' as const, label: t('ssh_tab'), href: `/orgs/${org.id}/relay` }] : []),
		...(org.personal ? [] : [{ key: 'members' as const, label: t('perm_members'), href: `/orgs/${org.id}?tab=members` }]),
		...(may.admin ? [{ key: 'settings' as const, label: t('project_settings'), href: `/orgs/${org.id}?tab=settings` }] : [])
	];
}
