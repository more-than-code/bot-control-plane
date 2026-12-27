import type { AgentUpgrade, AgentUpgradeState, Host } from './api-types';
import { i18n, t } from './i18n';

/**
 * Agent upgrades from the console (api-v1 v1.48): what the "Update available" badge offers, the words for a
 * row's state and reason, and the poll that follows a started upgrade.
 */

/** How often the badge re-reads the host's upgrades while one runs, and for how long at most. */
export const UPGRADE_POLL_MS = 5_000;
export const UPGRADE_POLL_LIMIT_MS = 16 * 60_000;

export type UpgradeOffer =
	/** No newer release, or a revoked host: nothing to offer. */
	| 'none'
	/** The caller is not an org owner or admin: the tooltip only. */
	| 'view'
	/** The host's runner.toml does not allow it: the tooltip says how to opt in. */
	| 'opt-in'
	/** The host allows it but is not online: the API would refuse, so no button, and the tooltip says why. */
	| 'offline'
	/** An upgrade is running: no button, a running note. */
	| 'running'
	/** The Upgrade button. */
	| 'upgrade';

export function upgradeOpen(state: AgentUpgradeState | null | undefined): boolean {
	return state === 'started' || state === 'running';
}

/** The upgrade ended without the new agent confirmed running. */
export function upgradeWentWrong(state: AgentUpgradeState): boolean {
	return !upgradeOpen(state) && state !== 'succeeded';
}

/** What the badge offers for this host and caller. `canUpgrade` is org owner or admin of the host's org. */
export function upgradeOffer(
	host: Partial<Pick<Host, 'status' | 'update_available' | 'latest_agent_version' | 'agent_upgrade_allowed' | 'agent_upgrade' | 'revoked_at'>>,
	canUpgrade: boolean
): UpgradeOffer {
	if (upgradeOpen(host.agent_upgrade?.state)) return 'running';
	if (!host.update_available || !host.latest_agent_version || host.revoked_at) return 'none';
	if (!canUpgrade) return 'view';
	if (!host.agent_upgrade_allowed) return 'opt-in';
	return host.status === 'online' ? 'upgrade' : 'offline';
}

/** The badge tooltip (api-v1 v1.34, v1.48). */
export function agentUpdateTooltip(latest: string, offer: UpgradeOffer): string {
	if (offer === 'upgrade') return t('upgrade_tip_upgrade', { version: latest });
	if (offer === 'offline') return t('upgrade_tip_offline', { version: latest });
	if (offer === 'opt-in') return t('upgrade_tip_opt_in', { version: latest });
	return t('upgrade_tip_view', { version: latest });
}

export function upgradeStateWord(state: AgentUpgradeState): string {
	return t(`upgrade_state_${state}`);
}

/** A reason token in plain words; an unknown token is shown as it is (it is a plain token). */
export function upgradeReasonText(reason: string | null): string | null {
	if (!reason) return null;
	const key = `upgrade_reason_${reason}`;
	return i18n.has(key) ? t(key) : reason.replaceAll('_', ' ');
}

/** One line for a row: "0.2.14 → 0.2.15: rolled back (the new agent did not connect)". */
export function upgradeLine(row: Pick<AgentUpgrade, 'from' | 'to' | 'state' | 'reason'>): string {
	const reason = upgradeReasonText(row.reason);
	const values = { from: row.from || t('upgrade_from_unknown'), to: row.to, state: upgradeStateWord(row.state) };
	return reason ? t('upgrade_line_reason', { ...values, reason }) : t('upgrade_line', values);
}

/** The notice after an upgrade settles. */
export function upgradeOutcomeText(row: Pick<AgentUpgrade, 'to' | 'state' | 'reason'>): string {
	const reason = upgradeReasonText(row.reason);
	const version = row.to;
	switch (row.state) {
		case 'succeeded':
			return t('upgrade_done', { version });
		case 'rolled_back':
			return reason ? t('upgrade_rolled_back_reason', { version, reason }) : t('upgrade_rolled_back', { version });
		case 'failed':
			return reason ? t('upgrade_failed_reason', { version, reason }) : t('upgrade_failed', { version });
		case 'unknown':
			return t('upgrade_no_report', { version });
		default:
			return t('upgrade_running', { version });
	}
}

/** How long the badge waits for the started upgrade's row before it says the upgrade did not start. */
export const UPGRADE_START_WAIT_MS = 30_000;
/** Browser and API clocks may differ: a row started this long before the click still counts as this one. */
export const UPGRADE_CLOCK_SLACK_MS = 60_000;

/** Which upgrade the poll follows: the API's upgrade id when it gave one, else the first row started after the click. */
export type UpgradeTarget = { upgradeId: string | null; clickedMs: number };

export function isTargetUpgrade(row: Pick<AgentUpgrade, 'id' | 'started_at'>, target: UpgradeTarget): boolean {
	if (target.upgradeId) return row.id === target.upgradeId;
	const started = Date.parse(row.started_at);
	return Number.isFinite(started) && started >= target.clickedMs - UPGRADE_CLOCK_SLACK_MS;
}

export type UpgradePollStep =
	/** Read again later. */
	| 'wait'
	/** The followed row settled, or the poll limit passed: show the row's outcome. */
	| 'done'
	/** No row of this upgrade appeared in time: the upgrade did not start. */
	| 'not-started';

/**
 * One poll step. `row` is the newest row the read returned (null when it failed). Only the followed upgrade's row
 * counts: an older upgrade's outcome is never shown as this one's. `done` with a row that is not the followed one
 * shows no outcome.
 */
export function upgradePollNext(
	row: Pick<AgentUpgrade, 'id' | 'state' | 'started_at'> | null,
	target: UpgradeTarget,
	startedMs: number,
	nowMs: number
): UpgradePollStep {
	const elapsed = nowMs - startedMs;
	if (row == null || !isTargetUpgrade(row, target)) {
		// With the API's upgrade id the row exists: a failed read keeps polling up to the limit. Only a start the
		// host did not answer (followed by time) may have made no row, so only it ends as not started.
		if (target.upgradeId) return elapsed >= UPGRADE_POLL_LIMIT_MS ? 'done' : 'wait';
		return elapsed >= UPGRADE_START_WAIT_MS ? 'not-started' : 'wait';
	}
	if (elapsed >= UPGRADE_POLL_LIMIT_MS) return 'done';
	return upgradeOpen(row.state) ? 'wait' : 'done';
}

/** The notice when no row of the upgrade appeared. */
export function upgradeNotStartedText(hostName: string): string {
	return t('upgrade_not_started', { host: hostName });
}
