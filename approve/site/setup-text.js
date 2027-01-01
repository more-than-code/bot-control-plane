// The texts that the setup page takes and gives: the relay's line, the two
// commands and a host's block. What goes into a block is run as root, so only
// values of exactly these forms are taken, and only from the relay's line.
import { fromBase64url } from './terms.js?v=6febc5221073';

/** The release whose setup script the commands run, and the script's SHA-256. Null until there is one. */
export const RELEASE = { version: 'v0.2.80', sha256: '5c2e7c5833bc3dbbfee9be73e39c1f1523a871f861fa2e56bc3b74f16b1de0cf' };

const ID = '(?!0{8}-)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}';
const NUMBER = '(?:25[0-5]|2[0-4]\\d|1\\d\\d|[1-9]?\\d)';
const PREFIX = 'deploybot-relay:';
const FIELDS = {
	google_project: /^deploybot-relay-[a-z]{8}$/,
	server_id: /^[0-9]{6,20}$/,
	service_account: /^[a-z0-9-]{1,63}@deploybot-relay-[a-z]{8}\.iam\.gserviceaccount\.com$/,
	key_version: /^projects\/deploybot-relay-[a-z]{8}\/locations\/[a-z0-9-]{1,30}\/keyRings\/[A-Za-z0-9_-]{1,63}\/cryptoKeys\/[A-Za-z0-9_-]{1,63}\/cryptoKeyVersions\/[1-9][0-9]{0,8}$/,
	// An ed25519 key in SSH's own form always starts the same and has this length.
	ca_key: /^ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI[A-Za-z0-9+/]{43}$/,
	address: new RegExp(`^${NUMBER}(?:\\.${NUMBER}){3}$`),
};

/** What the address asks for after its #: {} for the whole page, {to} for one part, {host} for a host's block; null for anything else. */
export function readLink(search, hash) {
	if (search) return null;
	if (hash === '' || hash === '#') return {};
	if (hash === '#create' || hash === '#start') return { to: hash.slice(1) };
	const host = new RegExp(`^#host=(${ID})$`).exec(hash);
	return host && { host: host[1] };
}

/** The values of one whole line, or null. */
function parseLine(line) {
	const code = line.slice(PREFIX.length);
	if (line.length > 4096 || !/^[A-Za-z0-9_-]+$/.test(code)) return null;
	let relay;
	try {
		relay = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(fromBase64url(code)));
	} catch {
		return null;
	}
	if (relay === null || typeof relay !== 'object') return null;
	const names = Object.keys(FIELDS);
	if (Object.keys(relay).length !== names.length || !names.every((name) => typeof relay[name] === 'string' && FIELDS[name].test(relay[name]))) return null;
	const project = relay.google_project;
	if (!relay.service_account.endsWith(`@${project}.iam.gserviceaccount.com`) || !relay.key_version.startsWith(`projects/${project}/`)) return null;
	return { line, relay };
}

/** The last line of `relay-setup.sh make` and its six values, or null. The text may be the whole output, and a terminal may have broken the line. */
export function readLine(text) {
	const start = text.lastIndexOf(PREFIX);
	if (start < 0) return null;
	let line = '';
	for (const piece of text.slice(start, start + 8192).split('\n')) {
		line += piece.trim();
		const read = parseLine(line);
		if (read) return read;
	}
	return null;
}

/** The kept entry of a passkey, or null when it is not one. */
export function readEntry(text) {
	try {
		const { id, key } = JSON.parse(text);
		return /^[\w-]{1,1400}$/.test(id) && /^[\w-]{40,1400}$/.test(key) ? { id, key } : null;
	} catch {
		return null;
	}
}

/** Downloads the release's setup script to a file, checks it, and only then runs it. */
export function command({ version, sha256 }, part) {
	return `curl -fsSLo relay-setup.sh https://github.com/more-than-code/bot-control-plane/releases/download/${version}/relay-setup.sh && echo '${sha256}  relay-setup.sh' | sha256sum -c && bash relay-setup.sh ${part}`;
}

/** The block that lets the relay into one host. `relay` is from readLine and `host` from readLink. */
export function hostBlock(script, relay, host) {
	const values = { RELAY_ADDRESS: relay.address, HOST_ID: host, CA_KEY: relay.ca_key };
	return script.replace(/@(RELAY_ADDRESS|HOST_ID|CA_KEY)@/g, (_, name) => values[name]);
}
