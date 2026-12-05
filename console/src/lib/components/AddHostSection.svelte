<script lang="ts">
	import AddHostGuide from '$lib/components/AddHostGuide.svelte';

	let {
		slug,
		open
	}: {
		/** The project the host is for (its runner.toml slug). Null on the org page. */
		slug: string | null;
		/** Initial state of the guide. */
		open: boolean;
	} = $props();
</script>

<div id="new-host">
	<AddHostGuide {slug} {open} />
</div>
