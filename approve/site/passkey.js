import { makePasskey } from './make-passkey.js?v=6febc5221073';
import { fingerprint } from './passkey-data.js?v=6febc5221073';
import { fromBase64url } from './terms.js?v=6febc5221073';
import { translate } from './words.js?v=6febc5221073';

const words = translate(document, navigator.languages);
const $ = (id) => document.getElementById(id);

$('make').addEventListener('click', async () => {
	if (!navigator.credentials || !window.PublicKeyCredential) {
		$('message').textContent = words.no_passkeys;
		return;
	}
	$('make').disabled = true;
	$('message').textContent = '';
	try {
		const entry = await makePasskey();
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
