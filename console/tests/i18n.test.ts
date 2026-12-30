import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import HostAccessEditor from '../src/lib/components/HostAccessEditor.svelte';
import { accessSummary } from '../src/lib/host-access.ts';
import { agentUpdateTooltip, upgradeLine, upgradeOutcomeText } from '../src/lib/agent-upgrade.ts';
import { formatAgo, formatPercent, formatProcessMemory, formatUptime, formatWhen } from '../src/lib/format.ts';
import { outcomeText } from '../src/lib/deploy-log.ts';
import { runtimeDetail } from '../src/lib/service-actions.ts';
import { networkSnippetHeading, networkSnippetProblem, parseReadiness, usedByText } from '../src/lib/settings-auto.ts';
import { refusedTabNote } from '../src/lib/tab-refused.ts';
import { validateHealthChecks, blankCheck } from '../src/lib/health-checks.ts';
import { routesFromDrafts, blankRouteDraft } from '../src/lib/edge-routes.ts';
import { dotenvWarnings } from '../src/lib/env-lint.ts';
import { envLinkNote, redeployNote, regenerateMessage } from '../src/lib/env-generate.ts';
import { envOverrideNote, envOverrides, setConflictNotes, setOrderLine } from '../src/lib/env-precedence.ts';
import { blankImageDraft, imageSpecFromDraft, parseDockerRun } from '../src/lib/image-spec.ts';
import { deleteMessage, versionStatus } from '../src/lib/image-versions.ts';
import { headerNav } from '../src/lib/header-nav.ts';
import { alertSettingsFromForm, alertsStagedFromUrl, DEFAULT_ALERT_SETTINGS } from '../src/lib/host-alerts.ts';
import { i18n, messageText, t, textLang, textParts } from '../src/lib/i18n.ts';
import { problemAge } from '../src/lib/notifications.ts';
import { problemSummaryText } from '../src/lib/problem-alerts.ts';
import { applyOutcomeMessage, hostFileOutcomeBadge, parseSecretChanges, versionText } from '../src/lib/host-files.ts';
import { changeLines, imagePatternProblem, joinLines, parseHostPolicy, stagedFromUrl } from '../src/lib/host-policy.ts';
import { hostServicesSummary, sortHostServices } from '../src/lib/host-services.ts';
import { hostPolicyLine, hostPrivateAddress, hostSharedNetworks, processColumns } from '../src/lib/host-view.ts';
import DiskUsageCard from '../src/routes/hosts/[id]/DiskUsageCard.svelte';
import HostEdgeSection from '../src/routes/hosts/[id]/HostEdgeSection.svelte';
import OverviewTab from '../src/routes/hosts/[id]/OverviewTab.svelte';
import PolicyTab from '../src/routes/hosts/[id]/PolicyTab.svelte';
import SecretFileEditor from '../src/routes/hosts/[id]/SecretFileEditor.svelte';
import HostAlertsSection from '../src/routes/hosts/[id]/HostAlertsSection.svelte';
import { bellLabel, releaseDateTitle } from '../src/lib/notifications.ts';
import { statusTooltipText } from '../src/lib/service-view.ts';
import zhTW from '../src/lib/i18n/zh-TW.ts';
import kitZhTW from '../src/lib/i18n/zh-TW/kit.ts';
import MessageText from '../src/lib/components/MessageText.svelte';
import StatusBadge from '../src/lib/components/StatusBadge.svelte';
import Tabs from '../src/lib/components/Tabs.svelte';
import ErrorPage from '../src/routes/+error.svelte';
import RootLayout from '../src/routes/+layout.svelte';
import AddHostFlow from '../src/lib/components/AddHostFlow.svelte';
import { agentPrompt } from '../src/lib/add-host.ts';
import DevicePage from '../src/routes/device/+page.svelte';
import EnrollPage from '../src/routes/enroll/+page.svelte';
import EnvSetTable from '../src/routes/projects/[id]/EnvSetTable.svelte';
import { addErrorText, addFailed, initialAddDraft } from '../src/routes/projects/[id]/env-add-variable.ts';
import CatalogEntryForm from '../src/routes/projects/[id]/CatalogEntryForm.svelte';
import CatalogImageForm from '../src/routes/projects/[id]/CatalogImageForm.svelte';
import CatalogPermissionsForm from '../src/routes/projects/[id]/CatalogPermissionsForm.svelte';
import HostsSection from '../src/routes/projects/[id]/HostsSection.svelte';
import MembersSection from '../src/routes/projects/[id]/MembersSection.svelte';
import SettingsSection from '../src/routes/projects/[id]/SettingsSection.svelte';
import ReadinessView from '../src/routes/projects/[id]/ReadinessView.svelte';
import RequestsPage from '../src/routes/requests/+page.svelte';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import FillPage from '../src/routes/fill/[id]/+page.svelte';
import ConsentPage from '../src/routes/oauth/consent/+page.svelte';
import InvitePage from '../src/routes/invite/[token]/+page.svelte';
import EmailsPage from '../src/routes/account/emails/+page.svelte';
import PasskeysPage from '../src/routes/account/passkeys/+page.svelte';
import ProjectsPage from '../src/routes/projects/+page.svelte';
import { fillBody } from '../src/lib/fill-request.ts';
import { eventText, passkeyName } from '../src/lib/passkey.ts';
import { stepFacts, stepResult, stepSentence, wideWarning, type SetupStep } from '../src/lib/setup-request.ts';
import en from '../src/lib/i18n/en.ts';
import zhCN from '../src/lib/i18n/zh-CN.ts';
import OrgDomainsSection from '../src/routes/orgs/[id]/OrgDomainsSection.svelte';
import OrgMembersSection from '../src/routes/orgs/[id]/OrgMembersSection.svelte';
import OrgProjectsSection from '../src/routes/orgs/[id]/OrgProjectsSection.svelte';
import OrgSettingsSection from '../src/routes/orgs/[id]/OrgSettingsSection.svelte';
import { assignmentsFromForm } from '../src/lib/actions/edge-actions.ts';
import OrgHostsSection from '../src/routes/orgs/[id]/OrgHostsSection.svelte';
import SigninPage from '../src/routes/signin/+page.svelte';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';
import { inFull, SHELL } from './harness.ts';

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
		const signin = render(SigninPage, { props: { data: { next: '/projects', methods: { google: true, email: true } } } as never }).body;
		assert.match(text(signin), /使用 Google 继续/);
		assert.match(text(signin), /继续即表示你同意 服务条款 ，并已知悉 隐私政策 。/);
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

