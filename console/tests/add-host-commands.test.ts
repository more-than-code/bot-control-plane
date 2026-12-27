import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import {
	PLACEHOLDER_SERVER,
	addHostSteps,
	agentPrompt,
	chosenImages,
	enrolCommand,
	installCommand,
	loopbackWs,
	typedImages
} from '../src/lib/add-host.ts';
import { acceptedServerUrl } from '../src/lib/validate.ts';
import type { Host } from '../src/lib/api-types.ts';
import AddHostFlow from '../src/lib/components/AddHostFlow.svelte';
import { PROJECT } from './harness.ts';
import { page, setPageUrl } from './stubs/app-state.ts';

const SERVER = 'wss://api.example/agent/v1/ws';
const Q = "(?:'|&#39;)";

function strip(html: string): string {
	return html.replace(/<!--[\s\S]*?-->/g, '');
}

test('a server URL is accepted only as plain wss://, or ws:// on loopback, with nothing a shell or a reader could misread', () => {
	for (const ok of [SERVER, 'wss://api.deploybot.dev/agent/v1/ws', 'wss://10.0.0.5:8443/agent', 'ws://127.0.0.1:8090/agent/v1/ws', 'ws://localhost:8090/x', 'ws://[::1]:8090/x', 'wss://[2001:db8::1]/agent']) {
		assert.equal(acceptedServerUrl(ok), ok, ok);
	}
	const rejected = [
		'wss://api.example/a`id`',
		'wss://api.example/$HOME',
		'wss://api.example/$(id)',
		"wss://api.example/a'b",
		'wss://api.example/a"b',
		'wss://api.example/a b',
		'wss://api.example/‮evil',
		'wss://api.example/​x',
		'wss://ap​i.example/x',
		'wss://user:pass@api.example/x',
		'wss://user@api.example/x',
		'wss://api.example/x?a=1',
		'wss://api.example/x#frag',
		'wss://api.example/%2e%2e',
		'http://api.example/x',
		'https://api.example/x',
		'javascript:alert(1)',
		'ws://api.example/x',
		'ws://evil.example/x',
		'ws://127.0.0.1.evil.example/x',
		'wss://',
		'',
		'api.example/x'
	];
	for (const bad of rejected) {
		assert.equal(acceptedServerUrl(bad), null, JSON.stringify(bad));
	}
});

test('with a server the prompt puts the URL on its own line, enrols with --approve and leaves approval to the person', () => {
	const prompt = agentPrompt(PROJECT.slug, SERVER);
	const lines = prompt.split('\n');
	assert.equal(lines.length, 6);
	assert.equal(
		lines[3],
		'Enrol it with "install.sh enroll --approve" and --server set to the URL on the next line, then give me the "approve:" link it prints. I will approve the host myself.'
	);
	assert.equal(lines[4], SERVER);
	assert.equal(lines[5], 'Never approve the host yourself.');
	assert.match(lines[0] ?? '', /Deploybot project "lab"/);
	assert.doesNotMatch(prompt, /join token|--join-token|Stop before enrolment/i);
	// The other lines match the prompt without a server.
	const plain = agentPrompt(PROJECT.slug).split('\n');
	assert.deepEqual([...lines.slice(0, 3), lines[5]], [...plain.slice(0, 3), plain[4]]);
	assert.equal(plain.length, 5);
	assert.match(plain[3] ?? '', /enrol server URL from Deploybot MCP list_orgs/);
	assert.equal(agentPrompt(PROJECT.slug, null), agentPrompt(PROJECT.slug));
	assert.equal(agentPrompt(PROJECT.slug, ''), agentPrompt(PROJECT.slug));
	// Nothing in it is left for the person to fill in.
	assert.doesNotMatch(prompt, /[<>]/);
});

test('the enrol command asks for approval, quotes the server, adds --insecure-dev only for loopback ws, and falls back to a placeholder', () => {
	assert.equal(enrolCommand(SERVER), `sudo ./install.sh enroll --server '${SERVER}' --runner --approve`);
	assert.equal(enrolCommand(null), `sudo ./install.sh enroll --server '${PLACEHOLDER_SERVER}' --runner --approve`);
	for (const local of ['ws://127.0.0.1:8090/agent/v1/ws', 'ws://localhost:8090/x', 'ws://[::1]:8090/x']) {
		assert.equal(loopbackWs(local), true, local);
		assert.equal(enrolCommand(local), `sudo ./install.sh enroll --server '${local}' --runner --insecure-dev --approve`);
	}
	for (const remote of [SERVER, 'wss://127.0.0.1/x', 'ws://evil.example/x', 'ws://user:p@127.0.0.1/x', 'not a url', null]) {
		assert.equal(loopbackWs(remote), false, String(remote));
	}
});

