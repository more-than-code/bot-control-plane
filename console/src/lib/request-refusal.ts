import { fail, isHttpError, isRedirect } from '@sveltejs/kit';
import { t, type TextKey } from './i18n';
import { ApiError, loadFailure } from './request-api';

/**
 * A refused Approve or Decline. `stale` says the request or what it changes is different now (`conflict`, `not_found`):
 * the page loads again and shows what is true. `stepUp` asks for the passkey check again. `missing` is the page's own
 * sentence for a request that is gone.
 */
export function requestRefusal(err: unknown, missing: TextKey) {
	if (isRedirect(err) || isHttpError(err)) throw err;
	const code = err instanceof ApiError ? err.code : '';
	if (code === 'not_found') return fail(404, { message: t(missing), stale: true, stepUp: false });
	const status = err instanceof ApiError && err.status >= 400 && err.status <= 599 ? err.status : 503;
	return fail(status, { message: loadFailure(err).message, stale: code === 'conflict', stepUp: code === 'step_up_required' });
}
