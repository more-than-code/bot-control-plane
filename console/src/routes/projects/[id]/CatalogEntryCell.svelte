<script lang="ts">
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import type { CatalogEntry } from '$lib/api-types';
	import CommandText from '$lib/components/CommandText.svelte';
	import CutText from '$lib/components/CutText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import * as Tooltip from '@more-than-code/product-kit-web/tooltip';
	import { catalogKindInfo } from '$lib/catalog';
	import { hostsText, worstState, type CopySummary } from '$lib/catalog-copies';
	import { t } from '$lib/i18n';
	import { formatAgo, formatWhen } from '$lib/format';

	/** One cell of a catalog entry's row (the kit table's cell snippet), except Actions (`CatalogEntryActions`). */
	let {
		column,
		entry,
		summary,
		isOpen,
		copiesComplete,
		now,
		timeZone
	}: {
		/** The column key: name, kind, command, services or last_deployed. */
		column: string;
		entry: CatalogEntry;
		/** The Services column (see `copySummary`). */
		summary: CopySummary;
		/** Its services row is open. */
		isOpen: boolean;
		/** "Not deployed" needs a complete services list. */
		copiesComplete: boolean;
		/** One clock for every row. */
		now: number;
		timeZone?: string;
	} = $props();

	const kind = $derived(catalogKindInfo(entry));
	const worst = $derived(worstState(summary));
</script>

{#if column === 'name'}
	<div class="flex min-w-0 items-center gap-2" data-entry={entry.name} data-open={isOpen ? 'true' : 'false'}>
		<span class="min-w-0 truncate font-semibold" data-entry-name>{entry.name}</span>
		<span class="sm:hidden" data-phone-kind><Badge variant="outline">{kind.label}</Badge></span>
	</div>
	<div class="min-w-0 sm:hidden" data-phone-command><CutText value={entry.command_display} class="text-muted-foreground text-sm" /></div>
	<!-- Below sm the Services column hides, so a problem stays visible here: the worst state and where it runs. -->
	{#if summary.total > 0}
		<div class="flex min-w-0 items-center gap-1 text-sm sm:hidden" data-phone-summary>
			{#if summary.loading}
				<LoaderCircle class="text-muted-foreground size-4 shrink-0 motion-safe:animate-spin" aria-hidden="true" />
				<span class="sr-only">{t('copy_reading_all')}</span>
			{:else if worst}
				<StatusBadge status={worst.tone} text={worst.text} />
			{/if}
			<CutText value={t('copy_count_on', { count: summary.total, hosts: hostsText(summary.hosts) })} class="text-muted-foreground" />
		</div>
	{:else if copiesComplete}
		<div class="sm:hidden" data-phone-summary><StatusBadge status="unknown" text={t('copy_not_deployed')} /></div>
	{/if}
{:else if column === 'kind'}
	{#if kind.tip}
		<Tooltip.Provider>
			<Tooltip.Root>
				<Tooltip.Trigger>
					{#snippet child({ props })}
						<span {...props} title={kind.tip} data-kind={kind.kind}>
							<Badge variant="outline"><span aria-hidden="true">{kind.label}</span><span class="sr-only">{t('catalog_kind_help', { label: kind.label, tip: kind.tip })}</span></Badge>
						</span>
					{/snippet}
				</Tooltip.Trigger>
				<Tooltip.Content>{kind.tip}</Tooltip.Content>
			</Tooltip.Root>
		</Tooltip.Provider>
	{:else}
		<span data-kind={kind.kind}><Badge variant="outline">{kind.label}</Badge></span>
	{/if}
{:else if column === 'command'}
	<CommandText value={entry.command_display} />
{:else if column === 'services'}
	<!-- "N on host1, host2" and counts by state; a problem stays visible while collapsed. -->
	<div data-summary>
		{#if summary.total === 0}
			<!-- Only a complete copy list may say so (spec §10): not capped, nothing left out, no failure. -->
			{#if copiesComplete}<StatusBadge status="unknown" text={t('copy_not_deployed')} />{/if}
		{:else}
			<div class="flex min-w-0 flex-wrap items-center gap-1">
				<span class="text-sm" title={summary.hosts.join(', ')}>{t('copy_count_on', { count: summary.total, hosts: hostsText(summary.hosts) })}</span>
				{#if summary.running > 0}<StatusBadge status="up" text={t('copy_count_running', { count: summary.running })} />{/if}
				{#if summary.unhealthy > 0}<StatusBadge status="down" text={t('copy_count_unhealthy', { count: summary.unhealthy })} />{/if}
				{#if summary.stopped > 0}<StatusBadge status="stopped" text={t('copy_count_stopped', { count: summary.stopped })} />{/if}
				{#if summary.notStarted > 0}<StatusBadge status="unknown" text={t('copy_count_not_started', { count: summary.notStarted })} />{/if}
				{#if summary.noStatus > 0}<StatusBadge status="unknown" text={t('copy_count_no_status', { count: summary.noStatus })} />{/if}
				{#if summary.loading}
					<span class="text-muted-foreground inline-flex items-center" data-state-loading>
						<LoaderCircle class="size-4 motion-safe:animate-spin" aria-hidden="true" />
						<span class="sr-only">{t('copy_reading_all')}</span>
					</span>
				{/if}
			</div>
		{/if}
	</div>
{:else}
	<span data-last-deployed>
		{#if entry.last_deployed_at}
			{@const iso = entry.last_deployed_at}
			{@const when = formatWhen(iso, timeZone)}
			<Tooltip.Provider>
				<Tooltip.Root>
					<Tooltip.Trigger>
						{#snippet child({ props })}
							<time {...props} datetime={iso} title={when}
								>{formatAgo(iso, now)}<span class="sr-only">, {when}</span></time
							>
						{/snippet}
					</Tooltip.Trigger>
					<Tooltip.Content>{when}</Tooltip.Content>
				</Tooltip.Root>
			</Tooltip.Provider>
		{:else if entry.last_deployed_at === null}
			{t('catalog_never')}
		{/if}
	</span>
{/if}
