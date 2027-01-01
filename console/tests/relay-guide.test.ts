// The guide for an organization's own SSH relay (docs/spec-ssh-relay-setup.md): the lines it takes and gives, what it
// keeps in the browser, and who sees what.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { bringLine, draftFor, dropDraft, hostAddress, hostLine, hostText, keepDraft, NEW_DRAFT, openGuide, readDraft, relayLine, relayStarted, resumeAt, setupPage, setupText, withHost } from '../src/lib/relay-guide.ts';
import { leftDoneBodies, parseRelaySetup, type Relay } from '../src/lib/relay-setup.ts';
import RelayGuide from '../src/routes/orgs/[id]/relay/RelayGuide.svelte';
import RelayPage from '../src/routes/orgs/[id]/relay/+page.svelte';
import { load } from '../src/routes/orgs/[id]/relay/+page.ts';
import { ORG, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST = '22222222-3333-4444-8555-666666666666';
const OTHER = '77777777-7777-4777-8777-777777777777';
const KEY = `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI${'k'.repeat(43)}`;
const made = { google_project: 'deploybot-relay-abcdefgh', server_id: '1234567890', service_account: 'deploybot-relay@deploybot-relay-abcdefgh.iam.gserviceaccount.com', key_version: 'projects/deploybot-relay-abcdefgh/locations/us-west1/keyRings/deploybot-relay/cryptoKeys/relay-ca/cryptoKeyVersions/1', ca_key: KEY, address: '203.0.113.50' };
const pack = (prefix: string, value: unknown) => `${prefix}:${Buffer.from(typeof value === 'string' ? value : JSON.stringify(value)).toString('base64url')}`;
const line = pack('deploybot-relay', made);
const host = { host_id: HOST, name: 'web-1 网', address: '198.51.100.7', port: 22, host_key: KEY, last_login_at: null, off_at: null, problem: '' };
const held = { state: 'awake', last_seen_at: null, url: 'https://console.cloud.google.com/compute/instances?project=x', can_turn_on: true, id: OTHER, fingerprint: 'SHA256:abc', ...made, hosts: [host], set_by: { name: 'Ann', email: 'ann@example.com', owner: true } };
const answer = { relay: null as object | null, api: 'https://api.example.com', approve_at: 'https://approve.example.com', scripts: { server_start: '', host_setup: '', host_remove: 'rm it' }, may_set_up: true, off: false };
const store = () => {
	const kept = new Map<string, string>();
	return { kept, getItem: (key: string) => kept.get(key) ?? null, setItem: (key: string, value: string) => void kept.set(key, value), removeItem: (key: string) => void kept.delete(key) };
};

describe('the lines', () => {
	test('the relay’s line is found in the whole output, also when the terminal broke it', () => {
		assert.deepEqual(relayLine(line), made);
		assert.deepEqual(relayLine(`ok\n${pack('deploybot-relay', { ...made, address: '1.1.1.1' })}\n\n${line.slice(0, 80)}\r\n${line.slice(80)}\nann@cloudshell:~ $ `), made);
		const { address, ...missing } = made;
		assert.ok(address);
		for (const bad of ['', 'x', line.slice(0, -5), pack('deploybot-relay', '{'), pack('deploybot-relay', '[]'), pack('deploybot-relay', missing), pack('deploybot-relay', { ...made, more: 'x' }), pack('deploybot-relay', { ...made, server_id: 1 }),
			pack('deploybot-relay', { ...made, google_project: 'demo-project' }), pack('deploybot-relay', { ...made, address: '1.1.1.256' }), pack('deploybot-relay', { ...made, ca_key: `${KEY} x` })]) assert.equal(relayLine(bad), null, bad.slice(0, 60));
	});

	test('a host’s line', () => {
		const value = { id: HOST, key: KEY, ca: `SHA256:${'a'.repeat(43)}` };
		assert.deepEqual(hostLine(`This host accepts…\n${pack('deploybot-host', value)}\nroot@web-1:~# `), value);
		for (const bad of [{ ...value, id: 'x' }, { ...value, key: 'ssh-rsa AAAA' }, { ...value, ca: 'x' }, { ...value, more: '' }]) assert.equal(hostLine(pack('deploybot-host', bad)), null);
		assert.equal(hostLine(line), null);
	});

	test('the text for the script: the relay’s id and its hosts, and nothing else', () => {
		const text = setupText({ id: OTHER, hosts: [host, { ...host, host_id: OTHER, address: '2001:db8::7', port: 2222 }] });
		assert.match(text, /^deploybot-setup:[A-Za-z0-9_-]+$/);
		assert.deepEqual(JSON.parse(Buffer.from(text.split(':')[1], 'base64url').toString('utf8')), {
			relay_id: OTHER,
			hosts: [{ id: HOST, name: 'web-1 网', address: '198.51.100.7:22', host_key: KEY }, { id: OTHER, name: 'web-1 网', address: '[2001:db8::7]:2222', host_key: KEY }]
		});
	});

	test('an address the relay can reach', () => {
		for (const ok of ['198.51.100.7', ' 8.8.8.8 ', '172.32.0.1', '2001:db8::7']) assert.equal(hostAddress(ok), 'ok', ok);
		for (const own of ['10.0.0.1', '172.16.0.1', '192.168.1.5', '100.64.0.1', '169.254.1.1', '127.0.0.1', '::1', 'fd00::1', 'fe80::1']) assert.equal(hostAddress(own), 'private', own);
		for (const bad of ['', 'web-1', '1.2.3', '1.2.3.4:22', '1.2.3.400', '240.0.0.1', ':::', 'g::1', "1.1.1.1'"]) assert.equal(hostAddress(bad), 'bad', bad);
	});

	test('the hosts to save: the others stay, and one that is there is changed', () => {
		const added = { host_id: OTHER, address: '1.1.1.1', port: '22', host_key: 'k' };
		assert.deepEqual(withHost([host], added).map((row) => [row.host_id, row.address, row.port, row.turn_on]), [[HOST, '198.51.100.7', '22', false], [OTHER, '1.1.1.1', '22', false]]);
		assert.deepEqual(withHost([host], { ...added, host_id: HOST }).map((row) => row.address), ['1.1.1.1']);
	});
});

test('the relay runs with this setup only when it is connected and knows each host', () => {
	assert.equal(relayStarted({ state: 'awake', hosts: [host] }), true);
	assert.equal(relayStarted({ state: 'asleep', hosts: [host] }), false);
	assert.equal(relayStarted({ state: 'awake', hosts: [host, { ...host, problem: 'the relay does not know it' }] }), false);
	assert.equal(relayStarted({ state: 'awake', hosts: [host, { ...host, off_at: '2026-12-31T00:00:00Z', problem: 'off' }] }), true);
});

describe('what stays in the browser', () => {
	test('a draft comes back as it was, and a wrong one is no draft', () => {
		const kept = store();
		const draft = { ...NEW_DRAFT, step: 'host' as const, line, host: HOST };
		keepDraft(kept, ORG.id, draft);
		assert.deepEqual(readDraft(kept, ORG.id), draft);
		assert.equal(openGuide(kept, [OTHER, ORG.id]), ORG.id);
		assert.equal(openGuide(kept, [OTHER]), null);
		dropDraft(kept, ORG.id);
		assert.equal(kept.kept.size, 0);
		for (const bad of ['', '{', '[]', '{"step":"x"}']) {
			kept.setItem(`deploybot-relay-guide:${ORG.id}`, bad);
			assert.equal(readDraft(kept, ORG.id), null, bad);
		}
		assert.equal(readDraft(null, ORG.id), null);
	});

	test('the setup page’s line goes to the step that shows it, and keeps the rest', () => {
		const kept = store();
		keepDraft(kept, ORG.id, { ...NEW_DRAFT, step: 'host', line: 'old', host: HOST });
		bringLine(kept, ORG.id, line);
		assert.deepEqual(readDraft(kept, ORG.id), { ...NEW_DRAFT, step: 'create', line, host: HOST });
	});

	test('another relay’s email does not count for the one that was brought', () => {
		const kept = store();
		keepDraft(kept, ORG.id, { ...NEW_DRAFT, step: 'create', line: 'old', mail: true });
		bringLine(kept, ORG.id, line);
		assert.equal(readDraft(kept, ORG.id)?.mail, false);
	});

	test('a brought line of another relay makes one more host a whole setup, and one of this relay does not', () => {
		const kept = store();
		const made = relayLine(line);
		assert.ok(made);
		keepDraft(kept, ORG.id, { ...NEW_DRAFT, add: true, step: 'host', host: HOST });
		bringLine(kept, ORG.id, line);
		assert.equal(draftFor(kept, ORG.id, made)?.add, true);
		assert.equal(draftFor(kept, ORG.id, { ...made, address: '198.51.100.99' })?.add, false);
		assert.deepEqual([draftFor(kept, ORG.id, { ...made, ca_key: 'x' })?.add, draftFor(kept, ORG.id, { ...made, ca_key: 'x' })?.step], [false, 'create']);
	});

	test('it goes on where it was: at the kept step, or where a relay that never connected was left', () => {
		const relay = (last_seen_at: string | null) => ({ last_seen_at });
		assert.equal(resumeAt({ ...NEW_DRAFT, step: 'try' }, relay('2026-12-31T00:00:00Z')), 'try');
		assert.equal(resumeAt(null, relay(null)), 'start');
		assert.equal(resumeAt(null, relay('2026-12-31T00:00:00Z')), null);
		assert.equal(resumeAt(null, null), null);
	});
});

describe('the pages', () => {
	const setup = (relay: object | null, over: object = {}) => {
		const parsed = parseRelaySetup({ ...answer, relay, ...over });
		assert.ok(parsed);
		return parsed;
	};
	const page = (relay: object | null, over: object = {}, owner = false) => {
		setPageUrl(`http://console.example/orgs/${ORG.id}/relay`);
		return render(RelayPage as never, { props: { data: { ...SHELL, owner, org: ORG, setup: setup(relay, over), hosts: [{ id: HOST, name: 'web-1' }], message: null, asked: false } } as never }).body;
	};
	const guide = (from: string, relay: Relay | object | null = null, add = false) => render(RelayGuide as never, { props: { orgId: ORG.id, setup: setup(relay), hosts: [{ id: HOST, name: 'web-1' }], add, from, done: () => {}, cancel: () => {} } as never }).body;

	test('before: what it takes and one button; nobody who may not set one up sees the button', () => {
		assert.match(page(null), /Google Cloud for now\. Azure and AWS are planned\.[\s\S]*href="\/account\/help"[\s\S]*Google account with billing[\s\S]*can reach your hosts[\s\S]*Set up an SSH relay/);
		assert.doesNotMatch(page(null, { may_set_up: false }), /Set up an SSH relay|You need/);
	});

	test('with a relay: its hosts, who set it up, one more host, and no form', () => {
		const html = page({ ...held, last_seen_at: '2026-12-31T00:00:00Z' });
		assert.match(html, /Set up by Ann[\s\S]*web-1[\s\S]*Add a host to the relay[\s\S]*Remove the relay/);
		assert.doesNotMatch(html, /no longer an owner|Google project ID|Start script/);
		assert.match(page({ ...held, google_project: 'demo-project' }, {}, true), /<details[\s\S]*Google project ID/);
		assert.doesNotMatch(page({ ...held, google_project: 'demo-project' }), /Google project ID|Add a host to the relay/);
	});

	test('the person who made it is no longer the owner: what they can reach, and the block that ends it', () => {
		const html = page({ ...held, set_by: { name: 'Sam', email: '', owner: false } });
		assert.match(html, /Sam is no longer an owner, but can still reach these hosts: web-1[\s\S]*rm it/);
		assert.match(page({ ...held, set_by: { name: '', email: '', owner: false } }), /The person who set up the relay is no longer/);
	});

	const left = { host_id: OTHER, name: 'old-1 网', left_at: '2026-12-31T00:00:00.123456Z' };
	test('hosts that still trust a relay they had: shown with the block, also without a relay', () => {
		for (const html of [page(null, { may_set_up: false, left_hosts: [left] }), page(held, { left_hosts: [left] })]) {
			assert.match(html, /These hosts still trust the key[\s\S]*old-1 网[\s\S]*Left the relay[\s\S]*datetime="2026-12-31T00:00:00.123456Z"[\s\S]*rm it[\s\S]*I ran it on all of them/);
		}
		assert.doesNotMatch(page(held), /still trust the key of a relay that|I ran it/);
		for (const bad of [{}, [1], [{ ...left, host_id: 'x' }], [{ ...left, left_at: null }], [{ ...left, name: '' }]]) assert.equal(parseRelaySetup({ ...answer, left_hosts: bad }), null);
	});

	test('the next owner finds them, also where no relay may be set up', async () => {
		const open = async (left_hosts: object[], role = 'owner') => {
			const fetch = async (url: string) => Response.json({ code: 'ok', msg: '', payload: url.endsWith('/relay') ? { ...answer, may_set_up: false, left_hosts } : { items: [] } });
			const event = { depends: () => {}, fetch, params: { id: ORG.id }, parent: async () => ({ ...SHELL, owner: false, orgs: [{ ...ORG, role }] }), url: new URL(`http://console.example/orgs/${ORG.id}/relay`) };
			return (await load(event as never)) as { setup: { left_hosts: object[] } | null };
		};
		assert.deepEqual((await open([left])).setup?.left_hosts, [left]);
		await assert.rejects(open([]), { status: 404 });
		await assert.rejects(open([left], 'admin'), { status: 404 });
	});

	test('the ones that are done go back as they came, at most 50 at once', () => {
		assert.deepEqual(leftDoneBodies([]), []);
		assert.deepEqual(leftDoneBodies([left]), [{ hosts: [{ host_id: OTHER, left_at: left.left_at }] }]);
		const many = Array.from({ length: 101 }, (_, n) => ({ ...left, name: `h${n}`, left_at: `2026-12-31T00:00:00.${String(n).padStart(6, '0')}Z` }));
		const bodies = leftDoneBodies(many);
		assert.deepEqual(bodies.map((body) => body.hosts.length), [50, 50, 1]);
		assert.deepEqual(bodies.flatMap((body) => body.hosts.map((row) => row.left_at)), many.map((row) => row.left_at));
	});

	test('a link can only fill the line in: the arrival page calls no API, and the guide saves only after the passkey', () => {
		const read = (file: string) => readFileSync(new URL(file, import.meta.url), 'utf8');
		assert.doesNotMatch(read('../src/routes/relay-setup/+page.svelte') + read('../src/routes/relay-setup/+page.ts'), /apiCall|apiFetch|fetch\(|enhance/);
		const writes = read('../src/routes/orgs/[id]/relay/RelayGuide.svelte').split("method: '");
		assert.equal(writes.length, 2);
		assert.match(writes[0], /async function save\(\) \{\s*if \([^\n]*!\(await passkey\.pass\(\)\)\) return;/);
		assert.match(writes[1], /^PUT'/);
	});

	test('the page has the guide in one place, so that saving the first relay does not start it anew', () => {
		const source = readFileSync(new URL('../src/routes/orgs/[id]/relay/+page.svelte', import.meta.url), 'utf8');
		assert.equal(source.split('<SetUpRelay').length, 2);
	});

	test('the switch at Nobody says so', () => assert.match(page({ ...held, state: 'asleep' }, { off: true }), /turned off on this server/));

	test('each step opens the setup page at its part, and names its address', () => {
		assert.equal(setupPage('https://approve.example.com'), 'https://approve.example.com/relay-setup');
		assert.match(guide('passkey'), /href="https:\/\/approve\.example\.com\/relay-setup"[\s\S]*approve\.example\.com<\/p>/);
		assert.match(guide('create'), /relay-setup#create"[\s\S]*Take commands only from approve\.example\.com/);
		assert.match(guide('start', held), /relay-setup#start"[\s\S]*deploybot-setup:/);
		assert.match(guide('try', held), /open an SSH session on web-1/);
		// Without a saved relay there is nothing to start.
		assert.doesNotMatch(guide('start'), /deploybot-setup:/);
	});

	test('another relay in the place of this one: the guide says so and names the hosts before the save', () => {
		const kept = store();
		keepDraft(kept, ORG.id, { ...NEW_DRAFT, step: 'create', line });
		const had = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
		Object.defineProperty(globalThis, 'localStorage', { value: kept, configurable: true });
		try {
			const other = { ...held, ca_key: `${held.ca_key.slice(0, -4)}AAAA` };
			assert.match(guide('host', other, true), /takes the place of the present one at [\s\S]*they still trust the present relay[^<]*: web-1 网\./);
			assert.doesNotMatch(guide('host', held, true), /takes the place/);
		} finally {
			if (had) Object.defineProperty(globalThis, 'localStorage', had);
			else delete (globalThis as { localStorage?: unknown }).localStorage;
		}
	});

	test('the console never shows a command for Google Cloud, and sends no address or key to the setup page', () => {
		const source = ['../src/lib/relay-guide.ts', '../src/routes/orgs/[id]/relay/RelayGuide.svelte', '../src/routes/orgs/[id]/relay/SetUpRelay.svelte', '../src/routes/relay-setup/+page.svelte'].map((file) => readFileSync(new URL(file, import.meta.url), 'utf8')).join('\n');
		assert.doesNotMatch(source, /curl|gcloud|relay-setup\.sh|bash /);
		assert.deepEqual([...source.matchAll(/@render page\((.*?), t\(/g)].map((found) => found[1]), ["''", "'create'", '`host=${draft.host}`', "'start'"]);
	});
});
