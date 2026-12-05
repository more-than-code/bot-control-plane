import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, before, describe, test } from 'node:test';
import { isActionFailure, isHttpError, isRedirect } from '@sveltejs/kit';
import { load as layoutLoad } from '../src/routes/+layout.ts';
import { load as signInLoad } from '../src/routes/signin/+page.ts';
import { signinActions, signoutActions } from '../src/lib/actions/session.ts';
import { actions as deviceActions, load as deviceLoad } from '../src/lib/device-page.ts';
import { load as projectsLoad } from '../src/routes/projects/+page.ts';
import { actions as projectActions, load as projectLoad } from '../src/lib/project-page.ts';
import { buttonVariants } from '../src/lib/components/ui/button/index.ts';
import { cn } from '../src/lib/utils.ts';
import { actions as hostActions } from '../src/lib/host-page.ts';
import { containsToken, envelope, fakeEvent, installFetch, meEnvelope, ORG, PROJECT, TOKEN, USER, runClientAction, runLayoutLoad, runPageLoad } from './harness.ts';
import { imageCatalogEntry, programCatalogEntry } from './copies.ts';

const originalFetch = globalThis.fetch;

function pageData<T>(value: T): Exclude<T, void | undefined | null> {
	if (value == null) assert.fail('missing page data');
	return value as Exclude<T, void | undefined | null>;
}
const STATE = 'oauth-state-0123456789abcdef';
const HOST_ID = '00000000-0000-4000-8000-0000000000aa';
const SERVICE_ID = '00000000-0000-4000-8000-0000000000bb';
const CHECK_ID = '00000000-0000-4000-8000-0000000000cc';

