// How a server's facts read, on the console's host page and on the public demo's page. demo/web keeps an equal copy
// (its tests/parity.test.ts): change both in one pull request. No text of a language here, so it needs no i18n.

/** The clouds the API can name (api-v1 v1.132). Brand names, the same in every language. */
const PROVIDERS: Record<string, string> = {
	aws: 'Amazon Web Services',
	gcp: 'Google Cloud',
	azure: 'Microsoft Azure',
	alibaba: 'Alibaba Cloud'
};

/** The cloud's name, or null for `other` and for a provider that is not known. */
export function providerName(provider: string | null): string | null {
	return provider && Object.hasOwn(PROVIDERS, provider) ? PROVIDERS[provider] : null;
}

/** A country's name in the reader's language: `NZ` is `New Zealand`. The code itself when the browser has no name for it. */
export function countryName(code: string, locale: string): string {
	try {
		// The long name of HK is "Hong Kong SAR China", which reads badly after the city.
		return new Intl.DisplayNames([locale], { type: 'region', style: code === 'HK' ? 'short' : 'long' }).of(code) ?? code;
	} catch {
		return code;
	}
}

/** `Intel(R) Xeon(R) CPU @ 2.20GHz` is `Intel Xeon`: the marks, the words CPU and 64-Core Processor, and the speed (its own fact) go. */
export function cpuName(model: string | null): string {
	if (!model) return '';
	return model
		.replace(/\((?:R|TM|C)\)/gi, ' ')
		.replace(/@\s*[\d.]+\s*[GM]Hz/i, ' ')
		.replace(/\b\d+-Core Processor\b/i, ' ')
		.replace(/\bCPU\b/g, ' ')
		.replace(/\s+/g, ' ')
		.trim();
}

/** One decimal below 100, none from there: `2.2`, `34`, `250`. */
export function scaled(amount: number): string {
	const digits = Math.abs(amount) >= 100 ? 0 : 1;
	const text = amount.toFixed(digits);
	return text.endsWith('.0') ? text.slice(0, -2) : text;
}

/** The largest unit not above value, moved up one when rounding reaches base (999,999 B is "1 MB", not "1000 kB"). */
export function scaledBytes(value: number, base: number, units: readonly string[]): string {
	let scale = 1;
	let index = 0;
	while (value >= scale * base && index < units.length - 1) {
		scale *= base;
		index += 1;
	}
	if (Number(scaled(value / scale)) >= base && index < units.length - 1) {
		scale *= base;
		index += 1;
	}
	return `${scaled(value / scale)} ${units[index]}`;
}

/** Memory in units of 1024. */
export const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'] as const;
/** Disks in units of 1000, as `df -H` prints them. */
export const DECIMAL_BYTE_UNITS = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'] as const;

/** A CPU speed: 2200 MHz is "2.2 GHz". */
export function formatGigahertz(mhz: number): string {
	return `${scaled(mhz / 1000)} GHz`;
}
