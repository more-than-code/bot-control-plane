import { goto } from '$app/navigation';
import { assistant, type HelpTopic } from './assistant.svelte';

/** Help and feedback: the form for a report about Deploybot itself. */
export const HELP_PAGE = '/account/help';
/** The reports the person sent. */
export const REPORTS_PAGE = '/account/reports';
/** The person's own chats with the assistant. */
export const CHATS_PAGE = '/account/chats';

/** What the person needs help with, and in which project. */
export type HelpAbout = { topic?: HelpTopic; projectId?: string };

/**
 * Opens help from a page where somebody can get stuck: the support agent beside the page, starting from the topic, or
 * Help and feedback where the server has no agent. The form takes no topic yet (Product Kit
 * DEF-20261227-reportcard-and-server-feedback-an-option-r6c9), and the open page goes with a message and a report anyway.
 */
export async function openHelp({ topic }: HelpAbout = {}): Promise<void> {
	if (assistant.available) {
		try {
			return await assistant.show(topic);
		} catch {
			// The panel's code did not load, for instance after a release. The page is a new load.
		}
	}
	return goto(HELP_PAGE);
}

/** The page somebody came to Help and feedback from. A page opened on its own has a `from` without an address. */
export function pageBefore(from: { url: URL | null } | null | undefined): string {
	return from?.url?.pathname ?? HELP_PAGE;
}
