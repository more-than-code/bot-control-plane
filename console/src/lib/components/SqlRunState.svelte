<script lang="ts">
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { t } from '$lib/i18n';
	import { lineAt, type SqlRun } from '$lib/sql-shape';

	/** How a SQL run went, with what Postgres said. `text` leaves out the state's badge, inside a notice. */
	let { run, text = false }: { run: SqlRun; text?: boolean } = $props();
	const going = $derived(run.state === 'queued' || run.state === 'running');
	const why = $derived(run.state === 'failed' ? run.reason : run.state === 'queued' ? run.wait : null);
	const where = $derived.by(() => {
		const error = run.error;
		if (!error || error.statement === 0) return '';
		return error.position > 0 ? t('sql_where', { n: error.statement, line: lineAt(run.sql, error.position) }) : t('sql_where_statement', { n: error.statement });
	});
</script>

<span class="grid min-w-0 justify-items-start gap-1 wrap-anywhere">
	{#if !text}<StatusBadge status={going ? 'in_flight' : run.state} text={run.state === 'succeeded' ? t(run.kind === 'try' ? 'sql_ok_try' : run.kind === 'change' ? 'sql_ok_change' : 'sql_ok') : t(`db_state_${run.state}`)} />{/if}
	{#if why}<span><MessageText text={why.msg} /></span>{/if}
	{#if run.error?.message}
		<!-- Postgres's own words, which can repeat what the statement or the data says: plain text. -->
		<span class="font-mono text-xs whitespace-pre-wrap" translate="no" lang="en">{run.error.message}{run.error.code ? ` (${run.error.code})` : ''}</span>
	{/if}
	{#if where}<span class="text-muted-foreground">{where}</span>{/if}
</span>
