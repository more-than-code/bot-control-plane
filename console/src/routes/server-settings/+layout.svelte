<script lang="ts">
	import { invalidateAll } from '$app/navigation';
	import { page } from '$app/state';
	import { onDestroy } from 'svelte';
	import { signinLocation } from '$lib/safe-next';
	import { provideVisit, SettingsVisit } from '$lib/settings-visit.svelte';

	let { children } = $props();

	const visit = new SettingsVisit((status) => {
		if (status === 401) location.assign(signinLocation(page.url));
		// No longer the owner: the layout reads the session again and the load answers "not found".
		else void invalidateAll();
	});
	provideVisit(visit);

	// A page the browser keeps holds no list and no typed key. Shown again (Back from another site), it starts over.
	let away = $state(false);
	function leave() {
		visit.leave();
		away = true;
	}
	onDestroy(() => visit.leave());
</script>

<svelte:window onpagehide={leave} onpageshow={() => (away = false)} />

{#if !away}{@render children()}{/if}
