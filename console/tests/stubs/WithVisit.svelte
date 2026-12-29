<script lang="ts">
	import type { Component } from 'svelte';
	import { provideVisit, SettingsVisit } from '../../src/lib/settings-visit.svelte';
	import type { ServerSettings } from '../../src/lib/owner-settings';

	/** A page of Server settings inside what its layout gives it: one visit, with the list or before the passkey. */
	let { page: Page, list = null, props = {} }: { page: Component<any>; list?: ServerSettings | null; props?: Record<string, unknown> } = $props();
	const visit = new SettingsVisit(() => {});
	// svelte-ignore state_referenced_locally
	visit.list = list;
	provideVisit(visit);
</script>

<Page {...props} />
