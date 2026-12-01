import { timingSafeEqual } from 'node:crypto';

// The pure checks moved to $lib/validate (spec-console-embedded §4.4); this shim goes with lib/server.
export * from '../validate';

export function secretEqual(left: string, right: string): boolean {
	const a = Buffer.from(left);
	const b = Buffer.from(right);
	if (a.length !== b.length) return false;
	return timingSafeEqual(a, b);
}
