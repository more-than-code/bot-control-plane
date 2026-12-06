<script lang="ts">
	import type { Snippet } from 'svelte';
	import * as Sheet from '@more-than-code/product-kit-web/sheet';

	/**
	 * The phone's bottom sheet (docs/spec-console-phone.md §3.1): what a menu, the bell or a small dialog opens
	 * as below 640 px. Full width, at most 85% of the screen, a title and a close button, content that scrolls
	 * inside, bottom padding for the phone's safe area. Escape, the close button and a tap outside close it, and
	 * focus returns to the trigger.
	 */
	let {
		open = $bindable(false),
		title,
		titleId,
		titleRef = $bindable(null),
		triggerId,
		triggerClass,
		triggerLabel,
		triggerProps = {},
		trigger,
		lead,
		actions,
		footer,
		children,
		onOpenChange,
		onCloseComplete
	}: {
		open?: boolean;
		title: string;
		titleId?: string;
		/** The title element, for callers that move focus to it. */
		titleRef?: HTMLElement | null;
		triggerId?: string;
		triggerClass?: string;
		/** The trigger's accessible name. */
		triggerLabel: string;
		/** More attributes for the trigger button (`disabled`, `title`, `data-*`). */
		triggerProps?: Record<string, unknown>;
		trigger: Snippet;
		/** Before the title (an avatar). */
		lead?: Snippet;
		/** After the title, left of the close button (Mark all read). */
		actions?: Snippet;
		/** Below the scrolling part, always visible. */
		footer?: Snippet;
		children: Snippet;
		onOpenChange?: (open: boolean) => void;
		/** Runs once the sheet has finished closing: the moment to open a dialog chosen in it. */
		onCloseComplete?: () => void;
	} = $props();
</script>

<Sheet.Root
	bind:open
	{onOpenChange}
	onOpenChangeComplete={(isOpen) => {
		if (!isOpen) onCloseComplete?.();
	}}
>
	<Sheet.Trigger {...triggerProps} id={triggerId} class={triggerClass} aria-label={triggerLabel}>
		{@render trigger()}
	</Sheet.Trigger>
	<Sheet.Content
		side="bottom"
		data-phone-sheet
		class="max-h-[85dvh] gap-0 rounded-t-2xl pb-[env(safe-area-inset-bottom)]"
		aria-labelledby={titleId}
	>
		<Sheet.Header class="flex-row items-center gap-3 pr-14">
			{@render lead?.()}
			<Sheet.Title id={titleId} tabindex={-1} bind:ref={titleRef} class="min-w-0 flex-1 text-base break-words">{title}</Sheet.Title>
			{@render actions?.()}
		</Sheet.Header>
		<div class="flex min-h-0 flex-col overflow-y-auto px-2 pb-3">
			{@render children()}
		</div>
		{@render footer?.()}
	</Sheet.Content>
</Sheet.Root>
