// What the page says about the server the demo runs on (`host` in /demo/state).
import type { HostFact, HostSize } from '@more-than-code/product-kit-web/host-card';
import type { Host } from './demo.ts';
import type { Translate } from './i18n.ts';
import { BYTE_UNITS, countryName, cpuName, DECIMAL_BYTE_UNITS, formatGigahertz, providerName, scaledBytes } from './server-facts.ts';

export type ServerCard = {
	provider: string | null;
	location: string[];
	region: string | null;
	name: string;
	noProvider: string;
	sizes: HostSize[];
	facts: HostFact[];
};

const place = (host: Host, locale: string) => (host.place ? [host.place.city, countryName(host.place.country, locale)] : []);

/** Product Kit's host card for the demo's server, with how busy it is. A fact that is not known is left empty. */
export function serverCard(host: Host, t: Translate, locale: string): ServerCard {
	const usage = (percent: number | null) => ({ percent, text: percent == null ? t('server_no_reading') : t('server_in_use', { percent: Math.round(percent) }) });
	const processor = [cpuName(host.cpu_model), host.cpu_mhz && formatGigahertz(host.cpu_mhz)].filter(Boolean).join(t('list_separator'));
	return {
		provider: providerName(host.provider),
		location: place(host, locale),
		region: host.region,
		name: t('server_linux'),
		noProvider: t(host.provider === 'other' ? 'server_no_cloud' : 'server_place_unknown'),
		sizes: [
			{ label: t('server_cpu'), value: host.cpus && t('server_cpus', { count: host.cpus }), usage: usage(host.cpu_percent) },
			{ label: t('server_ram'), value: host.memory_bytes && scaledBytes(host.memory_bytes, 1024, BYTE_UNITS), usage: usage(host.memory_percent) },
			{ label: t('server_disk'), value: host.disk_bytes && scaledBytes(host.disk_bytes, 1000, DECIMAL_BYTE_UNITS), usage: usage(host.disk_percent) }
		].map((size) => ({ ...size, value: size.value || null })),
		facts: [
			{ label: t('server_processor'), value: processor },
			{ label: t('server_system'), value: host.os_name }
		]
	};
}

/** The start page's line, "Runs on Microsoft Azure in Auckland, New Zealand", or null at no known cloud. */
export function runsOn(host: Host | null, t: Translate, locale: string): string | null {
	const provider = providerName(host?.provider ?? null);
	if (!host || !provider) return null;
	const where = [...new Set(place(host, locale))].join(', ');
	return where ? t('start_runs_on', { provider, place: where }) : t('start_runs_on_cloud', { provider });
}
