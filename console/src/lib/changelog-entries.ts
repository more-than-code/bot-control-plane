// The repository's CHANGELOG.md, inlined at build time (Vite `?raw`) and parsed by the kit's release-notes parser
// (product-kit web/v0.12.0, the same format as the API's server/release). The What's new page reads it in the browser
// (spec-console-embedded §9 PR 6b), so `vite.config.ts` lets the dev server serve that one file outside console/.
// The parser throws on a file that does not fit; the Go and console tests parse the file, so a bad one fails the gates.
import text from '../../../CHANGELOG.md?raw';
import { latestRelease, parseChangelog, type Release } from '@more-than-code/product-kit-web/release-notes';

const releases: Release[] = parseChangelog(text);

/** Every section, newest first, an "## Unreleased" one included. */
export function changelogReleases(): Release[] {
	return releases;
}

/** The newest release's version (X.Y.Z), skipping Unreleased, or null when the file has none. */
export function latestVersion(): string | null {
	return latestRelease(releases)?.version ?? null;
}
