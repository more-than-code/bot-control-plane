<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { invalidateAll } from '$app/navigation';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import { stepUp } from '$lib/passkey-gate';

	/** `passkey`: the project is protected, so the API wants the passkey before it keeps the connection (api-v1 v1.103). */
	let { data } = $props();

	let asking = $state(false);

	async function ask() {
		asking = true;
		if (await stepUp()) await invalidateAll();
		asking = false;
	}

	onMount(async () => {
		// The layout's passkey dialog mounts after this page.
		await tick();
		if (data.passkey) void ask();
	});
</script>

<svelte:head>
	<title>{t('github_connecting_title')} · Deploybot</title>
</svelte:head>

<p class="text-muted-foreground text-sm">{t(data.passkey ? 'pkgate_github' : 'github_connecting')}</p>
{#if data.passkey}
	<Button type="button" class="mt-4" disabled={asking} onclick={ask}>{t('passkey_confirm')}</Button>
{/if}
