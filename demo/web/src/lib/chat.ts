// The words around the chat of a visit. The screen and the session are Product Kit's.
import type { ChatProblem } from '@more-than-code/product-kit-web/chat';
import type { TextKey } from './i18n.ts';
import { SIGNUP_URL, SITE_URL } from './site.ts';

export const CHAT_PATH = '/demo/chat';
export const stopPath = (turn: string) => `${CHAT_PATH}/${turn}/stop`;
/** The server's own limit for one message. */
export const CHAT_MAX_LENGTH = 500;

/** What an answer may link to: the public site, the sign-up page and the visitor's own app. */
export const chatLinks = (address: string) => [SITE_URL, SIGNUP_URL, address];

export const STARTERS = ['chat_start_steps', 'chat_start_wrong', 'chat_start_own'] as const satisfies TextKey[];

const TOOLS = ['deploy', 'restart', 'rollback', 'stop', 'remove', 'status', 'logs'] as const;
/** The key of what the assistant is doing; undefined for a tool the demo does not have. */
export function toolKey(name: string): TextKey | undefined {
	const tool = TOOLS.find((known) => known === name);
	return tool && `chat_tool_${tool}`;
}

const PROBLEMS = ['chat_limit', 'chat_resting', 'chat_full', 'rate_limited', 'no_session'] as const;
/** The key of the demo's own sentence for a refusal; undefined leaves the kit's. */
export function problemKey(problem: ChatProblem): TextKey | undefined {
	const code = PROBLEMS.find((known) => known === problem.code);
	return code && `chat_problem_${code}`;
}
