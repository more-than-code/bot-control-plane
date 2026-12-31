<script lang="ts">
	import CommandText from '$lib/components/CommandText.svelte';
	import CutText from '$lib/components/CutText.svelte';
	import KindBadge from '$lib/components/BuiltInBadge.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { BUILT_INS, builtInCounts, builtInName, isJobs, jobsSummary, type BuiltInRow } from '$lib/built-in';
	import { hostsText } from '$lib/catalog-copies';
	import { t } from '$lib/i18n';
	import { CELL_LINK } from '$lib/table-cells';
	import BuiltInSwitch, { type SwitchProject } from '$lib/components/BuiltInSwitch.svelte';

	/** One cell of a built-in service's row in Catalog & services, laid out as `CatalogEntryCell`. Its one action turns it off or on for the project. */
	let { column, row, isOpen, canAdmin = false, project = null }: { column: string; row: BuiltInRow; isOpen: boolean; canAdmin?: boolean; project?: SwitchProject | null } = $props();

	const off = $derived(project?.built_in?.[BUILT_INS[row.builtIn].switch].on === false);
	const counts = $derived(off ? [{ tone: 'stopped', text: t('builtin_off_here') }] : isJobs(row) ? jobsSummary(row) : builtInCounts(row.lines));
	const hosts = $derived(off || isJobs(row) ? [] : row.lines.map((line) => line.host.name));
	const on = $derived(hosts.length > 0 ? t('copy_count_on', { count: hosts.length, hosts: hostsText(hosts) }) : '');
	const image = $derived(isJobs(row) ? '' : (row.lines.find((line) => line.image)?.image ?? ''));
	/** Everything about databases is set up and started on their own tab. */
	const databasesLink = $derived(
		isJobs(row) && row.builtIn === 'database-jobs' ? { href: `/projects/${row.projectId}?tab=databases`, text: canAdmin && row.jobs?.length === 0 ? t('builtin_db_set_up') : t('builtin_db_open') } : null
	);
</script>

{#if column === 'name'}
	<div class="flex min-w-0 items-center gap-2" data-entry={row.id} data-open={isOpen ? 'true' : 'false'}>
		<span class="min-w-0 truncate font-semibold" title={t(BUILT_INS[row.builtIn].about)} data-entry-name>{builtInName(row.builtIn)}</span>
		<span class="sm:hidden" data-phone-kind><KindBadge /></span>
	</div>
	{#if image}<div class="min-w-0 sm:hidden" data-phone-command><CutText value={image} class="text-muted-foreground text-sm" /></div>{/if}
	{#if databasesLink}<div class="min-w-0 text-sm sm:hidden"><a class={CELL_LINK} href={databasesLink.href}>{databasesLink.text}</a></div>{/if}
	<div class="flex min-w-0 items-center gap-1 text-sm sm:hidden" data-phone-summary>
		{#if counts.length > 0}
			<StatusBadge status={counts[0].tone} text={counts[0].text} />
			{#if on}<CutText value={on} class="text-muted-foreground" />{/if}
		{:else}
			<StatusBadge status="unknown" text={t('builtin_no_host')} />
		{/if}
	</div>
{:else if column === 'kind'}
	<KindBadge />
{:else if column === 'command'}
	{#if databasesLink}<a class="{CELL_LINK} text-sm" href={databasesLink.href}>{databasesLink.text}</a>{:else if image}<CommandText value={image} />{:else}<span class="text-muted-foreground">—</span>{/if}
{:else if column === 'services'}
	<div class="flex min-w-0 flex-wrap items-center gap-1" data-summary>
		{#if counts.length > 0}
			{#if on}<span class="text-sm" title={hosts.join(', ')}>{on}</span>{/if}
			{#each counts as count (count.text)}<StatusBadge status={count.tone} text={count.text} />{/each}
		{:else}
			<StatusBadge status="unknown" text={t('builtin_no_host')} />
		{/if}
	</div>
{:else if column === 'actions'}
	{#if canAdmin && project?.built_in}<BuiltInSwitch builtIn={row.builtIn} {project} />{/if}
{:else if column === 'last_deployed'}
	<span class="text-muted-foreground">—</span>
{/if}
