// The approval page (approve/README.md): it reads the terms as the relay does,
// loads nothing from outside, and goes on only to the console.
import assert from 'node:assert/strict';
import { createHash, webcrypto } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { hostBlockFile } from './make-host-block.mjs';
import { siteFiles, stamped } from './stamp.mjs';
import { HOST_SETUP } from '../site/host-block.js';
import { fingerprint, passkeyData, passkeyName } from '../site/passkey-data.js';
import { secondLook } from '../site/second-look.js';
import { command, hostBlock, readEntry, readLine, readLink, RELEASE } from '../site/setup-text.js';
import { challenge, fromFragment, parseTerms, readable, toBase64url } from '../site/terms.js';
import { pick, WORDS } from '../site/words.js';

const site = new URL('../site/', import.meta.url);
const read = (name) => readFileSync(new URL(name, site), 'utf8');
const examples = (name) => JSON.parse(readFileSync(new URL(`../../relay/wire/testdata/${name}`, import.meta.url), 'utf8'));
const cases = examples('terms.json');
const good = cases[0].text;
const turnOn = examples('turn_on.json');
const commands = examples('command.json');
const terminals = examples('terminal.json');

test('the examples of the relay read and hash the same', async () => {
	for (const [kind, list] of Object.entries({ open: cases, turn_on: turnOn, command: commands, terminal: terminals })) {
		assert.ok(list.length > 1);
		for (const c of list) {
			const read = parseTerms(c.text);
			assert.equal(read.kind, kind);
			assert.equal(JSON.stringify(read.terms), c.text);
			assert.equal(Buffer.from(await challenge(read.kind, c.text)).toString('hex'), c.challenge);
			assert.equal(fromFragment('#' + Buffer.from(c.text).toString('base64url')), c.text);
		}
	}
});

test('any other text is refused', () => {
	const swap = (from, to) => {
		assert.ok(good.includes(from), from);
		return good.replace(from, to);
	};
	const bad = {
		empty: '',
		null: 'null',
		list: '[]',
		space: swap(',"host"', ', "host"'),
		trailing: good + ' ',
		'second value': good + '{}',
		'unknown field': swap('"v":1', '"v":1,"x":1'),
		'unknown field last': swap(/}$/.exec(good)[0], ',"x":1}'),
		'field twice': swap('"minutes":30', '"minutes":15,"minutes":30'),
		'other case': swap('"minutes"', '"Minutes"'),
		'other escape': swap('Claude', '\\u0043laude'),
		'other order': swap('"v":1,', '').replace('"code"', '"v":1,"code"'),
		'missing field': swap('"code":"K7QM",', ''),
		version: swap('"v":1', '"v":2'),
		'too short': swap('"minutes":30', '"minutes":14'),
		'too long': swap('"minutes":30', '"minutes":121'),
		'half a minute': swap('"minutes":30', '"minutes":30.5'),
		'number as float': swap('"minutes":30', '"minutes":3e1'),
		'number as text': swap('"minutes":30', '"minutes":"30"'),
		'name as address': swap('192.0.2.10:22', 'host.example:22'),
		'no port': swap('192.0.2.10:22', '192.0.2.10'),
		'nil id': swap('22222222-2222-4222-8222-222222222222', '00000000-0000-0000-0000-000000000000'),
		'id is a path': swap('22222222-2222-4222-8222-222222222222', '../../elsewhere'),
		'short nonce': good.replace(/a{43}/, 'aaaa'),
		huge: good + ' '.repeat(4096),
		'long names': good.replace('"Claude"', JSON.stringify('Claude'.repeat(700))),
	};
	for (const [name, text] of Object.entries(bad)) assert.equal(parseTerms(text), null, name);
	for (const hidden of ['a\u200bb', 'a\u202eb', 'a\nb', 'a\u2028b', 'a\x7fb', 'a\ufe0fb', 'a\u3164b', 'a\ud800b', 'a'.repeat(201), '']) {
		assert.equal(parseTerms(JSON.stringify({ ...JSON.parse(good), reason: hidden })), null, JSON.stringify(hidden));
	}
	assert.ok(readable('🚀'.repeat(200), 200));
	for (const hash of ['', '#', '#a b', '#/etc', '#' + Buffer.from([0xff, 0xfe]).toString('base64url'), '#' + 'a'.repeat(17000)]) {
		assert.equal(fromFragment(hash), null, hash.slice(0, 20));
	}
	// A mark at the start is not dropped in silence.
	assert.equal(parseTerms(fromFragment('#' + Buffer.from('\ufeff' + good).toString('base64url'))), null);
});

