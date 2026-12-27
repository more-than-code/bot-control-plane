import { isRecord, text } from './shape.ts';

export type ParsedMetric = {
	step: number | null;
	series: Array<{ name: string; points: Array<{ t: string; value: number | null }> }>;
};

function parseStep(value: unknown): number | null {
	if (typeof value !== 'number' || !Number.isInteger(value) || value < 10 || value > 3600) return null;
	return value;
}

function parsePoint(value: unknown): { t: string; value: number | null } | null {
	if (!Array.isArray(value) || value.length !== 2) return null;
	const t = text(value[0], 64);
	if (!t || !Number.isFinite(Date.parse(t))) return null;
	if (value[1] == null) return { t, value: null };
	if (typeof value[1] !== 'number' || !Number.isFinite(value[1])) return null;
	return { t, value: value[1] };
}

/**
 * Metric payload for one `m`. Series not in `names` are dropped.
 * A malformed point or series fails the whole payload so the chart shows an error.
 */
export function parseMetricPayload(value: unknown, m: string, names: readonly string[]): ParsedMetric | null {
	if (!isRecord(value) || value.m !== m) return null;
	if (!Array.isArray(value.series) || value.series.length > 20) return null;
	const parsed: Array<{ name: string; points: Array<{ t: string; value: number | null }> }> = [];
	for (const item of value.series) {
		if (!isRecord(item)) return null;
		const name = text(item.name, 64);
		if (!name) return null;
		if (!Array.isArray(item.points) || item.points.length > 2000) return null;
		const points: Array<{ t: string; value: number | null }> = [];
		for (const raw of item.points.slice(0, 500)) {
			const point = parsePoint(raw);
			if (!point) return null;
			points.push(point);
		}
		parsed.push({ name, points });
	}
	const series = names
		.map((name) => parsed.find((item) => item.name === name))
		.filter((item): item is { name: string; points: Array<{ t: string; value: number | null }> } => item != null);
	return { step: parseStep(value.step), series };
}
