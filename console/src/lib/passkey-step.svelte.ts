/**
 * The passkey check in front of one button, for a page or dialog that offers something the API guards with it: which
 * step comes next, and running it from the tap. A ceremony is prepared before the tap, so the tap starts the browser
 * prompt at once (Safari needs that). The API checks again: `need` only picks what the page offers.
 */
import { failureMessage } from './api';
import { askPasskey, challengeFresh, loadPasskeys, passkeyUnsupported, prepareAdd, prepareCheck, preparedFresh, runAdd, runCheck, type CredentialJson, type PasskeyStatus, type Prepared } from './passkey';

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
	/** How many passkeys the account has, or null before `start` has read them. */
	passkeys = $state<number | null>(null);
	error = $state('');
	/** The browser prompt is open. */
	waiting = $state(false);
	#checkedUntil = 0;
	#check: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	#add: Prepared<PublicKeyCredentialCreationOptions> | null = null;

	async start(): Promise<void> {
		try {
			const status = await loadPasskeys();
			this.passkeys = status.passkeys.length;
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

/**
 * The passkey prompt of a step that asks each time (api-v1 v1.103): its answer goes with the step itself and works
 * once. Prepared before the tap, like the check above; someone without a passkey adds one first.
 */
export class PasskeyPrompt {
	/** Null until `start` has read the account's passkeys; never `none`, because no earlier check counts. */
	need = $state<PasskeyNeed | null>(null);
	/** How many passkeys the account has, or null before `start` has read them. */
	passkeys = $state<number | null>(null);
	error = $state('');
	/** The browser prompt is open. */
	waiting = $state(false);
	#prepare: () => Promise<Prepared<PublicKeyCredentialRequestOptions>>;
	#ready: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	#add: Prepared<PublicKeyCredentialCreationOptions> | null = null;

	constructor(prepare: () => Promise<Prepared<PublicKeyCredentialRequestOptions>>) {
		this.#prepare = prepare;
	}

	async start(): Promise<void> {
		try {
			const { passkeys } = await loadPasskeys();
			this.passkeys = passkeys.length;
			this.need = passkeyNeed({ passkeys, checked_until: null }, passkeyUnsupported() == null);
		} catch (err) {
			this.error = failureMessage(err);
			this.need = 'check';
		}
		await this.#refill();
	}

	get ready(): boolean {
		return this.need === 'check';
	}

	/** Prepares the next ceremony. A failure waits for the tap, which prepares again and says what went wrong. */
	async #refill(): Promise<void> {
		if (this.need === 'check') this.#ready = await this.#prepare().catch(() => null);
		if (this.need === 'add') this.#add = await prepareAdd('').catch(() => null);
	}

	async #tap<T>(run: () => Promise<T | null>): Promise<T | null> {
		this.error = '';
		this.waiting = true;
		let result: T | null = null;
		try {
			result = await run();
		} catch (err) {
			this.error = failureMessage(err);
		} finally {
			this.waiting = false;
		}
		if (result == null) void this.#refill();
		return result;
	}

	/** From the tap: the answer to send with the step, or null with `error` set. */
	ask(): Promise<CredentialJson | null> {
		return this.#tap(async () => {
			const ready = this.#ready && challengeFresh(this.#ready) ? this.#ready : await this.#prepare();
			this.#ready = null;
			const asked = await askPasskey(ready);
			if (asked.ok) return asked.credential;
			this.error = asked.message;
			return null;
		});
	}

	/** From the tap: adds the account's first passkey. The step still asks for it. */
	async add(): Promise<boolean> {
		const added = await this.#tap(async () => {
			const ready = this.#add && preparedFresh(this.#add) ? this.#add : await prepareAdd('');
			this.#add = null;
			const result = await runAdd(ready);
			if (result.ok) return true;
			this.error = result.message;
			return null;
		});
		if (!added) return false;
		this.passkeys = 1;
		this.need = 'check';
		await this.#refill();
		return true;
	}
}
