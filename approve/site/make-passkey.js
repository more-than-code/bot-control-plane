import { toBase64url } from './terms.js?v=6febc5221073';
import { passkeyData } from './passkey-data.js?v=6febc5221073';

const random = () => crypto.getRandomValues(new Uint8Array(32));

/** Makes a passkey for a relay and returns its entry for the relay's file: {id, key}. */
export async function makePasskey() {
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
	return { id: toBase64url(id), key: toBase64url(key) };
}
