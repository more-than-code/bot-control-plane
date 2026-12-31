<script lang="ts">
	import CommandText from '$lib/components/CommandText.svelte';
	import CutText from '$lib/components/CutText.svelte';
	import KindBadge from '$lib/components/BuiltInBadge.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { builtInCounts, builtInName, type BuiltInRow } from '$lib/built-in';
	import { hostsText } from '$lib/catalog-copies';
	import { t } from '$lib/i18n';

	/** One cell of a built-in service's row in Catalog & services, laid out as `CatalogEntryCell`. It has no actions of its own. */
	let { column, row, isOpen }: { column: string; row: BuiltInRow; isOpen: boolean } = $props();

	const counts = $derived(builtInCounts(row.lines));
	const hosts = $derived(row.lines.map((line) => line.host.name));
	const on = $derived(t('copy_count_on', { count: hosts.length, hosts: hostsText(hosts) }));
	const image = $derived(row.lines.find((line) => line.image)?.image ?? '');
</script>

{#if column === 'name'}
	<div class="flex min-w-0 items-center gap-2" data-entry={row.id} data-open={isOpen ? 'true' : 'false'}>
		<span class="min-w-0 truncate font-semibold" data-entry-name>{builtInName(row.builtIn)}</span>
		<span class="sm:hidden" data-phone-kind><KindBadge /></span>
	</div>
	{#if image}<div class="min-w-0 sm:hidden" data-phone-command><CutText value={image} class="text-muted-foreground text-sm" /></div>{/if}
	<div class="flex min-w-0 items-center gap-1 text-sm sm:hidden" data-phone-summary>
		{#if counts.length > 0}
			<StatusBadge status={counts[0].tone} text={counts[0].text} />
			<CutText value={on} class="text-muted-foreground" />
		{:else}
			<StatusBadge status="unknown" text={t('builtin_no_host')} />
		{/if}
	</div>
{:else if column === 'kind'}
	<KindBadge />
{:else if column === 'command'}
	<CommandText value={image} />
{:else if column === 'services'}
	<div class="flex min-w-0 flex-wrap items-center gap-1" data-summary>
		{#if counts.length > 0}
			<span class="text-sm" title={hosts.join(', ')}>{on}</span>
			{#each counts as count (count.text)}<StatusBadge status={count.tone} text={count.text} />{/each}
		{:else}
			<StatusBadge status="unknown" text={t('builtin_no_host')} />
		{/if}
	</div>
{:else if column === 'last_deployed'}
	<span class="text-muted-foreground">—</span>
{/if}
