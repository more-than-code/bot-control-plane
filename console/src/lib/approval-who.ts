import type { Who } from '@more-than-code/product-kit-web/approval';
import type { Org, Project } from './api-types';
import { t } from './i18n';
import { orgInWords, projectOrgName } from './org-name';
import { quotedNames } from './project-grants';
import { visibleName } from './request-shape';

/**
 * The three lines of an approve page (docs/spec-approve-pages.md): who it is for, who it affects, and in what role the
 * person approves. The role is looked up by the request's own organization or project, never by what is selected in the
 * app. It only words the line: the API decides who may approve.
 */

/** The part of the layout's data the lines need. */
export type Me = {
	user: { name: string; email: string } | null;
	orgs: ReadonlyArray<Pick<Org, 'id' | 'name' | 'role' | 'personal' | 'account'>>;
	projects: ReadonlyArray<Pick<Project, 'id' | 'org_id' | 'role' | 'via'> & { org_name: string | null }>;
};

/** The signed-in account as a person knows it: the email address, or the name of an account without one. */
export function accountName(user: Me['user']): string {
	return user?.email || user?.name || '';
}

/** "Owner of Acme", "Admin of Acme"; null for a role that approves nothing. */
function roleOf(role: string | undefined, name: string): string | null {
	if (role === 'owner') return t('who_role_owner', { name });
	if (role === 'admin') return t('who_role_admin', { name });
	return null;
}

/** A request about the person's own account names it in the same words as every decision (api-v1 v1.131), not by its stored name. */
export function requestOrgName(me: Pick<Me, 'orgs'>, request: { org_id: string; org_name: string }): string {
	const org = me.orgs.find((item) => item.id === request.org_id);
	return org?.personal ? orgInWords(org) : request.org_name;
}

function orgRole(me: Me, orgId: string | null | undefined, name?: string): string | null {
	const org = me.orgs.find((item) => item.id === orgId);
	return org ? roleOf(org.role, name ?? visibleName(orgInWords(org))) : null;
}

/**
 * The role that lets the person answer for a project: their own membership first, then the organization's. `/v1/me` gives
 * an org owner who is a viewer member of the project `role: "viewer", via: "member"`, and the API still lets them approve.
 */
export function projectRole(me: Me, project: { id: string; name: string }): string {
	const found = me.projects.find((item) => item.id === project.id);
	const own = found?.via === 'member' ? roleOf(found.role, project.name) : null;
	// The API shows the page only to an owner or admin, so the last line is true when the role is not known here.
	return own ?? orgRole(me, found?.org_id) ?? t('who_role_either', { name: project.name });
}

function forProject(me: Me, request: { project_id: string; project_name: string }, affects: string): Who {
	const project = me.projects.find((item) => item.id === request.project_id);
	const organization = project ? projectOrgName(project, me.orgs, orgInWords) : null;
	return {
		scope: 'project',
		owner: request.project_name,
		note: organization ? t('who_project_in', { organization: visibleName(organization) }) : undefined,
		affects,
		role: projectRole(me, { id: request.project_id, name: request.project_name }),
		account: accountName(me.user)
	};
}

/** `hosts`: the ones the ticked steps change, in a request for several. */
export function setupWho(me: Me, request: { org_id: string; org_name: string; projects: Array<{ name: string }>; host: { name: string } | null; hosts?: Array<{ name: string }> }): Who {
	const n = request.projects.length;
	const project = request.projects[0].name;
	const hosts = request.hosts ?? [];
	const host = request.host ?? (hosts.length === 1 ? hosts[0] : null);
	const affects =
		hosts.length > 1
			? t(n > 1 ? 'who_setup_several_hosts' : 'who_setup_hosts', { n, project, hosts: hosts.length })
			: n > 1
				? host ? t('who_setup_several_host', { n, host: host.name }) : t('who_setup_several', { n })
				: host ? t('who_setup_host', { project, host: host.name }) : t('who_setup', { project });
	return {
		scope: 'organization',
		owner: requestOrgName(me, request),
		affects,
		role: orgRole(me, request.org_id, requestOrgName(me, request)) ?? t('who_role_either', { name: request.org_name }),
		account: accountName(me.user)
	};
}

