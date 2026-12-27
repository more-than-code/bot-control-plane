import { goto } from '$app/navigation';

/** Help and feedback: the form for a report about Deploybot itself, and the reports the person sent. */
export const HELP_PAGE = '/account/help';

/** What the person needs help with, and in which project. */
export type HelpAbout = { topic?: 'project' | 'host' | 'deploy'; projectId?: string };

/**
 * Opens Help and feedback from a page where somebody can get stuck. Today it takes `about` along nowhere: the form
 * has no topic yet (Product Kit DEF-20261227-reportcard-and-server-feedback-an-option-r6c9), and the page they came
 * from goes with the report anyway.
 */
export function openHelp(_about: HelpAbout = {}): Promise<void> {
	return goto(HELP_PAGE);
}

/** The page somebody came to Help and feedback from. A page opened on its own has a `from` without an address. */
export function pageBefore(from: { url: URL | null } | null | undefined): string {
	return from?.url?.pathname ?? HELP_PAGE;
}
