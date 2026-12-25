/**
 * The passkey check in front of one button, for a page or dialog that offers something the API guards with it: which
 * step comes next, and running it from the tap. A ceremony is prepared before the tap, so the tap starts the browser
 * prompt at once (Safari needs that). The API checks again: `need` only picks what the page offers.
 */
import { failureMessage } from './api';
import { loadPasskeys, passkeyUnsupported, prepareAdd, prepareCheck, preparedFresh, runAdd, runCheck, type PasskeyStatus, type Prepared } from './passkey';

/** None, a check, a first passkey, or a browser that cannot do either. */
export type PasskeyNeed = 'none' | 'check' | 'add' | 'unsupported';

export function passkeyNeed(status: Pick<PasskeyStatus, 'passkeys' | 'checked_until'>, supported: boolean, now: number = Date.now()): PasskeyNeed {
	if (status.checked_until != null && Date.parse(status.checked_until) > now) return 'none';
	if (!supported) return 'unsupported';
	return status.passkeys.length > 0 ? 'check' : 'add';
}

export class PasskeyStep {
	/** Null until `start` has read the account's passkeys. */
	need = $state<PasskeyNeed | null>(null);
	error = $state('');
	/** The browser prompt is open. */
	waiting = $state(false);
	#checkedUntil = 0;
	#check: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	#add: Prepared<PublicKeyCredentialCreationOptions> | null = null;

	async start(): Promise<void> {
		try {
			const status = await loadPasskeys();
			if (status.checked_until != null) this.#checkedUntil = Date.parse(status.checked_until);
			await this.#prepare(passkeyNeed(status, passkeyUnsupported() == null));
		} catch (err) {
			this.error = failureMessage(err);
			await this.#prepare('check');
		}
	}

	/** The API refused with `step_up_required`: the next tap checks again. */
	again(): void {
		void this.#prepare('check');
	}

	/** True when the button may try: a check lasts, or a tap can start one. */
	get ready(): boolean {
		return this.need === 'none' || this.need === 'check';
	}

	/** From the tap: true when a check lasts or was just made. */
	async pass(): Promise<boolean> {
		if (!this.ready) return false;
		return (this.need === 'none' && Date.now() < this.#checkedUntil) || this.#run('check');
	}

	/** From the tap: adds the account's first passkey, which also counts as a check. */
	add(): Promise<boolean> {
		return this.#run('add');
	}

	/** Prepares the next ceremony. A failure waits for the tap, which prepares again and says what went wrong. */
	async #prepare(next: PasskeyNeed): Promise<void> {
		this.need = next;
		try {
			if (next === 'check') this.#check = await prepareCheck();
			if (next === 'add') this.#add = await prepareAdd('');
		} catch {
			// See above.
		}
	}

	/** One ceremony: true when the API accepted it. Its prompt starts before any other await when it is ready. */
	async #run(kind: 'check' | 'add'): Promise<boolean> {
		this.error = '';
		this.waiting = true;
		try {
			let result;
			if (kind === 'check') {
				const ready = this.#check && preparedFresh(this.#check) ? this.#check : await prepareCheck();
				this.#check = null;
				result = await runCheck(ready);
			} else {
				const ready = this.#add && preparedFresh(this.#add) ? this.#add : await prepareAdd('');
				this.#add = null;
				result = await runAdd(ready);
			}
			if (result.ok) {
				// The API keeps a check for 5 minutes; ask again a little earlier.
				this.#checkedUntil = Date.now() + 4 * 60_000;
				this.need = 'none';
				return true;
			}
			this.error = result.message;
		} catch (err) {
			this.error = failureMessage(err);
		} finally {
			this.waiting = false;
		}
		void this.#prepare(kind);
		return false;
	}
}
