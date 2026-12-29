<script lang="ts">
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import SqlResultTable from '$lib/components/SqlResultTable.svelte';
	import SqlRunState from '$lib/components/SqlRunState.svelte';
	import { t } from '$lib/i18n';
	import type { SqlOutcome } from '$lib/sql-shape';

	/** What a SQL run that ended did: whether it was kept, why it failed, and its rows. */
	let { outcome }: { outcome: SqlOutcome } = $props();
</script>

{#if outcome.state === 'failed'}
	<!-- A change whose end nobody saw may stand, and its reason says so. -->
	<Notice tone={outcome.reason?.code === 'unknown' ? 'warning' : 'error'}><SqlRunState run={outcome} text /></Notice>
{:else if outcome.kind === 'try'}
	<Notice tone="info">{t('sql_tried')}{#if outcome.unguarded}{' '}{t('sql_unguarded')}{/if}</Notice>
{:else if outcome.kind === 'change'}
	<Notice tone="success">{t('sql_kept')}</Notice>
{/if}
{#if outcome.rows_gone}
	<Notice tone="info">{t('sql_rows_gone')}</Notice>
{/if}
{#each outcome.results as result, index (`${outcome.id} ${index}`)}
	{#if outcome.statements[index]}
		<SqlResultTable {result} statement={outcome.statements[index]} title={outcome.results.length > 1 ? t('sql_result_n', { n: index + 1 }) : t('sql_result')} />
	{/if}
{/each}
