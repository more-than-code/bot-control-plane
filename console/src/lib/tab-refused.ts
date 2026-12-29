import { t, type TextKey } from './i18n';

/**
 * A link (often from an agent) that asks for a tab the person's role cannot use falls back to another tab. Without
 * a word the person would not know the link was meant for someone else, so the page says whose tab it is.
 */

/** The restricted tabs a link can name, per page, with the note that names the tab and who may use it. */
const REFUSED: Record<'host' | 'project' | 'org', Record<string, TextKey>> = {
	host: { policy: 'refused_host_policy', services: 'refused_host_services', check: 'refused_host_check', ssh: 'refused_host_ssh' },
	project: { settings: 'refused_project_settings' },
	org: { hosts: 'refused_org_hosts', tokens: 'refused_org_hosts', settings: 'refused_org_settings' }
};

/**
 * The note when `requested` (the URL's `tab`) is a restricted tab of this page and the page shows `shown` instead,
 * or null. `name` is the host, project or organization the tab belongs to.
 */
export function refusedTabNote(page: 'host' | 'project' | 'org', requested: string | null, shown: string, name: string): string | null {
	if (requested == null) return null;
	const refused = REFUSED[page][requested];
	if (!refused || shown === requested || (requested === 'tokens' && shown === 'hosts')) return null;
	return t(refused, { name });
}
