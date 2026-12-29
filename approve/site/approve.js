import { challenge, fromFragment, parseTerms, toBase64url } from './terms.js';
import { translate } from './words.js';

// The only address this page goes on to.
const CONSOLE = 'https://console.deploybot.dev';

// Read once: what is shown is what is signed. Another link starts over.
const text = fromFragment(location.hash);
const terms = text === null ? null : parseTerms(text);
addEventListener('hashchange', () => location.reload());
addEventListener('pageshow', (e) => e.persisted && location.reload());

const words = translate(document, navigator.languages);
const $ = (id) => document.getElementById(id);

if (!terms) {
	$('notice').textContent = location.hash ? words.bad : words.none;
	$('no-terms').hidden = false;
} else {
	const page = `${CONSOLE}/host-session/${terms.session}`;
	$('host').textContent = terms.host;
	$('address').textContent = terms.address;
	$('minutes').textContent = words.minutes.replace('{n}', terms.minutes);
	$('agent').textContent = terms.agent;
	$('code').textContent = terms.code;
	$('reason').textContent = terms.reason;
	$('raw').textContent = text;
	$('back').href = page;
	$('request').hidden = false;

	const button = $('approve');
	button.addEventListener('click', async () => {
		if (!navigator.credentials || !window.PublicKeyCredential) {
			$('message').textContent = words.no_passkeys;
			return;
		}
		button.disabled = true;
		$('message').textContent = '';
		try {
			const c = await navigator.credentials.get({
				publicKey: { challenge: await challenge(text), rpId: location.hostname, userVerification: 'required', timeout: 120000 },
			});
			const answer = {
				id: c.id,
				rawId: toBase64url(c.rawId),
				type: c.type,
				response: {
					clientDataJSON: toBase64url(c.response.clientDataJSON),
					authenticatorData: toBase64url(c.response.authenticatorData),
					signature: toBase64url(c.response.signature),
					userHandle: c.response.userHandle ? toBase64url(c.response.userHandle) : undefined,
				},
			};
			const back = new TextEncoder().encode(JSON.stringify({ terms: text, answer }));
			location.replace(`${page}#${toBase64url(back)}`);
		} catch {
			$('message').textContent = words.cancelled;
			button.disabled = false;
		}
	});
}
