import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { isActionFailure } from '@sveltejs/kit';
import { render } from 'svelte/server';
import type { Host, ImageDeploy, ImageEntry, ImageSpec } from '../src/lib/api-types.ts';
import {
	CATALOG_DEPLOY_PARAM,
	DEPLOY_LOG_EMPTY,
	DEPLOY_LOG_FORBIDDEN,
	DEPLOY_NOT_FOUND,
	canShowLog,
	deployLogNote,
	deployLogRequest,
	withoutDeployLog
} from '../src/lib/deploy-log.ts';
import { actions as projectActions } from '../src/lib/project-page.ts';
import { parseImageDeployDetail } from '../src/lib/shape.ts';
import CatalogDeployForm from '../src/routes/projects/[id]/CatalogDeployForm.svelte';
import { PROJECT, TOKEN, USER, envelope, fakeEvent, installFetch } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// Spec docs/spec-deploy-log-view.md (api-v1 v1.67): the Deploy log view and its `catalog.deploy` link.

const HOST_ID = '00000000-0000-4000-8000-0000000000aa';
const ENTRY_ID = '00000000-0000-4000-8000-0000000000c1';
const DEPLOY_ID = '00000000-0000-4000-8000-0000000000d1';
const HASH = 'ab'.repeat(32);

function row(id: string, outcome: ImageDeploy['outcome'], reason: string | null = null): ImageDeploy {
	return {
		id,
		entry_id: ENTRY_ID,
		host_id: HOST_ID,
		digest: `sha256:${'a'.repeat(64)}`,
		spec_hash: HASH,
		outcome,
		exit_code: null,
		started_at: '2026-12-02T00:00:00Z',
		finished_at: outcome === 'in_flight' ? null : '2026-12-02T00:01:00Z',
		by: USER.id,
		via: 'console',
		ends_by: null,
		reason
	};
}

function imageSpec(): ImageSpec {
	return {
		kind: 'service',
		image: 'ghcr.io/acme/web:1',
		command: null,
		entrypoint: null,
		ports: [],
		env: {},
		env_sets: [],
		secret_env: {},
		volumes: [],
		files: [],
		restart: 'unless-stopped',
		user: '',
		healthy_after_sec: 30,
		memory_mb: null,
		timeout_sec: 600,
		healthcheck: null,
		logging: null,
		health_policy: null
	};
}

function imageEntry(): ImageEntry {
	return {
		id: ENTRY_ID,
		project_id: PROJECT.id,
		name: 'web',
		kind: 'image',
		spec: imageSpec(),
		spec_hash: HASH,
		command_display: 'ghcr.io/acme/web:1',
		created_by: USER.id,
		created_at: '2026-10-14T00:00:00Z',
		updated_at: '2026-10-14T00:00:00Z',
		my_actions: ['deploy']
	};
}

function host(): Host {
	return {
		id: HOST_ID,
		org_id: PROJECT.id,
		name: 'pi1',
		node_type: 'pi',
		os: 'linux',
		arch: 'arm64',
		always_on: true,
		agent_version: '1.2.0',
		status: 'online',
		last_seen_at: '2026-10-14T00:00:00Z',
		enrolled_at: '2026-10-13T00:00:00Z',
		revoked_at: null,
		access_level: 'deploy',
		access: null,
		programs: { enabled: true, run_as: ['joe'], allow_shell: true, policy_hash: 'policy-1', images: true, docker: true, files: false, logging: false, health_policy: false, secrets: false, projects: null, project_listed: null, shared_networks: null, env_hash: false }
	};
}

function deployHtml(history: ImageDeploy[]): string {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=catalog`);
	return render(CatalogDeployForm, {
		props: {
			entry: imageEntry(),
			hosts: [host()],
			deployAction: '?/catalogDeploy',
			rollbackAction: '?/catalogRollback',
			removeAction: '?/catalogRemove',
			confirmAction: '?/catalogConfirm',
			historyAction: '?/catalogDeploys',
			logAction: '?/catalogDeployLog',
			result: {
				name: 'web',
				resultId: '00000000-0000-4000-8000-000000000199',
				hostId: HOST_ID,
				workload: 'service',
				waitSec: 30,
				outcome: null,
				status: null,
				lines: [],
				history,
				confirmation: null,
				confirmKind: null,
				message: null
			}
		}
	}).body;
}

function logAction(form: Record<string, string>) {
	return projectActions.catalogDeployLog(
		fakeEvent({
			url: `http://console.example/projects/${PROJECT.id}?tab=catalog&/catalogDeployLog`,
			session: TOKEN,
			user: USER,
			projects: [PROJECT],
			params: { id: PROJECT.id },
			form
		}).event as never
	);
}

type LogData = { deployLog?: { deployId: string; hostId: string; deploy: ImageDeploy | null; lines: string[] | null; message: string | null } };

function data(result: unknown): LogData {
	if (isActionFailure(result)) return result.data as unknown as LogData;
	return result as LogData;
}

