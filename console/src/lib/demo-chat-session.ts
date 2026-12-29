import { csrfFetch } from '@more-than-code/product-kit-web';
import { ChatSession, type ChatProblem } from '@more-than-code/product-kit-web/chat';
import { DEMO_CSRF_HEADER } from './demo.ts';
import type { TextKey } from './i18n';

/** The server's own limit for one message (demo/chat.go). */
export const DEMO_CHAT_MAX_LENGTH = 500;

/** The kit's chat on the demo page's own routes. The server keeps the conversation, so a turn carries only the new message. */
export function startDemoChat(onend: () => void): ChatSession {
	return new ChatSession({
		url: '/demo/chat',
		stopUrl: (turn) => `/demo/chat/${turn}/stop`,
		fetch: csrfFetch(DEMO_CSRF_HEADER),
		onend
	});
}

export const DEMO_STARTERS = ['demo_chat_start_steps', 'demo_chat_start_wrong', 'demo_chat_start_own'] as const satisfies TextKey[];

const TOOLS = ['deploy', 'restart', 'rollback', 'stop', 'remove', 'status', 'logs'] as const;
/** What the assistant is doing; undefined for a tool the demo does not have. */
export function demoToolKey(name: string): TextKey | undefined {
	const tool = TOOLS.find((known) => known === name);
	return tool && `demo_chat_tool_${tool}`;
}

const PROBLEMS: Record<string, TextKey> = {
	chat_limit: 'demo_chat_problem_limit',
	chat_resting: 'demo_chat_problem_resting',
	chat_full: 'demo_chat_problem_full',
	rate_limited: 'demo_chat_problem_rate_limited',
	no_session: 'demo_chat_problem_no_session'
};
/** The demo's own sentence for a refusal; undefined leaves the kit's. */
export function demoProblemKey({ code = '' }: ChatProblem): TextKey | undefined {
	return Object.hasOwn(PROBLEMS, code) ? PROBLEMS[code] : undefined;
}
