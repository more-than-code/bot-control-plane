import { t } from './i18n';

type Named = { name: string; personal?: boolean; account?: { name: string } | null };

/**
 * What a page calls an organization: its name, or for the person's own account what they first signed up with, their
 * email address or username (api-v1 v1.131, docs/spec-account-name.md). "Your account" when the API doesn't say. The
 * stored name of an account ("Ada's org") is the API's word for it and is never shown to its owner. Called where the
 * name is shown, so it follows the page's language.
 */
export function orgName(org: Named): string {
	return org.personal ? org.account?.name || t('shell_your_account') : org.name;
}

/** The same in a sentence, a choice or a decision: "Your account (ann@example.com)", so nobody takes it for somebody else's. */
export function orgInWords(org: Named): string {
	return org.personal && org.account?.name ? t('shell_your_account_named', { name: org.account.name }) : orgName(org);
}

/** The same for a project's row, which carries only its organization's id and name. */
export function projectOrgName(project: { org_id: string | null; org_name?: string | null }, orgs: readonly (Named & { id: string })[], say: (org: Named) => string = orgName): string | null {
	const org = orgs.find((item) => item.id === project.org_id);
	return org ? say(org) : (project.org_name ?? null);
}

/** The person's account first, then the organizations by name. */
export function byOrg(a: Named, b: Named): number {
	return Number(b.personal === true) - Number(a.personal === true) || a.name.localeCompare(b.name);
}
