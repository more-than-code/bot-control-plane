import type en from './en.ts';

export default {
	title: '詢問 Deploybot',
	intro: '你可以問 Deploybot 能做什麼，或者它是否適合你的服務。',
	placeholder: '輸入你的問題',
	notice: '這是 AI 助理，回答可能有誤。你的訊息會傳送給 Anthropic 以產生回答。',
	notice_not_kept: '我們不會保留你的訊息。',
	keep_late: '如需刪除，請寫信到 support@deploybot.dev，並註明日期和對話中的幾個詞。',
	privacy: '隱私權政策',
	starter_what: 'Deploybot 能做什麼？',
	starter_safe: '讓 AI agent 來部署安全嗎？',
	starter_start: '開始使用需要準備什麼？',
	off: '助理目前已關閉。你可以寫信給我們：',
	offline: '助理沒有回應。請檢查網路連線，然後再試一次。',
	problem_check_failed: '真人驗證未通過，請再試一次。',
	problem_check_missing: '真人驗證未能載入。你可以寫信到 support@deploybot.dev。',
	problem_unavailable: '暫時無法進行真人驗證，請過一分鐘再試。',
	problem_chat_limit: '你的網路今天的提問次數已用完。請明天再來，或寫信到 support@deploybot.dev。',
	problem_rate_limited: '你的網路今天的提問次數已用完。請明天再來，或寫信到 support@deploybot.dev。',
	problem_chat_resting: '助理今天的額度已用完。你可以寫信到 support@deploybot.dev。',
	problem_chat_full: '現在提問的人很多，請稍後再試。',
	problem_chat_off: '助理目前已關閉。你可以寫信到 support@deploybot.dev。',
	problem_no_session: '此對話因長時間沒有訊息而結束。請再次傳送你的問題，開始新的對話。'
} satisfies Record<keyof typeof en, string>;
