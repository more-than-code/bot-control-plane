<script lang="ts">
	import { FormDialog } from '@more-than-code/product-kit-web/form-dialog';
	import type { Host } from '$lib/api-types';
	import AddHostFlow from '$lib/components/AddHostFlow.svelte';
	import { t } from '$lib/i18n';

	/** The one way to add a host: a button that opens its own screen, one step at a time. */
	let {
		projects,
		hosts = [],
		open = $bindable(false),
		onclosed
	}: {
		/** The project of this page, or on the org page all of them, to choose from. */
		projects: readonly { name: string; slug: string }[];
		/** The page's hosts, which it keeps reading: one that joins while this is open ticks the last step. */
		hosts?: readonly Host[];
		open?: boolean;
		/** Runs once the screen is gone. */
		onclosed?: () => void;
	} = $props();
</script>

<FormDialog bind:open onCloseComplete={onclosed} label={t('addhost_title')} variant="default" title={t('addhost_title')} holdOutside>
	{#snippet children(settle, cancel)}
		<AddHostFlow {projects} {hosts} {cancel} done={() => settle('success')} />
	{/snippet}
</FormDialog>
