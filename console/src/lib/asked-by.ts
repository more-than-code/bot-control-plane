import { t, type TextKey } from './i18n';
import { WITHDRAWN_MESSAGE } from './request-shape';

/** Who asked, on the page that approves a request (api-v1 v1.157): the console's assistant has its own words where the page would speak of an AI agent. */
export type Asked = { assistant: boolean };

/** `via` in a page's answer. An older API does not send it. */
export function byAssistant(record: Record<string, unknown>): boolean {
	return record.via === 'assistant';
}

const ASSISTANT: Partial<Record<TextKey, TextKey>> = {
	setup_about: 'asked_about',
	dbreq_about: 'asked_about',
	remove_about: 'asked_about',
	restore_about: 'asked_restore_about',
	move_about: 'asked_move_about',
	vcopy_about: 'asked_copy_about',
	setup_expired: 'asked_expired',
	req_withdrawn: 'asked_withdrawn',
	setup_withdrawn_partly: 'asked_withdrawn_partly',
	appr_story_asked: 'asked_story',
	appr_story_asked_ever: 'asked_story_ever',
	enrolls_proposed: 'asked_proposed',
	restore_expired: 'asked_expired',
	move_expired: 'asked_expired',
	setup_declined_now: 'asked_declined_now',
	dbreq_declined_now: 'asked_declined_now',
	enrolls_declined_now: 'asked_declined_now',
	remove_declined_now: 'asked_declined_now',
	dbreq_was_declined: 'asked_was_declined',
	remove_was_declined: 'asked_was_declined',
	dbreq_used: 'asked_used',
	dbreq_safety: 'asked_database_safety'
};

/** The page's text `key`, or the assistant's in its place. */
export function askedText(request: Asked | null | undefined, key: TextKey, values: Record<string, string> = {}): string {
	return t((request?.assistant && ASSISTANT[key]) || key, values);
}

/** Who gave the reason, for the kit's "What … says it is for"; the kit's own word is the agent. */
export function claimBy(request: Asked | null | undefined): string | undefined {
	return request?.assistant ? t('asked_by') : undefined;
}

/** A failure's message. The API's refusal of an answer to a request that was taken back speaks of an agent. */
export function askedMessage(request: Asked | null | undefined, message: string | null): string | null {
	return request?.assistant && message === WITHDRAWN_MESSAGE ? t('asked_withdrawn_open') : message;
}
