<script lang="ts">
	import History from '@lucide/svelte/icons/history';
	import { goto } from '$app/navigation';
	import { buttonVariants } from '@more-than-code/product-kit-web/button';
	import { DataTable, type Column } from '@more-than-code/product-kit-web/data-table';
	import * as Dialog from '@more-than-code/product-kit-web/dialog';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import LocalTime from '$lib/components/LocalTime.svelte';
	import MessageText from '$lib/components/MessageText.svelte';
	import { leftOut, sizeText, type DatabaseRun } from '$lib/database-shape';
	import { postAction } from '$lib/forms';
	import { t } from '$lib/i18n';
	import DatabaseRunState from './DatabaseRunState.svelte';

	/** The newest backups of one database, read when it opens. */
	let { name, action }: { name: string; action: string } = $props();

	let runs = $state.raw<DatabaseRun[] | null>(null);
	let message = $state<string | null>(null);
	let reading = 0;

	async function load() {
		const turn = ++reading;
		runs = null;
		message = null;
		const form = new FormData();
		form.set('name', name);
		let read: DatabaseRun[] | null = null;
		let failure: string | null = null;
		try {
			const result = await postAction(action, form);
			if (result.type === 'redirect') return void goto(result.location);
			const data = result.type === 'success' || result.type === 'failure' ? result.data : null;
			read = (data?.runs as DatabaseRun[] | null | undefined) ?? null;
			failure = read ? null : ((data?.message as string | null | undefined) ?? t('api_unavailable'));
		} catch {
			failure = t('api_unavailable');
		}
		// A read from before the dialog closed and opened again does not count.
		if (turn !== reading) return;
		runs = read;
		message = failure;
	}

	const columns = $derived<Column<DatabaseRun>[]>([
		{ key: 'when', label: t('db_when'), value: (run) => run.created_at },
		{ key: 'result', label: t('db_result'), value: (run) => run.state, class: 'whitespace-normal wrap-anywhere' },
		{ key: 'size', label: t('db_size'), value: (run) => (run.state === 'succeeded' ? run.bytes : null), class: 'whitespace-normal wrap-anywhere' }
	]);
</script>

<Dialog.Root onOpenChange={(open) => open && void load()}>
	<Dialog.Trigger class={buttonVariants({ variant: 'outline' })}>
		<History class="size-4" />
		{t('db_history')}
	</Dialog.Trigger>
	<Dialog.Content class="flex max-h-[calc(100dvh-2rem)] flex-col overflow-y-auto sm:max-w-2xl">
		<Dialog.Header class="pr-8">
			<Dialog.Title class="break-words">{t('db_history_title', { name })}</Dialog.Title>
			<Dialog.Description>{t('db_history_about')}</Dialog.Description>
		</Dialog.Header>
		{#if message}
			<Notice tone="error"><MessageText text={message} /></Notice>
		{:else if runs == null}
			<p class="text-muted-foreground text-sm" role="status">{t('snippet_loading')}</p>
		{:else}
			<DataTable rows={runs} {columns} rowKey={(run) => run.id} label={t('db_history_title', { name })} empty={t('db_history_none')} pageSize={10} expandable={(run) => run.log_tail.length > 0}>
				{#snippet cell(run, column)}
					{#if column.key === 'when'}
						<LocalTime iso={run.created_at} />
					{:else if column.key === 'result'}
						<DatabaseRunState {run} />
					{:else if run.state === 'succeeded'}
						<span class="grid gap-1">
							<span>{sizeText(run)}</span>
							{#if !run.stored}<span class="text-muted-foreground">{t('db_deleted_file')}</span>{/if}
							{#each leftOut(run) as line (line)}<span class="text-muted-foreground wrap-anywhere">{line}</span>{/each}
						</span>
					{/if}
				{/snippet}
				{#snippet detail(run)}
					<!-- The job's own output: plain text, never a link. -->
					<pre class="bg-muted max-h-60 overflow-auto rounded-md p-2 font-mono text-xs break-words whitespace-pre-wrap">{run.log_tail.join('\n')}</pre>
				{/snippet}
			</DataTable>
		{/if}
		<div>
			<Dialog.Close type="button" class={buttonVariants({ variant: 'outline' })}>{t('run_close')}</Dialog.Close>
		</div>
	</Dialog.Content>
</Dialog.Root>