describe('add a host, approve it and the org\'s hosts, in both Chinese scripts', () => {
	const request = { user_code: 'BCDF-GHJK', status: 'pending', expires_at: '2026-12-22T09:15:00Z', hostname: 'pi9', os: 'linux', arch: 'arm64', agent_version: null, remote_addr: '203.0.113.9', created_at: null, org_id: null, host_id: null };
	const orgs = [{ id: 'o1', name: 'Lab', role: 'owner' }];
	const enroll = (data: object) => text(inFull(() => render(EnrollPage, { props: { data: { ...SHELL, request: null, code: '', message: null, orgs, projects: [], ...data }, form: null } as never }).body));

	test('the guide keeps commands as they are, and translates the rest', async () => {
		setPageUrl('http://console.example/orgs/o1?tab=hosts');
		const command = "sudo ./install.sh install --runner --project lab --image 'docker.io/library/*' --enable";
		const plain = (html: string) => text(html).replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&#39;/g, "'");
		for (const [lang, title, button] of [['zh-CN', '选择添加方式', '点击“批准主机”'], ['zh-TW', '選擇新增方式', '按「核准主機」']] as const) {
			await i18n.setLocale(lang);
			const guide = [0, 1, 2, 3].map((at) => plain(render(AddHostFlow, { props: { projects: [{ name: 'Lab', slug: 'lab' }], hosts: [], done: () => {}, cancel: createRawSnippet(() => ({ render: () => '<i></i>' })), way: 'self', at } }).body)).join(' ');
			assert.ok(guide.includes(title) && guide.includes(button) && guide.includes(command), lang);
			// The button the guide names is the one on the approval page.
			assert.ok(button.includes(t('enroll_approve')), lang);
			const prompt = agentPrompt('lab', 'wss://api.example/agent/v1/ws').split('\n');
			assert.equal(prompt.length, 6);
			assert.equal(prompt[4], 'wss://api.example/agent/v1/ws');
			assert.match(prompt.join(' '), /https:\/\/deploybot\.dev\/llms\.txt .*--project lab.*install\.sh enroll --approve/);
		}
	});

	test('the approval pages, and a load\'s own message, follow the language', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(enroll({ request }), /只批准你此刻正在安装的主机。.*pi9.*未知.*BCDF-GHJK，过期时间：.*项目权限（可选）.*批准主机.*拒绝/);
		assert.match(enroll({ message: 'That code is not valid. Check the code the host printed and try again.' }), /该代码无效。/);
		assert.match(enroll({ request: { ...request, status: 'consumed' } }), /此主机已被其他人批准。/);
		const device = { user_code: 'BCDF-GHJK', client_name: 'laptop', expires_at: '2026-12-22T09:15:00Z', status: 'expired' };
		const shown = (data: object) => text(render(DevicePage, { props: { data: { ...SHELL, device: null, code: '', message: null, ...data }, form: null } as never }).body);
		assert.match(shown({ device }), /laptop 将以你的身份操作.*代码 BCDF-GHJK 。过期时间：.*此代码已过期。/);
		assert.match(shown({ message: 'That device code is not valid. Check the code and try again.' }), /该设备代码无效。/);
	});

	test('the org\'s Hosts table and its row actions', async () => {
		await i18n.setLocale('zh-TW');
		const host = { id: 'h1', org_id: 'o1', name: 'pi2', status: 'revoked', access: [], agent_version: '0.2.24', last_seen_at: null, programs: null };
		const { body } = render(OrgHostsSection, { props: { hosts: [host], omitted: 2, truncated: true, projects: [], message: 'The API is unavailable.' } as never });
		assert.match(text(body), /API 無法使用。.*還有 2 列未顯示。.*專案權限.*上次上線/);
		assert.match(body, /aria-label="移除 pi2（已撤銷）"/);
	});
});

describe('the catalog, a deploy, logs and readiness, in both Chinese scripts', () => {
	test('a deploy that finished, one still running and an unknown outcome', async () => {
		await i18n.setLocale('zh-CN');
		assert.equal(outcomeText('rolled_back'), '已回滚');
		assert.equal(outcomeText('brand_new'), 'brand new');
		assert.equal(t('deploy_finished', { name: 'web', outcome: outcomeText('succeeded') }), 'web 已结束：成功。');
		await i18n.setLocale('zh-TW');
		assert.equal(outcomeText('rolled_back'), '已還原');
	});

	test('the readiness list: own words translated, the API\'s detail marked as English', async () => {
		await i18n.setLocale('zh-TW');
		const result = parseReadiness({ ready: false, checks: [{ check: 'host_online', status: 'missing', message: 'pi9 is offline', fix: { action: 'none' } }] });
		const { body } = render(ReadinessView, {
			props: { result, rights: { canAdmin: true, canOrgAdmin: true, githubConnect: false }, entry: 'web', projectPath: '/projects/p1', connectAction: '?/c', snippetAction: '?/s' }
		});
		assert.match(body, /lang="en"[^>]*>\s*(<!--[^>]*-->)*\s*pi9 is offline/);
		assert.match(text(body), /主機線上/);
	});

	test('a container\'s state and why it cannot start', async () => {
		await i18n.setLocale('zh-CN');
		assert.equal(runtimeDetail({ state: 'missing', restarts: null }, 'online'), t('copy_no_container'));
		assert.match(runtimeDetail({ state: 'unknown', restarts: null }, 'offline') ?? '', /离线/);
		await i18n.setLocale('zh-TW');
		assert.match(t('copy_no_container'), /此主機上沒有容器/);
	});
});

