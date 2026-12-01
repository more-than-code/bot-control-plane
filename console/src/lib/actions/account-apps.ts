import { apiCall } from '../api';
import { apiFailure, failure, redirectTo, type ClientAction } from '../action-result';
import { formText } from '../form';
import { isUuid } from '../validate';

const BAD_GRANT = 'That app could not be revoked.';

/** The `/account/apps` actions (was routes/account/apps/+page.server.ts). */
export const accountAppsActions: Record<string, ClientAction> = {
	async revoke({ formData, url, signal }) {
		const id = formText(formData, 'grant_id');
		if (!isUuid(id)) return failure(400, { message: BAD_GRANT });
		try {
			await apiCall(fetch, `/v1/me/grants/${encodeURIComponent(id)}`, { method: 'DELETE', signal });
			return redirectTo('/account/apps');
		} catch (err) {
			return apiFailure(err, url);
		}
	}
};
