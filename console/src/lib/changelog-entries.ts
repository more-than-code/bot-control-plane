// The repository's CHANGELOG.md, inlined at build time (Vite `?raw`). The What's new page reads it in the browser
// (spec-console-embedded §9 PR 6b), so `vite.config.ts` lets the dev server serve that one file outside console/.
import text from '../../../CHANGELOG.md?raw';
import { parseChangelog, type ChangelogEntry } from '$lib/changelog';

const entries: ChangelogEntry[] = parseChangelog(text);

export function changelogEntries(): ChangelogEntry[] {
	return entries;
}

/** The newest release's version (X.Y.Z), or null when the file has none. */
export function latestVersion(): string | null {
	return entries[0]?.version ?? null;
}
