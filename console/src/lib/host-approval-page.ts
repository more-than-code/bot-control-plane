import { fail, type Action, type RequestEvent } from '@sveltejs/kit';
import { formText } from '$lib/form';
import { ACCESS_LEVELS, HOST_APPROVAL_TEXT, hostApprovalView, isHostApprovalId, parseHostApproval, type HostApprovalRequest, type HostApprovalView } from '$lib/host-approval';
import { t } from '$lib/i18n';
import { present } from '$lib/redact';
import { ApiError, apiFetch, loadFailure, requireUser } from '$lib/request-api';
import { requestRefusal } from '$lib/request-refusal';
import { isUuid } from '$lib/validate';

/** In English: a load must not call `t()`, and the page translates it where it shows. */
const UNEXPECTED = 'The API returned an unexpected response.';

/**
 * The page that approves several new hosts (api-v1 v1.104). Signed out, the hook sends the browser to sign-in and back
 * here. The API answers only the person who asked, in a console session, while they are owner or admin of the
 * organization, and checks every machine again at Approve.
 */

function requestPath(id: string): string {
	return `/v1/host-approval-requests/${encodeURIComponent(id)}`;
}

type Loaded = { view: HostApprovalView; request: HostApprovalRequest | null; message: string | null };

async function loadRequest(event: RequestEvent, id: string): Promise<Loaded> {
	if (!isHostApprovalId(id)) return { view: 'invalid', request: null, message: null };
	try {
		const request = parseHostApproval(await apiFetch(event, `${requestPath(id)}/page`));
		if (!request) return { view: 'error', request: null, message: UNEXPECTED };
		return { view: hostApprovalView(request.state), request, message: null };
	} catch (err) {
		if (err instanceof ApiError && err.code === 'not_found') return { view: 'missing', request: null, message: null };
		return { view: 'error', request: null, message: loadFailure(err).message };
	}
}

/** Page code run in the browser (spec-console-embedded §12 A7): `routes/enroll/[id]/+page.ts` runs this load in the browser. */
export const load = async (event: RequestEvent) => {
	requireUser(event);
	return present(event, await loadRequest(event, event.params.id ?? ''));
};

const invalid = () => fail(400, { message: t(HOST_APPROVAL_TEXT.invalid), stale: true, stepUp: false });

export const actions: Record<string, Action> = {
	/** Approve: add the ticked machines, with the project access as the page has it. The page then shows each result. */
	approve: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isHostApprovalId(id)) return invalid();
		const form = await event.request.formData();
		const codes = [...new Set(form.getAll('item').filter((v): v is string => typeof v === 'string'))];
		const project_id = formText(form, 'grant_project_id');
		const level = formText(form, 'grant_level');
		if (project_id && (!isUuid(project_id) || !ACCESS_LEVELS.some((known) => known === level))) {
			return fail(400, { message: t('enroll_pick_grant'), stale: false, stepUp: false });
		}
		const body = { codes, grant: project_id ? { project_id, level } : null };
		try {
			await apiFetch(event, `${requestPath(id)}/approve`, { method: 'POST', body: JSON.stringify(body) });
			return { approved: true as const };
		} catch (err) {
			return requestRefusal(err, HOST_APPROVAL_TEXT.missing);
		}
	},

	/** Decline. Its form is empty. The machines stay as they are. */
	decline: async (event: RequestEvent) => {
		requireUser(event);
		const id = event.params.id ?? '';
		if (!isHostApprovalId(id)) return invalid();
		try {
			await apiFetch(event, `${requestPath(id)}/decline`, { method: 'POST', body: '{}' });
			return { declined: true as const };
		} catch (err) {
			return requestRefusal(err, HOST_APPROVAL_TEXT.missing);
		}
	}
};
