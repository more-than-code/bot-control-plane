import { MediaQuery } from 'svelte/reactivity';

/**
 * The one boundary between the phone layout and the wide one (docs/spec-console-phone.md §3.0): the screen's
 * width, below Tailwind's `sm` (640 px). Components that swap an element (a popover for a bottom sheet) read
 * `phone.current`; sizes use `max-sm:` classes and the phone block in `src/app.css`.
 */
const query = new MediaQuery('(max-width: 639.98px)', false);
let forced: boolean | null = null;

export const phone = {
	get current(): boolean {
		return forced ?? query.current;
	}
};

const hoverless = new MediaQuery('(hover: none)', false);

/**
 * Where no tooltip can show text that a line cuts: the phone layout, or a screen of any width that cannot hover
 * (spec §3.0, tooltips). There `CutText` opens on a tap.
 */
export const tapToOpen = {
	get current(): boolean {
		return forced ?? (query.current || hoverless.current);
	}
};

/** Tests render on the server, where no media query matches: `true` renders the phone layout, `null` undoes it. */
export function forcePhone(value: boolean | null): void {
	forced = value;
}

/** A row of a bottom sheet: a link or a button, at least 48 px high (`!`: over the 44 px button rule), whose text wraps. */
export const SHEET_ROW =
	'hover:bg-muted focus-visible:outline-ring flex min-h-12! w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-base focus-visible:outline-2';
/** A group heading inside a bottom sheet. */
export const SHEET_HEADING = 'text-muted-foreground px-3 pt-1 pb-1 text-xs font-medium';
/** A rule between the groups of a bottom sheet. */
export const SHEET_RULE = 'bg-border my-2 h-px shrink-0';

/**
 * Keeps `--keyboard-inset` on the root element equal to the height the on-screen keyboard covers, so a dialog
 * anchored to the bottom sits above it (docs/spec-console-phone.md §3.1). Returns the cleanup.
 */
export function watchKeyboard(win: Window = window): () => void {
	const view = win.visualViewport;
	if (!view) return () => {};
	const set = () => {
		const inset = Math.max(0, Math.round(win.innerHeight - view.height - view.offsetTop));
		win.document.documentElement.style.setProperty('--keyboard-inset', `${inset}px`);
	};
	set();
	view.addEventListener('resize', set);
	view.addEventListener('scroll', set);
	return () => {
		view.removeEventListener('resize', set);
		view.removeEventListener('scroll', set);
	};
}

/**
 * How far a strip that scrolls sideways (the tabs) must scroll so that `item` is inside it: negative to the
 * left, 0 when it already is. Setting `scrollLeft` moves only the strip; `scrollIntoView` could move the page.
 */
export function stripScrollBy(strip: { left: number; right: number }, item: { left: number; right: number }): number {
	if (item.left < strip.left) return item.left - strip.left;
	if (item.right > strip.right) return item.right - strip.right;
	return 0;
}