test('typed images become runner.toml patterns: any tag, Docker Hub names in full, several at once', () => {
	const images = (text: string) => typedImages(text).images;
	assert.deepEqual(images('ghcr.io/you/app'), ['ghcr.io/you/app']);
	assert.deepEqual(images('ghcr.io/You/App:1.2.3'), ['ghcr.io/you/app']);
	assert.deepEqual(images(`ghcr.io/you/app@sha256:${'a'.repeat(64)}`), ['ghcr.io/you/app']);
	assert.deepEqual(images(`localhost:5000/app:1@sha256:${'a'.repeat(64)}`), ['localhost:5000/app']);
	assert.deepEqual(images('https://ghcr.io/you/*'), ['ghcr.io/you/*']);
	assert.deepEqual(images(' nginx:1.29, you/app\nghcr.io/you/web  nginx '), ['docker.io/library/nginx', 'docker.io/you/app', 'ghcr.io/you/web']);
	assert.deepEqual(typedImages('  '), { images: [], bad: null });
});

test('an image that is not one gives no command, and nothing typed can leave the quotes', () => {
	for (const bad of ["ghcr.io/you/app'", 'ghcr.io/you/$(id)', 'ghcr.io/you/`id`', 'ghcr.io/you/app;id', 'ghcr.io/you/a"b', 'ghcr.io', 'ghcr.io/', '--force', '*', 'ghcr.io/you/ap*', '<pattern>', 'ghcr.io/you/應用', "nginx:la'test", 'nginx:', 'nginx@sha256:12', "ghcr.io/you/app@';id"]) {
		assert.deepEqual(typedImages(`ghcr.io/you/app ${bad}`), { images: [], bad }, bad);
	}
	// A long name that does not match must not hang the page.
	const started = performance.now();
	assert.equal(typedImages(`ghcr.io/${'a'.repeat(200)}!`).images.length, 0);
	assert.ok(performance.now() - started < 500);
});

test('more images than install.sh takes give no command', () => {
	const other = (n: number) => Array.from({ length: n }, (_, index) => `ghcr.io/you/app${index}`).join(' ');
	const pick = (n: number) => chosenImages({ sources: ['official', 'other'], github: '', hub: '', other: other(n) });
	assert.equal(pick(19).images?.length, 20);
	assert.equal(pick(19).many, false);
	assert.deepEqual([pick(20).images, pick(20).many], [null, true]);
});

test('the picked sources become patterns, and a command is whole or not there', () => {
	const pick = (change: object) => chosenImages({ sources: [], github: '', hub: '', other: '', ...change });
	assert.deepEqual(pick({ sources: ['official'] }).images, ['docker.io/library/*']);
	assert.deepEqual(pick({ sources: ['github', 'official'], github: ' @Kea-Shop ' }).images, ['docker.io/library/*', 'ghcr.io/kea-shop/*']);
	assert.deepEqual(pick({ sources: ['hub', 'other'], hub: 'kea', other: 'quay.io/kea/app:2 docker.io/kea/*' }).images, ['docker.io/kea/*', 'quay.io/kea/app']);
	// Nothing picked, or a picked source without its name. Text of a source that is not picked does not count.
	for (const missing of [{}, { sources: ['official', 'github'] }, { sources: ['hub'], hub: '  ' }, { sources: ['other'] }]) {
		assert.deepEqual(pick(missing), { images: null, wrong: [], bad: null, many: false }, JSON.stringify(missing));
	}
	assert.deepEqual(pick({ sources: ['official'], github: '$(id)' }).images, ['docker.io/library/*']);
	for (const name of ["a'b", '$(id)', 'a b', 'a/b', '*', 'https://github.com/kea', '-kea', 'kea;id']) {
		assert.deepEqual(pick({ sources: ['github'], github: name }), { images: null, wrong: ['github'], bad: null, many: false }, name);
	}
	assert.deepEqual(pick({ sources: ['other'], other: 'quay.io/kea/`id`' }), { images: null, wrong: ['other'], bad: 'quay.io/kea/`id`', many: false });
});

test('the install command carries the project and every image', () => {
	assert.equal(installCommand('lab', ['ghcr.io/you/app', 'docker.io/library/*']), "sudo ./install.sh install --runner --project lab --image 'ghcr.io/you/app' --image 'docker.io/library/*' --enable");
});