describe('the catalog\'s forms, in both Chinese scripts', () => {
	test('the image, program and permissions forms, with their config values as they are', async () => {
		setPageUrl('http://console.example/projects/p1?tab=catalog');
		const image = () => text(render(CatalogImageForm, { props: { mode: 'create', saveAction: '?/c', sets: [] } }).body);
		const program = () => text(render(CatalogEntryForm, { props: { mode: 'create', hosts: [], saveAction: '?/c', parseAction: '?/p' } }).body);
		await i18n.setLocale('zh-CN');
		assert.match(image(), /名称.*镜像.*命令.*入口点.*端口.*环境变量.*数据卷.*重启策略.*unless-stopped.*健康检查（Docker）.*共享网络.*创建/);
		assert.match(program(), /工作目录.*运行身份.*预期端口.*保存 预览/);
		await i18n.setLocale('zh-TW');
		assert.match(image(), /名稱.*映像檔.*進入點.*連接埠.*磁碟區.*重新啟動原則.*unless-stopped.*共用網路.*建立/);
		const grants = render(CatalogPermissionsForm, { props: { action: '?/s', name: 'web', grants: [], members: [], loaded: true } }).body;
		assert.match(text(grants), /管理員.*啟動.*檢視者.*成員/);
		// The posted field names never follow the language.
		assert.match(grants, /name="admin_run"/);
	});

	test('what the forms refuse: the field stays the same, the sentence follows the language', async () => {
		const draft = { ...blankImageDraft(), name: 'web', image: 'ghcr.io/acme/web', ports: [{ host: '0', container: '80', public: false }] };
		const answers: string[] = [];
		for (const lang of ['en', 'zh-CN', 'zh-TW'] as const) {
			await i18n.setLocale(lang);
			const checked = imageSpecFromDraft(draft, undefined, true);
			assert.ok(!checked.ok && checked.field === 'ports', lang);
			answers.push(checked.message);
			// A form Deploybot does not take names the flag; it is not told apart by its English text.
			const pasted = parseDockerRun('docker run -p 1:2:3:4 web');
			assert.ok(!pasted.ok && pasted.message === t('paste_unsupported', { flag: '-p' }), lang);
			const bound = parseDockerRun('docker run -p 10.0.0.1:80:80 web');
			assert.ok(!bound.ok && bound.message === t('paste_bind_address'), lang);
		}
		assert.deepEqual(answers, ['Ports must be from 1 to 65535.', '端口必须在 1 到 65535 之间。', '連接埠必須在 1 到 65535 之間。']);
		assert.deepEqual(validateHealthChecks([blankCheck('http', 80, 'a')], [80]).map((issue) => issue.message), ['請輸入以 / 開頭的路徑。']);
		const routes = routesFromDrafts([blankRouteDraft(80)]);
		assert.equal(routes.ok ? '' : routes.message, '路由 1：請輸入主機名稱，例如 app.example.com。');
	});

	test('env notes and image versions put the names where the language wants them', async () => {
		await i18n.setLocale('zh-CN');
		const overrides = envOverrides(['A'], [], [{ name: 'one', keys: ['A', 'B'] }, { name: 'two', keys: ['A', 'B'] }]);
		assert.equal(envOverrideNote(overrides, 'A'), '覆盖以下来源的值：环境变量集 one 和 two。将使用此值。');
		assert.equal(setOrderLine(['one', 'two']), '使用顺序：one, two。两者都有的键以靠后的集合为准。');
		assert.equal(setConflictNotes(overrides)[1]?.text, 'B 出现在 one 和 two 中；将使用 two，因为它在顺序中更靠后。');
		const version = { version_id: 1, digest: 'sha256:abc', tags: ['v1', 'v2'], created_at: '', updated_at: '', in_use: [], stale: true, release: true };
		assert.equal(versionStatus(version, 'p1'), '过期');
		assert.equal(deleteMessage(version), '要从 GitHub 删除 sha256:abc 吗？删除此版本会移除以下所有标签：v1、v2。此版本带有发布标签。此操作无法撤销。');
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
	const signin = render(SigninPage, { props: { data: { next: '/projects', methods: { google: true, email: true } } } as never }).body;
	assert.match(text(signin), /使用 Google 繼續/);
	assert.match(text(signin), /忘記密碼？/);
	assert.match(signin, /aria-label="語言"/);
	assert.match(signin, /繁體中文/);
	assert.equal(formatWhen('2026-12-22T09:05:06Z', 'UTC'), '2026年12月22日 09:05:06 [UTC]');
	assert.equal(textLang('host is offline'), 'en');
	const tables = [...Object.values(zhTW), ...Object.values(kitZhTW)].join('');
	// Characters that exist only in the simplified script, and mainland words: a conversion or a copy would leave them.
	assert.doesNotMatch(tables, /[项组织设删务网络复这个为应该权状态请选择无见页备]|软件|服务器|默认|信息|用户|项目|存储|控制台|登录|账|屏幕/u);
	assert.doesNotMatch(tables, /[“”]/);
});

describe('problem alerts, in both Chinese scripts', () => {
	const at = Date.parse('2026-12-22T12:00:00Z');
	const problem = { key: 'p', kind: 'problem' as const, title: 'pi1 is offline', detail: '', href: '/hosts/x', at: '2026-12-22T09:00:00Z', read: false, level: 'needs_action' as const, state: 'open' as const };
	const params = new URLSearchParams('alerts.enabled=off&alerts.mem=20&alerts.cpu=7');

	test('the age of a problem, the summary toast and a staged change follow the language on the same data', async () => {
		await i18n.setLocale('zh-CN');
		assert.equal(problemAge(problem, at), '已持续 3 小时');
		assert.equal(problemAge({ ...problem, state: 'resolved', read: true }, at), '3 小时前已解决');
		assert.equal(problemSummaryText(1), '1 个新问题需要处理');
		assert.deepEqual(alertsStagedFromUrl(params, DEFAULT_ALERT_SETTINGS).changes, ['告警 开启 → 关闭', '可用内存低于 默认（15%） → 20%']);
		await i18n.setLocale('zh-TW');
		assert.equal(problemAge(problem, at), '已持續 3 小時');
		assert.equal(problemSummaryText(4), '4 個新問題需要處理');
		assert.deepEqual(alertsStagedFromUrl(params, DEFAULT_ALERT_SETTINGS).changes, ['警示 開啟 → 關閉', '可用記憶體低於 預設（15%） → 20%']);
	});

	test('a refused threshold is marked in every language', async () => {
		const form = new FormData();
		form.set('disk_max_used_percent', '10');
		for (const [locale, words] of [['zh-CN', '磁盘使用达到或超过：请输入 50 到 99 之间的整数'], ['zh-TW', '磁碟使用達到或超過：請輸入 50 到 99 之間的整數']] as const) {
			await i18n.setLocale(locale);
			const refused = alertSettingsFromForm(form);
			assert.ok(!refused.ok);
			assert.ok(refused.message.startsWith(words), refused.message);
			const html = render(HostAlertsSection, { props: { settings: DEFAULT_ALERT_SETTINGS, canEdit: true, actionMessage: refused.message, actionField: refused.field } }).body;
			assert.equal(html.match(/aria-invalid="true"/g)?.length, 1);
			assert.match(html, /name="disk_max_used_percent"[^>]*aria-invalid="true"|aria-invalid="true"[^>]*name="disk_max_used_percent"/);
		}
	});
});

describe('env sets and secret values, in both Chinese scripts', () => {
	const key = (name: string, extra: object) => ({ key: name, is_secret: false, needs_value: false, reveal_pending: false, generated: false, ...extra });
	const set = { name: 'app', updated_at: '2026-12-22T09:00:00Z', keys: [key('LOG_LEVEL', { value: 'info' }), key('DB_PASSWORD', { is_secret: true, preview: 'ab…', reveal_pending: true, generated: true }), key('API_KEY', { is_secret: true, needs_value: true })] };
	const props = { set, putAction: '?/p', deleteAction: '?/d', deleteSetAction: '?/s', makeSecretAction: '?/m', mergeAction: '?/g', revealAction: '?/r', regenerateAction: '?/n' };

	test('the table names its columns, states and actions, and leaves keys and values as they are', async () => {
		setPageUrl('http://console.example/projects/p1?tab=settings');
		const html = () => render(EnvSetTable, { props: props as never }).body;
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /app 3 个键.*添加变量.*LOG_ LEVEL.*info.*普通.*密钥.*需要值/);
		for (const label of ['将 LOG_LEVEL 设为密钥', '显示 DB_PASSWORD 一次', '重新生成 DB_PASSWORD', '删除环境变量集 app']) assert.ok(html().includes(`aria-label="${label}"`), label);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /app 3 個鍵.*新增變數.*一般.*金鑰.*需要值/);
		assert.ok(html().includes('aria-label="重新產生 DB_PASSWORD"'));
	});

	test('sentences put the names where the language wants them, and a failure asks for the value again', async () => {
		await i18n.setLocale('zh-CN');
		assert.match(regenerateMessage('PW', ['web', 'api']), /^要为 PW 生成新值吗？.*在你重新部署 web 和 api 之前/);
		assert.equal(redeployNote(['a', 'b', 'c']), '请立即重新部署 a、b 和 c 以使用新值；在此之前它们仍使用旧值。');
		assert.deepEqual(dotenvWarnings('A=A=1'), ['A：值以 A= 开头。请删除重复的名称。']);
		assert.equal(envLinkNote({ set: 'app', key: 'GONE', action: 'reveal' }, []).text, '此链接指向 app 中的 GONE，但该键已不在集合中。');
		// The API client's own sentence is translated inside the longer one; the API's text stays.
		const draft = { ...initialAddDraft(), key: 'A', value: 'x', secret: true };
		assert.equal(addErrorText(addFailed(draft, 'The API is unavailable.')), 'API 不可用。（请重新粘贴该值）');
		await i18n.setLocale('zh-TW');
		assert.match(addErrorText(addFailed(draft, 'key A is reserved')), /^key A is reserved（請重新貼上這個值）$/);
	});
});

