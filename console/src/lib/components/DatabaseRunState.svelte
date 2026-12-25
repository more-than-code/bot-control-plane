<script lang="ts">
	import MessageText from '$lib/components/MessageText.svelte';
	import StatusBadge from '$lib/components/StatusBadge.svelte';
	import { runGoing, type DatabaseRun, type HeldService } from '$lib/database-shape';
	import { t, type TextKey } from '$lib/i18n';

	/** How a run of a database went: its state, why it waits or failed, and the services it stopped. */
	let { run }: { run: DatabaseRun } = $props();
	const GOOD = { backup: 'db_state_succeeded', test: 'db_state_test_ok', restore: 'db_state_restore_ok', check: 'db_state_test_ok' } as const satisfies Record<DatabaseRun['kind'], TextKey>;
	const state = $derived(run.checking ? t('db_state_checking') : run.state === 'succeeded' ? t(GOOD[run.kind]) : t(`db_state_${run.state}`));
	const why = $derived(run.state === 'failed' ? run.reason : run.state === 'queued' ? run.wait : null);
	const about = $derived(run.state === 'failed' && run.reason_names.length > 0 ? `: ${run.reason_names.join(t('common_list_separator'))}` : '');

	const listed = (states: ReadonlyArray<HeldService['state']>) =>
		run.services
			.filter((service) => states.includes(service.state))
			.map((service) => t('db_service_on', { name: service.name, host: service.host_name }))
			.join(t('common_list_separator'));
	// The backup of a move holds the services until the move ends, long after its own end.
	const held = $derived(runGoing(run) || run.kind === 'backup' ? listed(['stopped']) : '');
	const left = $derived(listed(['left']));
	const failed = $derived(listed(['not_started']));
</script>

<span class="grid min-w-0 justify-items-start gap-1">
	<StatusBadge status={runGoing(run) ? 'in_flight' : run.state} text={state} />
	{#if run.checking}<span class="text-muted-foreground">{t('db_checking')}</span>{/if}
	{#if why}
		<span class="text-muted-foreground min-w-0 wrap-anywhere"><MessageText text={why.msg + about} />{#if run.error_code}{' '}<span class="font-mono" translate="no">({run.error_code})</span>{/if}</span>
	{/if}
	{#if held}<span class="text-muted-foreground wrap-anywhere">{t(run.kind === 'backup' ? 'move_services_held' : 'db_services_held', { names: held })}</span>{/if}
	{#if left}<span class="text-muted-foreground wrap-anywhere">{t('move_services_left', { names: left })}</span>{/if}
	{#if failed}<span class="text-destructive wrap-anywhere">{t('db_services_failed', { names: failed })}</span>{/if}
</span>
