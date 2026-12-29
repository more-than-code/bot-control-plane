import type en from './en.ts';

export default {
	title: '咨询 Deploybot',
	intro: '你可以问 Deploybot 能做什么，或者它是否适合你的服务。',
	placeholder: '输入你的问题',
	notice: '这是 AI 助手，回答可能有误。你的消息会发送给 Anthropic 以生成回答。',
	notice_not_kept: '我们不会保留你的消息。',
	keep_late: '如需删除，请写信到 support@deploybot.dev，并注明日期和对话中的几个词。',
	privacy: '隐私政策',
	starter_what: 'Deploybot 能做什么？',
	starter_safe: '让 AI agent 来部署安全吗？',
	starter_start: '开始使用需要准备什么？',
	off: '助手目前已关闭。你可以写邮件给我们：',
	offline: '助手没有响应。请检查网络连接，然后重试。',
	problem_check_failed: '真人验证未通过，请重试。',
	problem_check_missing: '真人验证未能加载。你可以写邮件到 support@deploybot.dev。',
	problem_unavailable: '暂时无法进行真人验证，请过一分钟再试。',
	problem_chat_limit: '你的网络今天的提问次数已用完。请明天再来，或写邮件到 support@deploybot.dev。',
	problem_rate_limited: '你的网络今天的提问次数已用完。请明天再来，或写邮件到 support@deploybot.dev。',
	problem_chat_resting: '助手今天的额度已用完。你可以写邮件到 support@deploybot.dev。',
	problem_chat_full: '现在提问的人很多，请稍后再试。',
	problem_chat_off: '助手目前已关闭。你可以写邮件到 support@deploybot.dev。',
	problem_no_session: '此对话因长时间没有消息而结束。请再次发送你的问题，开始新的对话。'
} satisfies Record<keyof typeof en, string>;
