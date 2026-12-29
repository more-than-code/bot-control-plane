<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { t, type TextKey } from '$lib/i18n';
	import { settingGroups, type ServerSetting, type ServerSettings } from '$lib/owner-settings';

	/** What is on, then one table per group. View only. The keys that can be saved stand above it (`SavedKeys`). */
	let { list }: { list: ServerSettings } = $props();

	/** Where a key saved here stands, beside its state. */
	function savedText(row: ServerSetting): TextKey | null {
		if (row.pending === 'restart') return 'srvset_at_restart';
		if (row.pending === 'unused') return 'srvset_unused';
		return row.origin === 'console' ? 'srvset_saved_here' : null;
	}

	const columns = $derived<Column<ServerSetting>[]>([
		{ key: 'name', label: t('srvset_setting'), class: 'sm:w-96 whitespace-normal' },
		{ key: 'state', label: t('srvset_state'), class: 'whitespace-normal' }
	]);
	const groups = $derived(settingGroups(list));
</script>

{#snippet value(text: string)}
	<span class="min-w-0 font-mono text-sm [overflow-wrap:anywhere]" translate="no">{text}</span>
{/snippet}

<section id="server-file" class="grid gap-6" aria-labelledby="server-file-title">
	<h2 id="server-file-title" class="text-base font-medium">{t('srvset_on_server')}</h2>
	<section id="features" class="grid gap-2">
		<h3 class="text-sm font-medium">{t('srvset_features')}</h3>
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
		<section id={group.id} class="grid gap-2">
			<h3 class="text-sm font-medium">{t(`srvset_group_${group.id}`)}</h3>
			<DataTable rows={group.rows} {columns} label={t(`srvset_group_${group.id}`)} empty="" rowKey={(row) => row.name}>
				{#snippet cell(row, column)}
					{#if column.key === 'name'}
						{@render value(row.name)}
					{:else if row.value != null && !savedText(row)}
						{@render value(row.value)}
					{:else}
						{@const saved = savedText(row)}
						<span class="inline-flex min-w-0 flex-wrap items-center gap-2">
							{#if row.value != null}
								{@render value(row.value)}
							{:else if row.set}
								<Badge variant="outline" tone="success">{t('srvset_set')}</Badge>
								{#if row.source}<span class="text-muted-foreground text-sm">{t(row.source === 'file' ? 'srvset_from_file' : 'srvset_as_value')}</span>{/if}
							{:else if row.fallback != null}
								<Badge variant="outline" tone="neutral">{t('srvset_default')}</Badge>
								{@render value(row.fallback)}
							{:else}
								<Badge variant="outline" tone="neutral">{t('srvset_not_set')}</Badge>
							{/if}
							{#if saved}<span class="text-muted-foreground text-sm">{t(saved)}</span>{/if}
						</span>
					{/if}
				{/snippet}
			</DataTable>
		</section>
	{/each}
</section>
