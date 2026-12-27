import type en from '../en/auth';

export default {
	auth_sign_in: '登入',
	auth_sign_up: '建立帳號',
	auth_reset_password: '重設密碼',
	auth_choose_password: '設定密碼',
	auth_choose_new_password: '設定新密碼',
	auth_add_email: '新增第二個電子郵件',
	auth_sign_in_help: '多種登入方式',
	auth_legal: '繼續即表示你同意{terms}，並已知悉{privacy}。',
	auth_terms: '服務條款',
	auth_privacy: '隱私權政策',
	auth_unavailable: '登入功能暫時無法使用。',
	auth_sign_out: '登出',
	auth_sign_out_help: '這會結束此瀏覽器上的主控台工作階段。'
} satisfies Partial<Record<keyof typeof en, string>>;