describe('the project page\'s members, hosts and settings, in both Chinese scripts', () => {
	const PROJECT = { id: 'p1', name: 'Web', slug: 'web', role: 'owner', via: 'member', org_id: 'o1', created_at: '2026-12-22T09:00:00Z' };
	const member = (id: string, role: string) => ({ user_id: id, name: id, email: `${id}@example.com`, role, created_at: '2026-12-22T09:00:00Z' });
	const invite = (id: string, extra: object) => ({ id, role: 'viewer', created_by: 'ada', expires_at: '2999-01-01T00:00:00Z', uses: 0, max_uses: 5, revoked_at: null, created_at: '2026-12-22T09:00:00Z', ...extra });

	test('roles and invite states are words', async () => {
		setPageUrl('http://console.example/projects/p1?tab=members');
		const props = { project: PROJECT, canOrgAdmin: true, members: [member('ada', 'owner'), member('bo', 'admin')], omitted: 0, truncated: false, canAdmin: true, canOwner: true, currentUserId: 'ada', message: 'The API is unavailable.', invites: [invite('i1', {}), invite('i2', { uses: 5 }), invite('i3', { revoked_at: '2026-12-22T09:00:00Z' })] };
		const html = () => render(MembersSection, { props: props as never }).body;
		await i18n.setLocale('zh-CN');
		assert.match(text(html()), /API 不可用。.*成员.*ada.*所有者.*有效.*已用完.*已撤销/);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /擁有者.*已用完.*已撤銷/);
	});

	test('the settings cards and the project\'s hosts', async () => {
		setPageUrl('http://console.example/projects/p1?tab=settings');
		const registries = [{ host: 'ghcr.io', username: 'octo', source: 'github', connected_by: { name: 'Ada' }, updated_at: '2026-12-22T09:00:00Z', delete_packages: false }];
		const files = [{ name: 'app.conf', size: 12, is_secret: false, updated_at: '2026-12-22T09:00:00Z' }];
		const settings = () => render(SettingsSection, { props: { project: PROJECT, canOwner: true, canAdmin: true, message: null, registries, files, githubConnect: true, githubNote: 'expired' } as never }).body;
		await i18n.setLocale('zh-CN');
		assert.match(text(settings()), /重命名.*没有环境变量集。.*app\.conf 普通.*这次 GitHub 登录已过期或已被使用。请重新开始。.*— 已由 Ada 连接 GitHub 账户 octo ，/);
		assert.match(text(settings()), /无法读取主机|没有向这个项目开放的共享网络/);
		const hosts = () => render(HostsSection, { props: { hosts: [], omitted: 0, truncated: false, canAdmin: true, canOrgAdmin: true, projectId: 'p1', orgId: 'o1', message: null, hostsMessage: null } }).body;
		assert.match(text(hosts()), /还没有主机。/);
		await i18n.setLocale('zh-TW');
		assert.match(text(settings()), /重新命名.*沒有環境變數集。.*映像檔儲存庫/);
	});

	test('a refused tab, a used-by line and the runner.toml heading are whole sentences', async () => {
		await i18n.setLocale('zh-CN');
		assert.equal(refusedTabNote('project', 'settings', 'hosts', 'Web'), '这个链接打开的是 Web 的“设置”标签页，只有项目的管理员，以及所属组织的所有者和管理员可以使用。请把链接发给他们。');
		assert.equal(usedByText(['api', 'web'], false), '使用它的条目：api、web（列表可能不完整）');
		assert.equal(networkSnippetProblem('dd', 'x'), '请以 IPv4 网段的形式输入子网，例如 10.200.10.0/24。');
		await i18n.setLocale('zh-TW');
		assert.match(networkSnippetHeading({ hostName: 'pi3', network: 'dd', subnet: '10.0.0.0/24', snippet: 'x' }), /^在 pi3 的 .*重新啟動 bot-agent：$/);
	});
});

