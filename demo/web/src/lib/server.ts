// What the page says about the server the demo runs on (`host` in /demo/state).
import type { Host } from './demo.ts';
import type { Translate } from './i18n.ts';
import { BYTE_UNITS, countryName, DECIMAL_BYTE_UNITS, providerName, scaledBytes } from './server-facts.ts';

export type ServerRow = { label: string; value: string };

const place = (host: Host, locale: string) => (host.place ? [host.place.city, countryName(host.place.country, locale)] : []);

/** The cloud and the place: "Microsoft Azure, Auckland, New Zealand". A place that repeats, as Singapore does, shows once. */
export function serverPlace(host: Host, t: Translate, locale: string): string {
	const provider = providerName(host.provider);
	if (!provider) return t(host.provider === 'other' ? 'server_no_cloud' : 'server_place_unknown');
	return [...new Set([provider, ...place(host, locale)])].join(t('list_separator'));
}

/** The rows under the server's name: how big it is, how busy, its system. What is not known is left out. */
export function serverRows(host: Host, t: Translate): ServerRow[] {
	const list = (parts: (string | number | null)[]) => parts.filter(Boolean).join(t('list_separator'));
	const used = (label: string, percent: number | null) => (percent == null ? null : `${label} ${Math.round(percent)}%`);
	return [
		{
			label: t('server_size'),
			value: list([
				host.cpus && t('server_cpus', { count: host.cpus }),
				host.memory_bytes ? t('server_ram_size', { size: scaledBytes(host.memory_bytes, 1024, BYTE_UNITS) }) : null,
				host.disk_bytes ? t('server_disk_size', { size: scaledBytes(host.disk_bytes, 1000, DECIMAL_BYTE_UNITS) }) : null
			])
		},
		{
			label: t('server_used'),
			value: list([used(t('server_cpu'), host.cpu_percent), used(t('server_ram'), host.memory_percent), used(t('server_disk'), host.disk_percent)])
		},
		{ label: t('server_system'), value: host.os_name ?? '' }
	].filter((row) => row.value);
}

/** The start page's line, "Runs on Microsoft Azure in Auckland, New Zealand", or null at no known cloud. */
export function runsOn(host: Host | null, t: Translate, locale: string): string | null {
	const provider = providerName(host?.provider ?? null);
	if (!host || !provider) return null;
	const where = [...new Set(place(host, locale))].join(', ');
	return where ? t('start_runs_on', { provider, place: where }) : t('start_runs_on_cloud', { provider });
}
