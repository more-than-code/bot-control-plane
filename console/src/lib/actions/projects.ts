import { apiCall } from '../api';
import { apiFailure, failure, redirectTo, type ClientAction } from '../action-result';
import type { Org } from '../api-types';
import { formText } from '../form';
import { isOrgAdmin } from '../roles';
import { parseOrg, parseProject } from '../shape';
import { cleanName } from '../validate';

const UNEXPECTED = 'The API returned an unexpected response.';

/** Orgs where the caller may create a project (owner or admin), for the New project dialog. */
export function creatableOrgs(orgs: readonly Org[]): Array<{ id: string; name: string }> {
	return orgs.filter((org) => isOrgAdmin(orgs, org.id)).map((org) => ({ id: org.id, name: org.name }));
}

function layoutOrgs(data: Record<string, unknown>): Org[] {
	return Array.isArray(data.orgs) ? (data.orgs as Org[]) : [];
}

/** The `/projects` actions (was routes/projects/+page.server.ts). */
export const projectsActions: Record<string, ClientAction> = {
	async create({ formData, url, data, signal }) {
		const name = cleanName(formText(formData, 'name'));
		const orgId = formText(formData, 'org_id');
		if (!name) return failure(400, { message: 'Enter a project name (1–80 characters).' });
		const creatable = creatableOrgs(layoutOrgs(data));
		if (orgId !== '' && !creatable.some((org) => org.id === orgId)) return failure(400, { message: 'Choose an organization.' });
		if (orgId === '' && creatable.length > 1) return failure(400, { message: 'Choose an organization.' });
		// api-v1 v1.24: a project is created in an org. Without one, POST /v1/projects uses the caller's only org.
		const path = orgId ? `/v1/orgs/${encodeURIComponent(orgId)}/projects` : '/v1/projects';
		try {
			const project = parseProject(await apiCall(fetch, path, { method: 'POST', body: { name }, signal }));
			if (!project) return failure(502, { message: UNEXPECTED });
			return redirectTo(`/projects/${encodeURIComponent(project.id)}`);
		} catch (err) {
			return apiFailure(err, url);
		}
	},
	// spec-new-org: any signed-in user may create an org (POST /v1/orgs) and becomes its owner.
	async createOrg({ formData, url, signal }) {
		const name = cleanName(formText(formData, 'name'));
		if (!name) return failure(400, { message: 'Enter an organization name (1–80 characters).' });
		try {
			const org = parseOrg(await apiCall(fetch, '/v1/orgs', { method: 'POST', body: { name }, signal }));
			if (!org) return failure(502, { message: UNEXPECTED });
			return redirectTo(`/orgs/${encodeURIComponent(org.id)}?tab=projects`);
		} catch (err) {
			return apiFailure(err, url);
		}
	}
};