describe('the host page, in both Chinese scripts', () => {
	const AT = '2026-12-22T08:00:00Z';
	const programs = { enabled: true, images: false, projects: ['web', 'api'], shared_networks: [{ name: 'dd', subnet: '10.0.0.0/24', projects: [] }], private_ports: { interface: 'tailscale0', address: '' } };
	const host = { id: 'h1', name: 'pi3', status: 'online', last_seen_at: AT, os: 'linux', arch: 'arm64', always_on: true, access: [], programs } as never;

	test('the overview: facts, charts and Docker usage', async () => {
		setPageUrl('http://console.example/hosts/h1');
		const upgrades = [{ id: 'u1', from: '0.2.23', to: '0.2.24', state: 'succeeded', reason: null, started_at: AT, started_by: { name: 'Ada' } }];
		const html = () => render(OverviewTab, { props: { host, range: '1h', metrics: [], snapshot: null, upgrades } as never }).body;
		await i18n.setLocale('zh-CN');
		assert.equal(hostPolicyLine(host), '程序：开启，镜像：关闭，项目：web、api');
		assert.deepEqual(hostPrivateAddress(host), { line: '无（tailscale0 没有地址）', address: null });
		assert.deepEqual(hostSharedNetworks(host), { networks: ['dd（10.0.0.0/24）：没有项目'] });
		assert.match(text(html()), /始终在线 是.*：0\.2\.23 → 0\.2\.24：已升级，操作人：Ada.*1 小时.*内存.*磁盘读写.*负载/);
		const total = { count: 1, active: 1, size: 2e9, reclaimable: 1e9 };
		const usage = { totals: { images: total, containers: total, volumes: total, build_cache: total }, images: [], volumes: [], containers: [], at: AT };
		const card = text(render(DiskUsageCard, { props: { usage } as never }).body);
		assert.match(card, /Docker 占用 8 GB，其中 4 GB 可以回收。检查时间：.*构建缓存.*用 docker image prune 、 docker builder prune 和 docker container prune 回收空间。/);
		assert.deepEqual(processColumns().map((column) => column.label).slice(0, 6), ['PID', '进程', '服务', '端口', '用户', '命令']);
		await i18n.setLocale('zh-TW');
		assert.match(text(html()), /永遠在線上 是.*操作者：Ada.*1 小時.*記憶體.*磁碟讀寫.*負載/);
	});

	test('the services: the load\'s order does not follow the language', async () => {
		const row = (id: string, project: string | null, extra = {}) => ({ id, name: id, source: 'owned', project_id: `p-${id}`, project_name: project, catalog_entry: id, gone_at: null, ...extra });
		const rows = [row('a', null), row('b', 'zeta'), row('c', 'alpha')] as never[];
		const order = () => sortHostServices(rows).map((item) => item.id);
		assert.deepEqual(order(), ['c', 'b', 'a']);
		await i18n.setLocale('zh-CN');
		assert.deepEqual(order(), ['c', 'b', 'a']);
		assert.equal(hostServicesSummary(rows), '3 个服务，来自 3 个项目');
		await i18n.setLocale('zh-TW');
		assert.equal(hostServicesSummary(rows), '3 個服務，來自 3 個專案');
	});

	test('the edge and the policy: a link\'s change, the lines and the refusals', async () => {
		setPageUrl('http://console.example/hosts/h1?tab=policy');
		const base = { edge: false, images: ['ghcr.io/a/*'], projects: [] };
		const change = { edge_from: false, edge_to: true, images_added: ['ghcr.io/b/*'], images_removed: [], projects_added: ['web', 'api'], projects_removed: [] };
		await i18n.setLocale('zh-CN');
		assert.equal(joinLines(changeLines(change, [])), '允许边缘。允许镜像 ghcr.io/b/*。只允许项目 web、api 部署到这里（此前有部署权限的项目都可以）');
		assert.deepEqual(stagedFromUrl(new URLSearchParams('policy.edge=off&policy.add_image=ghcr.io/a/*&policy.add_project=BAD!'), base), { values: base, dropped: ['BAD!'], already: ['边缘未允许', '已允许镜像 ghcr.io/a/*'] });
		assert.equal(imagePatternProblem('ghcr.io/a/*', base.images), '该规则已在列表中。');
		const edge = { enabled: false, available: false, status: 'off', detail: '', routes: 2, applied_at: null, config_hash: null };
		assert.match(text(render(HostEdgeSection, { props: { hostName: 'pi3', edge, policyHref: '?tab=policy' } as never }).body), /边缘.*关 .*关闭 2 条路由.*也可以 在上方的“主机策略”中允许边缘 。.*开启边缘/);
		const policy = parseHostPolicy({ managed: true, policy_hash: 'a'.repeat(64), ...base, apply: { state: 'rolled_back', started_at: AT, ends_by: AT, started_by: { id: 'u', name: 'Ada' }, change, finished_at: AT } });
		assert.ok(policy);
		const tab = () => text(render(PolicyTab, { props: { hostName: 'pi3', tab: { policy, message: null }, online: false } as never }).body);
		assert.match(tab(), /上次更改 .*已回滚 操作人：Ada，.*已回滚：agent 没有用新策略重新连接.*此主机可以运行的镜像.*还没有更改。/);
		await i18n.setLocale('zh-TW');
		assert.match(tab(), /上次變更 .*已還原 操作者：Ada，.*此主機可以執行的映像檔.*還沒有變更。/);
	});

	test('the config files: outcomes keep the host\'s token apart, and a secret file\'s keys', async () => {
		setPageUrl('http://console.example/hosts/h1?tab=files&files.name=env');
		const result = (outcome: string, reason: string | null = null) => ({ outcome, stage: 'health', reason, took_ms: 1 });
		await i18n.setLocale('zh-CN');
		assert.deepEqual(applyOutcomeMessage(3, result('rolled_back', 'not_connected')).parts, [{ text: '新文件失败（' }, { text: 'health: not_connected', mono: true }, { text: '）；已恢复之前的文件。' }]);
		assert.deepEqual(applyOutcomeMessage(3, result('succeeded')).parts, [{ text: '已应用 v3。' }]);
		assert.deepEqual(hostFileOutcomeBadge('rollback_failed'), { status: 'rollback_failed', text: '回滚失败' });
		assert.equal(hostFileOutcomeBadge('something_new').text, 'something new');
		assert.equal(versionText(null), '无');
		assert.equal(parseSecretChanges('{"set":{"A":""}}'), 'A：请输入值。');
		const editor = () => render(SecretFileEditor, { props: { orgId: 'o1', name: 'env', keys: [{ name: 'API_TOKEN', set: true }], latest: 2, message: 'The API is unavailable.' } }).body;
		assert.match(text(editor()), /值会加密保存，不会显示。.*API_TOKEN.*已设置.*添加键/);
		await i18n.setLocale('zh-TW');
		assert.match(text(editor()), /值會加密儲存，不會顯示。.*已設定.*新增鍵/);
		assert.deepEqual(applyOutcomeMessage(3, result('check_failed', 'bad_repo')).parts, [{ text: '檢查沒有通過該檔案：' }, { text: 'bad_repo', mono: true }]);
	});
});

