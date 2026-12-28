// The words around the chat of a visit. The screen and the session are Product Kit's.
import type { ChatProblem } from '@more-than-code/product-kit-web/chat';
import { SIGNUP_URL, SITE_URL } from './site.ts';

export const CHAT_PATH = '/demo/chat';
export const stopPath = (turn: string) => `${CHAT_PATH}/${turn}/stop`;
/** The server's own limit for one message. */
export const CHAT_MAX_LENGTH = 500;
export const CHAT_NOTICE = 'An AI assistant. Your messages are sent to Anthropic to answer you. We delete the chat when your visit ends.';

/** What an answer may link to: the public site, the sign-up page and the visitor's own app. */
export const chatLinks = (address: string) => [SITE_URL, SIGNUP_URL, address];

export const STARTERS = ['Show me the demo, step by step', 'What happens when a deploy goes wrong?', 'Can I use this on my own server?'];

const TOOLS: Record<string, string> = {
	deploy: 'Deploying',
	restart: 'Restarting the app',
	rollback: 'Rolling back',
	stop: 'Stopping the app',
	remove: 'Removing the app',
	status: 'Looking at the app',
	logs: 'Reading the log'
};
export const toolText = (tool: string): string | undefined => (Object.hasOwn(TOOLS, tool) ? TOOLS[tool] : undefined);

const PROBLEMS: Record<string, string> = {
	chat_limit: 'You have used all your messages. The buttons still work.',
	chat_resting: 'The chat has done its work for today. The buttons still work.',
	chat_full: 'The chat is busy with other visitors. Try again in a moment.',
	rate_limited: 'That was too fast. Wait a minute and try again.',
	no_session: 'Your demo has ended.'
};
/** The demo's own sentence for a refusal; the kit's for everything else. */
export const problemText = (problem: ChatProblem): string | undefined =>
	problem.code && Object.hasOwn(PROBLEMS, problem.code) ? PROBLEMS[problem.code] : undefined;
