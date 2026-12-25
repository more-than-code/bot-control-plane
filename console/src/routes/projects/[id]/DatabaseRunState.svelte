<script lang="ts">
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { runGoing, type DatabaseRun } from '$lib/database-shape';
	import { t } from '$lib/i18n';

	/** How a backup went: its state, and why it waits or failed. */
	let { run }: { run: DatabaseRun } = $props();
	const why = $derived(run.state === 'failed' ? run.reason : run.state === 'queued' ? run.wait : null);
</script>

<span class="grid min-w-0 justify-items-start gap-1">
	<StatusBadge status={runGoing(run) ? 'in_flight' : run.state} text={t(`db_state_${run.state}`)} />
	{#if why}
		<span class="text-muted-foreground min-w-0 break-words"><MessageText text={why.msg} />{#if run.error_code}{' '}<span class="font-mono" translate="no">({run.error_code})</span>{/if}</span>
	{/if}
</span>
