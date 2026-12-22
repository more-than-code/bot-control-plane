import { isHttpError, isRedirect, type RequestEvent } from '@sveltejs/kit';
import type { AgentUpgrade } from '$lib/api-types';
import { t } from '$lib/i18n';
import { ApiError, apiFetch, loadFailure } from '$lib/request-api';
import { isRecord, parseAgentUpgrade } from '$lib/shape';

/**
 * Agent upgrades (api-v1 v1.48): start one and read the history. The API waits up to 130 s for the host to
 * accept the task, so the start passes a longer timeout than the default 35 s.
 */
export const AGENT_UPGRADE_WAIT_MS = 140_000;

export type UpgradeStart = { ok: true; upgradeId: string } | { ok: false; status: number; code: string; message: string };

/** POST /v1/hosts/{id}/agent-upgrade with the version the API named as latest. */
export async function startAgentUpgrade(event: RequestEvent, hostId: string, version: string): Promise<UpgradeStart> {
	try {
		const payload = await apiFetch(
			event,
			`/v1/hosts/${hostId}/agent-upgrade`,
			{ method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ version }) },
			AGENT_UPGRADE_WAIT_MS
		);
		const id = isRecord(payload) && typeof payload.upgrade_id === 'string' ? payload.upgrade_id : null;
		if (!id) return { ok: false, status: 502, code: 'error', message: 'The API returned an unexpected response.' };
		return { ok: true, upgradeId: id };
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		if (err instanceof ApiError) return { ok: false, status: err.status, code: err.code, message: err.msg };
		return { ok: false, status: 503, code: 'error', message: loadFailure(err).message };
	}
}

/** GET /v1/hosts/{id}/agent-upgrades: newest first; rows that do not parse are left out. */
export async function loadAgentUpgrades(event: RequestEvent, hostId: string): Promise<{ items: AgentUpgrade[]; message: string | null }> {
	try {
		const payload = await apiFetch(event, `/v1/hosts/${hostId}/agent-upgrades`);
		if (!isRecord(payload) || !Array.isArray(payload.items)) return { items: [], message: 'The API returned an unexpected response.' };
		const items = payload.items.slice(0, 20).map(parseAgentUpgrade).filter((row): row is AgentUpgrade => row != null);
		return { items, message: null };
	} catch (err) {
		if (isRedirect(err) || isHttpError(err)) throw err;
		return { items: [], message: loadFailure(err).message };
	}
}

const VERSION = /^\d{1,4}\.\d{1,4}\.\d{1,4}$/;

export type UpgradeRequest = { follow: true; upgradeId: string | null } | { follow: false; message: string } | { signin: string };

/**
 * The "Update available" badge's Upgrade, in the browser (spec-console-embedded §9 PR 7a). `follow` means poll
 * the history: the start was accepted (with its upgrade id), or the API's code is `unavailable` (the host did not
 * answer in time and may still have started). Every other refusal, `host_offline` and a console timeout included,
 * keeps its message and starts no poll.
 */
export async function requestAgentUpgrade(event: RequestEvent, hostId: string, version: string): Promise<UpgradeRequest> {
	if (!VERSION.test(version)) return { follow: false, message: t('upgrade_could_not_start') };
	try {
		const result = await startAgentUpgrade(event, hostId, version);
		if (result.ok) return { follow: true, upgradeId: result.upgradeId };
		if (result.code === 'unavailable') return { follow: true, upgradeId: null };
		return { follow: false, message: result.message };
	} catch (err) {
		if (isRedirect(err)) return { signin: err.location };
		return { follow: false, message: t('upgrade_could_not_start') };
	}
}

/** The newest upgrade row for the poll, or null on any failure (the poll then tries again). */
export async function readNewestUpgrade(event: RequestEvent, hostId: string): Promise<AgentUpgrade | null> {
	try {
		return (await loadAgentUpgrades(event, hostId)).items[0] ?? null;
	} catch {
		return null;
	}
}
