import type { RequestEvent } from '@sveltejs/kit';
import { parseCommandPage, type CommandPage } from '$lib/own-command';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { isRequestId, UUID } from '$lib/request-shape';

export function ownCommandPath(id: string): string {
	return `/v1/host-commands/${encodeURIComponent(id)}`;
}

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

type Loaded = { view: 'ok' | 'missing' | 'invalid' | 'error'; command: CommandPage | null; message: string | null };

async function loadCommand(event: RequestEvent, id: string): Promise<Loaded> {
	// The agent's link holds the request's id; the approval page and the host's list come with the command's own.
	if (!isRequestId(id) && !UUID.test(id)) return { view: 'invalid', command: null, message: null };
	try {
		const command = parseCommandPage(await apiFetch(event, `${ownCommandPath(id)}/page`));
		return command ? { view: 'ok', command, message: null } : { view: 'error', command: null, message: UNEXPECTED };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', command: null, message: null };
		return { view: 'error', command: null, message: loadFailure(err).message };
	}
}

/** The load of `/host-command/[id]`. The API answers only the person whose agent asked, in a console session. */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadCommand(event, event.params.id ?? ''));
};
