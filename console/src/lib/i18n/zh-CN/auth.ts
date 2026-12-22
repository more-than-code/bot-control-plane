import type en from '../en/auth';

export default {
	auth_sign_in: '登录',
	auth_sign_in_google: '使用 Google 登录',
	auth_legal: '继续即表示你同意{terms}，并已知悉{privacy}。',
	auth_terms: '服务条款',
	auth_privacy: '隐私政策',
	auth_not_started: '无法开始登录。',
	auth_unavailable: '登录暂时不可用。',
	auth_sign_out: '退出登录',
	auth_sign_out_help: '这会结束此浏览器上的控制台会话。'
} satisfies Partial<Record<keyof typeof en, string>>;
