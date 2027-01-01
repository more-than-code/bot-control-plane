<script lang="ts">
	import { afterNavigate, goto, replaceState } from '$app/navigation';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { t } from '$lib/i18n';
	import { orgName } from '$lib/org-name';
	import { bringLine, guideStore, openGuide, relayLine } from '$lib/relay-guide';

	/** It only puts the line into the guide, which shows it. Saving takes the person's passkey there. */
	let { data } = $props();

	let line = $state('');
	let read = $state(false);
	const made = $derived(relayLine(line));

	const on = (orgId: string) => {
		bringLine(guideStore(), orgId, line);
		return goto(`/orgs/${orgId}/relay?guide=1`, { replaceState: true });
	};

	// After the first navigation, because the address can't be changed before it.
	afterNavigate(() => {
		if (read) return;
		line = location.hash.slice(1);
		replaceState(location.pathname, {});
		read = true;
		const open = made && openGuide(guideStore(), data.own.map((org) => org.id));
		if (open) void on(open);
	});
</script>

<svelte:head>
	<title>{t('rguide_arrive_title')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('rguide_arrive_title')} />
{#if read}
	<div class="grid max-w-prose justify-items-start gap-3 text-sm">
		{#if !made}
			<Notice tone="warning">{t('rguide_arrive_bad')}</Notice>
		{:else if data.own.length === 0}
			<Notice tone="warning">{t('rguide_arrive_none')}</Notice>
		{:else}
			<p>{t('rguide_created', { address: made.address })}</p>
			<p>{t('rguide_arrive_pick')}</p>
			{#each data.own as org (org.id)}
				<Button type="button" variant="outline" class="h-auto max-w-full py-2 text-left whitespace-normal max-sm:min-h-11" onclick={() => on(org.id)}>{orgName(org)}</Button>
			{/each}
		{/if}
	</div>
{/if}
