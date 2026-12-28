import { csrfFetch } from '@more-than-code/product-kit-web';
import { ChatSession, type ChatMessage } from '@more-than-code/product-kit-web/chat';
import { CSRF_HEADER } from './api';
import { CHATS_PATH } from './assistant-chats';

/** The kit's chat on the API's routes. The API keeps the chat, so a turn carries only the new message and the open page. */
export function startSession(id: string, messages: ChatMessage[], onend: () => void): ChatSession {
	return new ChatSession({
		url: `${CHATS_PATH}/${id}/turns`,
		stopUrl: (turn) => `/v1/assistant/turns/${turn}/stop`,
		fetch: csrfFetch(CSRF_HEADER),
		body: ({ turnId, text, followUp, retry }) => ({
			turn_id: turnId,
			...(followUp ? { action_id: followUp } : { text }),
			...(retry ? { retry } : {}),
			page: (location.pathname + location.search).slice(0, 500)
		}),
		messages,
		onend
	});
}
