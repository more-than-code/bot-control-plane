import type { ActionResult } from '@sveltejs/kit';
import { failureMessage, failureStatus, isSignedOut } from './api';
import { signinLocation } from './safe-next';

/** A form action that runs in the browser ($lib/client-actions), and the results it returns. */
/** `data` is the current page's data (the layout's user, orgs and projects included). */
export type ClientActionContext = {
	formData: FormData;
	params: Record<string, string>;
	url: URL;
	data: Record<string, unknown>;
	signal?: AbortSignal;
};
export type ClientAction = (context: ClientActionContext) => Promise<ActionResult>;

export function failure(status: number, data: Record<string, unknown>): ActionResult {
	return { type: 'failure', status, data };
}

export function success(data?: Record<string, unknown>): ActionResult {
	return { type: 'success', status: 200, data };
}

export function redirectTo(location: string): ActionResult {
	return { type: 'redirect', status: 303, location };
}

/** A failed API call in a client action: sign-in when the session is gone (back to the page), else the message. */
export function apiFailure(err: unknown, url: URL): ActionResult {
	if (isSignedOut(err)) return redirectTo(signinLocation(new URL(url.pathname, url.origin)));
	return failure(failureStatus(err), { message: failureMessage(err) });
}
