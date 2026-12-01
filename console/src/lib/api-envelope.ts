import { isRecord } from './shape';

// The API's JSON envelope and error, shared by the browser client ($lib/api) and the Node console
// ($lib/server/api); moved from lib/server/api.ts (spec-console-embedded §4.4).

export const CODE_STATUS: Record<string, number> = {
	bad_request: 400,
	unauthorized: 401,
	forbidden: 403,
	not_found: 404,
	conflict: 409,
	unavailable: 503,
	timeout: 504,
	error: 500,
	authorization_pending: 400,
	slow_down: 400,
	expired_token: 400,
	access_denied: 400,
	not_implemented: 501
};

export class ApiError extends Error {
	readonly status: number;
	readonly code: string;
	/** Message shown to other callers. At most 500 characters. */
	readonly msg: string;
	/** Uncut API message. The file-save path redacts this before it clips. */
	readonly fullMsg: string;
	/** Error envelope payload, for codes that carry one (for example `registry_unavailable` `{reason}`). Never shown as is. */
	readonly payload: unknown;

	constructor(status: number, code: string, msg: string, fullMsg?: string, payload: unknown = null) {
		super(msg);
		this.name = 'ApiError';
		this.status = status;
		this.code = code;
		this.msg = msg;
		this.fullMsg = fullMsg ?? msg;
		this.payload = payload;
	}
}

export function readEnvelope(text: string, status: number): { code: string; msg: string; fullMsg: string; payload: unknown } {
	let body: unknown;
	try {
		body = text.length === 0 ? null : JSON.parse(text);
	} catch {
		throw new ApiError(status >= 400 ? status : 502, 'error', 'The API returned an unexpected response.');
	}
	if (!isRecord(body) || typeof body.code !== 'string' || typeof body.msg !== 'string' || !('payload' in body)) {
		throw new ApiError(status >= 400 ? status : 502, 'error', 'The API returned an unexpected response.');
	}
	const fullMsg = body.msg;
	const msg = fullMsg.length > 500 ? fullMsg.slice(0, 500) : fullMsg;
	return { code: body.code, msg, fullMsg, payload: body.payload };
}
