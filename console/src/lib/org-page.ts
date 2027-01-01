import { error, fail, redirect, type Action, type RequestEvent } from '@sveltejs/kit';
import type { Host, OrgDomain, OrgMember, Project } from '$lib/api-types';
import { validHostName } from '$lib/host-name';
import { t } from '$lib/i18n';
import { handleRefusal } from '$lib/org-handle';
import { cleanOrgMemberRole, orgTabOf, type OrgScope } from '$lib/org-view';
import { removeAccessAction, revokeCredentialAction, setAccessAction } from '$lib/actions/access-actions';
import { endHostSession } from '$lib/actions/ssh-actions';
import { addDomain, confirmDomainDelete, deleteDomain, setDomainAssignments, verifyDomain } from '$lib/actions/edge-actions';
import { parseDomainList } from '$lib/edge-shape';
import { ApiError, actionFailure, apiFetch, emptyList, loadFailure, loadList, type ListLoad } from '$lib/request-api';
import { failureStatus } from '$lib/api';
import { parseBackupStorage, record, type BackupStorage } from '$lib/database-shape';
import { formText } from '$lib/form';
import { requireUser } from '$lib/request-api';
import { present } from '$lib/redact';
import { orgRoleAtLeast, orgRoleOf, uiOrgRole } from '$lib/roles';
import { parseHost, parseOrg, parseOrgMember, parseProject } from '$lib/shape';
import { cleanEmail, cleanName, isUuid } from '$lib/validate';
import { backTo } from '$lib/url';

function orgIdOf(params: { id?: string }): string {
	if (!params.id || !isUuid(params.id)) error(404, 'Not found');
	return params.id;
}

function invalid(event: RequestEvent, scope: OrgScope, message: string, field?: 'addMember' | 'createProject') {
	return fail(400, present(event, field ? { scope, message, field } : { scope, message }));
}

const empty = {
	org: null,
	message: null as string | null,
	tab: 'projects' as OrgScope,
	canAdmin: false,
	canOwner: false,
	canSsh: false,
	userId: null as string | null,
	projects: emptyList<Project>(),
	hosts: emptyList<Host>(),
	members: emptyList<OrgMember>(),
	domains: emptyList<OrgDomain>(),
	storage: null as BackupStorage | null,
	storageMessage: null as string | null
};

/** The backup storage (api-v1 v1.91), for Settings. A failure stays in its card. */
async function loadStorage(event: RequestEvent, orgId: string): Promise<{ storage: BackupStorage | null; storageMessage: string | null }> {
	try {
		const storage = parseBackupStorage(await apiFetch(event, `/v1/orgs/${orgId}/backup-storage`));
		return storage === undefined ? { storage: null, storageMessage: 'The API returned an unexpected response.' } : { storage, storageMessage: null };
	} catch (err) {
		return { storage: null, storageMessage: loadFailure(err).message };
	}
}

/** Whether the SSH tab shows: for the organization's owner, once it has a relay or may have one (api-v1 v1.156). */
async function loadMaySsh(event: RequestEvent, orgId: string): Promise<boolean> {
	try {
		const setup = record(await apiFetch(event, `/v1/orgs/${orgId}/relay`));
		return setup?.may_set_up === true || record(setup?.relay) != null || (Array.isArray(setup?.left_hosts) && setup.left_hosts.length > 0);
	} catch {
		return false;
	}
}

/** A refused storage write: its message in its dialog, and whether the API wants the passkey check first. */
function storageRefused(event: RequestEvent, err: unknown, field: 'saveStorage' | 'removeStorage') {
	const failure = actionFailure(event, err, 'settings', field);
	return fail(failure.status, { ...failure.data, stepUp: err instanceof ApiError && err.code === 'step_up_required' });
}

/** PUT /v1/orgs/{id}/backup-storage (api-v1 v1.91): the API tries the bucket first. The secret is never sent back. Null when saved. */
export async function putBackupStorage(event: RequestEvent, form: FormData) {
	const id = orgIdOf(event.params);
	const text = (name: string) => formText(form, name).trim();
	const body: Record<string, string> = { endpoint: text('endpoint'), region: text('region'), bucket: text('bucket'), key_id: text('key_id') };
	// Left out, the API keeps what it has.
	for (const name of ['secret', 'recovery_key']) if (text(name) !== '') body[name] = text(name);
	try {
		await apiFetch(event, `/v1/orgs/${id}/backup-storage`, { method: 'PUT', body: JSON.stringify(body) });
		return null;
	} catch (err) {
		return storageRefused(event, err, 'saveStorage');
	}
}

