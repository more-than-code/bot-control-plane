import type { CatalogEntry } from '$lib/api-types';
import { CATALOG_NAME } from '$lib/catalog';

/**
 * Clone a catalog entry (api-v1 v1.66): the dialog's default name, its notes and the result the action returns.
 * The API copies the definition into a new entry in the same project; nothing runs until it is deployed.
 */

export const CLONE_FAILED = 'The clone did not finish. Close the dialog and try again.';
const NAME_MAX = 48;
const VOLUME_MAX = 48;

/** `<name>-2`, or the next free number, kept within 48 characters. */
export function defaultCloneName(name: string, taken: Iterable<string>): string {
	const used = new Set(taken);
	for (let n = 2; ; n += 1) {
		const suffix = `-${n}`;
		const base = name.slice(0, NAME_MAX - suffix.length).replace(/-+$/, '');
		const candidate = `${base}${suffix}`;
		if (!used.has(candidate)) return candidate;
	}
}

/** Why the name cannot be used, or null. The API checks again. */
export function cloneNameMessage(entry: CatalogEntry, name: string, taken: Iterable<string>): string | null {
	if (!CATALOG_NAME.test(name)) return 'Use 1–48 lowercase letters, digits and hyphens, starting with a letter or digit.';
	if (entry.kind === 'image' && (name.endsWith('-') || name.endsWith('-prev') || name.endsWith('-old'))) {
		return 'A service or job name cannot end in -, -prev or -old.';
	}
	for (const used of taken) if (used === name) return `${name} already exists. Pick another name.`;
	for (const volume of cloneVolumes(entry, name)) {
		if (volume.to.length > VOLUME_MAX) return `Volume ${volume.from} becomes ${volume.to}, longer than 48 characters. Pick a shorter name.`;
	}
	return null;
}

/** Each named volume and its new name: the clone starts with its own empty volumes. */
export function cloneVolumes(entry: CatalogEntry, name: string): { from: string; to: string }[] {
	if (entry.kind !== 'image') return [];
	return entry.spec.volumes.map((volume) => ({ from: volume.name, to: `${name}-${volume.name}` }));
}

/** The host ports both entries would publish, as the API's warnings say them. */
export function clonePortWarnings(entry: CatalogEntry): string[] {
	if (entry.kind === 'program') {
		return entry.spec.port == null ? [] : [`Port ${entry.spec.port} is also used by ${entry.name}. Change it before running both on one host.`];
	}
	return entry.spec.ports.map((port) => `Host port ${port.host} is also published by ${entry.name}. Change it before deploying both on one host.`);
}

export type CloneResult = { name: string; warnings: string[] };

function isRecord(value: unknown): value is Record<string, unknown> {
	return value != null && typeof value === 'object' && !Array.isArray(value);
}

/** The API's 201 answer: the new entry's name and its warnings, or null when the shape is wrong. */
export function parseCloneAnswer(payload: unknown): CloneResult | null {
	if (!isRecord(payload) || typeof payload.name !== 'string' || !CATALOG_NAME.test(payload.name)) return null;
	const warnings = Array.isArray(payload.warnings) ? payload.warnings.filter((item): item is string => typeof item === 'string') : [];
	return { name: payload.name, warnings };
}

/** The `catalogClone` action's data, as the dialog reads it. */
export function cloneOutcome(data: unknown): { result: CloneResult | null; message: string | null } {
	const clone = isRecord(data) && isRecord(data.catalogClone) ? data.catalogClone : null;
	if (!clone) return { result: null, message: CLONE_FAILED };
	const result = parseCloneAnswer(clone.result);
	const message = typeof clone.message === 'string' && clone.message !== '' ? clone.message : null;
	return { result, message: result ? null : (message ?? CLONE_FAILED) };
}

/**
 * Whether a row opens Edit for the section's clone request: a new, non-zero request. The section clears the request
 * (back to 0) once the row has used it, so a row that unmounts and mounts again later (a filter hides and shows it)
 * does not open Edit again.
 */
export function opensEditFor(request: number, seen: number): boolean {
	return request !== 0 && request !== seen;
}
