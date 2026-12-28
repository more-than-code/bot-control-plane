import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { i18n } from '../src/lib/i18n.ts';
import { parseMe } from '../src/lib/shape.ts';
import { acceptedMcpUrl } from '../src/lib/validate.ts';
import AppsPage from '../src/routes/account/apps/+page.svelte';
import ProjectsPage from '../src/routes/projects/+page.svelte';
import { PROJECT, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const MCP = 'https://mcp.example/mcp';
const EMPTY = {
	orgs: [{ id: 'o1', name: 'Lab org' }],
	projects: [] as unknown[],
	omitted: 0,
	truncated: false,
	message: null as string | null,
	projectOrgs: [{ id: 'o1', name: 'Lab org' }],
	askOrgAdmin: false,
	mcpUrl: MCP as string | null | undefined,
	problemEmails: { available: true, on: true }
};

function projects(change: Partial<typeof EMPTY> = {}): string {
	setPageUrl('http://console.example/projects');
	return render(ProjectsPage, { props: { data: { ...EMPTY, ...change }, form: null } as never }).body.replace(/<!--[\s\S]*?-->/g, '');
}

describe('/projects for a person with no projects (docs/spec-new-user-page.md)', () => {
	test('shows the first steps, the agent part and the tips instead of the empty table', () => {
		const html = projects();
		assert.match(html, /Welcome to Deploybot[\s\S]*Create a project[\s\S]*New project[\s\S]*Connect a server[\s\S]*Deploy your app/);
		assert.match(html, /Or ask your AI agent to do it/);
		assert.ok(html.includes(`>${MCP}</code>`));
		assert.ok(html.includes(`>claude mcp add --transport http deploybot ${MCP}</code>`));
		assert.equal(html.match(/data-slot="copy-button"/g)?.length, 5);
		assert.match(html, /Joining a team\?[\s\S]*href="\/account\/emails"[\s\S]*href="\/account\/passkeys"[\s\S]*href="https:\/\/deploybot\.dev\/docs"[\s\S]*mailto:support@deploybot\.dev/);
		assert.doesNotMatch(html, /No projects yet|<table/);
	});

	test('a project, a failed read, left-out rows or a cut list keep the list', () => {
		for (const change of [{ projects: [PROJECT] }, { message: 'The API is not reachable.' }, { omitted: 1 }, { truncated: true }]) {
			const html = projects(change);
			assert.doesNotMatch(html, /Welcome to Deploybot/, JSON.stringify(change));
			assert.match(html, /<h1 id="projects-heading"/);
		}
	});

	test('someone who may not create a project is told who to ask', () => {
		const html = projects({ askOrgAdmin: true, projectOrgs: [] });
		assert.match(html, /Welcome to Deploybot[\s\S]*Ask an org admin to create a project\./);
		assert.doesNotMatch(html, /New project/);
	});

	test('no MCP address hides the agent part, and no problem emails hides that tip', () => {
		for (const mcpUrl of [null, undefined]) {
			const html = projects({ mcpUrl, problemEmails: { available: false, on: true } });
			assert.match(html, /Welcome to Deploybot/);
			assert.doesNotMatch(html, /Or ask your AI agent|claude mcp add|account\/emails/);
		}
	});

	test('source: a link that fills in New organization still has its dialog, without a button', () => {
		const page = readFileSync(new URL('../src/routes/projects/+page.svelte', import.meta.url), 'utf8');
		assert.match(page, /<Welcome [\s\S]*<NewOrganization [^>]*ownResult showTrigger=\{false\} draft=\{orgDraft\} \/>\s*\{:else\}/);
		assert.doesNotMatch(projects(), /New organization/);
	});

	test('is in Simplified and Traditional Chinese', async () => {
		try {
			await i18n.setLocale('zh-CN');
			assert.match(projects(), /欢迎使用 Deploybot[\s\S]*新建项目[\s\S]*用 Deploybot 部署我的容器镜像。/);
			await i18n.setLocale('zh-TW');
			assert.match(projects(), /歡迎使用 Deploybot[\s\S]*新增專案[\s\S]*用 Deploybot 部署我的容器映像檔。/);
		} finally {
			await i18n.setLocale('en');
		}
	});
});

test('Connected apps always shows how to connect an agent, when the server has an MCP address', () => {
	setPageUrl('http://console.example/account/apps');
	const show = (data: object) => render(AppsPage, { props: { data, form: null } as never }).body;
	const html = show({ grants: [], message: null, mcpUrl: MCP });
	assert.match(html, /Connect your AI agent[\s\S]*No connected apps\./);
	assert.doesNotMatch(show({ grants: [], message: null, mcpUrl: null }), /AI agent/);
});

test('the MCP address is https, or http on loopback, with nothing a shell could misread (api-v1 v1.108)', () => {
	const me = (mcp_url: unknown) => parseMe({ user: USER, projects: [], orgs: [], mcp_url })?.mcpUrl;
	for (const ok of [MCP, 'https://mcp.example:8443/mcp', 'http://localhost:8091/mcp', 'http://127.0.0.1:8091/mcp']) assert.equal(me(ok), ok);
	const bad = ['', undefined, null, 42, 'http://mcp.example/mcp', 'wss://mcp.example/mcp', 'javascript:alert(1)', 'https://u:p@mcp.example/mcp', 'https://mcp.example/mcp?a=1', 'https://mcp.example/$(id)', 'https://mcp.example/`id`', 'https://mcp.example/a;id', 'https://mcp.example/a b', "https://mcp.example/'", 'https://mcp.example/a&b', 'https://mcp.example/a|b'];
	for (const value of bad) assert.equal(me(value), null, String(value));
	assert.equal(acceptedMcpUrl('https://mcp.example/\u202Emcp'), null);
});