test('the steps: a project to choose only when there are several, then the way', () => {
	assert.deepEqual(addHostSteps(1, 'agent'), ['way', 'ask', 'approve']);
	assert.deepEqual(addHostSteps(3, 'self'), ['project', 'way', 'download', 'install', 'connect']);
});

const LAB = [{ name: 'Lab', slug: 'lab' }];
const cancel = createRawSnippet(() => ({ render: () => '<button>Cancel</button>' }));
const flow = (props: object) => {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	return strip(render(AddHostFlow, { props: { projects: LAB, hosts: [], cancel, done: () => {}, ...props } }).body);
};

test('Add a host shows every step and opens one', () => {
	const first = flow({});
	for (const title of ['Choose how to add it', 'Ask your AI agent', 'Approve the host']) assert.ok(first.includes(title), title);
	assert.equal(first.match(/aria-current="step"/g)?.length, 1);
	assert.match(first, /Step 1 of 3: Choose how to add it/);
	assert.doesNotMatch(first, /Copy instructions|install\.sh|>Back</);
	const ask = flow({ at: 1 });
	assert.match(ask, /How: AI agent[\s\S]*Copy instructions for your AI agent[\s\S]*Next[\s\S]*Back/);
	const approve = flow({ at: 2 });
	assert.match(approve, /tap Approve host\.[\s\S]*Waiting for your server[\s\S]*>Done</);
	assert.doesNotMatch(approve, />Next</);
});

test('by hand: every command is ready to paste, with the server URL from /v1/me', () => {
	const data = page.data as Record<string, unknown>;
	try {
		data.agentServerUrl = SERVER;
		const self = (at: number, choice?: object) => flow({ way: 'self', at, ...(choice ? { choice: { sources: [], github: '', hub: '', other: '', ...choice } } : {}) });
		assert.match(self(1), /sha256sum -c SHA256SUMS</);
		// Official images are picked to begin with, so there is a whole command at once.
		assert.match(self(2), new RegExp(`install\\.sh install --runner --project lab --image ${Q}docker\\.io/library/\\*${Q} --enable<`));
		assert.match(self(2, { sources: ['github'], github: 'kea' }), new RegExp(`--image ${Q}ghcr\\.io/kea/\\*${Q} --enable<`));
		assert.match(self(3), new RegExp(`sudo \\./install\\.sh enroll --server ${Q}wss://api\\.example/agent/v1/ws${Q} --runner --approve<`));
		for (const at of [0, 1, 2, 3]) assert.doesNotMatch(self(at), /&lt;|join token/);
		// Something is missing or wrong: no command, a line that says why, and no way on.
		for (const [choice, line] of [[{ sources: ['github'] }, 'Fill in the name above'], [{}, 'Pick what may run'], [{ sources: ['hub'], hub: '$(id)' }, 'not an account name'], [{ sources: ['other'], other: 'a b!' }, 'is not an image name']] as const) {
			const html = self(2, choice);
			assert.ok(html.includes(line), line);
			assert.doesNotMatch(html, /install\.sh install/);
			assert.match(html, /<button[^>]*\sdisabled[^>]*>Next</);
		}
		delete data.agentServerUrl;
		assert.match(self(3), new RegExp(`--server ${Q}&lt;your server URL(?:>|&gt;)`));
	} finally {
		delete data.agentServerUrl;
	}
});

test('with several projects the project comes first, and none says to create one', () => {
	const two = [...LAB, { name: 'Shop', slug: 'shop' }];
	assert.match(flow({ projects: two }), /Step 1 of 4: Choose the project[\s\S]*<button[^>]*\sdisabled[^>]*>Next</);
	assert.doesNotMatch(flow({ projects: LAB }), /Choose the project/);
	assert.match(flow({ projects: [] }), /Create a project first[\s\S]*Cancel/);
	const source = readFileSync(new URL('../src/lib/components/AddHostFlow.svelte', import.meta.url), 'utf8');
	assert.match(source, /\{item\.name\} <span[^>]*>\{item\.slug\}/);
});

test('a host that was there before does not tick the last step', () => {
	const host = { id: 'h1', name: 'pi5', status: 'online', last_seen_at: '2026-12-27T01:00:00Z', access_level: 'deploy' } as unknown as Host;
	const html = flow({ hosts: [host], at: 2 });
	assert.match(html, /Waiting for your server/);
	assert.doesNotMatch(html, /pi5 is connected/);
});