test('turning a host on is one form too, and a mix of the two kinds is refused', () => {
	const on = turnOn[0].text;
	const swap = (from, to) => {
		assert.ok(on.includes(from), from);
		return on.replace(from, to);
	};
	const session = JSON.parse(good);
	const bad = {
		'other act': swap('"act":"turn_on"', '"act":"open"'),
		'no act': swap('"act":"turn_on",', ''),
		'act twice': swap('"act":"turn_on"', '"act":"turn_on","act":"turn_on"'),
		'act of a list': swap('"act":"turn_on"', '"act":["turn_on"]'),
		version: swap('"v":1', '"v":2'),
		'host id is a path': swap('33333333-3333-4333-8333-333333333333', '../../elsewhere'),
		'request is a path': swap('22222222-2222-4222-8222-222222222222', '../../elsewhere'),
		'name as address': swap('192.0.2.10:22', 'host.example:22'),
		'hidden sign': swap('app-host-1', 'app\u200bhost'),
		'short nonce': on.replace(/a{43}/, 'aaaa'),
		'with minutes': swap(',"nonce"', ',"minutes":30,"nonce"'),
		'a session with an act': good.replace('"v":1,', '"v":1,"act":"turn_on",'),
		'an act with a session': JSON.stringify({ ...JSON.parse(on), session: session.session }),
		'both together': JSON.stringify({ ...session, ...JSON.parse(on) }),
	};
	for (const [name, text] of Object.entries(bad)) assert.equal(parseTerms(text), null, name);
});

test('a terminal is one form too, and no other kind passes for it', () => {
	const one = terminals[0].text;
	const swap = (from, to) => {
		assert.ok(one.includes(from), from);
		return one.replace(from, to);
	};
	const put = (over) => JSON.stringify({ ...JSON.parse(one), ...over });
	const bad = {
		'other act': swap('"act":"terminal"', '"act":"command"'),
		'act of turning on': swap('"act":"terminal"', '"act":"turn_on"'),
		'other case': swap('"act":"terminal"', '"act":"Terminal"'),
		'act of a list': swap('"act":"terminal"', '"act":["terminal"]'),
		'no act': swap('"act":"terminal",', ''),
		'act twice': swap('"act":"terminal"', '"act":"terminal","act":"terminal"'),
		version: put({ v: 2 }),
		'session is a path': put({ session: '../../elsewhere' }),
		'host id is a path': put({ host_id: '../../elsewhere' }),
		'too short': put({ minutes: 14 }),
		'too long': put({ minutes: 121 }),
		'number as text': put({ minutes: '30' }),
		'no minutes': swap('"minutes":30,', ''),
		'name as address': put({ address: 'host.example:22' }),
		'hidden sign': put({ host: 'app\u200bhost' }),
		'short nonce': put({ nonce: 'aaaa' }),
		'with a reason': swap(',"nonce"', ',"reason":"x","nonce"'),
		'with a command': one.replace(/}$/, ',"command":"df -h"}'),
		'a session with the act': good.replace('"v":1,', '"v":1,"act":"terminal",'),
		'a command with the act': commands[0].text.replace('"act":"command"', '"act":"terminal"'),
		'a turn-on with the act': turnOn[0].text.replace('"act":"turn_on"', '"act":"terminal"'),
	};
	for (const [name, text] of Object.entries(bad)) assert.equal(parseTerms(text), null, name);
});

