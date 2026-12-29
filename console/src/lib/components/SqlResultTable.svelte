<script lang="ts">
	import { CopyButton } from '@more-than-code/product-kit-web/copy-button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { i18n, t } from '$lib/i18n';
	import { resultText, type SqlResult, type SqlStatement } from '$lib/sql-shape';

	/** What one statement returned. The values are data: text only, never HTML or a link. */
	let { result, statement, title }: { result: SqlResult; statement: SqlStatement; title: string } = $props();

	type Row = { n: number; cells: Array<string | null> };
	const rows = $derived<Row[]>(result.rows.map((cells, index) => ({ n: index + 1, cells })));
	// The row's number is its title on a phone, so that every value there has its column's name. The table leaves out
	// a field without a value there: NULL counts as one, so only empty text is left out.
	const columns = $derived<Column<Row>[]>([
		{ key: 'n', label: '#', value: (row) => row.n, phoneTitle: true, class: 'align-top text-muted-foreground sm:w-10' },
		...result.columns.map((label, index): Column<Row> => ({ key: String(index), label, value: (row) => row.cells[index] ?? 'NULL', class: 'align-top whitespace-normal wrap-anywhere sm:min-w-28 sm:max-w-96' }))
	]);
	const number = (value: number) => new Intl.NumberFormat(i18n.locale).format(value);
	const changed = $derived(statement.affected == null ? '' : t('sql_affected', { shown: number(statement.affected) }));
	// A statement without columns has no rows to count, only rows it changed.
	const counted = $derived(changed && result.columns.length === 0 ? changed : t('db_rows', { count: statement.row_count, shown: number(statement.row_count) }));
	const about = $derived(t('sql_result_line', { rows: counted, ms: number(statement.ms) }));
</script>

{#snippet copy()}
	<CopyButton value={resultText(result)} label={t('sql_copy')} />
{/snippet}

<section class="min-w-0">
	<PageHeader level={2} {title} subtitle={about} actions={result.rows.length > 0 ? copy : undefined} />
	{#if statement.cut}<Notice class="mb-3" text={t('sql_cut')} />{/if}
	{#if changed && result.columns.length > 0}<p class="mb-3 text-sm">{changed}</p>{/if}
	{#if result.columns.length > 0}
		<DataTable {rows} {columns} rowKey={(row) => String(row.n)} label={title} empty={t('sql_no_rows')} pageSize={50}>
			{#snippet cell(row, column)}
				{#if column.key === 'n'}
					<span class="sm:hidden">{t('sql_row')} </span>{row.n}
				{:else}
					{@const value = row.cells[Number(column.key)]}
					{#if value === null}<span class="text-muted-foreground italic" translate="no">NULL</span>{:else}<span class="font-mono text-xs whitespace-pre-wrap" translate="no">{value}</span>{/if}
				{/if}
			{/snippet}
		</DataTable>
	{/if}
</section>
