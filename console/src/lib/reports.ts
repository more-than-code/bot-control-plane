/**
 * Reports about Deploybot itself (api-v1 v1.115, docs/spec-support-agent.md; pictures v1.119, docs/spec-report-pictures.md), for the kit's `ReportCard`,
 * `ReportAdditionCard` and `ReportList`. The API redacts, limits and sends them.
 */
import type { ReportAdditionStatus, ReportDraft, ReportStatus } from '@more-than-code/product-kit-web/report-card';
import type { SentAddition, SentReport, SentReportPage } from '@more-than-code/product-kit-web/report-panel';
import { ApiError, apiCall, type CallInit } from './api';
import { latestVersion } from './changelog-entries';
import { displayText, isRecord } from './shape';

const REPORTS_PATH = '/v1/reports';

/** The API's limit of one picture, and the types it takes. */
const PICTURE_MAX_BYTES = 5 * 1024 * 1024;
const PICTURE_TYPES = ['image/png', 'image/jpeg', 'image/webp'];
/** A phone may take long to send pictures, and the API passes them on before it answers. */
const PICTURES_TIMEOUT_MS = 240_000;

/** False for a file the API would refuse. */
export function takesPicture(file: Blob): boolean {
	return PICTURE_TYPES.includes(file.type) && file.size > 0 && file.size <= PICTURE_MAX_BYTES;
}

/** The call's body: JSON, or with pictures a form whose first part, `name`, is that JSON. */
function reportCall(name: string, body: object, pictures: Blob[]): CallInit {
	if (!pictures.length) return { method: 'POST', body };
	const form = new FormData();
	form.append(name, JSON.stringify(body));
	for (const picture of pictures) form.append('picture', picture, 'picture'); // never the file's own name
	return { method: 'POST', form, timeoutMs: PICTURES_TIMEOUT_MS };
}

/** Text of several lines: each line as `displayText` shows it, with the line breaks kept. */
export function displayLines(value: string, max: number): string {
	return value.slice(0, max).split(/\r\n?|\n/).map((line) => displayText(line, max)).join('\n');
}

/** What was added later (v1.134); an API before that has no such list. */
function parseAdditions(value: unknown): SentAddition[] {
	if (!Array.isArray(value)) return [];
	return value.flatMap((item) => {
		if (!isRecord(item) || typeof item.note !== 'string' || typeof item.created_at !== 'string' || Number.isNaN(Date.parse(item.created_at))) return [];
		// Without a note there were pictures. The API does not say how many, so the page's words name no number.
		return [{ note: displayLines(item.note, 4000), createdAt: item.created_at, ...(item.note ? {} : { pictures: 1 }) }];
	});
}

function parseReport(value: unknown): SentReport | null {
	if (!isRecord(value) || typeof value.id !== 'string' || typeof value.title !== 'string' || typeof value.details !== 'string') return null;
	if (typeof value.created_at !== 'string' || Number.isNaN(Date.parse(value.created_at))) return null;
	return {
		id: value.id,
		kind: value.kind === 'requirement' ? 'requirement' : 'defect',
		title: displayText(value.title, 200),
		details: displayLines(value.details, 5000),
		createdAt: value.created_at,
		additions: parseAdditions(value.additions)
	};
}

/** Pages of the person's own reports, newest first; `last` is the kit's sign to go on from the page before. */
export function reportPages(fetchFn: typeof fetch): (last?: SentReport) => Promise<SentReportPage> {
	let next = '';
	return async (last) => {
		const payload = await apiCall(fetchFn, REPORTS_PATH + (last && next ? `?before=${encodeURIComponent(next)}` : ''));
		if (!isRecord(payload) || !Array.isArray(payload.items)) throw new ApiError(502, 'error', 'The API returned an unexpected response.');
		next = typeof payload.next_cursor === 'string' ? payload.next_cursor : '';
		return { reports: payload.items.map(parseReport).filter((report): report is SentReport => report != null), hasMore: next !== '' };
	};
}

/** Sends one. `id` stays the same for every try of one report, so a retry files nothing twice; `from` is the page the person was on. */
export async function sendReport(id: string, report: ReportDraft, from: string, pictures: Blob[] = []): Promise<Extract<ReportStatus, 'sent' | 'failed' | 'limited'>> {
	const version = latestVersion();
	try {
		const body = { report_id: id, ...report, client: 'web', route: from.slice(0, 500), ...(version ? { app_version: `v${version}` } : {}) };
		await apiCall(fetch, REPORTS_PATH, reportCall('report', body, pictures));
		return 'sent';
	} catch (err) {
		return err instanceof ApiError && err.code === 'rate_limited' ? 'limited' : 'failed';
	}
}

/** Adds a note, pictures or both to a report. One that takes no more offers to send the note as a new report. */
export async function addToReport(reportId: string, additionId: string, note: string, pictures: Blob[] = []): Promise<Exclude<ReportAdditionStatus, 'draft' | 'sending'>> {
	try {
		await apiCall(fetch, `${REPORTS_PATH}/${encodeURIComponent(reportId)}/additions`, reportCall('addition', { addition_id: additionId, note }, pictures));
		return 'sent';
	} catch (err) {
		const code = err instanceof ApiError ? err.code : '';
		if (code === 'rate_limited') return 'limited';
		return ['report_closed', 'report_full', 'report_gone', 'report_not_found'].includes(code) ? 'closed' : 'failed';
	}
}

/** Deletes a report where it was sent and here. False when it did not work; one that is gone already is done. */
export async function deleteReport(reportId: string): Promise<boolean> {
	try {
		await apiCall(fetch, `${REPORTS_PATH}/${encodeURIComponent(reportId)}`, { method: 'DELETE' });
		return true;
	} catch (err) {
		return err instanceof ApiError && err.code === 'report_not_found';
	}
}