describe('auth routes', { concurrency: false }, () => {
	before(() => {
	});

	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('sign-in posts /auth/signin with the safe next and the CSRF header, then goes to the https authorize URL', async () => {
		const calls = installFetch(() => envelope({ authorize_url: 'https://accounts.google.com/o/oauth2/v2/auth?state=s' }));
		const result = await runClientAction(signinActions, 'default', { url: 'http://console.example/signin?/', form: { next: '//evil.com' } });
		assert.deepEqual(result, { type: 'redirect', status: 303, location: 'https://accounts.google.com/o/oauth2/v2/auth?state=s' });
		assert.equal(calls.length, 1);
		assert.equal(calls[0].method, 'POST');
		assert.equal(calls[0].url.href, 'http://console.example/auth/signin');
		assert.equal(calls[0].headers.get('x-deploybot-console'), '1');
		assert.equal(calls[0].authorization, null);
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { next: '/projects' });

		// The form's next, else the page's ?next=.
		const fromQuery = installFetch(() => envelope({ authorize_url: 'https://accounts.google.com/x' }));
		await runClientAction(signinActions, 'default', { url: 'http://console.example/signin?next=%2Fhosts%2Fh1&/', form: { next: '' } });
		assert.deepEqual(JSON.parse(fromQuery[0].body ?? ''), { next: '/hosts/h1' });
	});

	test('sign-in refuses a non-https authorize URL and shows the API refusal', async () => {
		for (const url of ['http://accounts.google.com/x', 'javascript:alert(1)', null]) {
			installFetch(() => envelope({ authorize_url: url }));
			const refused = await runClientAction(signinActions, 'default', { url: 'http://console.example/signin?/', form: { next: '/projects' } });
			assert.deepEqual(refused, { type: 'failure', status: 502, data: { message: 'Sign-in could not start.', next: '/projects' } });
		}
		installFetch(() => envelope(null, 503, 'unavailable', 'Sign-in is temporarily unavailable.'));
		const down = await runClientAction(signinActions, 'default', { url: 'http://console.example/signin?/', form: { next: '/projects' } });
		assert.deepEqual(down, { type: 'failure', status: 503, data: { message: 'Sign-in is temporarily unavailable.', next: '/projects' } });
	});

	test('a signed-in visitor skips the sign-in page and goes to the safe next path', async () => {
		for (const [url, location] of [
			['http://console.example/signin?next=%2Fhosts%2Fh1', '/hosts/h1'],
			['http://console.example/signin?next=//evil.com', '/projects']
		] as const) {
			await assert.rejects(Promise.resolve(runPageLoad(signInLoad as never, { url })), (err: unknown) => isRedirect(err) && err.location === location);
		}
	});

	test('sign-out posts /auth/signout with the CSRF header and goes to /signin, also when the call fails', async () => {
		const calls = installFetch(() => envelope(null));
		assert.deepEqual(await runClientAction(signoutActions, 'default', { url: 'http://console.example/signout' }), {
			type: 'redirect',
			status: 303,
			location: '/signin'
		});
		assert.equal(calls[0].method, 'POST');
		assert.equal(calls[0].url.href, 'http://console.example/auth/signout');
		assert.equal(calls[0].headers.get('x-deploybot-console'), '1');
		installFetch(() => {
			throw new Error('down');
		});
		assert.deepEqual(await runClientAction(signoutActions, 'default', { url: 'http://console.example/signout' }), {
			type: 'redirect',
			status: 303,
			location: '/signin'
		});
	});

	test('page data never includes the session token', async () => {
		installFetch(() => meEnvelope());
		const layoutData = pageData(await runLayoutLoad(layoutLoad as never, 'http://console.example/projects')) as { user: { name: string } | null };
		assert.equal(layoutData.user?.name, 'Ada');
		assert.equal('email' in (layoutData.user ?? {}), false);
		assert.equal(containsToken(layoutData), false);

		const signInData = pageData(await runPageLoad(signInLoad as never, { url: 'http://console.example/signin?next=//evil.com', user: null })) as { next: string };
		assert.equal(signInData.next, '/projects');
		assert.equal(containsToken(signInData), false);

		installFetch((call) => {
			if (call.url.pathname === '/v1/projects') {
				return envelope({
					items: [{ ...PROJECT, name: 'Lab', token: TOKEN, install_command: `sudo ${TOKEN}` }],
					next_cursor: null
				});
			}
			return envelope(null, 500, 'error', 'unexpected');
		});
		// The browser load never holds the token; the API answer is still shown as parsed fields only.
		const listed = await runPageLoad(projectsLoad, { url: 'http://console.example/projects', projects: [PROJECT] });
		assert.ok(listed);
		assert.equal(listed.projects[0]?.name, 'Lab');
		assert.equal(containsToken(listed), false);
	});

	test('a lower payload role hides admin fetches, and a row without health checks does not crash the services page', async () => {
		const calls = installFetch((call) => {
			if (call.url.pathname === `/v1/projects/${PROJECT.id}`) return envelope({ ...PROJECT, role: 'viewer' });
			if (call.url.pathname.endsWith('/hosts')) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname.endsWith('/members')) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname.endsWith('/join-tokens')) return envelope({ items: [], next_cursor: null });
			return envelope(null, 404, 'not_found', 'missing');
		});
		const detail = pageData(await projectLoad(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}?tab=tokens`,
				session: TOKEN,
				user: USER,
				projects: [{ ...PROJECT, role: 'owner' }],
				params: { id: PROJECT.id }
			}).event as never
		));
		assert.equal(detail.canAdmin, false);
		assert.equal(detail.tab, 'hosts');
		assert.equal(calls.some((call) => call.url.pathname.endsWith('/join-tokens')), false);
		assert.equal(containsToken(detail), false);

		installFetch((call) => {
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/services`) {
				return envelope({
					items: [
						{
							id: SERVICE_ID,
							host_id: HOST_ID,
							name: 'api',
							source: 'owned',
							catalog_entry: 'api',
							kind: 'process',
							ports: [8080],
							health: null,
							display_name: null,
							owner_user: null,
							project_id: PROJECT.id,
							host_name: 'pi1',
							host_status: 'online',
							project_name: 'Lab',
							token: TOKEN
						}
					],
					next_cursor: null,
					prev_cursor: null,
					total: 1
				});
			}
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/catalog`) return envelope({ items: [programCatalogEntry('api', [], '00000000-0000-4000-8000-0000000000c2')], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/hosts`) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/members`) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/join-tokens`) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}`) return envelope(PROJECT);
			return envelope(null, 500, 'error', 'unexpected');
		});
		const services = pageData(await projectLoad(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}?tab=catalog`,
				session: TOKEN,
				user: USER,
				projects: [PROJECT],
				params: { id: PROJECT.id }
			}).event as never
		));
		assert.equal(services.project?.name, 'Lab');
		assert.equal(services.copies.api?.[0]?.name, 'api');
		assert.equal(services.copies.api?.[0]?.checksMessage, 'Health checks need API v1.18 or later.');
		assert.equal(containsToken(services), false);
	});

	test('delete requires the freshly loaded project name', async () => {
		const calls = installFetch((call) => {
			if (call.method === 'DELETE') return envelope(null);
			return envelope(PROJECT);
		});
		const wrong = await projectActions.deleteProject(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}`,
				session: TOKEN,
				user: USER,
				params: { id: PROJECT.id },
				form: { confirm: 'not-the-name' }
			}).event as never
		);
		assert.equal(isActionFailure(wrong), true);
		assert.equal(calls.some((call) => call.method === 'DELETE'), false);

		await assert.rejects(
			async () => {
				await projectActions.deleteProject(
				fakeEvent({
					url: `http://console.example/projects/${PROJECT.id}`,
					session: TOKEN,
					user: USER,
					params: { id: PROJECT.id },
					form: { confirm: 'Lab' }
				}).event as never);
			},
			(err: unknown) => isRedirect(err) && err.location === '/projects'
		);
		assert.equal(calls.some((call) => call.method === 'DELETE' && call.url.pathname === `/v1/projects/${PROJECT.id}`), true);
	});

	test('delete without the typed project name does not call the API', async () => {
		const calls = installFetch(() => envelope(PROJECT));
		const missing = await projectActions.deleteProject(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}`,
				session: TOKEN,
				user: USER,
				params: { id: PROJECT.id },
				form: {}
			}).event as never
		);
		assert.equal(isActionFailure(missing), true);
		if (!isActionFailure(missing)) assert.fail('expected the invalid result');
		assert.equal((missing.data as { message?: string } | undefined)?.message, 'Type the project name exactly to delete it.');

		const wrong = await projectActions.deleteProject(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}`,
				session: TOKEN,
				user: USER,
				params: { id: PROJECT.id },
				form: { confirm: 'lab' }
			}).event as never
		);
		assert.equal(isActionFailure(wrong), true);
		if (!isActionFailure(wrong)) assert.fail('expected the invalid result');
		assert.equal((wrong.data as { message?: string } | undefined)?.message, 'Type the project name exactly to delete it.');
		assert.equal(calls.some((call) => call.method === 'DELETE'), false);

		const settings = readFileSync(new URL('../src/routes/projects/[id]/SettingsSection.svelte', import.meta.url), 'utf8');
		assert.match(settings, /typeToConfirm=\{\{ name: 'confirm', expected: project\.name/);
		assert.doesNotMatch(settings, /type="hidden"[\s\S]{0,120}project\.name/);
		assert.doesNotMatch(settings, /hidden=\{[\s\S]*?project\.name/);
	});

	test('remove member keeps the members table query', async () => {
		installFetch(() => envelope(null));
		const userId = '00000000-0000-4000-8000-0000000000aa';
		await assert.rejects(
			async () => {
				await projectActions.removeMember(
					fakeEvent({
						url: `http://console.example/projects/${PROJECT.id}?tab=members&members.q=ada&members.page=2&confirm=remove-member-${userId}&/removeMember`,
						session: TOKEN,
						user: USER,
						params: { id: PROJECT.id },
						form: { user_id: userId }
					}).event as never
				);
			},
			(err: unknown) =>
				isRedirect(err) &&
				err.location === `/projects/${PROJECT.id}?tab=members&members.q=ada&members.page=2`
		);
	});

	test('probe posts only check_id and a snapshot result drops the session token', async () => {
		const calls = installFetch((call) => {
			if (call.url.pathname.endsWith('/probe')) return envelope({ service: 'api', protocol: 'http', port: 8080, path: '/health', result: 'up', http_status: 200, latency_ms: 3, checked_at: '2026-10-13T00:00:00Z' });
			return envelope({
				sampled_at: '2026-10-13T00:00:00Z',
				cpu_percent: 1,
				mem: null,
				disks: [],
				load: null,
				temp_celsius: null,
				uptime_sec: null,
				top: [{ pid: 1, process_name: 'bot', user: 'bot', cmdline: TOKEN, cpu_usage: 1.5, memory_rss: 1024 }]
			});
		});
		const probe = await projectActions.probe(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}?tab=catalog`,
				session: TOKEN,
				user: USER,
				projects: [PROJECT],
				params: { id: PROJECT.id },
				form: { service_id: SERVICE_ID, check_id: CHECK_ID }
			}).event as never
		);
		assert.equal(isActionFailure(probe), false);
		if (!probe || isActionFailure(probe)) assert.fail('expected a probe result');
		assert.equal(probe.probe?.result, 'up');
		assert.equal(calls[0]?.body, JSON.stringify({ check_id: CHECK_ID }));
		assert.equal(containsToken(probe), false);

		const snapshot = await hostActions.snapshot(
			fakeEvent({
				url: `http://console.example/hosts/${HOST_ID}`,
				session: TOKEN,
				user: USER,
				params: { id: HOST_ID }
			}).event as never
		);
		if (!snapshot || isActionFailure(snapshot)) assert.fail('expected a snapshot');
		assert.equal(snapshot.snapshot?.top[0]?.cmdline, '[redacted]');
		assert.equal(containsToken(snapshot), false);
	});

	test('layout returns the signed-in name and the header nav is Org / Project plus the user menu', async () => {
		installFetch(() => meEnvelope());
		const data = pageData(await runLayoutLoad(layoutLoad as never, 'http://pi.local/projects')) as { user: { name: string } | null };
		assert.equal(data.user?.name, 'Ada');
		assert.equal(Object.hasOwn(data, 'authEnabled'), false);
		const layout = readFileSync(new URL('../src/routes/+layout.svelte', import.meta.url), 'utf8');
		// spec-header-org-project-bell §3.1: the Projects link and org switcher became HeaderNav.
		assert.match(layout, /\{#if data\.user\}\s*<HeaderNav /);
		assert.equal(layout.includes('aria-label="Primary"'), false);
		const nav = readFileSync(new URL('../src/lib/components/HeaderNav.svelte', import.meta.url), 'utf8');
		assert.match(nav, /aria-label="Organization and project"/);
		assert.equal(/\b(Overview|Services|Processes|Databases|Ops)\b/.test(nav), false);
		assert.match(layout, /Sign out/);
		assert.match(layout, /data\.user\.name/);
	});

	test('the signed-in header wraps and the account name can shrink', () => {
		const layout = readFileSync(new URL('../src/routes/+layout.svelte', import.meta.url), 'utf8');
		const row = layout.match(/<div class="([^"]*sm:contents[^"]*)">/);
		assert.ok(row, 'signed-in header row');
		assert.match(row[1], /\bflex-wrap\b/);
		assert.match(row[1], /\bmin-w-0\b/);
		const account = layout.match(/<div class="([^"]*sm:order-2[^"]*)">/);
		assert.ok(account, 'account cluster');
		assert.match(account[1], /\bmin-w-0\b/);
		assert.match(account[1], /\bmax-w-full\b/);
		const trigger = layout.match(
			/class=\{cn\(\s*buttonVariants\(\{ variant: 'ghost', size: 'sm' \}\),\s*'([^']+)'\s*\)\}/
		);
		assert.ok(trigger, 'account trigger overrides button shrink-0');
		assert.match(trigger[1], /\bshrink\b/);
		assert.equal(trigger[1].includes('shrink-0'), false);
		assert.match(trigger[1], /\bmin-w-0\b/);
		assert.match(trigger[1], /\bmax-w-full\b/);
		assert.match(trigger[1], /\boverflow-hidden\b/);
		assert.match(layout, /<span class="min-w-0 truncate">\{data\.user\.name \|\| 'Account'\}<\/span>/);
		const merged = cn(buttonVariants({ variant: 'ghost', size: 'sm' }), trigger[1]).split(/\s+/);
		assert.equal(merged.includes('shrink'), true);
		assert.equal(merged.includes('shrink-0'), false);
		assert.equal(merged.includes('overflow-hidden'), true);
		assert.equal(merged.includes('min-w-0'), true);
	});

	test('the old tokens tab lands on Hosts, and no Hosts tab reads join tokens', async () => {
		const admin = { ...PROJECT, role: 'admin' as const };
		for (const [query, orgs] of [
			['?tab=tokens', []],
			['?tab=hosts', [ORG]]
		] as const) {
			const calls = installFetch((call) => {
				if (call.url.pathname === `/v1/projects/${PROJECT.id}`) return envelope(admin);
				if (call.url.pathname.endsWith('/hosts')) return envelope({ items: [], next_cursor: null });
				if (call.url.pathname.endsWith('/members')) return envelope({ items: [], next_cursor: null });
				return envelope(null, 500, 'error', 'unexpected');
			});
			const loaded = pageData(await projectLoad(
				fakeEvent({
					url: `http://console.example/projects/${PROJECT.id}${query}`,
					session: TOKEN,
					user: USER,
					projects: [admin],
					orgs: [...orgs],
					params: { id: PROJECT.id }
				}).event as never
			));
			assert.equal(loaded.tab, 'hosts', query);
			assert.equal(loaded.canOrgAdmin, orgs.length > 0, query);
			assert.equal(calls.some((call) => call.url.pathname.includes('/join-tokens')), false, query);
		}
		const addHost = ['AddHostSection.svelte', 'AddHostGuide.svelte']
			.map((name) => readFileSync(new URL(`../src/lib/components/${name}`, import.meta.url), 'utf8'))
			.join('\n');
		assert.equal(addHost.includes('install_command'), false);
		assert.doesNotMatch(addHost, /Copy token|join token|createToken/i);
		assert.match(addHost, /Copy enrol command/);
	});

	test('device load, approve, deny, a mismatched code, and an expired status', async () => {
		const pending = {
			user_code: 'BCDF-GHJK',
			client_name: 'laptop',
			expires_at: '2026-10-13T01:00:00Z',
			status: 'pending'
		};
		const calls = installFetch((call) => {
			assert.equal(call.url.pathname, '/v1/auth/device/BCDF-GHJK');
			assert.equal(call.method, 'GET');
			return envelope(pending);
		});
		const loaded = pageData(await deviceLoad(
			fakeEvent({
				url: 'http://console.example/device?code=bcdf-ghjk',
				session: TOKEN,
				user: USER
			}).event as never
		));
		assert.equal(calls.length, 1);
		assert.equal(loaded.device?.client_name, 'laptop');
		assert.equal(loaded.device?.status, 'pending');
		assert.equal(loaded.code, 'BCDF-GHJK');

		const approved = installFetch((call) => {
			assert.equal(call.method, 'POST');
			assert.equal(call.url.pathname, '/v1/auth/device/BCDF-GHJK/approve');
			return envelope(null);
		});
		await assert.rejects(async () => {
			await deviceActions.approve(
				fakeEvent({
					url: 'http://console.example/device?code=BCDF-GHJK',
					session: TOKEN,
					user: USER,
					form: { code: 'bcdf-ghjk' }
				}).event as never
			);
		}, (err: unknown) => isRedirect(err) && err.location === '/device?code=BCDF-GHJK');
		assert.equal(approved.length, 1);

		const denied = installFetch((call) => {
			assert.equal(call.method, 'POST');
			assert.equal(call.url.pathname, '/v1/auth/device/BCDF-GHJK/deny');
			return envelope(null);
		});
		await assert.rejects(async () => {
			await deviceActions.deny(
				fakeEvent({
					url: 'http://console.example/device?code=BCDF-GHJK',
					session: TOKEN,
					user: USER,
					form: { code: 'BCDFGHJK' }
				}).event as never
			);
		}, (err: unknown) => isRedirect(err) && err.location === '/device?code=BCDF-GHJK');
		assert.equal(denied.length, 1);

		const skipped = installFetch(() => {
			throw new Error('api called');
		});
		const mismatch = await deviceActions.approve(
			fakeEvent({
				url: 'http://console.example/device?code=BCDF-GHJK',
				session: TOKEN,
				user: USER,
				form: { code: 'LMNP-QRST' }
			}).event as never
		);
		assert.equal(isActionFailure(mismatch), true);
		if (!isActionFailure(mismatch)) return;
		assert.equal(mismatch.status, 400);
		assert.equal(skipped.length, 0);

		installFetch(() => envelope({ ...pending, status: 'expired' }));
		const expired = pageData(await deviceLoad(
			fakeEvent({
				url: 'http://console.example/device?code=BCDF-GHJK',
				session: TOKEN,
				user: USER
			}).event as never
		));
		assert.equal(expired.device?.status, 'expired');
		const page = readFileSync(new URL('../src/routes/device/+page.svelte', import.meta.url), 'utf8');
		assert.match(page, /This code has expired\. Start sign-in on the device again\./);
		assert.match(page, /data\.device\.status === 'pending'/);
	});

	test('the copies load reads health checks with the list in one call (api-v1 v1.18)', async () => {
		const row = (index: number, healthChecks: unknown) => ({
			id: `00000000-0000-4000-8000-${(index + 1).toString(16).padStart(12, '0')}`,
			host_id: HOST_ID,
			name: `s${index}`,
			source: 'owned',
			catalog_entry: 'web',
			kind: 'process',
			ports: [],
			health: null,
			display_name: null,
			owner_user: null,
			project_id: PROJECT.id,
			host_name: 'pi1',
			host_status: 'online',
			project_name: 'Lab',
			...(healthChecks === undefined ? {} : { health_checks: healthChecks })
		});
		const check = { id: CHECK_ID, protocol: 'http', port: 80, path: '/health', enabled: true };
		const services = [row(0, [check]), row(1, []), row(2, [{ ...check, protocol: 'udp' }]), row(3, undefined), ...Array.from({ length: 51 }, (_, index) => row(index + 4, []))];
		const calls = installFetch((call) => {
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/services`) {
				return envelope({ items: services, next_cursor: null, prev_cursor: null, total: services.length });
			}
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/catalog`) return envelope({ items: [imageCatalogEntry('web', [], '00000000-0000-4000-8000-0000000000c1')], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/hosts`) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/members`) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}/join-tokens`) return envelope({ items: [], next_cursor: null });
			if (call.url.pathname === `/v1/projects/${PROJECT.id}`) return envelope(PROJECT);
			return envelope(null, 500, 'error', 'unexpected');
		});
		const loaded = pageData(await projectLoad(
			fakeEvent({
				url: `http://console.example/projects/${PROJECT.id}?tab=catalog`,
				session: TOKEN,
				user: USER,
				projects: [PROJECT],
				params: { id: PROJECT.id }
			}).event as never
		));
		const lists = calls.filter((call) => call.url.pathname === `/v1/projects/${PROJECT.id}/services`);
		assert.equal(lists.length, 1);
		assert.equal(lists[0]?.url.searchParams.get('include'), 'health_checks');
		assert.equal(calls.filter((call) => call.url.pathname.startsWith('/v1/services/')).length, 0);
		const page = { services: loaded.copies.web ?? [] };
		assert.equal(page.services.length, 55);
		assert.equal(loaded.copiesOmitted, 0);
		assert.deepEqual(page.services[0]?.checks, [
			{ id: CHECK_ID, protocol: 'http', port: 80, path: '/health', enabled: true, interval_sec: 60, expect_status_min: 200, expect_status_max: 399 }
		]);
		assert.equal(page.services[0]?.checksMessage, null);
		assert.deepEqual(page.services[1]?.checks, []);
		assert.equal(page.services[1]?.checksMessage, null);
		assert.deepEqual(page.services[2]?.checks, []);
		assert.equal(page.services[2]?.checksMessage, 'Health checks could not be read.');
		assert.deepEqual(page.services[3]?.checks, []);
		assert.equal(page.services[3]?.checksMessage, 'Health checks need API v1.18 or later.');
		assert.equal(page.services[54]?.checksMessage, null);
		assert.equal(page.services[54]?.name, 's54');
	});
});