describe('the organization page, in both Chinese scripts', () => {
	const AT = '2026-12-22T08:00:00Z';

	test('projects and members: roles, the empty text and the search', async () => {
		setPageUrl('http://console.example/orgs/o1');
		const projects = (items: unknown[], canAdmin = true) => text(render(OrgProjectsSection, { props: { projects: items, omitted: 2, truncated: false, message: null, canAdmin } as never }).body);
		const project = { id: 'p1', name: 'web', slug: 'web', role: 'admin', via: 'org', created_at: AT };
		assert.match(projects([]), /2 more rows left out\..*No projects yet\. Create one with New project\./);
		assert.match(projects([project]), /admin \(org\)/);
		const members = [
			{ user_id: 'u1', name: 'Ada', email: 'ada@example.com', role: 'owner', added_at: AT },
			{ user_id: 'u2', name: 'Bo', email: 'bo@example.com', role: 'member', added_at: AT }
		];
		const people = (canAdmin: boolean) => render(OrgMembersSection, { props: { orgId: 'o1', orgName: 'Acme', members, omitted: 0, truncated: false, canAdmin, canOwner: canAdmin, currentUserId: 'u1', message: null } as never }).body;
		assert.match(text(people(true)), /Role for bo@example\.com member/);
		await i18n.setLocale('zh-CN');
		assert.match(projects([]), /还没有项目。请用“新建项目”创建一个。/);
		assert.match(projects([], false), /还没有项目。你会看到你所属的项目和对这里所有人开放的项目。/);
		assert.match(projects([project]), /管理员（来自组织）/);
		assert.match(text(people(true)), /所有者.*bo@example\.com 的角色 成员 .*转让所有权 .*新的所有者/);
		assert.match(people(true), /name="role" value="member"|value="member"[^>]*name="role"/, 'the form still posts the role itself');
		assert.match(text(people(false)), /Bo 成员/);
		await i18n.setLocale('zh-TW');
		assert.match(projects([]), /還沒有專案。請用「新增專案」建立一個。/);
		assert.match(text(people(true)), /擁有者.*bo@example\.com 的角色 成員 .*轉移擁有權/);
	});

	test('settings: the retention text keeps its names, the domains and an Assign link that fits nothing', async () => {
		setPageUrl('http://console.example/orgs/o1?tab=settings&domains.assign=gone');
		const domain = { id: 'd1', name: 'example.com', status: 'lapsed', txt_name: '_x.example.com', txt_value: 'v', verified_at: null, last_check_at: AT, assignments: [{ project_id: 'p1', project_name: '', pattern: '*' }] };
		const domains = (message: string | null = null) => text(render(OrgDomainsSection, { props: { domains: [domain], omitted: 1, projects: [], message } as never }).body);
		const settings = () => text(render(OrgSettingsSection, { props: { org: { id: 'o1', name: 'Acme', role: 'owner' }, canOwner: true, message: null } as never }).body);
		assert.match(domains(), /This Assign link names a domain this organization no longer has, so nothing was staged\..*1 domain could not be read\..*Lapsed.*→ a project/);
		assert.match(settings(), /retention jobs \( ?timescaledb_information\.job_stats ?\), its worker limit \( ?timescaledb\.max_background_workers ?\), and/);
		await i18n.setLocale('zh-CN');
		assert.match(domains(), /这个分配链接指向的域名已不属于这个组织.*有 1 个域名无法读取。.*已失效.*验证时间.*→ 某个项目.*验证 .*分配 .*删除/);
		assert.ok(domains('The API is unavailable.').includes(messageText('The API is unavailable.')) && messageText('The API is unavailable.') !== 'The API is unavailable.');
		assert.match(settings(), /保留任务（ ?timescaledb_information\.job_stats ?）、它的 worker 数量上限（ ?timescaledb\.max_background_workers ?）.*删除组织/);
		const form = new FormData();
		form.append('project_id', 'x');
		form.append('pattern', '@');
		assert.deepEqual(assignmentsFromForm(form), { ok: false, message: '第 1 行：请选择项目。' });
		await i18n.setLocale('zh-TW');
		assert.match(domains(), /這個指派連結指向的網域已不屬於這個組織.*有 1 個網域無法讀取。.*→ 某個專案/);
		assert.match(settings(), /重新命名組織.*監控資料的保留.*刪除組織/);
	});
});