/** The org's domains (api-v1 v1.35 item 1), for Settings. A failure stays in the Domains card. */
async function loadDomains(event: RequestEvent, orgId: string): Promise<ListLoad<OrgDomain>> {
	try {
		const list = parseDomainList(await apiFetch(event, `/v1/orgs/${orgId}/domains`));
		if (!list) return { ...emptyList<OrgDomain>(), message: 'The API returned an unexpected response.' };
		return { items: list.items, omitted: list.omitted, truncated: false, message: null };
	} catch (err) {
		return { ...emptyList<OrgDomain>(), message: loadFailure(err).message };
	}
}

/**
 * The organization page (`/orgs/[id]`), run in the browser (spec-console-embedded §12 A7):
 * `routes/orgs/[id]/+page.ts` runs this load in the browser, and `$lib/client-actions` runs these actions there.
 */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	const id = orgIdOf(event.params);
	const userId = event.locals.user?.id ?? null;
	let org;
	try {
		org = parseOrg(await apiFetch(event, `/v1/orgs/${id}`));
	} catch (err) {
		return present(event, { ...empty, userId, message: loadFailure(err).message });
	}
	if (!org) return present(event, { ...empty, userId, message: 'The API returned an unexpected response.' });
	// What the account is called comes with the session (api-v1 v1.131), not with this read.
	if (org.personal) org = { ...org, account: event.locals.orgs.find((item) => item.id === id)?.account ?? null };
	// Show a control only when the session and the org read agree on the role.
	const role = uiOrgRole(orgRoleOf(event.locals.orgs, org.id), org.role);
	const canAdmin = orgRoleAtLeast(role, 'admin');
	const canOwner = role === 'owner';
	// The account has no member list: a link to it opens its projects, whose Members tab is where sharing starts.
	const asked = orgTabOf(event.url.searchParams.get('tab'), canAdmin);
	const tab = org.personal && asked === 'members' ? 'projects' : asked;
	const [projects, hosts, members, domains, backup, canSsh] = await Promise.all([
		tab === 'projects' || tab === 'hosts' || tab === 'settings' ? loadList(event, `/v1/orgs/${id}/projects`, parseProject) : emptyList<Project>(),
		tab === 'hosts' ? loadList(event, `/v1/orgs/${id}/hosts`, parseHost) : emptyList<Host>(),
		tab === 'members' ? loadList(event, `/v1/orgs/${id}/members`, parseOrgMember) : emptyList<OrgMember>(),
		tab === 'settings' && canAdmin ? loadDomains(event, id) : emptyList<OrgDomain>(),
		tab === 'settings' && canAdmin ? loadStorage(event, id) : { storage: null, storageMessage: null },
		canOwner && !event.locals.demo ? loadMaySsh(event, id) : false
	]);
	return present(event, { org, message: null, tab, canAdmin, canOwner, canSsh, userId, projects, hosts, members, domains, ...backup });
};

