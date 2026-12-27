/**
 * Reports about Deploybot itself (api-v1 v1.115, docs/spec-support-agent.md), for the kit's `ReportCard`,
 * `ReportAdditionCard` and `ReportList`. The API redacts, limits and sends them.
 */
import type { ReportAdditionStatus, ReportDraft, ReportStatus } from '@more-than-code/product-kit-web/report-card';
import type { SentReport, SentReportPage } from '@more-than-code/product-kit-web/report-panel';
import { ApiError, apiCall } from './api';
import { latestVersion } from './changelog-entries';
import { displayText, isRecord } from './shape';

const REPORTS_PATH = '/v1/reports';

/** Text of several lines: each line as `displayText` shows it, with the line breaks kept. */
function displayLines(value: string, max: number): string {
	return value.slice(0, max).split(/\r\n?|\n/).map((line) => displayText(line, max)).join('\n');
}

function parseReport(value: unknown): SentReport | null {
	if (!isRecord(value) || typeof value.id !== 'string' || typeof value.title !== 'string' || typeof value.details !== 'string') return null;
	if (typeof value.created_at !== 'string' || Number.isNaN(Date.parse(value.created_at))) return null;
	return {
		id: value.id,
		kind: value.kind === 'requirement' ? 'requirement' : 'defect',
		title: displayText(value.title, 200),
		details: displayLines(value.details, 5000),
		createdAt: value.created_at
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
export async function sendReport(id: string, report: ReportDraft, from: string): Promise<Extract<ReportStatus, 'sent' | 'failed' | 'limited'>> {
	const version = latestVersion();
	try {
		await apiCall(fetch, REPORTS_PATH, {
			method: 'POST',
			body: { report_id: id, ...report, client: 'web', route: from.slice(0, 500), ...(version ? { app_version: `v${version}` } : {}) }
		});
		return 'sent';
	} catch (err) {
		return err instanceof ApiError && err.code === 'rate_limited' ? 'limited' : 'failed';
	}
}

/** Adds a note to a report. One that takes no more offers to send the note as a new report. */
export async function addToReport(reportId: string, additionId: string, note: string): Promise<Exclude<ReportAdditionStatus, 'draft' | 'sending'>> {
	try {
		await apiCall(fetch, `${REPORTS_PATH}/${encodeURIComponent(reportId)}/additions`, { method: 'POST', body: { addition_id: additionId, note } });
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
