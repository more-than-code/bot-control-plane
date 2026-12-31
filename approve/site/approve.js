import { challenge, fromFragment, parseTerms, toBase64url } from './terms.js';
import { translate } from './words.js';

// The only address this page goes on to.
const CONSOLE = 'https://console.deploybot.dev';

// Read once: what is shown is what is signed. Another link starts over.
const text = fromFragment(location.hash);
const read = text === null ? null : parseTerms(text);
addEventListener('hashchange', () => location.reload());
addEventListener('pageshow', (e) => e.persisted && location.reload());

const words = translate(document, navigator.languages);
const $ = (id) => document.getElementById(id);

if (!read) {
	$('notice').textContent = location.hash ? words.bad : words.none;
	$('no-terms').hidden = false;
} else {
	const { kind, terms } = read;
	const open = kind === 'open';
	const page = open ? `${CONSOLE}/host-session/${terms.session}` : `${CONSOLE}/hosts/${terms.host_id}?tab=ssh`;
	// Each kind has its own title, level, points and buttons in index.html.
	for (const el of document.querySelectorAll('[data-kind]')) el.hidden = el.dataset.kind !== kind;
	$('host').textContent = terms.host;
	$('address').textContent = terms.address;
	if (open) {
		$('minutes').textContent = words.minutes.replace('{n}', terms.minutes);
		$('agent').textContent = terms.agent;
		$('code').textContent = terms.code;
		$('reason').textContent = terms.reason;
	}
	$('raw').textContent = text;
	$(open ? 'back' : 'back-off').href = page;
	$('request').hidden = false;

	const button = $(open ? 'approve' : 'turn-on');
	button.addEventListener('click', async () => {
		if (!navigator.credentials || !window.PublicKeyCredential) {
			$('message').textContent = words.no_passkeys;
			return;
		}
		button.disabled = true;
		$('message').textContent = '';
		try {
			const c = await navigator.credentials.get({
				publicKey: { challenge: await challenge(kind, text), rpId: location.hostname, userVerification: 'required', timeout: 120000 },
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
			const result = new TextEncoder().encode(JSON.stringify({ terms: text, answer }));
			location.replace(`${page}#${toBase64url(result)}`);
		} catch {
			$('message').textContent = words.cancelled;
			button.disabled = false;
		}
	});
}
