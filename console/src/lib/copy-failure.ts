/**
 * The words and timing around an icon-only copy failure. The copy itself is the kit's `CopyButton` and
 * `copyText` (product-kit web `copy-button`); an icon button's failure is the caller's to show.
 */

/** Note shown when the clipboard write throws (the kit's default `failedLabel`). */
export const COPY_FAILED_NOTE = 'Copy failed. Select the text and copy it manually.';

/** How long an icon-only copy failure keeps the digest on screen. */
export const COPY_FAILURE_MS = 8000;

/** Digest still shown after an icon-only copy failure. Null once the note has expired. */
export function shownDigestFailure(value: string, failedAt: number | null, now: number): string | null {
	if (failedAt == null || value === '') return null;
	if (!Number.isFinite(failedAt) || !Number.isFinite(now)) return null;
	if (now - failedAt >= COPY_FAILURE_MS) return null;
	return value;
}