describe('the small pages, in both Chinese scripts', () => {
	const AT = '2026-12-22T08:00:00Z';
	const ID = '11111111-1111-4111-8111-111111111111';
	const step = (over: Partial<SetupStep>): SetupStep => ({
		id: over.step ?? 'host_access', step: 'host_access', project: null, host: null, state: 'proposed', error_code: null, message: null, level: 'deploy', pattern: null, images: [], projects: [], edge: false, snippet: null,
		can_run: true, reason: null, current_level: null, domain: null, name: null, rows: [], managed: true, adds: null, wide: [], edge_state: null, available: true, occupied: false, edge_starts: false, routes: null, ...over
	});
	const request = {
		state: 'pending', org_id: ID, org_name: 'Acme', projects: [{ key: 'web', project_id: null, name: 'web', slug: 'web' }], host: { id: ID, name: 'pi3', status: 'online', agent_version: '0.2.24' }, hosts: [],
		reason: 'note', expires_at: AT, steps: [step({ step: 'create_project', level: null }), step({ wide: ['ghcr.io/acme/*'], can_run: false, reason: 'the host is offline' })]
	};
	const show = (page: unknown, data: object, form: unknown = null) => text(render(page as never, { props: { data: { ...SHELL, ...data }, form } as never }).body);

	test('a setup request: whole sentences for each access level, and the page', async () => {
		const given = (level: string) => stepSentence(step({ level }), request as never);
		const now = (current_level: string | null) => stepFacts(step({ current_level }), request as never)[0];
		assert.deepEqual([given('deploy'), given('metrics')], ['Let project “web” deploy to host “pi3”', 'Let project “web” see host “pi3”']);
		assert.deepEqual([now('deploy'), now('metrics'), now(null)], ['Now: Deploy access.', 'Now: Metrics access.', 'Now: no access.']);
		setPageUrl('http://console.example/setup/x');
		const page = () => show(SetupPage, { view: 'form', request, message: null });
		await i18n.setLocale('zh-CN');
		assert.deepEqual([given('deploy'), given('metrics'), now('metrics')], ['让项目“web”部署到主机“pi3”', '让项目“web”查看主机“pi3”', '当前：监控权限。']);
		assert.equal(stepResult(step({ state: 'failed', message: 'host offline' })), '失败：host offline');
		assert.match(page(), /在组织“Acme”中创建项目“web” .*AI agent 提出了这个请求.*低 · 新项目 .*批准后会做什么 .*一个空项目.*现在无法运行：the host is offline。.*ghcr\.io\/acme\/\* 含有通配符.*创建项目 .*拒绝/);
		await i18n.setLocale('zh-TW');
		assert.match(page(), /在組織「Acme」中建立專案「web」 .*低 · 新專案 .*核准後會做什麼 .*建立專案 .*拒絕/);
		assert.match(wideWarning('ghcr.io/x'), /^ghcr\.io\/x 沒有指明擁有者/);

		// The host's edge (api-v1 v1.111).
		const routes = [{ hostname: 'www.acme.dev', path_prefix: '/', project_id: ID, project: 'Blog', entry: 'site' }];
		const edge = { ...request, projects: [{ key: 'web', project_id: ID, name: 'web', slug: 'web' }], steps: [step({ step: 'host_edge', level: null, routes })] };
		const edgePage = () => show(SetupPage, { view: 'form', request: edge, message: null });
		assert.match(edgePage(), /開啟主機「pi3」上的邊緣 .*中 · 主機邊緣 .*這台主機的邊緣開關：開啟。.*啟動邊緣 .*直到有人關閉 .*這些位址會在主機「pi3」上線 .*專案「Blog」，項目「site」 .*開啟邊緣 .*拒絕/);
		await i18n.setLocale('zh-CN');
		assert.match(edgePage(), /开启主机“pi3”上的边缘 .*中 · 主机边缘 .*这台主机的边缘开关：开启。.*启动边缘 .*直到有人关闭 .*这些地址会在主机“pi3”上线 .*项目“Blog”，条目“site” .*开启边缘 .*拒绝/);
		await i18n.setLocale('zh-TW');

		// Several projects in one request (api-v1 v1.100).
		const slugs = ['web', 'api'];
		const several = {
			...request, projects: slugs.map((slug) => ({ key: slug, project_id: null, name: slug.toUpperCase(), slug })),
			steps: [
				...slugs.map((slug) => step({ id: `create_project:${slug}`, step: 'create_project', project: slug, level: null })),
				...slugs.map((slug) => step({ id: `host_access:${slug}`, project: slug })),
				...slugs.map((slug) => step({ id: `domain:${slug}`, step: 'domain', project: slug, level: null, domain: 'acme.dev', name: `${slug}.acme.dev` })),
				step({ id: 'host_policy', step: 'host_policy', level: null, projects: slugs })
			]
		};
		const group = () => show(SetupPage, { view: 'form', request: several, message: null });
		assert.match(group(), /2 個專案在主機「pi3」上的 7 項變更 .*在組織「Acme」中建立 2 個專案 .*專案「WEB」（web） .*讓 2 個專案部署到主機「pi3」 .*指派 acme\.dev 下的 2 個名稱 .*api\.acme\.dev，指派給專案「API」（api） .*變更主機「pi3」的政策 .*專案 web .*專案 api .*核准 7 項變更/);
		await i18n.setLocale('zh-CN');
		assert.match(group(), /2 个项目在主机“pi3”上的 7 项更改 .*在组织“Acme”中创建 2 个项目 .*让 2 个项目部署到主机“pi3” .*分配 acme\.dev 下的 2 个名称 .*api\.acme\.dev，分配给项目“API”（api） .*更改主机“pi3”的策略/);
	});

	test('open requests, a value to fill and its refusals', async () => {
		setPageUrl('http://console.example/requests');
		const row = { type: 'value', handle: 'a'.repeat(64), project_id: ID, project_name: 'Lab', subject: 'app.API_KEY', expires_at: AT, created_at: AT };
		const fill = { request_id: 'r', project_id: ID, project_name: 'Lab', set: '@web', key: 'API_KEY', values: [{ key: 'API_KEY', plain: false, replace: true, generate: null }], state: 'pending', expires_at: AT, reason: '', replace: true, entry: 'web', generate: null };
		const pair = { ...fill, set: 'r2', key: '', entry: '', replace: false, values: [{ key: 'S3_ID', plain: true, replace: false, generate: null }, { key: 'S3_SECRET', plain: false, replace: false, generate: null }] };
		await i18n.setLocale('zh-CN');
		assert.match(show(RequestsPage, { requests: [row], message: null }), /待处理的请求.*环境变量值 ?Lab 的 app\.API_KEY/);
		assert.match(show(FillPage, { view: 'form', request: fill, message: null }), /替换 API_KEY 的值.*条目 web .*保存会替换当前的值.*替换值 .*拒绝/);
		assert.match(show(FillPage, { view: 'form', request: pair, message: null }), /输入 2 个值.*1 个密钥值，1 个普通值.*2 个新的值.*S3_ID .*普通，不隐藏.*S3_SECRET .*密钥，加密存储.*保存 2 个值 .*拒绝/);
		assert.match(show(FillPage, { view: 'expired', request: null, message: null }), /这个请求已过期。/);
		assert.match(show(FillPage, { view: 'error', request: null, message: 'The API returned an unexpected response.' }), new RegExp(zhCN.api_unexpected));
		assert.deepEqual(fillBody('value', '', ''), { ok: false, message: '请输入值，或选择“生成”。' });
		await i18n.setLocale('zh-TW');
		assert.match(show(RequestsPage, { requests: [], message: null }), /沒有待處理的請求。當 AI agent 向你請求值/);
		assert.match(show(FillPage, { view: 'form', request: pair, message: null }), /輸入 2 個值.*1 個金鑰值，1 個一般值.*S3_ID .*一般，不隱藏.*S3_SECRET .*金鑰，加密儲存.*儲存 2 個值 .*拒絕/);
		assert.deepEqual(fillBody('value', '', ''), { ok: false, message: '請輸入值，或選擇「產生」。' });
	});

	test('email notifications: the switch, and a server that sends none', async () => {
		setPageUrl('http://console.example/account/emails');
		const emails = (available: boolean, on: boolean) => show(EmailsPage, { user: { email: 'a@example.com' }, problemEmails: { available, on } });
		assert.match(emails(true, true), /Email notifications.*Sent to a@example\.com\..*Host problems.*goes offline/);
		assert.match(emails(false, true), /This server does not send emails about host problems\./);
		assert.doesNotMatch(emails(false, true), /Sent to/);
		await i18n.setLocale('zh-CN');
		assert.match(emails(true, false), /邮件通知.*发送到 a@example\.com。.*主机问题.*离线、内存不足或磁盘空间不足/);
		await i18n.setLocale('zh-TW');
		assert.match(emails(true, false), /電子郵件通知.*寄送到 a@example\.com。.*主機問題.*關閉警示/);
	});

	test('consent, an invite, projects and passkeys', async () => {
		setPageUrl('http://console.example/oauth/consent');
		const ask = { id: 'r', client: { name: 'Claude', verified: true }, redirect_host: 'claude.ai', projects_count: 3, remembered: false };
		const status = { passkeys: [{ id: ID, name: 'Phone', created_at: AT, last_used_at: null }], events: [{ at: AT, action: 'passkey.check', name: 'Phone', ok: false }], checked_until: null, can_add: 'check', removal: { requested_at: AT, effective_at: AT } };
		const project = { id: ID, name: 'web', slug: 'web', role: 'viewer', via: 'org', org_id: null, created_at: AT };
		const projects = () => show(ProjectsPage, { projects: [project], omitted: 1, truncated: false, message: null, projectOrgs: [], askOrgAdmin: true });
		assert.match(projects(), /Ask an org admin to create a project\..*1 more row left out\..*viewer \(org\)/);
		assert.equal(passkeyName(' '), 'Passkey');
		await i18n.setLocale('zh-CN');
		assert.match(show(ConsentPage, { request: ask, message: null }), /要允许访问吗？.*Claude 想以你的身份使用 Deploybot。.*在你的 3 个项目中/);
		assert.match(show(ConsentPage, { request: null, message: en.grant_expired, user: null }), /无法使用这个请求.*这个登录请求已过期或已使用过。/);
		assert.match(show(InvitePage, { view: 'join', projectName: 'Lab', projectId: null, role: 'viewer', message: null }), /要加入 Lab 吗？.*你将以查看者的身份加入。.*加入/);
		assert.match(show(InvitePage, { view: 'member', projectName: 'Lab', projectId: ID, role: null, message: null }), /你已经是 Lab 的成员。/);
		assert.match(projects(), /请让组织管理员创建项目。.*查看者（来自组织）/);
		assert.match(show(PasskeysPage, { status, message: null }), /你的所有通行密钥将于 .* 移除。如果不是你本人操作，请取消。.*通行密钥验证失败（Phone）/);
		assert.equal(passkeyName(' '), '通行密钥');
		await i18n.setLocale('zh-TW');
		assert.match(show(InvitePage, { view: 'invalid', projectName: null, projectId: null, role: null, message: null }), /這個邀請連結無效、已過期或已使用過。.*返回專案清單/);
		assert.match(projects(), /請讓組織管理員建立專案。.*檢視者（來自組織）/);
		assert.equal(eventText({ at: AT, action: 'passkey.add', name: '', ok: true }), '已新增通行金鑰');
		assert.equal(eventText({ at: AT, action: 'passkey.other', name: 'x', ok: true }), 'passkey.other');
	});
});

