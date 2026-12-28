import type { KitMessages } from '@more-than-code/product-kit-web/i18n';

/** What the page /ask shows of the kit's own text, in the console's words (console/src/lib/i18n/zh-TW/kit.ts). */
export default {
	chat_answer_ready: '回答已完成。',
	chat_back: '{time} 恢復',
	chat_busy: '助理仍在此對話中回答。你的訊息未傳送。',
	chat_characters: '{count}/{max} 個字元',
	chat_empty: '沒有收到回答。請再問一次，或換一種問法。',
	chat_failed: '回答失敗。',
	chat_length: '這則回覆已達到長度上限，在此停止。再問一次即可繼續。',
	chat_limit: '助理正在休息。你的訊息未傳送。',
	chat_message: '訊息',
	chat_messages: '訊息清單',
	chat_responding: '正在回答',
	chat_rested: '助理已恢復。你的訊息未傳送。',
	chat_send: '傳送',
	chat_stop: '停止',
	chat_stopped: '你停止了這則回覆。',
	chat_timeout: '這則回覆逾時，在此停止。再問一次即可繼續。',
	chat_too_long: '你的訊息太長，未傳送。',
	chat_unsent: '未傳送',
	human_check: '請確認你是真人',
	try_again: '再試一次'
} satisfies KitMessages;
