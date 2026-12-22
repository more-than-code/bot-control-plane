<script lang="ts">
	import * as Tooltip from '@more-than-code/product-kit-web/tooltip';
	import { notAvailable } from '$lib/format';
	import CutText from './CutText.svelte';

	let { value }: { value: string } = $props();
	const text = $derived(value || notAvailable());
</script>

<Tooltip.Provider>
	<Tooltip.Root>
		<Tooltip.Trigger>
			{#snippet child({ props })}
				<CutText {...props} value={text} class="max-w-64 font-mono max-sm:min-h-11 max-sm:content-center" />
			{/snippet}
		</Tooltip.Trigger>
		<Tooltip.Content class="max-w-sm font-mono break-all">{text}</Tooltip.Content>
	</Tooltip.Root>
</Tooltip.Provider>
