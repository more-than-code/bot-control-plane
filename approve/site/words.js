// The texts in the three languages of the console. No choice is stored: the
// browser's language decides.

export const WORDS = {
	en: {
		approve_title: 'Allow commands as root',
		level: 'High · Full control of a host',
		level_reason: 'The agent can run any command as root on this host.',
		host: 'Host',
		length: 'For',
		minutes: '{n} minutes, from when it opens',
		agent: 'Who asks',
		code: 'Code',
		code_hint: 'The same as in your chat',
		claim: 'What the agent says it is for',
		claim_by: "The agent's words. Nobody checked them.",
		stays: 'What it changes, starts or copies stays after the session ends.',
		output: "Its output goes to the agent's AI provider.",
		approve: 'Approve with passkey',
		back: 'Back without approving',
		raw: 'The exact text you sign',
		bad: 'This link cannot be used. Go back to the session in the console and press Review and approve again.',
		none: 'This page approves sessions on your hosts. You reach it from a session in the console.',
		to_passkey: 'Make a passkey for the relay',
		cancelled: 'Not approved: the passkey was not used. You can try again.',
		no_passkeys: 'This browser cannot use passkeys. Open the page in another one.',
		passkey_title: 'A passkey for your relay',
		passkey_lead: 'It approves sessions on your hosts and nothing else. Your relay accepts only the passkeys in its own file.',
		make: 'Make a passkey',
		made: 'The passkey is ready',
		made_next: "Copy this. In the console, open the organization's SSH tab and paste it into 'Passkeys that may approve'. It is not secret.",
		short: 'Short fingerprint',
		short_hint: 'The relay prints the same one when it checks its file. Compare them.',
		copy: 'Copy',
		copied: 'Copied',
		copy_failed: 'Select the text and copy it.',
		second: 'Make a second one on another device, so that you can still approve if you lose this one.',
		failed: 'No passkey was made. You can try again.',
	},
	'zh-CN': {
		approve_title: '允许以 root 运行命令',
		level: '高 · 完全控制一台主机',
		level_reason: 'AI agent 可以在这台主机上以 root 运行任何命令。',
		host: '主机',
		length: '时长',
		minutes: '{n} 分钟，从会话打开时算起',
		agent: '谁在请求',
		code: '代码',
		code_hint: '与聊天中的相同',
		claim: 'AI agent 说明的用途',
		claim_by: '这是 AI agent 的原话，没有人核实过。',
		stays: '它更改、启动或复制的内容，在会话结束后仍会保留。',
		output: '命令的输出会发送给该 AI agent 的 AI 服务商。',
		approve: '用通行密钥批准',
		back: '不批准，返回',
		raw: '你签署的原文',
		bad: '此链接无法使用。请回到控制台中的会话，再次点按“查看并批准”。',
		none: '此页面用于批准你主机上的会话。请从控制台中的会话进入。',
		to_passkey: '为中继创建通行密钥',
		cancelled: '未批准：没有使用通行密钥。你可以重试。',
		no_passkeys: '此浏览器无法使用通行密钥。请换一个浏览器打开此页面。',
		passkey_title: '中继的通行密钥',
		passkey_lead: '它只用于批准你主机上的会话。中继只接受它自己文件中的通行密钥。',
		make: '创建通行密钥',
		made: '通行密钥已创建',
		made_next: '复制下面的内容，在控制台打开组织的“SSH”标签页，粘贴到“可以批准的通行密钥”中。它不是机密。',
		short: '短指纹',
		short_hint: '中继检查文件时会显示同样的指纹。请比对。',
		copy: '复制',
		copied: '已复制',
		copy_failed: '请选中文本并复制。',
		second: '请在另一台设备上再创建一个，这样丢失这一台时仍可批准。',
		failed: '没有创建通行密钥。你可以重试。',
	},
	'zh-TW': {
		approve_title: '允許以 root 執行指令',
		level: '高 · 完全控制一台主機',
		level_reason: 'AI agent 可以在這台主機上以 root 執行任何指令。',
		host: '主機',
		length: '時長',
		minutes: '{n} 分鐘，從工作階段開啟時算起',
		agent: '誰在請求',
		code: '代碼',
		code_hint: '與聊天中的相同',
		claim: 'AI agent 說明的用途',
		claim_by: '這是 AI agent 的原話，沒有人核實過。',
		stays: '它變更、啟動或複製的內容，在工作階段結束後仍會保留。',
		output: '指令的輸出會傳送給該 AI agent 的 AI 供應商。',
		approve: '用通行金鑰核准',
		back: '不核准，返回',
		raw: '你簽署的原文',
		bad: '此連結無法使用。請回到主控台中的工作階段，再次點按「查看並核准」。',
		none: '此頁面用於核准你主機上的工作階段。請從主控台中的工作階段進入。',
		to_passkey: '為中繼建立通行金鑰',
		cancelled: '未核准：沒有使用通行金鑰。你可以再試一次。',
		no_passkeys: '此瀏覽器無法使用通行金鑰。請換一個瀏覽器開啟此頁面。',
		passkey_title: '中繼的通行金鑰',
		passkey_lead: '它只用於核准你主機上的工作階段。中繼只接受它自己檔案中的通行金鑰。',
		make: '建立通行金鑰',
		made: '通行金鑰已建立',
		made_next: '複製下面的內容，在主控台開啟組織的「SSH」分頁，貼到「可以核准的通行金鑰」中。它不是機密。',
		short: '短指紋',
		short_hint: '中繼檢查檔案時會顯示同樣的指紋。請比對。',
		copy: '複製',
		copied: '已複製',
		copy_failed: '請選取文字並複製。',
		second: '請在另一台裝置上再建立一個，這樣遺失這一台時仍可核准。',
		failed: '沒有建立通行金鑰。你可以再試一次。',
	},
};

/** The language to use for the browser's list. */
export function pick(languages) {
	for (const l of languages) {
		if (/^en\b/i.test(l)) return 'en';
		if (/^zh\b.*\b(tw|hk|mo|hant)\b/i.test(l)) return 'zh-TW';
		if (/^zh\b/i.test(l)) return 'zh-CN';
	}
	return 'en';
}

/** Fills every element with data-t and returns the texts. */
export function translate(doc, languages) {
	const lang = pick(languages);
	const words = WORDS[lang];
	doc.documentElement.lang = lang;
	doc.getElementById('not-running').hidden = true;
	for (const el of doc.querySelectorAll('[data-t]')) el.textContent = words[el.dataset.t];
	return words;
}