describe('deploy log link', () => {
	test('catalog.deploy needs a deploy id, a host id and an entry name', () => {
		const ok = new URLSearchParams({ tab: 'catalog', 'catalog.q': 'web', 'catalog.host': HOST_ID, [CATALOG_DEPLOY_PARAM]: DEPLOY_ID });
		assert.deepEqual(deployLogRequest(ok), { entry: 'web', hostId: HOST_ID, deployId: DEPLOY_ID });
		const bad = (change: Record<string, string | null>) => {
			const params = new URLSearchParams(ok);
			for (const [key, value] of Object.entries(change)) {
				if (value == null) params.delete(key);
				else params.set(key, value);
			}
			return deployLogRequest(params);
		};
		assert.equal(bad({ [CATALOG_DEPLOY_PARAM]: 'not-a-uuid' }), null);
		assert.equal(bad({ [CATALOG_DEPLOY_PARAM]: null }), null);
		assert.equal(bad({ 'catalog.host': 'pi1' }), null);
		assert.equal(bad({ 'catalog.q': null }), null);
		assert.equal(bad({ 'catalog.q': '../web' }), null);
	});

	test('closing the drawer drops only catalog.deploy', () => {
		const url = new URL(`http://console.example/projects/${PROJECT.id}?tab=catalog&catalog.q=web&catalog.host=${HOST_ID}&catalog.deploy=${DEPLOY_ID}`);
		assert.equal(withoutDeployLog(url), `/projects/${PROJECT.id}?tab=catalog&catalog.q=web&catalog.host=${HOST_ID}`);
		assert.equal(withoutDeployLog(new URL(`http://console.example/projects/x?catalog.deploy=${DEPLOY_ID}`)), '/projects/x');
	});

	test('the view says why there are no lines', () => {
		assert.equal(deployLogNote(['boom']), null);
		assert.equal(deployLogNote([]), DEPLOY_LOG_EMPTY);
		assert.equal(deployLogNote(null), DEPLOY_LOG_FORBIDDEN);
	});

	test('the deploy detail keeps null lines apart from an empty tail', () => {
		const deploy = row(DEPLOY_ID, 'rolled_back', 'unhealthy');
		assert.deepEqual(parseImageDeployDetail({ deploy, lines: ['a', 'b'] })?.lines, ['a', 'b']);
		assert.deepEqual(parseImageDeployDetail({ deploy, lines: [] })?.lines, []);
		assert.equal(parseImageDeployDetail({ deploy, lines: null })?.lines, null);
		assert.equal(parseImageDeployDetail({ deploy })?.lines, null);
		assert.equal(parseImageDeployDetail({ deploy, lines: 'boom' }), null);
		assert.equal(parseImageDeployDetail({ lines: [] }), null);
	});
});

describe('History rows', () => {
	test('only finished rows offer Show log', () => {
		assert.equal(canShowLog(row(DEPLOY_ID, 'in_flight')), false);
		for (const outcome of ['succeeded', 'failed', 'rolled_back', 'auto_rolled_back', 'unchanged'] as const) {
			assert.equal(canShowLog(row(DEPLOY_ID, outcome)), true, outcome);
		}
		const html = deployHtml([row('00000000-0000-4000-8000-0000000000d2', 'in_flight'), row(DEPLOY_ID, 'rolled_back', 'unhealthy')]);
		assert.equal(html.match(/data-show-log/g)?.length, 1);
		assert.equal(html.includes('action="?/catalogDeployLog"'), true);
	});
});

describe('catalogDeployLog action', () => {
	test('reads the stored deploy for that host', async () => {
		const deploy = row(DEPLOY_ID, 'rolled_back', 'the new container did not become healthy');
		const calls = installFetch(() => envelope({ deploy, lines: ['migration failed: duplicate column'] }));
		const result = data(await logAction({ name: 'web', host_id: HOST_ID, deploy_id: DEPLOY_ID }));
		assert.equal(calls.length, 1);
		assert.equal(calls[0]?.url.pathname, `/v1/projects/${PROJECT.id}/catalog/web/deploys/${DEPLOY_ID}`);
		assert.equal(calls[0]?.url.searchParams.get('host_id'), HOST_ID);
		assert.equal(result.deployLog?.deploy?.reason, 'the new container did not become healthy');
		assert.deepEqual(result.deployLog?.lines, ['migration failed: duplicate column']);
		assert.equal(result.deployLog?.message, null);
	});

	test('lines stay null without the logs permission', async () => {
		installFetch(() => envelope({ deploy: row(DEPLOY_ID, 'failed'), lines: null }));
		const result = data(await logAction({ name: 'web', host_id: HOST_ID, deploy_id: DEPLOY_ID }));
		assert.equal(result.deployLog?.lines, null);
		assert.notEqual(result.deployLog?.deploy, null);
	});

	test('an unknown or malformed deploy is not found', async () => {
		installFetch(() => envelope(null, 404, 'not_found', 'deploy not found'));
		const missing = await logAction({ name: 'web', host_id: HOST_ID, deploy_id: DEPLOY_ID });
		assert.equal(isActionFailure(missing), true);
		assert.equal(data(missing).deployLog?.message, DEPLOY_NOT_FOUND);

		const calls = installFetch(() => envelope({}));
		const malformed = await logAction({ name: 'web', host_id: HOST_ID, deploy_id: 'nope' });
		assert.equal(calls.length, 0);
		assert.equal(data(malformed).deployLog?.message, DEPLOY_NOT_FOUND);
	});
});
