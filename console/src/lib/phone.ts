/**
 * Deploybot's part of the phone layout (docs/spec-console-phone.md). `phone`, `tapToOpen`, `forcePhone`,
 * `watchKeyboard` and the bottom sheet's `SHEET_ROW`, `SHEET_HEADING` and `SHEET_RULE` come from
 * `@more-than-code/product-kit-web`.
 */

/**
 * How far a strip that scrolls sideways (the tabs) must scroll so that `item` is inside it: negative to the
 * left, 0 when it already is. Setting `scrollLeft` moves only the strip; `scrollIntoView` could move the page.
 */
export function stripScrollBy(strip: { left: number; right: number }, item: { left: number; right: number }): number {
	if (item.left < strip.left) return item.left - strip.left;
	if (item.right > strip.right) return item.right - strip.right;
	return 0;
}