/** The hosts an agent asked to remove (api-v1 v1.101). */
export function removalWho(me: Me, request: { org_id: string; org_name: string }): Who {
	return {
		scope: 'organization',
		owner: requestOrgName(me, request),
		affects: t('who_removal'),
		role: orgRole(me, request.org_id, requestOrgName(me, request)) ?? t('who_role_either', { name: request.org_name }),
		account: accountName(me.user)
	};
}

/** The organization whose backups go to the bucket a link names (docs/spec-backup-storage-link.md). */
export function storageWho(me: Me, org: { id: string; name: string }): Who {
	const owner = visibleName(requestOrgName(me, { org_id: org.id, org_name: org.name }));
	return {
		scope: 'organization',
		owner,
		affects: t('who_storage'),
		role: orgRole(me, org.id, owner) ?? t('who_role_either', { name: owner }),
		account: accountName(me.user)
	};
}

/** The projects whose logs a link gives a limit (docs/spec-save-pages.md). */
export function logLimitWho(me: Me, projects: ReadonlyArray<{ id: string; name: string }>): Who {
	const names = projects.map(({ name }) => visibleName(name));
	if (projects.length === 1) return forProject(me, { project_id: projects[0].id, project_name: names[0] }, t('who_log', { project: names[0] }));
	return { scope: 'project', owner: names.join(t('common_list_separator')), note: '', affects: t('who_log_many'), role: t('who_log_role'), account: accountName(me.user) };
}

/** The host whose alerts a link changes (docs/spec-save-pages.md). */
export function alertsWho(me: Me, org: { id: string; name: string }, host: string): Who {
	const owner = visibleName(requestOrgName(me, { org_id: org.id, org_name: org.name }));
	return {
		scope: 'organization',
		owner,
		affects: t('who_alerts', { organization: owner, host: visibleName(host) }),
		role: orgRole(me, org.id, owner) ?? t('who_role_either', { name: owner }),
		account: accountName(me.user)
	};
}

/** The machines an agent asked to add (api-v1 v1.104); `projects` are the ones picked on the page. */
export function hostApprovalWho(me: Me, request: { org_id: string; org_name: string }, projects: string[]): Who {
	return {
		scope: 'organization',
		owner: requestOrgName(me, request),
		affects: projects.length > 0 ? t('who_hosts_projects', { projects: quotedNames(projects) }) : t('who_no_project'),
		role: orgRole(me, request.org_id, requestOrgName(me, request)) ?? t('who_role_either', { name: request.org_name }),
		account: accountName(me.user)
	};
}

export function valueWho(me: Me, request: { project_id: string; project_name: string; set: string; entry: string | null }): Who {
	const project = request.project_name;
	return forProject(me, request, request.entry ? t('who_value_entry', { entry: request.entry, project }) : t('who_value_set', { project, set: request.set }));
}

/** The project that receives the values (api-v1 v1.90): its owners and admins can use and show them from then on. */
export function copyWho(me: Me, request: { to: { project_id: string; project_name: string; set: string } }): Who {
	return forProject(me, request.to, t('who_copy', { project: request.to.project_name, set: request.to.set }));
}

/** The database an agent proposed backups for (api-v1 v1.91): which host reads it and where the copies go. */
export function databaseWho(me: Me, request: { project_id: string; project_name: string; org_name: string; host_name: string; name: string }): Who {
	const project = me.projects.find((item) => item.id === request.project_id);
	// The request carries the stored name, which for the person's own account is never shown.
	const organization = (project && projectOrgName(project, me.orgs, orgInWords)) ?? request.org_name;
	const values = { name: request.name, project: request.project_name, host: request.host_name, organization };
	return forProject(me, request, t(request.host_name ? 'who_database' : 'who_database_nohost', values));
}

