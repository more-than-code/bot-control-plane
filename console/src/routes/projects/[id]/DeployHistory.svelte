<script lang="ts">
	import LocalTime from '$lib/components/LocalTime.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { Button } from '@more-than-code/product-kit-web/button';
	import type { ImageDeploy } from '$lib/api-types';
	import { canShowLog } from '$lib/deploy-log';
	import { formatClock } from '$lib/format';
	import { t, textLang, textParts } from '$lib/i18n';
	import { shortDigest } from '$lib/image-spec';
	import { timeZoneSource } from '$lib/time-zone';

	/** An entry's deploys on one host, newest first. */
	let { items, onShowLog }: { items: ImageDeploy[]; onShowLog: (id: string) => void } = $props();

	const zones = timeZoneSource();
</script>

<ul class="grid gap-2">
	{#each items as item (item.id)}
		<li class="flex flex-wrap items-center gap-2 text-sm">
			<StatusBadge status={item.outcome} />
			{#if item.outcome === 'in_flight'}
				<span class="text-muted-foreground">{#each textParts('deploy_since') as part, index (index)}{#if part.name}<LocalTime iso={item.started_at} />{:else}{part.text}{/if}{/each}</span>
				{#if formatClock(item.ends_by, zones?.current) !== ''}
					<span class="text-muted-foreground">{t('deploy_ends_by', { time: formatClock(item.ends_by, zones?.current) })}</span>
				{/if}
			{:else}
				{#if item.outcome !== 'auto_failed'}
					<span class="font-mono">{shortDigest(item.digest) ?? t('deploy_no_digest')}</span>
				{/if}
				<span class="text-muted-foreground"><LocalTime iso={item.finished_at ?? item.started_at} /></span>
			{/if}
			{#if item.via === 'agent'}
				<span class="text-muted-foreground">{t('deploy_by_agent')}</span>
			{/if}
			{#if canShowLog(item)}
				<Button type="button" variant="link" size="sm" class="h-auto p-0" data-show-log onclick={() => onShowLog(item.id)}>{t('deploy_show_log')}</Button>
			{/if}
			{#if item.reason}
				<span class="text-muted-foreground w-full break-words" lang={textLang(item.reason)}>{item.reason}</span>
			{/if}
		</li>
	{/each}
</ul>
