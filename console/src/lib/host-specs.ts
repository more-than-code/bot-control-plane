import type { Host, HostDisk, HostSpecs } from './api-types';
import type { HostFact, HostSize } from '@more-than-code/product-kit-web/host-card';
import { formatBytes, formatDecimalBytes } from './format';
import { i18n, t } from './i18n';
import { countryName, cpuName, formatGigahertz, providerName } from './server-facts';

/** Smaller mounts, such as `/boot/efi`, are not worth a place in the specs. */
const MIN_DISK_BYTES = 1_000_000_000;

/** What Product Kit's host card shows of a host. */
export type HostCardFacts = {
	provider: string | null;
	location: string[];
	region: string | null;
	name: string;
	noProvider: string;
	sizes: HostSize[];
	facts: HostFact[];
	/** What a newer agent would add, or null. */
	note: string | null;
};

function list(parts: ReadonlyArray<string | null>): string {
	return parts.filter((part) => part).join(t('common_list_separator'));
}

function processorLine(specs: HostSpecs): string {
	return list([cpuName(specs.cpu_model), specs.cpu_mhz == null ? null : formatGigahertz(specs.cpu_mhz)]);
}

/** How each cloud's machines start their own name, which the provider above it already says. */
const MACHINE_PREFIX: Record<string, RegExp> = {
	aws: /^Amazon EC2\b/,
	gcp: /^Google( Compute Engine)?\b/,
	azure: /^Microsoft Corporation( Virtual Machine)?\b/,
	alibaba: /^Alibaba Cloud( ECS)?\b/
};

/** `Amazon EC2 t4g.medium` at AWS is `t4g.medium`; empty when the provider says it all. */
function machineType(machine: string | null, provider: string | null): string {
	const prefix = MACHINE_PREFIX[provider ?? ''];
	return (prefix ? machine?.replace(prefix, '') : machine)?.trim() ?? '';
}

/** The main disk (`/`, else the largest), then every other one of 1 GB or more with its path. */
function diskLine(disks: readonly HostDisk[]): string {
	const size = (disk: HostDisk) => disk.total ?? 0;
	const known = disks.filter((disk) => size(disk) > 0).sort((a, b) => size(b) - size(a) || (a.path < b.path ? -1 : 1));
	const main = known.find((disk) => disk.path === '/') ?? known[0];
	if (!main) return '';
	const others = known.filter((disk) => disk !== main && size(disk) >= MIN_DISK_BYTES);
	return list([formatDecimalBytes(size(main)), ...others.map((disk) => t('hspec_disk_at', { path: disk.path, size: formatDecimalBytes(size(disk)) }))]);
}

/** `6.1.0-28-cloud-amd64` is `6.1.0`. */
function kernelVersion(kernel: string | null): string | null {
	return kernel ? (/^\d+(?:\.\d+)*/.exec(kernel)?.[0] ?? kernel) : null;
}

function systemLine(host: Pick<Host, 'os' | 'arch'>, specs: HostSpecs | null): string {
	const kernel = kernelVersion(specs?.kernel ?? null);
	return list([specs?.os_name ?? host.os, host.arch, kernel && t('hspec_kernel', { version: kernel })]);
}

function note(host: HostCardHost): string | null {
	if (host.revoked_at) return null;
	if (!host.specs) return t('hspec_update_agent');
	// A newer agent answers `other` for a machine that names its hardware, so null here comes from an older one.
	return host.specs.provider == null && host.specs.machine && host.update_available ? t('hspec_update_place') : null;
}

type HostCardHost = Pick<Host, 'os' | 'arch' | 'specs' | 'revoked_at' | 'update_available'>;

/**
 * The Specs card of the host page (api-v1 v1.110 and v1.132, docs/spec-host-provider.md). A fact the host could not
 * tell is left empty, and the card says "Not reported" there. A host whose agent does not send its specs has no
 * processor row. `memoryTotal` is the newest stored memory reading, for such a host.
 */
export function hostCardFacts(host: HostCardHost, memoryTotal: number | null, disks: readonly HostDisk[]): HostCardFacts {
	const specs = host.specs ?? null;
	const provider = providerName(specs?.provider ?? null);
	const memory = specs?.memory_bytes ?? memoryTotal;
	const machine = provider ? machineType(specs?.machine ?? null, specs?.provider ?? null) : '';
	return {
		provider,
		location: specs?.place ? [specs.place.city, countryName(specs.place.country, i18n.locale)] : [],
		region: specs?.region ?? null,
		name: specs?.machine ?? t('hspec_linux_server'),
		noProvider: t(specs?.provider === 'other' ? 'hspec_no_cloud' : 'hspec_place_not_reported'),
		sizes: [
			{ label: t('chart_cpu'), value: specs?.cpus == null ? null : t('hspec_cpus', { count: specs.cpus }) },
			{ label: t('hspec_ram'), value: memory == null ? t('hspec_no_reading') : formatBytes(memory) },
			{ label: t('chart_disk'), value: diskLine(disks) || t('hspec_no_reading') }
		],
		facts: [
			...(machine ? [{ label: t('hspec_machine'), value: machine }] : []),
			...(specs ? [{ label: t('hspec_processor'), value: processorLine(specs) }] : []),
			{ label: t('hpage_system'), value: systemLine(host, specs) }
		],
		note: note(host)
	};
}
