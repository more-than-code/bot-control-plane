import { secondLook } from './second-look.js?v=6febc5221073';
import { challenge, fromFragment, parseTerms, toBase64url } from './terms.js?v=6febc5221073';
import { translate } from './words.js?v=6febc5221073';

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
	const page = {
		open: () => `${CONSOLE}/host-session/${terms.session}`,
		terminal: () => `${CONSOLE}/host-session/${terms.session}`,
		command: () => `${CONSOLE}/host-command/${terms.request}`,
		turn_on: () => `${CONSOLE}/hosts/${terms.host_id}?tab=ssh`,
	}[kind]();
	// Each kind has its own title, level, points and buttons in index.html.
	for (const el of document.querySelectorAll('[data-kind]')) el.hidden = !el.dataset.kind.split(' ').includes(kind);
	$('host').textContent = terms.host;
	$('address').textContent = terms.address;
	if (kind === 'open' || kind === 'terminal') $('minutes').textContent = words.minutes.replace('{n}', terms.minutes);
	if (kind === 'command') {
		$('seconds').textContent = words.seconds.replace('{n}', terms.seconds);
		$('internet').textContent = terms.internet ? words.internet_yes : words.internet_no;
		$('ends').textContent = new Date(terms.ends).toLocaleTimeString(document.documentElement.lang);
		for (const line of terms.command.split('\n')) {
			const row = document.createElement('li');
			row.textContent = line;
			$('command').append(row);
		}
		const found = secondLook(terms.command);
		for (const name of found) {
			const point = document.createElement('li');
			point.textContent = words[name];
			$('looks').append(point);
		}
		$('look').hidden = found.length === 0;
	}
	if (kind === 'open' || kind === 'command') {
		$('agent').textContent = terms.agent;
		$('code').textContent = terms.code;
		$('reason').textContent = terms.reason;
	}
	$('raw').textContent = text;
	$({ open: 'back', terminal: 'back-terminal', command: 'back-command', turn_on: 'back-off' }[kind]).href = page;
	$('request').hidden = false;

	const button = $({ open: 'approve', terminal: 'open-terminal', command: 'run', turn_on: 'turn-on' }[kind]);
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
