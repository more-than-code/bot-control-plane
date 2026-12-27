import type { Host, HostDisk, HostSpecs } from './api-types';
import { formatBytes, formatDecimalBytes, formatGigahertz } from './format';
import { t } from './i18n';

/** Smaller mounts, such as `/boot/efi`, are not worth a place in the specs. */
const MIN_DISK_BYTES = 1_000_000_000;

export type SpecRow = { key: 'machine' | 'cpu' | 'ram' | 'disk' | 'system'; label: string; value: string };

function list(parts: ReadonlyArray<string | null>): string {
	return parts.filter((part) => part).join(t('common_list_separator'));
}

/** `Intel(R) Xeon(R) CPU @ 2.20GHz` is `Intel Xeon`: the marks, the word CPU and the speed (its own fact) go. */
export function cpuName(model: string | null): string {
	if (!model) return '';
	return model
		.replace(/\((?:R|TM|C)\)/gi, ' ')
		.replace(/@\s*[\d.]+\s*[GM]Hz/i, ' ')
		.replace(/\bCPU\b/g, ' ')
		.replace(/\s+/g, ' ')
		.trim();
}

function cpuLine(specs: HostSpecs): string {
	return list([
		specs.cpus == null ? null : t('hspec_cpus', { count: specs.cpus }),
		cpuName(specs.cpu_model),
		specs.cpu_mhz == null ? null : formatGigahertz(specs.cpu_mhz)
	]);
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

/**
 * The Specs card of the host page (api-v1 v1.110), always in this order. A host whose agent does not send its specs
 * has no Machine and CPU rows: the card says once that a newer agent fills them. `memoryTotal` is the newest stored
 * memory reading, for such a host.
 */
export function hostSpecRows(host: Pick<Host, 'os' | 'arch' | 'specs'>, memoryTotal: number | null, disks: readonly HostDisk[]): SpecRow[] {
	const specs = host.specs ?? null;
	const memory = specs?.memory_bytes ?? memoryTotal;
	const or = (value: string, missing: string) => value || missing;
	const unknown = t('hspec_not_reported');
	const rows: SpecRow[] = [
		{ key: 'ram', label: t('hspec_ram'), value: memory == null ? t('hspec_no_reading') : formatBytes(memory) },
		{ key: 'disk', label: t('chart_disk'), value: or(diskLine(disks), t('hspec_no_reading')) },
		{ key: 'system', label: t('hpage_system'), value: systemLine(host, specs) }
	];
	if (!specs) return rows;
	return [
		{ key: 'machine', label: t('hspec_machine'), value: or(specs.machine ?? '', unknown) },
		{ key: 'cpu', label: t('chart_cpu'), value: or(cpuLine(specs), unknown) },
		...rows
	];
}
