import type en from '../en/auth';

export default {
	auth_sign_in: '登录',
	auth_sign_up: '创建账户',
	auth_reset_password: '重置密码',
	auth_choose_password: '设置密码',
	auth_choose_new_password: '设置新密码',
	auth_add_email: '添加第二个邮箱',
	auth_sign_in_help: '多种登录方式',
	auth_legal: '继续即表示你同意{terms}，并已知悉{privacy}。',
	auth_terms: '服务条款',
	auth_privacy: '隐私政策',
	auth_unavailable: '登录暂时不可用。',
	auth_sign_out: '退出登录',
	auth_sign_out_help: '这会结束此浏览器上的控制台会话。'
} satisfies Partial<Record<keyof typeof en, string>>;
