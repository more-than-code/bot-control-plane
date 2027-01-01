import { HOST_SETUP } from './host-block.js?v=de2f068ca9e1';
import { makePasskey } from './make-passkey.js?v=de2f068ca9e1';
import { fingerprint, passkeyName } from './passkey-data.js?v=de2f068ca9e1';
import { command, hostBlock, readEntry, readLine, readLink, RELEASE } from './setup-text.js?v=de2f068ca9e1';
import { fromBase64url } from './terms.js?v=de2f068ca9e1';
import { translate } from './words.js?v=de2f068ca9e1';

const CONSOLE = 'https://console.deploybot.dev';
const words = translate(document, navigator.languages);
const $ = (id) => document.getElementById(id);
const link = readLink(location.search, location.hash);

// What a person needs again after the browser dropped the page. Neither is
// secret, and both are read as strictly as a pasted text when they come back.
const kept = {
	get(name) {
		try {
			return localStorage.getItem(name) ?? '';
		} catch {
			return '';
		}
	},
	set(name, text) {
		try {
			localStorage.setItem(name, text);
		} catch {
			$('storage').hidden = false;
		}
	},
};

async function showEntry(entry) {
	const short = await fingerprint(fromBase64url(entry.key));
	$('entry').textContent = JSON.stringify(entry);
	$('fingerprint').textContent = short;
	$('result').hidden = false;
}

async function showLine() {
	const text = $('line').value;
	const read = readLine(text);
	const short = read && (await fingerprint(fromBase64url(read.relay.ca_key.split(' ')[1])));
	if (text !== $('line').value) return; // changed meanwhile, and shown by its own call
	// Every host trusts the key of this line, so another relay never takes the place of the kept one by itself.
	const was = readLine(kept.get('relay-line'));
	const other = Boolean(read && was) && (read.relay.ca_key !== was.relay.ca_key || read.relay.address !== was.relay.address);
	$('other').hidden = !other;
	$('line-message').textContent = read || !text.trim() ? '' : words.setup_line_bad;
	$('line').setAttribute('aria-invalid', String(!read && text.trim() !== ''));
	$('relay').hidden = !read || other;
	$('block-part').hidden = !read || other || !link.host;
	if (!read || other) {
		$('block').textContent = '';
		$('go').removeAttribute('href');
		return;
	}
	kept.set('relay-line', read.line);
	$('address').textContent = read.relay.address;
	$('ca').textContent = short;
	$('go').href = `${CONSOLE}/relay-setup#${read.line}`;
	if (link.host) $('block').textContent = hostBlock(HOST_SETUP, read.relay, link.host);
}

$('make').addEventListener('click', async () => {
	if (!navigator.credentials || !window.PublicKeyCredential) {
		$('message').textContent = words.no_passkeys;
		return;
	}
	const name = passkeyName($('name').value, new Date());
	$('name').setAttribute('aria-invalid', String(!name));
	if (!name) {
		$('message').textContent = words.name_bad;
		$('name').focus();
		return;
	}
	$('make').disabled = true;
	$('message').textContent = '';
	try {
		const entry = await makePasskey(name);
		kept.set('relay-passkey', JSON.stringify(entry));
		await showEntry(entry);
		$('result').focus();
	} catch {
		$('message').textContent = words.failed;
	}
	$('make').disabled = false;
});

for (const button of document.querySelectorAll('[data-copy]')) {
	button.addEventListener('click', async () => {
		try {
			await navigator.clipboard.writeText($(button.dataset.copy).textContent);
			button.textContent = words.copied;
		} catch {
			button.textContent = words.copy_failed;
		}
	});
}

$('line').addEventListener('input', showLine);
$('other-take').addEventListener('click', async () => {
	const read = readLine($('line').value);
	if (!read) return;
	kept.set('relay-line', read.line);
	await showLine();
	$('line').focus();
});
// The console's next link can open in the same tab.
window.addEventListener('hashchange', () => location.reload());

if (!link || !RELEASE) {
	$('refused').textContent = link ? words.setup_not_yet : words.setup_bad_link;
} else {
	for (const part of ['make', 'start']) $(`command-${part}`).textContent = command(RELEASE, part);
	for (const id of ['passkey', 'create-top', 'relay-next', 'start']) $(id).hidden = Boolean(link.host);
	$('host-top').hidden = !link.host;
	if (link.host) {
		$('line-label').textContent = words.setup_line_host;
		$('host-id').textContent = link.host;
	}
	const entry = readEntry(kept.get('relay-passkey'));
	if (entry) await showEntry(entry);
	$('line').value = kept.get('relay-line');
	await showLine();
	$('steps').hidden = false;
	if (link.to) $(link.to).scrollIntoView();
}
