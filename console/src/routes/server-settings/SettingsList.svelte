<script lang="ts">
	import { Badge } from '@more-than-code/product-kit-web/badge';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { t } from '$lib/i18n';
	import type { ServerSetting } from '$lib/owner-settings';

	/** The section's settings that only the server's own file changes. What can be saved stands above it (`SavedKeys`). */
	let { rows }: { rows: ServerSetting[] } = $props();

	const columns = $derived<Column<ServerSetting>[]>([
		{ key: 'name', label: t('srvset_setting'), class: 'sm:w-96 whitespace-normal' },
		{ key: 'state', label: t('srvset_state'), class: 'whitespace-normal' }
	]);
</script>

{#snippet value(text: string)}
	<span class="min-w-0 font-mono text-sm [overflow-wrap:anywhere]" translate="no">{text}</span>
{/snippet}

<section id="server-file" class="grid gap-2">
	<h2 class="text-base font-medium">{t('srvset_file')}</h2>
	<p class="text-muted-foreground text-sm">{t('srvset_file_about')}</p>
	<DataTable {rows} {columns} label={t('srvset_file')} empty="" rowKey={(row) => row.name}>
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
