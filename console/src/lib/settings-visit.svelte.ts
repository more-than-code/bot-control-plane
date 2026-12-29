/**
 * One visit to the Server settings pages: the list the passkey opened, shared by the main page and the sections, so that
 * going from one to the other asks nothing more. It lives in the layout only, never in storage or the URL, and goes when
 * the pages are left.
 */
import { getContext, setContext } from 'svelte';
import { ApiError, failureMessage } from './api';
import { t } from './i18n';
import { prepareSettings, readSettings, type ServerSettings } from './owner-settings';
import { challengeFresh, passkeyUnsupported, type Prepared } from './passkey';

export class SettingsVisit {
	list = $state.raw<ServerSettings | null>(null);
	/** What the last save or clear of a key did. */
	done = $state('');
	message = $state('');
	needsPasskey = $state(false);
	unsupported = $state<string | null>(null);
	busy = $state(false);
	/** The challenge for the next tap: Safari opens its prompt only straight from a tap. */
	#next: Prepared<PublicKeyCredentialRequestOptions> | null = null;
	#open = new AbortController();
	#gone: (status: 401 | 404) => void;

	/** `gone` takes a person away who is signed out (401) or no longer the owner (404). */
	constructor(gone: (status: 401 | 404) => void) {
		this.#gone = gone;
	}

	/** True when the page is no longer theirs to use, and is on its way out. */
	lost = (err: unknown): boolean => {
		const status = err instanceof ApiError ? err.status : 0;
		if (status !== 401 && status !== 404) return false;
		this.#gone(status);
		return true;
	};

	/** Asks for the passkey when a page opens, unless the list is there. */
	start(): void {
		if (this.list) return;
		this.stop();
		this.needsPasskey = false;
		this.unsupported = passkeyUnsupported();
		if (!this.unsupported) void this.open();
	}

	/** The prompt and the list. From a tap, or at the start: a browser that wants a tap first refuses that one. */
	open = async (): Promise<void> => {
		const { signal } = this.#open;
		this.busy = true;
		this.message = '';
		try {
			const ready = challengeFresh(this.#next) && this.#next ? this.#next : await prepareSettings();
			this.#next = null;
			if (signal.aborted) return;
			const answer = await readSettings(ready, signal);
			if (signal.aborted) return;
			if (answer.ok) this.list = answer.list;
			else this.message = answer.message;
		} catch (err) {
			if (signal.aborted || this.lost(err)) return;
			this.needsPasskey = err instanceof ApiError && err.code === 'conflict';
			if (!this.needsPasskey) this.message = err instanceof ApiError && err.status === 403 ? t('srvset_refused') : failureMessage(err);
		} finally {
			if (!signal.aborted) this.busy = false;
		}
		if (this.list || this.needsPasskey) return;
		// A failure here waits for the tap, which prepares again and says what went wrong.
		const prepared = await prepareSettings().catch(() => null);
		if (!signal.aborted) this.#next = prepared;
	};

	/** Ends a prompt that waits. */
	stop(): void {
		this.#open.abort();
		this.#open = new AbortController();
		this.#next = null;
		this.busy = false;
		this.message = '';
	}

	leave(): void {
		this.stop();
		this.list = null;
		this.done = '';
	}

	/** The answer of a save or clear is the new list, so the list needs no passkey of its own. */
	changed(list: ServerSettings, done: string): void {
		this.list = list;
		this.done = done;
	}
}

const VISIT = Symbol('server settings');
export const provideVisit = (visit: SettingsVisit) => setContext(VISIT, visit);
export const settingsVisit = () => getContext<SettingsVisit>(VISIT);
