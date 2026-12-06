<script lang="ts">
	import { COPY_FAILED_NOTE } from '$lib/copy-text';
	import { tapToOpen } from '$lib/phone';
	import { cn } from '$lib/utils';
	import CopyButton from './CopyButton.svelte';

	/**
	 * Text that one line cuts with "…" (docs/spec-console-phone.md rule 8: nothing depends on hover). Where
	 * no tooltip can show it (`tapToOpen`: below 640 px, or a screen that cannot hover) a tap shows it in full,
	 * wrapped, with Copy beside it (a button's text cannot be selected on a phone), and again cuts it. On a wide
	 * screen with a mouse it is the plain cut line with the full text in `title`, as before. Extra attributes (a
	 * tooltip trigger's) go on the text.
	 */
	let { value, class: className = '', ...rest }: { value: string; class?: string; [key: string]: unknown } = $props();
	let open = $state(false);
	let note = $state('');
</script>

{#if tapToOpen.current}
	<span class="inline-flex max-w-full min-w-0 flex-wrap items-start gap-x-1" data-cut-text-box>
		<button
			{...rest}
			type="button"
			data-cut-text
			class={cn('block max-w-full min-w-0 text-left', open ? 'break-words whitespace-normal [overflow-wrap:anywhere]' : 'truncate', className, open && 'max-w-full')}
			aria-expanded={open}
			title={open ? undefined : value}
			onclick={() => (open = !open)}>{value}</button
		>
		{#if open}
			<CopyButton {value} label="Copy" tip="Copy" iconOnly onResult={(result) => (note = result)} />
			{#if note === COPY_FAILED_NOTE}<span class="text-muted-foreground basis-full text-sm" role="status">{note}</span>{/if}
		{/if}
	</span>
{:else}
	<span class={cn('block max-w-full min-w-0 truncate', className)} title={value} {...rest}>{value}</span>
{/if}