describe('the first visit follows the browser\'s language', () => {
	const KEY = 'deploybot_locale';
	async function firstVisit(languages: string[], saved: string | null = null): Promise<string> {
		const before = [Object.getOwnPropertyDescriptor(globalThis, 'navigator'), Object.getOwnPropertyDescriptor(globalThis, 'localStorage')] as const;
		const store = new Map(saved ? [[KEY, saved]] : []);
		Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { languages, language: languages[0] } });
		Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => void store.set(key, value) } });
		try {
			await i18n.start();
			assert.equal(store.get(KEY) ?? null, saved, 'the browser\'s language is not saved as a choice');
			return i18n.locale;
		} finally {
			for (const [index, name] of (['navigator', 'localStorage'] as const).entries()) {
				const old = before[index];
				if (old) Object.defineProperty(globalThis, name, old);
				else delete (globalThis as Record<string, unknown>)[name];
			}
		}
	}

	test('Chinese by script, English for a language the console does not have', async () => {
		for (const tag of ['zh-CN', 'zh', 'zh-SG', 'zh-Hans-HK']) assert.equal(await firstVisit([tag]), 'zh-CN', tag);
		for (const tag of ['zh-TW', 'zh-HK', 'zh-Hant']) assert.equal(await firstVisit([tag]), 'zh-TW', tag);
		for (const tag of ['en-US', 'en-NZ', 'fr-FR', 'ja']) assert.equal(await firstVisit([tag]), 'en', tag);
	});

	test('a choice made here wins over the browser', async () => {
		assert.equal(await firstVisit(['zh-CN'], 'en'), 'en');
		assert.equal(await firstVisit(['en-US'], 'zh-TW'), 'zh-TW');
	});
});

// console/docs/i18n-terms.md, "One name for the assistant".
test('every AI chat is called Assistant, in the console and on the demo page', () => {
	const other = /\b(support|deploy|help|AI) chat\b|\b(support|deploy) (agent|assistant|bot)\b|\bchatbot\b|(支持|支援|客服|部署)(聊天|对话|對話|助手|助理|机器人|機器人)|智能助手|智慧助理/i;
	const texts = ['../src/lib/i18n/', '../../demo/web/src/lib/i18n/', '../../demo/web/src/lib/ask/'].flatMap((dir) => {
		const folder = new URL(dir, import.meta.url);
		return readdirSync(folder, { recursive: true, encoding: 'utf8' }).filter((name) => name.endsWith('.ts')).map((name) => new URL(name, folder));
	});
	assert.ok(texts.length > 20);
	for (const file of texts) {
		for (const line of readFileSync(file, 'utf8').split('\n')) {
			if (/^\s*(\/\/|\*|\/\*)/.test(line)) continue;
			// Only the words: a key may keep its code name.
			assert.doesNotMatch(line.replace(/^\s*\w+:/, ''), other, `${file.pathname}: ${line.trim()}`);
		}
	}
});
