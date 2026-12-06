/**
 * Deploybot's part of the phone layout (docs/spec-console-phone.md). `phone`, `tapToOpen`, `forcePhone`,
 * `watchKeyboard`, `SHEET_HEADING` and `SHEET_RULE` come from `@more-than-code/product-kit-web`.
 */

/**
 * A row of a bottom sheet: a link or a button, at least 48 px high (`!`: over the 44 px button rule), whose text
 * wraps. Kept here until the kit's own `SHEET_ROW` has the `!` (filed in the Product Kit project).
 */
export const SHEET_ROW =
	'hover:bg-muted focus-visible:outline-ring flex min-h-12! w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-base focus-visible:outline-2';

/**
 * How far a strip that scrolls sideways (the tabs) must scroll so that `item` is inside it: negative to the
 * left, 0 when it already is. Setting `scrollLeft` moves only the strip; `scrollIntoView` could move the page.
 */
export function stripScrollBy(strip: { left: number; right: number }, item: { left: number; right: number }): number {
	if (item.left < strip.left) return item.left - strip.left;
	if (item.right > strip.right) return item.right - strip.right;
	return 0;
}
