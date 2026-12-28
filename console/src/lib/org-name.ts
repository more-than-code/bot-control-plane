import { t } from './i18n';

/**
 * What a page calls an organization (api-v1 v1.126): its name, or "Your account" for the one that is the person's own.
 * The stored name of an account ("Ada's org") is the API's word for it and is never shown to its owner. Called where the
 * name is shown, so it follows the page's language.
 */
export function orgName(org: { name: string; personal?: boolean }): string {
	return org.personal ? t('shell_your_account') : org.name;
}

/** The same for a project's row, which carries only its organization's id and name. */
export function projectOrgName(project: { org_id: string | null; org_name?: string | null }, orgs: readonly { id: string; name: string; personal?: boolean }[]): string | null {
	const org = orgs.find((item) => item.id === project.org_id);
	return org ? orgName(org) : (project.org_name ?? null);
}

/** "Your account" first, then the organizations by name. */
export function byOrg(a: { name: string; personal?: boolean }, b: { name: string; personal?: boolean }): number {
	return Number(b.personal === true) - Number(a.personal === true) || a.name.localeCompare(b.name);
}
