import assert from 'node:assert/strict';
import { readdirSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import HostAccessEditor from '../src/lib/components/HostAccessEditor.svelte';
import { accessSummary } from '../src/lib/host-access.ts';
import { agentUpdateTooltip, upgradeLine, upgradeOutcomeText } from '../src/lib/agent-upgrade.ts';
import { formatAgo, formatPercent, formatProcessMemory, formatUptime, formatWhen } from '../src/lib/format.ts';
import { headerNav } from '../src/lib/header-nav.ts';
import { i18n, messageText, t, textLang, textParts } from '../src/lib/i18n.ts';
import { bellLabel, releaseDateTitle } from '../src/lib/notifications.ts';
import { statusTooltipText } from '../src/lib/service-view.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import kitZhTW from '../src/lib/i18n/zh-TW/kit.ts';
import MessageText from '../src/lib/components/MessageText.svelte';
import StatusBadge from '../src/lib/components/StatusBadge.svelte';
import Tabs from '../src/lib/components/Tabs.svelte';
import ErrorPage from '../src/routes/+error.svelte';
import RootLayout from '../src/routes/+layout.svelte';
import SigninPage from '../src/routes/signin/+page.svelte';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

const NOW = Date.parse('2026-12-22T09:00:00Z');
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();

afterEach(() => i18n.setLocale('en'));

describe('the English console reads as before', () => {
	test('dates, ages and missing values', () => {
		assert.equal(formatWhen('2026-12-22T09:05:06Z', 'UTC'), '22 Dec 2026, 09:05:06 UTC');
		assert.deepEqual([formatAgo('2026-12-22T08:59:30Z', NOW), formatAgo('2026-12-22T08:55:00Z', NOW)], ['just now', '5 min ago']);
		assert.deepEqual([formatAgo('2026-12-22T06:00:00Z', NOW), formatAgo('2026-12-20T09:00:00Z', NOW)], ['3 h ago', '2 d ago']);
		assert.deepEqual([formatUptime(90_061), formatUptime(3_660), formatUptime(60)], ['1d 1h', '1h 1m', '1m']);
		assert.equal(formatPercent(null), 'n/a');
	});

	test('counts and sentences built from parts', () => {
		assert.equal(t('toast_version_deleted', { digest: 'sha256:ab', count: 1 }), 'Deleted version sha256:ab (1 tag).');
		assert.equal(t('toast_version_deleted', { digest: 'sha256:ab', count: 2 }), 'Deleted version sha256:ab (2 tags).');
		assert.equal(t('toast_host_renamed', { from: 'a', to: 'b' }), 'Renamed a to b.');
		assert.equal(bellLabel(3, 1), 'Notifications, 3 unread, 1 need action');
		const row = { from: '', to: '0.2.15', state: 'rolled_back' as const, reason: 'not_reconnected' };
		assert.equal(upgradeLine(row), 'unknown → 0.2.15: rolled back (the new agent did not connect)');
		assert.equal(upgradeLine({ ...row, reason: 'some_new_token' }), 'unknown → 0.2.15: rolled back (some new token)');
		assert.equal(upgradeOutcomeText(row), 'The upgrade to 0.2.15 was rolled back: the new agent did not connect. The previous agent is running.');
		assert.equal(accessSummary([{ project_id: '1', project_name: 'Daikou', level: 'deploy' }, { project_id: '2', project_name: 'DD', level: 'metrics' }] as never), 'Daikou (deploy), DD (metrics)');
	});
});

describe('the console in Simplified Chinese', () => {
	test('helpers answer in the language chosen, and go back with it', async () => {
		await i18n.setLocale('zh-CN');
		assert.equal(formatAgo('2026-12-22T08:55:00Z', NOW), '5 分钟前');
		assert.equal(formatWhen('2026-12-22T09:05:06Z', 'UTC'), '2026年12月22日 UTC 09:05:06');
		assert.equal(formatWhen(null), '暂无');
		assert.equal(formatProcessMemory(null, 5), '5.0%');
		assert.equal(statusTooltipText('', null, null), '');
		assert.equal(bellLabel(3, 1), '通知，3 条未读，1 条需要处理');
		assert.equal(releaseDateTitle({ at: '2026-11-24T00:00:00Z' } as never), '发布于 2026年11月24日');
		assert.equal(headerNav({ path: '/projects', orgs: [], projects: [] }).projectLabel, '所有项目');
		assert.equal(t('toast_version_deleted', { digest: 'sha256:ab', count: 1 }), '已删除版本 sha256:ab（1 个标签）。');
		assert.match(agentUpdateTooltip('0.2.30', 'opt-in'), /agent_upgrade = true/);
		await i18n.setLocale('en');
		assert.equal(formatAgo('2026-12-22T08:55:00Z', NOW), '5 min ago');
	});

	test('a failure: the console\'s own sentence is translated where it is shown, the API\'s stays English and says so', async () => {
		await i18n.setLocale('zh-CN');
		assert.equal(messageText('The API is unavailable.'), 'API 不可用。');
		assert.equal(messageText('host is offline'), 'host is offline');
		assert.deepEqual([textLang('host is offline'), textLang('API 不可用。'), textLang(null)], ['en', undefined, undefined]);
		assert.match(render(MessageText, { props: { text: 'host is offline' } }).body, /<span lang="en">/);
		assert.doesNotMatch(render(MessageText, { props: { text: 'The API is unavailable.' } }).body, /lang=/);
		await i18n.setLocale('en');
		assert.equal(textLang('host is offline'), undefined);
	});

	test('a sentence with links keeps the language\'s own order', async () => {
		const names = () => textParts('auth_legal').flatMap((part) => part.name ?? []);
		assert.deepEqual(names(), ['terms', 'privacy']);
		assert.deepEqual(textParts('access_runner_note', { slug: 'dd' }).map((part) => part.text ?? `<${part.name}>`).join(''), 'This host also needs dd in its runner.toml <field>.');
		await i18n.setLocale('zh-CN');
		assert.deepEqual(names(), ['terms', 'privacy']);
		assert.match(textParts('access_runner_note').at(0)?.text ?? '', /^此主机/);
	});

	test('a closed select shows the level\'s word, not its value', async () => {
		await i18n.setLocale('zh-CN');
		const rows = [{ project_id: 'p1', project_name: 'Lab', level: 'metrics' as const }];
		const projects = [{ id: 'p1', name: 'Lab', slug: 'lab' }, { id: 'p2', name: 'Shop', slug: 'shop' }];
		const { body } = render(HostAccessEditor, { props: { hostId: 'h', hostName: 'pi4', rows, projects, setAction: '?/a', removeAction: '?/b' } });
		const shown = [...body.matchAll(/data-slot="select-value"[^>]*>([\s\S]*?)<\/span>/g)].map((match) => text(match[1]));
		assert.deepEqual(shown, ['部署', '监控']);
	});

	test('sign-in, the signed-in frame, the error page, badges and tabs', async () => {
		await i18n.setLocale('zh-CN');
		setPageUrl('http://console.example/signin');
		setRouteId('/signin');
		const signin = render(SigninPage, { props: { data: { next: '/projects' }, form: { message: 'host is offline', next: '/projects' } } as never }).body;
		assert.match(text(signin), /使用 Google 登录/);
		assert.match(text(signin), /继续即表示你同意 服务条款 ，并已知悉 隐私政策 。/);
		assert.match(signin, /<span lang="en">host is offline<\/span>/);
		assert.match(signin, /简体中文/);

		setPageUrl('http://console.example/projects');
		setRouteId('/projects');
		const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
		const user = { id: 'u', name: 'Ann', avatarUrl: null };
		const frame = render(RootLayout, { props: { children, data: { user, orgs: [], projects: [], timeZone: 'UTC', whatsNew: null } } as never }).body;
		assert.match(frame, /aria-label="组织和项目"/);
		assert.match(frame, /aria-label="项目：所有项目"/);
		assert.match(text(frame), /隐私 条款/);

		assert.match(text(render(StatusBadge, { props: { status: 'online' } }).body), /在线/);
		assert.match(text(render(StatusBadge, { props: { status: 'constructor' } }).body), /未知/);
		// Icons go by the tab's key, so a translated tab keeps its icon.
		const tabs = render(Tabs, { props: { label: 'x', current: 'hosts', items: [{ key: 'hosts', label: '主机', href: '#' }] } }).body;
		assert.match(tabs, /<svg/);
		assert.ok(render(ErrorPage).body.length > 0);
	});
});

test('the Chinese tables mirror the English ones file for file', () => {
	const files = (lang: string) => readdirSync(new URL(`../src/lib/i18n/${lang}/`, import.meta.url)).sort();
	assert.deepEqual(files('zh-CN'), files('en'));
	// The kit has no Traditional Chinese, so its phrases are a file here too.
	assert.deepEqual(files('zh-TW'), [...files('en'), 'kit.ts'].sort());
});

test('the console in Traditional Chinese uses Taiwan\'s words, the kit\'s own text included', async () => {
	await i18n.setLocale('zh-TW');
	setPageUrl('http://console.example/signin');
	setRouteId('/signin');
	const signin = render(SigninPage, { props: { data: { next: '/projects' }, form: { message: 'The API is unavailable.', next: '/projects' } } as never }).body;
	assert.match(text(signin), /使用 Google 登入/);
	assert.match(text(signin), /API 無法使用。/);
	assert.match(signin, /aria-label="語言"/);
	assert.match(signin, /繁體中文/);
	assert.equal(formatWhen('2026-12-22T09:05:06Z', 'UTC'), '2026年12月22日 09:05:06 [UTC]');
	assert.equal(textLang('host is offline'), 'en');
	const tables = [...Object.values(zhTW), ...Object.values(kitZhTW)].join('');
	// Characters that exist only in the simplified script, and mainland words: a conversion or a copy would leave them.
	assert.doesNotMatch(tables, /[项组织设删务网络复这个为应该权状态请选择无见页备]|软件|服务器|默认|信息|用户|项目|存储|控制台|登录|账|屏幕/u);
	assert.doesNotMatch(tables, /[“”]/);
});