export const actions: Record<string, Action> = {
	endHostSession,
	setAccess: setAccessAction('hosts'),
	removeAccess: removeAccessAction('hosts'),
	revokeCredential: revokeCredentialAction('hosts'),

	/** PATCH /v1/hosts/{id} (api-v1 v1.38). A failure, the rule's or the API's, shows in that host's dialog. */
	renameHost: async (event: RequestEvent) => {
		requireUser(event);
		orgIdOf(event.params);
		const form = await event.request.formData();
		const hostId = formText(form, 'host_id');
		const name = formText(form, 'name');
		if (!isUuid(hostId)) return invalid(event, 'hosts', t('access_bad_host'));
		if (!validHostName(name)) return fail(400, present(event, { scope: 'hosts' as const, field: 'renameHost' as const, hostId, message: t('host_name_invalid') }));
		try {
			await apiFetch(event, `/v1/hosts/${hostId}`, { method: 'PATCH', body: JSON.stringify({ name }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			const failure = actionFailure(event, err, 'hosts', 'renameHost');
			return fail(failure.status, { ...failure.data, hostId });
		}
	},
	/** POST /v1/hosts/{id}/archive (api-v1 v1.40): remove a revoked host from the lists. A failure shows as the section Notice. */
	removeHost: async (event: RequestEvent) => {
		requireUser(event);
		orgIdOf(event.params);
		const hostId = formText(await event.request.formData(), 'host_id');
		if (!isUuid(hostId)) return invalid(event, 'hosts', t('access_bad_host'));
		try {
			await apiFetch(event, `/v1/hosts/${hostId}/archive`, { method: 'POST' });
		} catch (err) {
			return actionFailure(event, err, 'hosts');
		}
		redirect(303, backTo(event.url));
	},
	addDomain,
	verifyDomain,
	setDomainAssignments,
	deleteDomain,
	confirmDomainDelete,

	saveBackupStorage: async (event: RequestEvent) => {
		requireUser(event);
		const refused = await putBackupStorage(event, await event.request.formData());
		if (refused) return refused;
		redirect(303, backTo(event.url));
	},

	removeBackupStorage: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		try {
			await apiFetch(event, `/v1/orgs/${id}/backup-storage`, { method: 'DELETE' });
		} catch (err) {
			return storageRefused(event, err, 'removeStorage');
		}
		redirect(303, backTo(event.url));
	},

	createProject: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const name = cleanName(formText(await event.request.formData(), 'name'));
		if (!name) return invalid(event, 'projects', t('shell_enter_project_name'), 'createProject');
		try {
			const project = parseProject(await apiFetch(event, `/v1/orgs/${id}/projects`, { method: 'POST', body: JSON.stringify({ name }) }));
			if (!project) return fail(502, present(event, { scope: 'projects' as const, field: 'createProject' as const, message: 'The API returned an unexpected response.' }));
			redirect(303, `/projects/${project.id}`);
		} catch (err) {
			return actionFailure(event, err, 'projects', 'createProject');
		}
	},

	addMember: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const form = await event.request.formData();
		const email = cleanEmail(formText(form, 'email'));
		const role = cleanOrgMemberRole(formText(form, 'role'));
		if (!email) return invalid(event, 'members', t('member_bad_email'), 'addMember');
		if (!role) return invalid(event, 'members', t('omember_pick_role'), 'addMember');
		try {
			await apiFetch(event, `/v1/orgs/${id}/members`, { method: 'POST', body: JSON.stringify({ email, role }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'members', 'addMember');
		}
	},

	changeRole: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const form = await event.request.formData();
		const userId = formText(form, 'user_id');
		const role = cleanOrgMemberRole(formText(form, 'role'));
		if (!isUuid(userId)) return invalid(event, 'members', t('member_invalid'));
		if (!role) return invalid(event, 'members', t('omember_pick_role'));
		try {
			await apiFetch(event, `/v1/orgs/${id}/members/${userId}`, { method: 'PATCH', body: JSON.stringify({ role }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'members');
		}
	},

	removeMember: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const userId = formText(await event.request.formData(), 'user_id');
		if (!isUuid(userId)) return invalid(event, 'members', t('member_invalid'));
		try {
			await apiFetch(event, `/v1/orgs/${id}/members/${userId}`, { method: 'DELETE' });
			// Leaving the org yourself ends access to its page.
			if (userId === event.locals.user?.id) redirect(303, '/projects');
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'members');
		}
	},

	transfer: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const userId = formText(await event.request.formData(), 'user_id');
		if (!isUuid(userId)) return invalid(event, 'members', t('member_pick_error'));
		try {
			await apiFetch(event, `/v1/orgs/${id}/transfer-ownership`, { method: 'POST', body: JSON.stringify({ user_id: userId }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'members');
		}
	},

	rename: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const name = cleanName(formText(await event.request.formData(), 'name'));
		if (!name) return invalid(event, 'settings', t('shell_enter_org_name'));
		try {
			await apiFetch(event, `/v1/orgs/${id}`, { method: 'PATCH', body: JSON.stringify({ name }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			return actionFailure(event, err, 'settings');
		}
	},

	/** PUT /v1/orgs/{id}/handle (api-v1 v1.85): the unique name, owner only. A refusal of the name shows under its field. */
	setHandle: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const handle = formText(await event.request.formData(), 'handle').trim();
		try {
			await apiFetch(event, `/v1/orgs/${id}/handle`, { method: 'PUT', body: JSON.stringify({ handle }) });
			redirect(303, backTo(event.url));
		} catch (err) {
			const refusal = handleRefusal(err);
			if (!refusal) return actionFailure(event, err, 'settings');
			return fail(failureStatus(err), present(event, { scope: 'settings' as const, field: 'handle' as const, handleError: refusal }));
		}
	},

	deleteOrg: async (event: RequestEvent) => {
		requireUser(event);
		const id = orgIdOf(event.params);
		const typed = formText(await event.request.formData(), 'confirm');
		try {
			// The server check is the authority: the typed name must match the org's current name.
			const current = parseOrg(await apiFetch(event, `/v1/orgs/${id}`));
			if (!current || typed !== current.name) return invalid(event, 'settings', t('oset_type_exactly'));
			await apiFetch(event, `/v1/orgs/${id}`, { method: 'DELETE' });
			redirect(303, '/projects');
		} catch (err) {
			return actionFailure(event, err, 'settings');
		}
	}
};
