/**
 * The owner's connection of this server to Defect Drainer, where reports go (api-v1 v1.115,
 * docs/spec-support-agent.md). The console never sees its token.
 */
import { ApiError, apiCall } from './api';
import type { CredentialJson } from './passkey';
import { displayText, isRecord } from './shape';
import { isHttpsUrl } from './validate';

const CONNECTION_PATH = '/v1/feedback-connection';
const STATUSES = ['off', 'disconnected', 'connected', 'ended'] as const;

export type FeedbackConnection = { status: (typeof STATUSES)[number]; connectedAt: string | null; project: string };

export async function loadConnection(fetchFn: typeof fetch): Promise<FeedbackConnection> {
	const payload = await apiCall(fetchFn, CONNECTION_PATH);
	const status = isRecord(payload) ? STATUSES.find((name) => name === payload.status) : undefined;
	if (!isRecord(payload) || !status) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return {
		status,
		connectedAt: typeof payload.connected_at === 'string' && !Number.isNaN(Date.parse(payload.connected_at)) ? payload.connected_at : null,
		project: typeof payload.project_name === 'string' ? displayText(payload.project_name, 200) : ''
	};
}

/** Starts connecting: the address at Defect Drainer to send the browser to. */
export async function startConnection(credential: CredentialJson): Promise<string> {
	const payload = await apiCall(fetch, `${CONNECTION_PATH}/connect`, { method: 'POST', body: { credential } });
	if (!isRecord(payload) || !isHttpsUrl(payload.url)) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
	return new URL(payload.url).href;
}

/** Disconnects. False when Defect Drainer did not confirm, so the connection may still be listed there. */
export async function endConnection(credential: CredentialJson): Promise<boolean> {
	const payload = await apiCall(fetch, CONNECTION_PATH, { method: 'DELETE', body: { credential } });
	return isRecord(payload) && payload.revoked === true;
}

export type FoundReport = { id: string; kind: 'defect' | 'requirement'; title: string; details: string; createdAt: string; deleted: boolean; name: string; email: string };

function parseFound(value: unknown): FoundReport | null {
	if (!isRecord(value) || !isRecord(value.user) || typeof value.id !== 'string' || typeof value.created_at !== 'string') return null;
	const shown = (field: unknown, max: number) => (typeof field === 'string' ? displayText(field, max) : '');
	return {
		id: value.id,
		kind: value.kind === 'requirement' ? 'requirement' : 'defect',
		title: shown(value.title, 200),
		details: shown(value.details, 5000),
		createdAt: value.created_at,
		deleted: value.deleted === true,
		name: shown(value.user.name, 200),
		email: shown(value.user.email, 254)
	};
}

/** Who sent the report with this code; none for a code nobody has. */
export async function findReports(code: string): Promise<FoundReport[]> {
	try {
		const payload = await apiCall(fetch, `${CONNECTION_PATH}/reports/${encodeURIComponent(code.trim().toUpperCase())}`);
		if (!isRecord(payload) || !Array.isArray(payload.items)) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
		return payload.items.map(parseFound).filter((row): row is FoundReport => row != null);
	} catch (err) {
		if (err instanceof ApiError && err.code === 'report_not_found') return [];
		throw err;
	}
}
