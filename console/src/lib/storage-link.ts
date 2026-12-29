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

/**
 * At these providers a host can name a bucket too, so only their forms without one pass. No list is complete: the page
 * also asks the person about the endpoint. The MCP tool has the same patterns (`mcp/internal/tools/backup_storage.go`).
 */
const PROVIDER_HOST = /(^|\.)(amazonaws\.com(\.cn)?|cloudflarestorage\.com|digitaloceanspaces\.com|backblazeb2\.com|wasabisys\.com|googleapis\.com)$/;
const PLAIN_HOST =
	/^(s3([.-](fips|dualstack|[a-z]{2,4}(-[a-z]+)+-[0-9]+))*\.amazonaws\.com(\.cn)?|[0-9a-f]{32}(\.[a-z]{2,10})?\.r2\.cloudflarestorage\.com|[a-z]{3}[0-9]\.digitaloceanspaces\.com|s3\.[a-z]{2,4}(-[a-z]+)+-[0-9]+\.backblazeb2\.com|s3(\.[a-z]{2,4}(-[a-z]+)+-[0-9]+)?\.wasabisys\.com|storage\.googleapis\.com)$/;

function hostNamesBucket(endpoint: string): boolean {
	const host = endpoint.slice('https://'.length);
	return PROVIDER_HOST.test(host) && !PLAIN_HOST.test(host);
}

/** The parameters of the link. Any other one is ignored. */
export const STORAGE_PARAMS = ['endpoint', 'region', 'bucket'] as const;

/** Null when a value is missing, given twice or not valid. */
export function parseStoragePlace(params: URLSearchParams): StoragePlace | null {
	const read = (name: keyof StoragePlace) => {
		const [value, more] = params.getAll(name);
		return value !== undefined && more === undefined && value.length <= RULES[name].max && RULES[name].pattern.test(value) ? value : null;
	};
	const [endpoint, region, bucket] = STORAGE_PARAMS.map(read);
	return endpoint && region && bucket && !hostNamesBucket(endpoint) ? { endpoint, region, bucket } : null;
}

export function samePlace(a: StoragePlace | null, b: StoragePlace | null): boolean {
	return a != null && b != null && STORAGE_PARAMS.every((name) => a[name] === b[name]);
}

/** The storage the person saw when they pressed Save, '' for none. */
export function placeKey(place: StoragePlace | null): string {
	return place ? STORAGE_PARAMS.map((name) => place[name]).join(' ') : '';
}