/** The database a restore replaces (api-v1 v1.92). */
export function restoreWho(me: Me, request: { project_id: string; project_name: string; name: string }): Who {
	return forProject(me, request, t('who_restore', { name: request.name, project: request.project_name }));
}

/** The two databases of a move (api-v1 v1.93); the project is the new one's. */
export function moveWho(me: Me, request: { project_id: string; project_name: string; name: string; from: string; mode: string }): Who {
	const values = { from: request.from || t('move_old_database'), name: request.name, project: request.project_name };
	return forProject(me, request, t(request.mode === 'final' ? 'who_move_final' : 'who_move_rehearsal', values));
}

/** The app whose files a copy brings to another host (api-v1 v1.141). */
export function volumeCopyWho(me: Me, request: { project_id: string; project_name: string; entry: string; mode: string; from: { name: string }; to: { name: string } }): Who {
	const values = { entry: request.entry, project: request.project_name, from: request.from.name || t('net_the_host'), to: request.to.name || t('net_the_host') };
	return forProject(me, request, t(request.mode === 'final' ? 'who_vcopy_final' : 'who_vcopy_rehearsal', values));
}

export function fileWho(me: Me, request: { project_id: string; project_name: string }): Who {
	return forProject(me, request, t('who_file', { project: request.project_name }));
}

export function githubWho(me: Me, request: { project_id: string; project_name: string }): Who {
	return forProject(me, request, t('who_github', { project: request.project_name }));
}

/** The protected project an AI agent asks to change for a while (api-v1 v1.103). */
export function unlockWho(me: Me, request: { project_id: string; project_name: string }): Who {
	return forProject(me, request, t('who_unlock', { project: request.project_name }));
}

/** The database an AI agent asks to read (api-v1 v1.129). */
export function sqlWho(me: Me, request: { kind: 'access' | 'change'; project_id: string; project_name: string; database: string }): Who {
	return forProject(me, request, t(request.kind === 'change' ? 'who_sqlchg' : 'who_sql', { database: request.database, project: request.project_name }));
}

/** The host an AI agent asks to run commands on (api-v1 v1.135), with the projects that live there. */
export function sshWho(me: Me, session: { org_id: string; org_name: string; host_name: string; projects: Array<{ name: string; protected: boolean }> }): Who {
	const names = session.projects.map(({ name, protected: guarded }) => t(guarded ? 'who_ssh_protected' : 'who_ssh_project', { project: name }));
	return {
		scope: 'organization',
		owner: requestOrgName(me, session),
		affects: names.length > 0 ? t('who_ssh_projects', { host: session.host_name, projects: names.join(t('who_ssh_comma')) }) : t('who_ssh', { host: session.host_name }),
		role: orgRole(me, session.org_id, requestOrgName(me, session)) ?? t('who_role_either', { name: session.org_name }),
		account: accountName(me.user)
	};
}

/** An app or device that will act as the person: `/device` and `/oauth/consent`. */
export function appWho(me: Me, app: string): Who {
	return { scope: 'account', owner: t('who_account'), affects: t('who_app', { app: visibleName(app) }), role: t('who_yourself'), account: accountName(me.user) };
}

/** The host's organization is the one picked in the form; `projects` are the ones picked with it. */
export function enrollWho(me: Me, orgId: string, projects: string[]): Who {
	const account = accountName(me.user);
	const org = me.orgs.find((item) => item.id === orgId);
	if (!org) return { scope: 'organization', owner: t('who_no_org'), note: '', affects: t('who_pick_org'), role: t('who_role_picked'), account };
	const name = visibleName(orgInWords(org));
	return {
		scope: 'organization',
		owner: name,
		affects: projects.length > 0 ? t('who_host_projects', { organization: name, projects: quotedNames(projects) }) : t('who_host', { organization: name }),
		role: orgRole(me, org.id) ?? t('who_role_either', { name }),
		account
	};
}
