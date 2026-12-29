import type { BackupStorage } from './database-shape';

/**
 * The backup storage named by a link (docs/spec-backup-storage-link.md). Anyone can write such a link, so the page shows
 * the values in full and sends exactly what it shows; the API checks them again at Save.
 */
export type StoragePlace = Pick<BackupStorage, 'endpoint' | 'region' | 'bucket'>;

/** The rules of the API's `objstore`, but without a path in the endpoint: it could name another bucket than the one shown. */
const RULES: Record<keyof StoragePlace, { pattern: RegExp; max: number }> = {
	endpoint: { pattern: /^https:\/\/[a-z0-9-]+(\.[a-z0-9-]+)+$/, max: 200 },
	region: { pattern: /^[a-z0-9][a-z0-9-]{0,31}$/, max: 32 },
	bucket: { pattern: /^[a-z0-9](?!.*\.\.)[a-z0-9.-]{1,61}[a-z0-9]$/, max: 63 }
};

/** The parameters of the link. Any other one is ignored. */
export const STORAGE_PARAMS = ['endpoint', 'region', 'bucket'] as const;

/** Null when a value is missing, given twice or not valid. */
export function parseStoragePlace(params: URLSearchParams): StoragePlace | null {
	const read = (name: keyof StoragePlace) => {
		const [value, more] = params.getAll(name);
		return value !== undefined && more === undefined && value.length <= RULES[name].max && RULES[name].pattern.test(value) ? value : null;
	};
	const [endpoint, region, bucket] = STORAGE_PARAMS.map(read);
	return endpoint && region && bucket ? { endpoint, region, bucket } : null;
}

export function samePlace(a: StoragePlace | null, b: StoragePlace | null): boolean {
	return a != null && b != null && STORAGE_PARAMS.every((name) => a[name] === b[name]);
}
