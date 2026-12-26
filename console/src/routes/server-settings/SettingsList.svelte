<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { t } from '$lib/i18n';
	import { SETTING_GROUPS, type ServerSetting, type ServerSettings } from '$lib/server-settings';

	/** What is on, then one table per group. View only. */
	let { list }: { list: ServerSettings } = $props();

	const columns = $derived<Column<ServerSetting>[]>([
		{ key: 'name', label: t('srvset_setting'), class: 'sm:w-96 whitespace-normal' },
		{ key: 'state', label: t('srvset_state'), class: 'whitespace-normal' }
	]);
	const groups = $derived(SETTING_GROUPS.map((id) => ({ id, rows: list.settings.filter((row) => row.group === id) })).filter((group) => group.rows.length > 0));
</script>

{#snippet value(text: string)}
	<span class="min-w-0 font-mono text-sm [overflow-wrap:anywhere]" translate="no">{text}</span>
{/snippet}

<div class="grid gap-6">
	<section class="grid gap-2">
		<h2 class="text-base font-medium">{t('srvset_features')}</h2>
		<ul class="grid gap-x-8 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-3">
			{#each list.features as feature (feature.id)}
				<li class="flex items-center justify-between gap-3">
					<span>{t(`srvset_feature_${feature.id}`)}</span>
					<Badge variant="outline" tone={feature.on ? 'success' : 'neutral'}>{t(feature.on ? 'common_on' : 'common_off')}</Badge>
				</li>
			{/each}
		</ul>
	</section>
	{#each groups as group (group.id)}
		<section class="grid gap-2">
			<h2 class="text-base font-medium">{t(`srvset_group_${group.id}`)}</h2>
			<DataTable rows={group.rows} {columns} label={t(`srvset_group_${group.id}`)} empty="" rowKey={(row) => row.name}>
				{#snippet cell(row, column)}
					{#if column.key === 'name'}
						{@render value(row.name)}
					{:else if row.value != null}
						{@render value(row.value)}
					{:else}
						<span class="inline-flex min-w-0 flex-wrap items-center gap-2">
							{#if row.set}
								<Badge variant="outline" tone="success">{t('srvset_set')}</Badge>
								{#if row.source}<span class="text-muted-foreground text-sm">{t(row.source === 'file' ? 'srvset_from_file' : 'srvset_as_value')}</span>{/if}
							{:else if row.fallback != null}
								<Badge variant="outline" tone="neutral">{t('srvset_default')}</Badge>
								{@render value(row.fallback)}
							{:else}
								<Badge variant="outline" tone="neutral">{t('srvset_not_set')}</Badge>
							{/if}
						</span>
					{/if}
				{/snippet}
			</DataTable>
		</section>
	{/each}
</div>
