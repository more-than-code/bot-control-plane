import { makePasskey } from './make-passkey.js?v=de2f068ca9e1';
import { fingerprint, passkeyName } from './passkey-data.js?v=de2f068ca9e1';
import { fromBase64url } from './terms.js?v=de2f068ca9e1';
import { translate } from './words.js?v=de2f068ca9e1';

const words = translate(document, navigator.languages);
const $ = (id) => document.getElementById(id);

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
		$('entry').textContent = JSON.stringify(entry);
		$('fingerprint').textContent = await fingerprint(fromBase64url(entry.key));
		$('copy').textContent = words.copy;
		$('result').hidden = false;
		$('result').focus();
	} catch {
		$('message').textContent = words.failed;
	}
	$('make').disabled = false;
});

$('copy').addEventListener('click', async () => {
	try {
		await navigator.clipboard.writeText($('entry').textContent);
		$('copy').textContent = words.copied;
	} catch {
		$('copy').textContent = words.copy_failed;
	}
});