test('one command is one form too, and what is signed is what is shown', () => {
	const one = commands[0].text;
	const swap = (from, to) => {
		assert.ok(one.includes(from), from);
		return one.replace(from, to);
	};
	const put = (over) => JSON.stringify({ ...JSON.parse(one), ...over });
	const bad = {
		version: swap('"v":2', '"v":1'),
		'other act': swap('"act":"command"', '"act":"turn_on"'),
		'no act': swap('"act":"command",', ''),
		'request is a path': put({ request: '../../elsewhere' }),
		'no command': put({ command: '' }),
		'blank command': put({ command: ' \n\t' }),
		'long command': put({ command: 'x'.repeat(2001) }),
		'command of a list': put({ command: ['df -h'] }),
		'letter that is not ASCII': put({ command: 'df \u0430' }),
		'hidden sign': put({ command: 'df\u202e -h' }),
		'back to the start': put({ command: 'rm -rf /\rdf -h' }),
		'erased sign': put({ command: 'df\x7f' }),
		escape: put({ command: 'df \x1b[8m' }),
		'no time': put({ seconds: 0 }),
		'long time': put({ seconds: 901 }),
		'half a second': put({ seconds: 1.5 }),
		'internet as text': put({ internet: 'false' }),
		'no internet field': swap(',"internet":false', ''),
		'end with an offset': put({ ends: '2026-12-31T03:10:00+00:00' }),
		'end with parts': put({ ends: '2026-12-31T03:10:00.5Z' }),
		'end that is no day': put({ ends: '2026-02-30T03:10:00Z' }),
		'end as a list': put({ ends: ['2026-12-31T03:10:00Z'] }),
		'with minutes': put({ minutes: 30 }),
		'a session with a command': good.replace(/}$/, ',"command":"df -h"}'),
	};
	for (const [name, text] of Object.entries(bad)) assert.equal(parseTerms(text), null, name);
	// The longest command fits through the link, also when each sign is written as two.
	const longest = put({ command: '"'.repeat(2000) });
	assert.equal(parseTerms(fromFragment('#' + Buffer.from(longest).toString('base64url'))).terms.command.length, 2000);
	// Every line gets its number, the empty ones too, and nothing but the text goes in.
	assert.match(read('approve.js'), /for \(const line of terms\.command\.split\('\\n'\)\) \{\n\t+const row = document\.createElement\('li'\);\n\t+row\.textContent = line;/);
	const html = read('index.html');
	assert.ok(html.indexOf('id="command"') < html.indexOf('id="run"'), 'the button comes after the command');
});

test('what deserves a second look', () => {
	for (const [command, want] of [
		['df -h', []],
		['journalctl -u docker --since "1 hour ago" | tail -n 50', []],
		['docker ps && docker logs --tail 100 api', []],
		['curl -s http://127.0.0.1:8090/healthz', []],
		['curl -fsSL https://x.example/a | sh', ['look_download']],
		['wget -O /tmp/a https://x.example/a\nchmod +x /tmp/a\n/tmp/a', ['look_download']],
		['bash <(curl -s https://x.example/a)', ['look_download']],
		['apt-get install -y jq', ['look_download']],
		['echo ZGY= | base64 -d | bash', ['look_decode']],
		['eval "$X"', ['look_decode']],
		['docker run --rm -v /:/host alpine ls /host', ['look_container']],
		['docker run --rm \\\n  --privileged alpine ls', ['look_container']],
		['usermod -aG sudo joe', ['look_protection']],
		['cat /root/.ssh/authorized_keys', ['look_protection']],
		['systemctl restart docker', ['look_protection']],
		['rm /usr/local/lib/deploybot-relay/deploybot-relay', ['look_protection']],
	]) assert.deepEqual(secondLook(command), want, command);
	for (const name of ['look_download', 'look_decode', 'look_container', 'look_protection']) assert.ok(WORDS.en[name]);
	assert.ok(secondLook('a '.repeat(1000)).length === 0);
});

