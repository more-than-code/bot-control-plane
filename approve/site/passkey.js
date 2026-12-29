import { toBase64url } from './terms.js';
import { fingerprint, passkeyData } from './passkey-data.js';
import { translate } from './words.js';

const words = translate(document, navigator.languages);
const $ = (id) => document.getElementById(id);
const random = () => crypto.getRandomValues(new Uint8Array(32));

$('make').addEventListener('click', async () => {
	if (!navigator.credentials || !window.PublicKeyCredential) {
		$('message').textContent = words.no_passkeys;
		return;
	}
	$('make').disabled = true;
	$('message').textContent = '';
	try {
		const name = `Relay ${new Date().toISOString().slice(0, 10)}`;
		const c = await navigator.credentials.create({
			publicKey: {
				rp: { id: location.hostname, name: 'Deploybot relay' },
				// A new user each time, so that a second passkey does not replace the first.
				user: { id: random(), name, displayName: name },
				challenge: random(),
				pubKeyCredParams: [
					{ type: 'public-key', alg: -7 },
					{ type: 'public-key', alg: -257 },
				],
				authenticatorSelection: { residentKey: 'required', requireResidentKey: true, userVerification: 'required' },
				attestation: 'none',
				timeout: 120000,
			},
		});
		const { id, key } = passkeyData(c.response.getAuthenticatorData());
		$('entry').textContent = JSON.stringify({ id: toBase64url(id), key: toBase64url(key) });
		$('fingerprint').textContent = await fingerprint(key);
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
