import { apiCall, failureStatus } from '../api';
import { apiFailure, failure, redirectTo, type ClientAction } from '../action-result';
import type { Org } from '../api-types';
import { formText } from '../form';
import { t } from '../i18n';
import { byOrg } from '../org-name';
import { handleRefusal } from '../org-handle';
import { isOrgAdmin } from '../roles';
import { parseOrg, parseProject } from '../shape';
import { cleanName } from '../validate';

const UNEXPECTED = 'The API returned an unexpected response.';

/** Where the caller may create a project (their account, an org as owner or admin), for the New project dialog. The page names them. */
export function creatableOrgs(orgs: readonly Org[]): Array<{ id: string; name: string; personal?: boolean; account?: Org['account'] }> {
	return orgs.filter((org) => isOrgAdmin(orgs, org.id)).sort(byOrg).map((org) => ({ id: org.id, name: org.name, personal: org.personal === true, ...(org.account ? { account: org.account } : {}) }));
}

function layoutOrgs(data: Record<string, unknown>): Org[] {
	return Array.isArray(data.orgs) ? (data.orgs as Org[]) : [];
}

/** The `/projects` actions (was routes/projects/+page.server.ts). */
export const projectsActions: Record<string, ClientAction> = {
	async create({ formData, url, data, signal }) {
		const name = cleanName(formText(formData, 'name'));
		const orgId = formText(formData, 'org_id');
		if (!name) return failure(400, { message: t('shell_enter_project_name') });
		const creatable = creatableOrgs(layoutOrgs(data));
		if (orgId !== '' && !creatable.some((org) => org.id === orgId)) return failure(400, { message: t('shell_choose_org_error') });
		if (orgId === '' && creatable.length > 1) return failure(400, { message: t('shell_choose_org_error') });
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
	// spec-new-org: any signed-in user may create an org (POST /v1/orgs) and becomes its owner. The unique name is
	// required here, though not by the API (docs/spec-org-names.md D5).
	async createOrg({ formData, url, signal }) {
		const name = cleanName(formText(formData, 'name'));
		if (!name) return failure(400, { message: t('shell_enter_org_name') });
		const handle = formText(formData, 'handle').trim();
		if (!handle) return failure(400, { handleError: { code: 'invalid_input', payload: null } });
		try {
			const org = parseOrg(await apiCall(fetch, '/v1/orgs', { method: 'POST', body: { name, handle }, signal }));
			if (!org) return failure(502, { message: UNEXPECTED });
			return redirectTo(`/orgs/${encodeURIComponent(org.id)}?tab=projects`);
		} catch (err) {
			const refusal = handleRefusal(err);
			if (refusal) return failure(failureStatus(err), { handleError: refusal });
			return apiFailure(err, url);
		}
	}
};