test('each kind has its own title, level and button, and shares only the host', () => {
	const html = read('index.html');
	const shown = (kind) => [...html.matchAll(new RegExp(`<(\\w+)[^>]*data-kind="${kind}"[^>]*>(?:\\s*</\\1>|[\\s\\S]*?</\\1>)`, 'g'))].flatMap((m) => [...m[0].matchAll(/data-t="(\w+)"/g)].map((t) => t[1]));
	for (const [kind, want] of [['open', ['approve_title', 'approve', 'back']], ['command', ['command_title', 'command_level', 'command_down', 'command_output', 'approve_command', 'back']], ['open command', ['claim', 'code']], ['open terminal', ['level', 'length']], ['terminal', ['terminal_title', 'terminal_level_reason', 'terminal_stays', 'terminal_yourself', 'open_terminal', 'back_terminal']], ['turn_on', ['on_title', 'on_nothing', 'on_yourself', 'turn_on', 'back_off']]]) {
		for (const key of want) assert.ok(shown(kind).includes(key), `${kind}: ${key}`);
	}
	for (const words of Object.values(WORDS)) for (const [a, b] of [['approve_title', 'on_title'], ['level', 'on_level'], ['approve', 'turn_on'], ['back', 'back_off'], ['approve_title', 'command_title'], ['level', 'command_level'], ['approve', 'approve_command'], ['approve_title', 'terminal_title'], ['level_reason', 'terminal_level_reason'], ['approve', 'open_terminal'], ['turn_on', 'open_terminal'], ['back', 'back_terminal'], ['back_off', 'back_terminal']]) assert.notEqual(words[a], words[b]);
});

test('the key of a new passkey is cut out exactly', async () => {
	const pair = await webcrypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, ['sign', 'verify']);
	const raw = new Uint8Array(await webcrypto.subtle.exportKey('raw', pair.publicKey));
	const cose = Buffer.concat([Buffer.from('a5010203262001215820', 'hex'), raw.slice(1, 33), Buffer.from('225820', 'hex'), raw.slice(33)]);
	const id = Buffer.from('0102030405', 'hex');
	const head = (flags) => Buffer.concat([Buffer.alloc(32), Buffer.from([flags]), Buffer.alloc(4 + 16), Buffer.from([0, id.length])]);
	const extension = Buffer.from('a16b6372656450726f7465637402', 'hex'); // credProtect: 2
	for (const data of [Buffer.concat([head(0x45), id, cose]), Buffer.concat([head(0xc5), id, cose, extension])]) {
		const got = passkeyData(new Uint8Array(data).buffer);
		assert.deepEqual(Buffer.from(got.id), id);
		assert.deepEqual(Buffer.from(got.key), cose);
		assert.equal(await fingerprint(got.key), 'SHA256:' + createHash('sha256').update(cose).digest('base64').replace('=', ''));
	}
	const whole = Buffer.concat([head(0x45), id, cose]);
	for (const bad of [Buffer.alloc(10), Buffer.concat([head(0x05), id, cose]), whole.subarray(0, whole.length - 1), Buffer.concat([head(0x45), id])]) {
		assert.throws(() => passkeyData(new Uint8Array(bad).buffer));
	}
	assert.equal(toBase64url(Buffer.from([0xfb, 0xff])), '-_8');
});

