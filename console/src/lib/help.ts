import { SUPPORT_EMAIL } from './site-url';

/** What the person needs help with. The support agent starts from it (docs/spec-support-agent.md). */
export type HelpTopic = 'project' | 'host' | 'deploy';

/**
 * The one way any page opens help. Until Help and feedback is live it starts an email to support, so `about` is
 * not used yet; callers pass it so that nothing changes for them then.
 */
export function openHelp(_about: { topic: HelpTopic; projectId: string | null }): void {
	location.assign(`mailto:${SUPPORT_EMAIL}`);
}
