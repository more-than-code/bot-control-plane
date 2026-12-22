/**
 * A link (often from an agent) that asks for a tab the person's role cannot use falls back to another tab. Without
 * a word the person would not know the link was meant for someone else, so the page says whose tab it is.
 */

/** The restricted tabs a link can name, per page, with the words for who may use them. */
const REFUSED: Record<'host' | 'project' | 'org', Record<string, { tab: string; who: string }>> = {
	host: {
		policy: { tab: 'Policy', who: 'owners and admins of the organization' },
		services: { tab: 'Services', who: 'owners and admins of the organization and members of a project with deploy access to it' }
	},
	project: { settings: { tab: 'Settings', who: 'admins of the project and owners and admins of its organization' } },
	org: {
		hosts: { tab: 'Hosts', who: 'its owners and admins' },
		tokens: { tab: 'Hosts', who: 'its owners and admins' },
		settings: { tab: 'Settings', who: 'its owners and admins' }
	}
};

/**
 * The note when `requested` (the URL's `tab`) is a restricted tab of this page and the page shows `shown` instead,
 * or null. `name` is the host, project or organization the tab belongs to.
 */
export function refusedTabNote(page: 'host' | 'project' | 'org', requested: string | null, shown: string, name: string): string | null {
	if (requested == null) return null;
	const refused = REFUSED[page][requested];
	if (!refused || shown === requested || (requested === 'tokens' && shown === 'hosts')) return null;
	return `This link opens the ${refused.tab} tab of ${name}, which only ${refused.who} can use. Send them the link.`;
}