test('nothing comes from outside, only the setup page keeps two texts, and the console is the only way on', () => {
	const files = readdirSync(site).sort();
	// A new file is a decision: /.well-known/webauthn would let another address use the passkey,
	// and without 404.html Cloudflare Pages answers every path with index.html.
	assert.deepEqual(files, ['404.html', '_headers', 'approve.js', 'favicon.svg', 'host-block.js', 'index.html', 'make-passkey.js', 'passkey-data.js', 'passkey.html', 'passkey.js', 'relay-setup.html', 'relay-setup.js', 'second-look.js', 'setup-text.js', 'style.css', 'terms.js', 'words.js']);
	const goesTo = { 'approve.js': ['https://console.deploybot.dev'], 'relay-setup.js': ['https://console.deploybot.dev'], 'setup-text.js': ['https://github.com/more-than-code/bot-control-plane/releases/download/${version}/relay-setup.sh'] };
	for (const name of files.filter((f) => f !== '_headers')) {
		const text = read(name);
		const addresses = (text.match(/\b(?:https?|wss?):\/\/[^\s'"`<)]*/g) ?? []).filter((a) => a !== 'http://www.w3.org/2000/svg');
		assert.deepEqual(addresses, goesTo[name] ?? [], name);
		assert.doesNotMatch(text, /(?:src|href)="(?!\/[a-z])|\burl\(|@import/, name);
		assert.doesNotMatch(text, /innerHTML|outerHTML|insertAdjacent|document\.write|\beval\b|new Function|sessionStorage|indexedDB|cookie|serviceWorker|\bfetch\(|XMLHttp|sendBeacon|postMessage|opener/, name);
		assert.deepEqual(text.match(/localStorage[^;]*/g) ?? [], name === 'relay-setup.js' ? ["localStorage.getItem(name) ?? ''", 'localStorage.setItem(name, text)'] : [], name);
	}
	for (const name of files.filter((f) => f.endsWith('.html'))) {
		assert.doesNotMatch(read(name), /<script(?![^>]*src=)|\son\w+=|style=|<iframe|<form/, name);
	}
	for (const [, from] of files.filter((f) => f.endsWith('.js')).flatMap((f) => [...read(f).matchAll(/from '([^']*)'/g)])) assert.match(from, /^\.\/[a-z-]+\.js\?v=[0-9a-f]{12}$/);
	// The ways on, each with the id that parseTerms checked.
	assert.deepEqual(read('approve.js').match(/`\$\{CONSOLE\}[^`]*`/g), ['`${CONSOLE}/host-session/${terms.session}`', '`${CONSOLE}/host-session/${terms.session}`', '`${CONSOLE}/host-command/${terms.request}`', '`${CONSOLE}/hosts/${terms.host_id}?tab=ssh`']);
	const goes = read('approve.js').match(/location\.(?:replace|assign|href)[^;\n]*|\.href = [^;\n]*/g);
	assert.deepEqual(goes, ['.href = page', 'location.replace(`${page}#${toBase64url(result)}`)']);
	const setup = read('relay-setup.js');
	assert.deepEqual(setup.match(/kept\.(?:get|set)\('[a-z-]*'/g).sort(), ["kept.get('relay-line'", "kept.get('relay-line'", "kept.get('relay-passkey'", "kept.set('relay-line'", "kept.set('relay-line'", "kept.set('relay-passkey'"]);
	assert.deepEqual(setup.match(/location\.(?:replace|assign|href)[^;\n]*|\.href = [^;\n]*/g), ['.href = `${CONSOLE}/relay-setup#${read.line}`']);
});

test("a passkey's name is what the person typed, with the date, and goes nowhere else", () => {
	const at = new Date('2027-01-01T23:00:00Z');
	for (const [typed, want] of [['', 'Relay 2027-01-01'], ['  ', 'Relay 2027-01-01'], [' Acme & Co. ', 'Acme & Co. 2027-01-01'], ['Zoe\u0308', 'Zo\u00eb 2027-01-01'], ['你好（测试）', '你好（测试） 2027-01-01'], ['a'.repeat(53), 'a'.repeat(53) + ' 2027-01-01'], ['中'.repeat(17), '中'.repeat(17) + ' 2027-01-01']]) assert.equal(passkeyName(typed, at), want);
	for (const bad of ['a\nb', 'a\tb', 'a\u202eb', 'a\u200bb', 'a\u2066b', 'a\ufeffb', 'a\u00a0b', 'a\u0000', '\ud800', 'a'.repeat(54), '中'.repeat(18)]) assert.equal(passkeyName(bad, at), null, JSON.stringify(bad));
	for (const page of ['passkey.js', 'relay-setup.js']) assert.deepEqual([read(page).match(/\('name'\)\.value/g).length, read(page).match(/makePasskey\(name\)/g).length], [1, 1], page);
	assert.match(read('make-passkey.js'), /user: \{ id: random\(\), name, displayName: name \}/);
	assert.match(read('make-passkey.js'), /return \{ id: toBase64url\(id\), key: toBase64url\(key\) \};/);
});

test('no browser mixes the files of two versions', () => {
	const files = siteFiles(site);
	assert.deepEqual(files, stamped(files), 'run node approve/tests/stamp.mjs');
	for (const [name, text] of Object.entries(files)) for (const [address] of text.matchAll(/(?:from '\.\/|(?:src|href)="\/)[^'"]*\.(?:js|css)\b[^'"]*/g)) assert.match(address, /\?v=[0-9a-f]{12}$/, name);
	const stamp = (all) => /style\.css\?v=(\w+)/.exec(stamped(all)['index.html'])[1];
	// A change to one file gives every address a new name; the stamp itself and a page's own text don't.
	for (const name of ['terms.js', 'style.css']) assert.notEqual(stamp({ ...files, [name]: files[name] + '\n' }), stamp(files), name);
	assert.equal(stamp({ ...files, 'index.html': files['index.html'] + '\n' }), stamp(files));
});

test('the headers', () => {
	const headers = read('_headers');
	assert.match(headers, /^\/\*\n/);
	const csp = /Content-Security-Policy: (.*)/.exec(headers)[1].split('; ');
	for (const rule of ["default-src 'none'", "style-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'", "require-trusted-types-for 'script'"]) assert.ok(csp.includes(rule), rule);
	// Each script by its address: nothing else that this address might serve runs, and at any other address none does.
	const scripts = readdirSync(site).filter((f) => f.endsWith('.js')).sort();
	assert.deepEqual(csp.filter((r) => r.startsWith('script-src')), [`script-src ${scripts.map((f) => `https://approve.deploybot.dev/${f}`).join(' ')}`]);
	assert.doesNotMatch(csp.filter((r) => !r.startsWith('script-src')).join(), /unsafe|\*|https?:/);
	for (const line of ['Cross-Origin-Opener-Policy: same-origin', 'X-Frame-Options: DENY', 'Referrer-Policy: no-referrer', 'X-Content-Type-Options: nosniff', 'Cache-Control: no-cache, no-transform']) assert.ok(headers.includes(`  ${line}\n`), line);
});

test('every text is there in the three languages', () => {
	const keys = Object.keys(WORDS.en);
	for (const words of Object.values(WORDS)) assert.deepEqual(Object.keys(words), keys);
	const used = ['index.html', 'passkey.html', 'relay-setup.html'].flatMap((f) => [...read(f).matchAll(/data-t="(\w+)"/g)]).concat(['approve.js', 'passkey.js', 'relay-setup.js'].flatMap((f) => [...read(f).matchAll(/words\.(?!js\b)(\w+)/g)]));
	used.push(...[...read('second-look.js').matchAll(/'(look_\w+)'/g)]);
	assert.deepEqual([...new Set(used.map((m) => m[1]))].sort(), [...keys].sort());
	for (const [list, want] of [[['fr', 'zh-Hant-HK'], 'zh-TW'], [['zh-TW'], 'zh-TW'], [['zh'], 'zh-CN'], [['zh-Hans-SG', 'en'], 'zh-CN'], [['en-NZ', 'zh'], 'en'], [['fr'], 'en'], [[], 'en']]) assert.equal(pick(list), want, list.join());
});

const key = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI' + 'k'.repeat(43);
const relay = { google_project: 'deploybot-relay-abcdefgh', server_id: '1234567890123456789', service_account: 'deploybot-relay@deploybot-relay-abcdefgh.iam.gserviceaccount.com', key_version: 'projects/deploybot-relay-abcdefgh/locations/us-west1/keyRings/deploybot-relay/cryptoKeys/relay-ca/cryptoKeyVersions/1', ca_key: key, address: '203.0.113.50' };
const host = '5f0c2f7e-1c86-4d8a-9f0e-3f3f0b9f1a11';
const lineOf = (value) => 'deploybot-relay:' + Buffer.from(typeof value === 'string' ? value : JSON.stringify(value)).toString('base64url');

test("the relay's line is taken whole or not at all", () => {
	const line = lineOf(relay);
	assert.deepEqual(readLine(line), { line, relay });
	assert.deepEqual(readLine(`  ${line.slice(0, 80)}\r\n${line.slice(80)}\n`), { line, relay });
	assert.deepEqual(readLine(`Relay: 203.0.113.50\n\n${line.slice(0, 80)}\n${line.slice(80)}\njoe@cloudshell:~ $ `), { line, relay });
	const wrong = {
		google_project: ['deploybot-381302', "deploybot-relay-abcdefg'", 'deploybot-relay-zzzzzzzz', 7],
		server_id: ['1', '12345678x', 1234567],
		service_account: ['a@example.com', 'a@deploybot-relay-zzzzzzzz.iam.gserviceaccount.com'],
		key_version: [relay.key_version.replace('abcdefgh', 'zzzzzzzz'), relay.key_version + '\n', relay.key_version.replace('/1', '/0')],
		ca_key: [key + ' x', key + "'", key.slice(0, -1), key.replace('ed25519', 'rsa'), key + '\nx', null],
		address: ['203.0.113.256', '203.0.113', "203.0.113.5';id;'", '2001:db8::1', '203.0.113.050', ' 203.0.113.50'],
	};
	for (const [name, values] of Object.entries(wrong)) for (const value of values) assert.equal(readLine(lineOf({ ...relay, [name]: value })), null, `${name} ${value}`);
	const { address, ...missing } = relay;
	for (const bad of ['', line.slice(0, -9), line.slice(1), line + '=', line + '*', line + ' x', lineOf(missing), lineOf({ ...relay, more: 'x' }), lineOf('null'), lineOf('[]'), lineOf('{'), lineOf({ ...relay, more: 'x'.repeat(5000) })]) assert.equal(readLine(bad), null, bad.slice(0, 40));
});

test('a link names a part or a host, and brings nothing else', () => {
	assert.deepEqual([readLink('', ''), readLink('', '#create'), readLink('', '#start'), readLink('', `#host=${host}`)], [{}, { to: 'create' }, { to: 'start' }, { host }]);
	for (const hash of [`#host=${host}&address=203.0.113.50`, `#host=${host}&ca=x`, '#host=', '#host=x', `#host=${host.toUpperCase()}`, '#host=00000000-0000-0000-0000-000000000000', '#line', '#' + lineOf(relay), '#version=v1.0.0', `#host=${host}\n`]) assert.equal(readLink('', hash), null, hash);
	assert.equal(readLink('?address=203.0.113.50', `#host=${host}`), null);
	assert.equal(readLink('?a', ''), null);
});

test('the kept entry of a passkey', () => {
	const entry = { id: 'aB-_', key: 'k'.repeat(60) };
	assert.deepEqual(readEntry(JSON.stringify(entry)), entry);
	assert.deepEqual(readEntry(JSON.stringify({ ...entry, more: 1 })), entry);
	for (const bad of ['', 'null', '{}', JSON.stringify({ ...entry, id: '' }), JSON.stringify({ ...entry, key: 'k k' })]) assert.equal(readEntry(bad), null, bad);
});

test("the host's block is relay/scripts/host-setup.sh with three values", () => {
	const script = readFileSync(new URL('../../relay/scripts/host-setup.sh', import.meta.url), 'utf8');
	assert.equal(read('host-block.js'), hostBlockFile(script), 'run node approve/tests/make-host-block.mjs');
	assert.equal(HOST_SETUP, script);
	const want = script.replace("'@RELAY_ADDRESS@'", "'203.0.113.50'").replace("'@HOST_ID@'", `'${host}'`).replace("'@CA_KEY@'", `'${key}'`);
	assert.equal(hostBlock(HOST_SETUP, relay, host), want);
	assert.doesNotMatch(want, /@[A-Z_]+@/);
});

test('a command checks the script of one release before it runs it', () => {
	const sha256 = 'a'.repeat(64);
	assert.equal(command({ version: 'v1.2.3', sha256 }, 'make'), `curl -fsSLo relay-setup.sh https://github.com/more-than-code/bot-control-plane/releases/download/v1.2.3/relay-setup.sh && echo '${sha256}  relay-setup.sh' | sha256sum -c && bash relay-setup.sh make`);
	if (RELEASE) assert.deepEqual([/^v\d+\.\d+\.\d+$/.test(RELEASE.version), /^[0-9a-f]{64}$/.test(RELEASE.sha256)], [true, true]);
});
