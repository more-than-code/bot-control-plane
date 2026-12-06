import assert from 'node:assert/strict';
import { test } from 'node:test';
import { render } from 'svelte/server';
import {
	PLACEHOLDER_BUNDLE_DIR,
	PLACEHOLDER_SERVER,
	PLACEHOLDER_SSH_HOST,
	agentPrompt,
	enrolCommand,
	loopbackWs,
	sshEnrolCommand
} from '../src/lib/add-host.ts';
import { acceptedServerUrl } from '../src/lib/validate.ts';
import AddHostGuide from '../src/lib/components/AddHostGuide.svelte';
import AddHostSection from '../src/lib/components/AddHostSection.svelte';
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
	// The org page names no project.
	assert.match(agentPrompt(null, SERVER), /Deploybot organization\./);
	assert.match(agentPrompt(null, SERVER), /--project <project slug>/);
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

test('the ssh enrol command wraps the enrol command for the bundle dir on <host>', () => {
	assert.equal(sshEnrolCommand(SERVER), `ssh -t ${PLACEHOLDER_SSH_HOST} "sudo ${PLACEHOLDER_BUNDLE_DIR}/install.sh enroll --server '${SERVER}' --runner --approve"`);
	assert.equal(sshEnrolCommand(null), `ssh -t <host> "sudo <bundle dir>/install.sh enroll --server '${PLACEHOLDER_SERVER}' --runner --approve"`);
	assert.match(sshEnrolCommand('ws://127.0.0.1:8090/agent/v1/ws'), / --runner --insecure-dev --approve"$/);
});

test('the Add a host guide shows one approval flow with the server URL from /v1/me, and no join token', () => {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	const data = page.data as Record<string, unknown>;
	try {
		data.agentServerUrl = SERVER;
		const withUrl = strip(render(AddHostGuide, { props: { slug: PROJECT.slug, open: true } }).body);
		assert.match(withUrl, new RegExp(`sudo \\./install\\.sh enroll --server ${Q}wss://api\\.example/agent/v1/ws${Q} --runner --approve<`));
		assert.match(withUrl, /ssh -t &lt;host(?:>|&gt;) "sudo &lt;bundle dir(?:>|&gt;)\/install\.sh enroll/);
		assert.match(withUrl, /Copy instructions for your AI agent/);
		assert.match(withUrl, /Needs bot-agent v0\.2\.22 or later/);
		assert.match(withUrl, /tap Approve host/);
		assert.doesNotMatch(withUrl, /join token|v0\.2\.7/i);
		delete data.agentServerUrl;
		const older = strip(render(AddHostGuide, { props: { slug: PROJECT.slug, open: true } }).body);
		assert.match(older, new RegExp(`--server ${Q}&lt;your server URL(?:>|&gt;)`));
	} finally {
		delete data.agentServerUrl;
	}
});

test('the Hosts tab section is the guide alone: no token button or dialog', () => {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=hosts`);
	const html = strip(render(AddHostSection, { props: { slug: PROJECT.slug, open: false } }).body);
	assert.match(html, /id="new-host"/);
	assert.doesNotMatch(html, /create-join-token|join token/i);
});
