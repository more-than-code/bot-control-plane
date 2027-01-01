import { toBase64url } from './terms.js?v=de2f068ca9e1';
import { passkeyData } from './passkey-data.js?v=de2f068ca9e1';

const random = () => crypto.getRandomValues(new Uint8Array(32));

/** Makes a passkey of this name (passkeyName) for a relay and returns its entry for the relay's file: {id, key}. */
export async function makePasskey(name) {
	const c = await navigator.credentials.create({
		publicKey: {
			rp: { id: location.hostname, name: 'Deploybot relay' },
			// A new user each time, so that a second passkey does not replace the first. The id comes back
			// with every approval, so it says nothing.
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
