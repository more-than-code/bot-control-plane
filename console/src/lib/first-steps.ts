/** First steps for new users (docs/spec-first-steps.md): what the card may say, from what was really read. */
import type { CatalogEntry, Host } from './api-types';

/** A project that has never deployed. `hasEntry`: an app is in its catalog, but not deployed yet. */
export type FirstStepsState = { hasEntry: boolean };

/**
 * Null hides the card: an app was deployed or run before (whatever came of it), or the list cannot prove that none
 * was, because the read failed, was cut, left out a row, or came from an API without `last_deployed_at`.
 */
export function firstSteps(list: { items: readonly CatalogEntry[]; omitted: number; truncated: boolean } | null): FirstStepsState | null {
	if (!list || list.omitted > 0 || list.truncated) return null;
	if (list.items.some((entry) => entry.last_deployed_at !== null)) return null;
	return { hasEntry: list.items.length > 0 };
}

/** The host that ticks "Connect a server": not revoked and seen at least once, one this project can deploy to first. */
export function connectedHost(hosts: readonly Host[]): Host | null {
	const live = hosts.filter((host) => host.status !== 'revoked' && host.last_seen_at != null);
	return live.find((host) => host.access_level === 'deploy') ?? live[0] ?? null;
}

/** `url` was checked by `acceptedMcpUrl`, so it is safe in a command people paste. */
export function mcpAddCommand(url: string): string {
	return `claude mcp add --transport http deploybot ${url}`;
}
