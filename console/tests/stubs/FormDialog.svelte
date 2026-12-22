<script lang="ts">
	import type { ComponentProps } from 'svelte';
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';

	// The kit's FormDialog opens on `failed` in an effect, before the first paint. Effects don't run in
	// svelte/server's render, so this starts it open, as the browser shows it.
	let props: ComponentProps<typeof FormDialog> = $props();
</script>

<FormDialog {...props} open={props.failed} />
