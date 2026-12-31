/**
 * The unlock page (api-v1 v1.103, docs/spec-protected-projects.md): an AI agent asks to change a protected project for
 * a while, and the person who connected it approves with their passkey. The app's name and the reason are the app's own
 * words: plain text, never a link. Anything unexpected in the page data fails closed (null).
 */
import { t } from '$lib/i18n';
import { boundedText, isRequestId, nameField, UUID } from '$lib/request-shape';
import { isRecord } from '$lib/shape';

const STATES = ['pending', 'approved', 'declined', 'withdrawn', 'expired', 'ended'] as const;
export type UnlockState = (typeof STATES)[number];

export type UnlockRequest = {
	state: UnlockState;
	project_id: string;
	project_name: string;
	org_name: string;
	/** The agent shows the same code beside its link. */
	code: string;
	reason: string;
	expires_at: string;
	/** When an approved unlock ends. */
	until: string | null;
	protected: boolean;
	can_approve: boolean;
	minutes: number;
	client: { name: string; connected_at: string; last_used_at: string | null; new: boolean };
};

export type UnlockView = 'form' | 'approved' | 'ended' | 'declined' | 'withdrawn' | 'expired' | 'missing' | 'invalid' | 'error';

/** The link's id only: an unlock request is in no list, so it has no handle. */
export function isUnlockId(value: unknown): value is string {
	return isRequestId(value) && !value.startsWith('h-');
}

const CODE = /^[A-Z2-7]{4}-[A-Z2-7]{4}$/;

function time(rec: Record<string, unknown>, key: string): string | null {
	const at = boundedText(rec, key, 64);
	return at && !Number.isNaN(Date.parse(at)) ? at : null;
}

/** `GET /v1/unlock-requests/{id}/page`, or null when any part is missing or unknown. */
export function parseUnlockRequest(payload: unknown): UnlockRequest | null {
	if (!isRecord(payload) || !isRecord(payload.client)) return null;
	const state = STATES.find((known) => known === payload.state);
	const project_id = boundedText(payload, 'project_id', 36);
	const project_name = nameField(payload, 'project_name');
	const org_name = nameField(payload, 'org_name');
	const code = boundedText(payload, 'code', 9);
	const reason = boundedText(payload, 'reason', 1000);
	const expires_at = time(payload, 'expires_at');
	const until = time(payload, 'until');
	const { minutes, client } = payload;
	const name = nameField(client, 'name');
	const connected_at = time(client, 'connected_at');
	const last_used_at = time(client, 'last_used_at');
	if (!state || !project_id || !UUID.test(project_id) || !project_name || !org_name || !code || !CODE.test(code) || reason == null || !expires_at) return null;
	if (typeof minutes !== 'number' || !Number.isInteger(minutes) || minutes < 1) return null;
	if (typeof payload.protected !== 'boolean' || typeof payload.can_approve !== 'boolean' || typeof client.new !== 'boolean') return null;
	if (name == null || !connected_at || (state === 'approved' && !until)) return null;
	return {
		state,
		project_id,
		project_name,
		org_name,
		code,
		reason,
		expires_at,
		until,
		protected: payload.protected,
		can_approve: payload.can_approve,
		minutes,
		client: { name, connected_at, last_used_at, new: client.new }
	};
}

export function unlockView(request: UnlockRequest): UnlockView {
	return request.state === 'pending' ? 'form' : request.state;
}

export function unlockTitle(request: UnlockRequest): string {
	return t('unlock_title_project', { project: request.project_name, minutes: request.minutes });
}
