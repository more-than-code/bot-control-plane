import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { isRedirect } from '@sveltejs/kit';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import { latestRelease, parseChangelog, releaseAnchor, type Release } from '@more-than-code/product-kit-web/release-notes';
import { agentUpdateTooltip } from '../src/lib/agent-upgrade.ts';

const agentUpdateText = (latest: string) => agentUpdateTooltip(latest, 'view');
import { parseHost } from '../src/lib/shape.ts';
import { changelogReleases, latestVersion } from '../src/lib/changelog-entries.ts';
import AgentVersion from '../src/lib/components/AgentVersion.svelte';
import { load as layoutLoad } from '../src/routes/+layout.ts';
import RootLayout from '../src/routes/+layout.svelte';
import { load as whatsNewLoad } from '../src/routes/whats-new/+page.ts';
import WhatsNewPage from '../src/routes/whats-new/+page.svelte';
import { installFetch, meEnvelope, runLayoutLoad, runPageLoad, USER } from './harness.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

// spec-update-awareness §2.4, §2.5 and §6 (console).

const CHANGELOG = readFileSync(new URL('../../CHANGELOG.md', import.meta.url), 'utf8');
const PACKAGE = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')) as { version: string };
const strip = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '');

describe('changelog', () => {
	test('the newest CHANGELOG.md release is the console package version (§5 item 1)', () => {
		const releases = parseChangelog(CHANGELOG);
		assert.ok(releases.length >= 2);
		assert.equal(latestRelease(releases)?.version, PACKAGE.version);
		assert.equal(latestVersion(), PACKAGE.version);
		assert.deepEqual(changelogReleases(), releases);
	});

	// The kit parser (web/v0.12.0) reads every existing entry the same as the Go side; an "## Unreleased" first is
	// shown but is not the latest release.
	test('an Unreleased section is kept first and skipped as the latest release', () => {
		const releases = parseChangelog('# Changelog\n\n## Unreleased\n- Merged.\n\n## v1.10.0 — 2026-11-20\n- New `tool`.\n');
		assert.deepEqual(
			releases.map((r: Release) => [r.version, r.date ?? '', r.changes.length]),
			[
				['unreleased', '', 1],
				['1.10.0', '2026-11-20', 1]
			]
		);
		assert.equal(latestRelease(releases)?.version, '1.10.0');
	});

	test('no markdown library, no {@html}, no localStorage', () => {
		for (const file of ['src/lib/changelog-entries.ts', 'src/routes/whats-new/+page.svelte', 'src/routes/+layout.svelte']) {
			const source = readFileSync(new URL(`../${file}`, import.meta.url), 'utf8');
			assert.equal(source.includes('{@html'), false, file);
			assert.equal(source.includes('localStorage'), false, file);
			assert.equal(/from ['"](marked|markdown-it|mdsvex|remark)/.test(source), false, file);
		}
	});
});

describe('/whats-new', () => {
	test('a signed-out visitor is sent to sign-in', async () => {
		{
			await assert.rejects(
				async () => runPageLoad(whatsNewLoad, { url: 'http://console.example/whats-new', user: null }),
				(err: unknown) => isRedirect(err) && err.status === 303 && err.location.startsWith('/signin')
			);
		}
	});

	test('renders every release, newest first, with inline code as <code>', async () => {
		{
			const data = (await runPageLoad(whatsNewLoad, { url: 'http://console.example/whats-new' })) as { releases: Release[] };
			assert.deepEqual(data.releases, parseChangelog(CHANGELOG));
			setPageUrl('http://console.example/whats-new');
			const html = strip(render(WhatsNewPage, { props: { data } as never }).body);
			assert.match(html, /<h1[^>]*>What's new<\/h1>/);
			let last = -1;
			for (const release of data.releases) {
				const at = html.indexOf(`id="${releaseAnchor(release.version)}"`);
				assert.ok(at > last, release.version);
				last = at;
				assert.equal(html.includes(release.date ?? ''), true);
			}
			assert.match(html, /<code[^>]*>whats_new<\/code>/);
			const dated = data.releases.find((release) => release.date);
			assert.match(html, new RegExp(`<time datetime="${dated?.date}">${dated?.date}</time>`));
			assert.match(html, /<span aria-hidden="true">·<\/span>/);
		}
	});
});

// spec-header-org-project-bell §3.2 and §4 option B: the dot moved to the bell; the cookie is imported once.
describe('What\'s new moves to the bell', () => {
	const latest = latestVersion() as string;
	test('the layout load passes the version only, no unseen flag, and imports no retired cookie (spec §12 A6)', async () => {
		const calls = installFetch(() => meEnvelope());
		const data = (await runLayoutLoad(layoutLoad as never, 'http://console.example/projects')) as { whatsNew: { version: string | null } | null };
		assert.deepEqual(data.whatsNew, { version: latest });
		assert.deepEqual(calls.map((call) => call.url.pathname), ['/v1/me']);
	});

	test('the account menu has a plain What\'s new item and no dot', () => {
		setPageUrl('http://console.example/projects');
		setRouteId('/projects');
		const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
		const user = { id: USER.id, name: USER.name, email: USER.email, avatarUrl: null };
		const html = render(RootLayout, {
			props: { children, data: { user, orgs: [], projects: [], timeZone: 'UTC', whatsNew: { version: latest } } }
		}).body;
		assert.equal(html.includes('data-unseen-dot'), false);
		assert.equal(html.includes('(new release)'), false);
		const layout = readFileSync(new URL('../src/routes/+layout.svelte', import.meta.url), 'utf8');
		assert.match(layout, /href: '\/whats-new'/);
		assert.match(layout, /label: t\('shell_whats_new'\)/);
		assert.match(layout, /meta: data\.whatsNew\.version \? `v\$\{data\.whatsNew\.version\}` : undefined/);
		assert.doesNotMatch(layout, /data-unseen-dot|SEEN_VERSION_COOKIE|unseen/);
		const shell = readFileSync(new URL('../src/routes/+layout.ts', import.meta.url), 'utf8');
		assert.doesNotMatch(shell, /hasUnseenRelease|unseen|bot_seen_version/);
	});

	test('/whats-new no longer stores a cookie and anchors each release for the bell', () => {
		const page = readFileSync(new URL('../src/routes/whats-new/+page.svelte', import.meta.url), 'utf8');
		assert.doesNotMatch(page, /rememberSeenVersion|document\.cookie/);
		// The kit's ReleaseList gives each release the id v0.2.56 (releaseAnchor), which the bell links to.
		assert.match(page, /<ReleaseList releases=\{data\.releases\}/);
	});
});

describe('agent update hint (api-v1 v1.34)', () => {
	const raw = {
		id: '00000000-0000-4000-8000-0000000000aa',
		org_id: '00000000-0000-4000-8000-0000000000a0',
		name: 'pi1',
		node_type: 'pi',
		os: 'linux',
		arch: 'arm64',
		always_on: true,
		agent_version: '0.2.9',
		status: 'online',
		last_seen_at: null,
		enrolled_at: '2026-11-01T00:00:00Z',
		revoked_at: null,
		access_level: 'deploy',
		programs: null
	};

	test('parseHost reads latest_agent_version and update_available as a hint', () => {
		const set = parseHost({ ...raw, latest_agent_version: '0.2.10', update_available: true });
		assert.equal(set?.latest_agent_version, '0.2.10');
		assert.equal(set?.update_available, true);
		const current = parseHost({ ...raw, agent_version: '0.2.10', latest_agent_version: '0.2.10', update_available: false });
		assert.equal(current?.update_available, false);
		const unset = parseHost({ ...raw, latest_agent_version: null, update_available: false });
		assert.equal(unset?.latest_agent_version, null);
		assert.equal(unset?.update_available, false);
		// An older API, or an odd value: the host stays, with no hint.
		const old = parseHost(raw);
		assert.equal(old?.latest_agent_version, null);
		assert.equal(old?.update_available, false);
		const odd = parseHost({ ...raw, latest_agent_version: '<b>1</b>', update_available: true });
		assert.equal(odd?.id, raw.id);
		assert.equal(odd?.update_available, false);
		assert.equal(parseHost({ ...raw, latest_agent_version: '0.2.10', update_available: 'yes' })?.update_available, false);
	});

	test('the badge shows only for update_available, with the latest version in its tooltip text', () => {
		const shown = render(AgentVersion, { props: { host: { agent_version: '0.2.9', latest_agent_version: '0.2.10', update_available: true } } }).body;
		assert.match(shown, /data-agent-update="0.2.10"/);
		assert.equal(shown.includes('Update available'), true);
		assert.equal(shown.includes(agentUpdateText('0.2.10')), true);
		// A button trigger (tap toggles it), described once by the sr-only text.
		assert.match(shown, /<button[^>]*aria-describedby="([^"]+)"[^>]*data-agent-update="0.2.10"/);
		const describedBy = /aria-describedby="([^"]+)"/.exec(shown)?.[1];
		assert.match(shown, new RegExp(`<span id="${describedBy}" class="sr-only">${agentUpdateText('0.2.10').replace(/\./g, '\\.')}</span>`));
		assert.equal(shown.split(agentUpdateText('0.2.10')).length - 1, 1);
		assert.equal(agentUpdateText('0.2.10').includes('0.2.10'), true);
		const none = render(AgentVersion, { props: { host: { agent_version: '0.2.10', latest_agent_version: '0.2.10', update_available: false } } }).body;
		assert.equal(none.includes('Update available'), false);
		assert.equal(none.includes('0.2.10'), true);
		const missing = render(AgentVersion, { props: { host: { agent_version: null } } }).body;
		assert.equal(missing.includes('n/a'), true);
		assert.equal(missing.includes('Update available'), false);
	});

	test('a revoked host the API marks update_available false shows no Update available', () => {
		const revoked = parseHost({ ...raw, status: 'revoked', revoked_at: '2026-11-10T00:00:00Z', latest_agent_version: '0.2.10', update_available: false });
		assert.equal(revoked?.status, 'revoked');
		assert.equal(revoked?.latest_agent_version, '0.2.10');
		assert.equal(revoked?.update_available, false);
		const html = render(AgentVersion, { props: { host: revoked! } }).body;
		assert.equal(html.includes('Update available'), false);
		assert.equal(html.includes('data-agent-update'), false);
		assert.equal(html.includes('0.2.9'), true);
	});

	test('all three host views use AgentVersion beside the agent version', () => {
		for (const file of ['src/routes/projects/[id]/HostsSection.svelte', 'src/routes/orgs/[id]/OrgHostsSection.svelte', 'src/routes/hosts/[id]/OverviewTab.svelte']) {
			const source = readFileSync(new URL(`../${file}`, import.meta.url), 'utf8');
			// api-v1 v1.48: with the caller's upgrade right (and icon-only in the tables).
			assert.match(source, /<AgentVersion \{host\} [^>]*canUpgrade[^>]*\/>/, file);
			assert.equal(source.includes("host.agent_version ?? 'n/a'"), false, file);
		}
	});
});
