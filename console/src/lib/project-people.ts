/**
 * The people of a project as the kit's panel takes them (api-v1 v1.126, docs/spec-personal-spaces.md), and the calls
 * the Members tab makes. A refusal is thrown: the kit words it in its dialog.
 */
import { projectErrorText, type Person, type ProjectPerson } from '@more-than-code/product-kit-web/project-people';
import { ApiError, apiCall, failureMessage, isSignedOut, type CallInit } from './api';
import type { Member, OrgMember, Visibility } from './api-types';
import { t } from './i18n';
import { displayText, isRecord, text } from './shape';
import { signinLocation } from './safe-next';
import { isUuid } from './validate';

/** Someone in the organization without a role on the project: `GET /v1/projects/{id}/member-candidates`, never an email. */
export type Candidate = { user_id: string; name: string; avatar_url: string | null };

export function parseCandidate(value: unknown): Candidate | null {
	if (!isRecord(value)) return null;
	const user_id = text(value.user_id, 36);
	if (!user_id || !isUuid(user_id)) return null;
	return { user_id, name: typeof value.name === 'string' ? displayText(value.name, 200) : '', avatar_url: text(value.avatar_url, 2000) || null };
}

const person = (row: { user_id: string; name: string; avatar_url?: string | null; email?: string | null }, me: string | null): Person => ({
	id: row.user_id,
	name: row.name || null,
	email: row.email ?? null,
	avatarUrl: row.avatar_url ?? null,
	you: row.user_id === me
});

export function candidatePeople(candidates: readonly Candidate[]): Person[] {
	return candidates.map((row) => person(row, null));
}

/**
 * Everyone with a role on the project, then the organization's owners and admins who have none. `ownerText` is the word
 * for the project's owner, a role the kit's panel does not know: it changes only by handing the project over.
 */
export function projectPeople(members: readonly Member[], orgMembers: readonly OrgMember[], me: string | null, ownerText: string): ProjectPerson[] {
	const runs = new Set(orgMembers.filter((row) => row.role !== 'member').map((row) => row.user_id));
	const own = members.map((row): ProjectPerson => {
		const base = person(row, me);
		if (row.outside) return { ...base, role: row.role === 'viewer' ? 'viewer' : 'admin', source: 'outside', own: row.role === 'viewer' ? 'viewer' : 'admin' };
		if (row.role === 'owner') return { ...base, role: 'admin', source: 'project', own: 'admin', fixedRole: ownerText };
		// An owner or admin of the organization acts as admin here, whatever role they were given.
		if (runs.has(row.user_id)) return { ...base, role: 'admin', source: 'org', own: row.role };
		return { ...base, role: row.role, source: 'project', own: row.role };
	});
	const listed = new Set(members.map((row) => row.user_id));
	const above = orgMembers.filter((row) => runs.has(row.user_id) && !listed.has(row.user_id));
	return [...own, ...above.map((row): ProjectPerson => ({ ...person(row, me), role: 'admin', source: 'org', own: null }))];
}

/** One change. A session that ended goes to sign-in and back; the caller reads the page again. */
async function change(path: string, init: CallInit): Promise<unknown> {
	try {
		return await apiCall(fetch, path, init);
	} catch (err) {
		if (isSignedOut(err)) location.assign(signinLocation(new URL(location.href)));
		throw err;
	}
}

const members = (projectId: string) => `/v1/projects/${encodeURIComponent(projectId)}/members`;

export const setVisibility = (projectId: string, visibility: Visibility) => change(`/v1/projects/${encodeURIComponent(projectId)}/visibility`, { method: 'PUT', body: { visibility } });
export const addMember = (projectId: string, userId: string, role: string) => change(members(projectId), { method: 'POST', body: { user_id: userId, role } });
/**
 * What to show on the page for a refusal the kit's dialog has no sentence for ("Something went wrong"), or null when it
 * has one. An address without an account answers `not_found`, which the kit would word as a project that is gone.
 */
export function refusalText(err: unknown, invited = false): string | null {
	if (invited && err instanceof ApiError && err.code === 'not_found') return t('people_no_account');
	if (invited && err instanceof ApiError && err.code === 'bad_request') return t('member_bad_email');
	return projectErrorText(err) === projectErrorText({}) ? failureMessage(err) : null;
}

/** Organization owners and admins only: someone who is not in the organization joins it too. */
export const inviteMember = (projectId: string, email: string, role: string) => change(members(projectId), { method: 'POST', body: { email, role } });
export const setMemberRole = (projectId: string, userId: string, role: string) => change(`${members(projectId)}/${encodeURIComponent(userId)}`, { method: 'PATCH', body: { role } });
export const removeMember = (projectId: string, userId: string) => change(`${members(projectId)}/${encodeURIComponent(userId)}`, { method: 'DELETE' });
/** Makes the person's account an organization with this unique name; they get a new, empty account. */
export const convertAccount = (orgId: string, handle: string) => change(`/v1/orgs/${encodeURIComponent(orgId)}/convert`, { method: 'POST', body: { handle } });

/** What the dialog that does it says: who can see its servers, and where a username goes (api-v1 v1.131). */
export function convertNote(username: string | null | undefined): string {
	const server = t('people_server_note');
	return username ? `${t('account_username_goes', { name: username })} ${server}` : server;
}
