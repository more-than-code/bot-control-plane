<script lang="ts">
	import { cn } from '$lib/utils';

	/**
	 * Text that one line cuts with "…" (docs/spec-console-phone.md rule 8: nothing depends on hover). A tap or a
	 * click shows it in full, wrapped, and again cuts it. Extra attributes (a tooltip trigger's) go on the button.
	 */
	let { value, class: className = '', ...rest }: { value: string; class?: string; [key: string]: unknown } = $props();
	let open = $state(false);
</script>

<button
	{...rest}
	type="button"
	data-cut-text
	class={cn('block max-w-full min-w-0 text-left', open ? 'break-words whitespace-normal [overflow-wrap:anywhere]' : 'truncate', className)}
	aria-expanded={open}
	title={open ? undefined : value}
	onclick={() => (open = !open)}>{value}</button
>
