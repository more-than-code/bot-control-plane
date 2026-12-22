<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { SheetResize } from '@more-than-code/product-kit-web/sheet-resize';
	import {
		DRAWER_DEFAULT_WIDTH,
		KEY_STEP,
		KEY_STEP_LARGE,
		WIDE_QUERY,
		WIDTH_MIN,
		clampWidth,
		clearWidth,
		commitChanges,
		maxWidth,
		readWidth,
		saveWidth,
		widthStorage,
		type DrawerType
	} from '$lib/drawer-width';
	import { t } from '$lib/i18n';

	/**
	 * Deploybot's remembered width for a right-side drawer (umbrella `docs/spec-resizable-drawers.md`), around
	 * the kit's `SheetResize` handle. Render it through `Sheet.Content`'s `after` snippet. From `md` up it reads
	 * the saved width, sets the drawer's width inline and saves a changed width; below `md` the kit hides the
	 * handle and the drawer keeps its classes. A double-click goes back to the default and forgets the saved one.
	 */
	let { type }: { type: DrawerType } = $props();

	/** Finds the drawer: the marker's parent is `Sheet.Content`. */
	let marker = $state<HTMLSpanElement | null>(null);
	let wide = $state(false);
	let windowWidth = $state(0);
	/** The chosen width, not clamped to the window: clamping never rewrites what is saved. */
	let preferred = $state(untrack(() => DRAWER_DEFAULT_WIDTH[type]));
	/** The width last read or saved, unclamped; a commit that matches it as the window shows it writes nothing. */
	let committed = untrack(() => DRAWER_DEFAULT_WIDTH[type]);
	let read = false;

	const max = $derived(windowWidth > 0 ? maxWidth(windowWidth) : Math.max(WIDTH_MIN, preferred));
	const width = $derived(windowWidth > 0 ? clampWidth(preferred, windowWidth) : preferred);

	onMount(() => {
		const media = window.matchMedia(WIDE_QUERY);
		function sync() {
			wide = media.matches;
			windowWidth = window.innerWidth;
			// Storage is read only once the window is wide, so a phone never touches it.
			if (wide && !read) {
				read = true;
				preferred = committed = readWidth(widthStorage(), type);
			}
		}
		sync();
		media.addEventListener('change', sync);
		window.addEventListener('resize', sync);
		return () => {
			media.removeEventListener('change', sync);
			window.removeEventListener('resize', sync);
		};
	});

	$effect(() => {
		const content = marker?.parentElement;
		if (!content) return;
		if (wide) {
			content.style.width = `${width}px`;
			content.style.maxWidth = 'none';
		} else {
			content.style.removeProperty('width');
			content.style.removeProperty('max-width');
		}
	});

	function oncommit(next: number) {
		if (!wide || !commitChanges(next, committed, windowWidth)) return;
		committed = next;
		saveWidth(widthStorage(), type, next);
	}

	function onreset() {
		if (!wide) return;
		preferred = committed = DRAWER_DEFAULT_WIDTH[type];
		clearWidth(widthStorage(), type);
	}
</script>

<span bind:this={marker} hidden></span>
<SheetResize
	bind:width={() => width, (next) => (preferred = next)}
	min={WIDTH_MIN}
	{max}
	step={KEY_STEP}
	largeStep={KEY_STEP_LARGE}
	label={t('common_resize_panel', { name: t(`common_panel_${type}`) })}
	{oncommit}
	{onreset}
/>
