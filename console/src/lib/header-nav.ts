/**
 * The header's Org ▾ / Project ▾ parts (spec-header-org-project-bell §3.1). Pure, so the rules are tested
 * without rendering: which org and project are current, what each menu lists, and who sees which link.
 * The data is the session's `/v1/me` orgs and projects, as the root layout load passes them.
 */
import type { Org, OrgRole } from './api-types';
import { t } from './i18n';
import { byOrg, orgInWords, orgName, projectOrgName } from './org-name';

export type NavOrg = { id: string; name: string; role: OrgRole; /** The person's own account (api-v1 v1.126), and what it is called (v1.131). */ personal?: boolean; account?: Org['account'] };
export type NavProject = { id: string; name: string; org_id: string | null; org_name: string | null; protected?: boolean };

export type NavLink = { id: string; name: string; href: string; current: boolean; /** The person's own account: an organization can be named like it, and never has this mark. */ you?: boolean; /** A protected project (api-v1 v1.103). */ protected?: boolean; /** The project's org, where the menu holds several orgs' projects. */ orgName?: string | null };

export type HeaderNav = {
	/**
	 * The current org. `menu` false: the caller is not in it (someone from outside in one project), so it is plain text from
	 * the project's `org_name`. Null when there is none to show (no orgs, an older API without `org_name`, or `allOrgs`).
	 */
	org: { id: string; name: string; menu: boolean } | null;
	/** The page belongs to no org (`/projects`, `/requests`, the account pages): the header says "All organizations". */
	allOrgs: boolean;
	/** The person's account, then the caller's organizations by name. */
	orgs: NavLink[];
	/** "Organization settings" for owners and admins, "Organization" for members; "Account settings" for the account; null outside the caller's orgs. */
	orgPage: { label: string; href: string } | null;
	/** The trigger text: the open project's name, "Select a project" or "All projects". */
	projectLabel: string;
	/** The open project's id, or null. */
	projectId: string | null;
	/** The caller's projects in the current org, or in every org when there is none, sorted by name. */
	projects: NavLink[];
	/** Where New project may create: the current org, or any org with `allOrgs`, if the caller is its owner or admin. */
	createOrgs: { id: string; name: string }[];
};

const byName = (a: { name: string }, b: { name: string }) => a.name.localeCompare(b.name);

function isAdmin(role: OrgRole): boolean {
	return role === 'owner' || role === 'admin';
}

/** The id after `/<prefix>/`, or null. */
function segment(path: string, prefix: string): string | null {
	if (!path.startsWith(`/${prefix}/`)) return null;
	const id = path.slice(prefix.length + 2).split('/')[0];
	return id === '' ? null : id;
}

/** The caller's one org when every project they see is in it, so that org is all there is; else null. */
function onlyOrg(orgs: readonly NavOrg[], projects: readonly NavProject[]): string | null {
	const id = orgs.length === 1 ? orgs[0].id : null;
	return id !== null && projects.every((item) => item.org_id === id) ? id : null;
}

/**
 * `pageOrgId` is the org a page names when the path does not (the host page's `org`), or null.
 */
export function headerNav(input: {
	path: string;
	orgs: readonly NavOrg[];
	projects: readonly NavProject[];
	pageOrgId?: string | null;
}): HeaderNav {
	const orgs = [...input.orgs].sort(byOrg);
	const projectId = segment(input.path, 'projects');
	const project = projectId ? (input.projects.find((item) => item.id === projectId) ?? null) : null;
	const pathOrgId = segment(input.path, 'orgs');

	let orgId: string | null;
	if (project) orgId = project.org_id;
	else if (pathOrgId) orgId = pathOrgId;
	else if (input.pageOrgId) orgId = input.pageOrgId;
	else if (!input.path.startsWith('/hosts/')) orgId = onlyOrg(orgs, input.projects);
	else orgId = null;
	// Never a guess: naming an org the page is not about reads as a filter that is not there (DD 9smm).
	const allOrgs = orgId === null && project === null && orgs.length > 0 && !input.path.startsWith('/hosts/');

	const member = orgId ? (orgs.find((org) => org.id === orgId) ?? null) : null;
	let org: HeaderNav['org'] = null;
	if (member) org = { id: member.id, name: orgName(member), menu: true };
	else if (project?.org_id && project.org_name) org = { id: project.org_id, name: project.org_name, menu: false };

	let projectLabel: string;
	if (project) projectLabel = project.name;
	else if (input.path === '/projects') projectLabel = t('shell_all_projects');
	else projectLabel = t('shell_select_project');

	const inOrg = orgId ? input.projects.filter((item) => item.org_id === orgId) : [...input.projects];
	return {
		org,
		allOrgs,
		orgs: orgs.map((item) => ({
			id: item.id,
			name: orgName(item),
			// Members land on the Projects tab; owners and admins on the org page (its default tab).
			href: isAdmin(item.role) ? `/orgs/${item.id}` : `/orgs/${item.id}?tab=projects`,
			current: item.id === member?.id,
			...(item.personal ? { you: true } : {})
		})),
		orgPage: member
			? isAdmin(member.role)
				? { label: t(member.personal ? 'shell_account_settings' : 'shell_org_settings'), href: `/orgs/${member.id}?tab=settings` }
				: { label: t('common_organization'), href: `/orgs/${member.id}` }
			: null,
		projectLabel,
		projectId: project?.id ?? null,
		projects: inOrg.sort(byName).map((item) => ({
			id: item.id,
			name: item.name,
			href: `/projects/${item.id}`,
			current: item.id === project?.id,
			protected: item.protected === true,
			...(allOrgs ? { orgName: projectOrgName(item, orgs) } : {})
		})),
		createOrgs: orgs.filter((item) => (allOrgs || item.id === member?.id) && isAdmin(item.role)).map((item) => ({ id: item.id, name: orgInWords(item) }))
	};
}

/**
 * The phone Project ▾ menu starts with the org items (the caller's orgs, New organization, the org page link,
 * All projects) only when the caller is in some org. New organization (spec-new-org, any signed-in user) is offered
 * wherever the Org menu or the phone org items render, and always on /projects; a project-only member with no org gets the project items alone.
 */
export function mobileOrgItems(nav: HeaderNav): boolean {
	return nav.orgs.length > 0;
}

/** The trigger's accessible names (§3.1). */
export function orgTriggerName(name: string): string {
	return t('shell_org_trigger', { name });
}

export function projectTriggerName(label: string): string {
	return t('shell_project_trigger', { name: label });
}
